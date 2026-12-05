#!/usr/bin/env python3
"""dia-mcp: a Dia Browser MCP server built with FastMCP.

Controls the Dia browser the user already has open, through a local bridge and a
browser extension. No launch flags, no restarts.

The tool surface deliberately mirrors chrome-devtools-mcp: same tool names, same
`pageId` routing, same `uid` element references. Anything chrome-devtools-mcp can
do that Dia cannot (Lighthouse, traces, screencast, heap snapshots) is present as a
tool and fails with an explicit message instead of silently missing.

Every bridge command carries this process's `AGENT_ID` (agent_lease.py), so the extension
can hand back only the tabs this server opened.
"""
from __future__ import annotations

import base64
import json
import os
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
from typing import Any, Literal

from fastmcp import FastMCP
from fastmcp.exceptions import ToolError
from fastmcp.utilities.types import Image

# A harness starts this file by absolute path from any directory, so the repo root is not always
# on sys.path; bridge_command.py (the pure rules, stdlib only) sits beside it.
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from bridge_command import poll_diagnosis, bridge_opener, bridge_url_refusal, token_refusal  # noqa: E402
from agent_lease import AGENT_ID, stamp  # noqa: E402
import exit_release  # noqa: E402

BRIDGE = os.environ.get("DIA_BRIDGE_URL", "http://127.0.0.1:9777")
CALL_TIMEOUT = float(os.environ.get("DIA_CALL_TIMEOUT", "60"))
HERE = os.path.dirname(os.path.abspath(__file__))

mcp = FastMCP(
    name="dia-mcp",
    instructions=(
        "Controls the Dia browser the user already has open. Tool names, pageId routing "
        "and uid element references follow chrome-devtools-mcp. Start with list_pages, "
        "then take_snapshot to get uids. Page calls focus the tab, because Dia freezes "
        "background tabs. Claim a page with dia_claim, and call dia_close_session when "
        "finished: it closes this session's tabs and detaches."
    ),
)

_state: dict[str, Any] = {
    "attached_tab": None,
    "current": None,
    # The window this session borrowed, so `dia_release` can give it back. Set by a claim
    # that asked the extension for one; a claim by tab id borrows no window, because that
    # tab may be sitting in a window of Jay's.
    "window": None,
}
_pages: dict[int, int] = {}          # pageId -> tabId
_tab_to_page: dict[int, int] = {}    # tabId -> pageId
_next_page_id = 1
_uids: dict[str, int] = {}           # "page:uid" -> backendNodeId
_net_ids: dict[int, list[str]] = {}  # pageId -> [requestId]
_console_ids: dict[int, list[dict]] = {}
_bridge_spawn: dict[str, bool] = {"tried": False}

# Which tab the *calling* thread is reading. This was one process-global (`_state["attached_tab"]`)
# until 4 Dec 2026: `_use_page` wrote it just before a read and `_tabbed` stamped the read from it,
# so two tool calls running at once in one server could be stamped with each other's tab and a read
# came back with another page's document without raising - the shape of the two-lane misread ruled
# VOID as row 6. Routing is now per caller. The global keeps the last attach for `dia_status`, and is
# no longer the source a command is stamped from.
_CALLER = threading.local()


def _caller_tab() -> int | None:
    return getattr(_CALLER, "tab", None)


def _set_caller_tab(tab_id: int | None) -> None:
    _CALLER.tab = tab_id


# --------------------------------------------------------------------------
# bridge transport
# --------------------------------------------------------------------------
def _bridge_alive() -> bool:
    if bridge_url_refusal(BRIDGE):
        return False
    try:
        with bridge_opener().open(BRIDGE + "/health", timeout=1.5) as r:
            return r.status == 200
    except Exception:
        return False


def _ensure_bridge() -> None:
    if _bridge_alive() or _bridge_spawn["tried"]:
        return
    _bridge_spawn["tried"] = True
    bridge_py = os.path.join(HERE, "tools", "bridge.py")
    if not os.path.exists(bridge_py):
        return
    subprocess.Popen(
        [sys.executable, bridge_py, "serve"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        start_new_session=True,
    )
    for _ in range(20):
        if _bridge_alive():
            return
        time.sleep(0.25)


def _bridge_token() -> str:
    """The bridge refuses calls without x-bridge-token since 20 Nov; read it per call, never log it."""
    try:
        with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".bridge-token"), encoding="utf-8") as fh:
            return fh.read().strip()
    except OSError:
        return ""


def _bridge(cmd: dict[str, Any], timeout: float | None = None) -> dict[str, Any]:
    refused = bridge_url_refusal(BRIDGE)
    if refused:
        # Refused before any socket opens: nothing of this session leaves the machine.
        raise ToolError(refused)
    if not _bridge_alive():
        _ensure_bridge()
    # Every command to the bridge leaves through here, so this one line gives all of them an
    # identity - page calls, status, health and the wake (pagehands P1, 4 Dec 2026). The extension
    # uses it to release only this process's tabs; ownership is `extension/owners.js`.
    payload = {"cmd": stamp(cmd, AGENT_ID), "timeout": timeout or CALL_TIMEOUT}
    # A process that has reached this line may now own a tab, so it must give it back even when
    # it is killed rather than asked to detach (pagehands P3). Armed once, from the single path
    # every command takes; a process that never sends anything registers nothing.
    exit_release.arm(lambda: exit_release.send(BRIDGE, _bridge_token(), AGENT_ID))
    req = urllib.request.Request(
        BRIDGE + "/request",
        data=json.dumps(payload).encode(),
        headers={"content-type": "application/json", "x-bridge-token": _bridge_token()},
    )
    try:
        with bridge_opener().open(req, timeout=(timeout or CALL_TIMEOUT) + 10) as r:
            return json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        # A refusal (409/403) is the bridge answering, not a missing one. Its body is the
        # sentence that says what to do ("wait until inflight 0", "pass force:true"); losing
        # it reports "bridge unreachable" at the one moment the repair matters (3 Dec review).
        try:
            body = json.loads(e.read() or b"{}")
        except Exception:
            body = {}
        said = str((body or {}).get("error") or "").strip() if isinstance(body, dict) else ""
        # A refused token is the failure a stranger meets most often - a token made after the
        # extension was loaded, or written on one side only. The bridge now carries the repair
        # itself (`bridge_command.token_refusal`); this keeps the sentence complete against a
        # bridge started before that change, and `token_refusal` is idempotent, so the pair never
        # doubles the same three steps.
        if e.code in (401, 403) and ("token" in said.lower() or not said):
            raise ToolError(token_refusal(said)) from None
        raise ToolError(said or f"bridge refused the command (HTTP {e.code}).") from None
    except Exception as e:
        raise ToolError(
            f"bridge unreachable ({type(e).__name__}: {e}). Check that Dia is running with "
            "the dia-mcp extension loaded: chrome://extensions, Developer mode, Load unpacked."
        )


def _health() -> dict:
    """The bridge's own account of itself, or {} when it cannot be asked."""
    if bridge_url_refusal(BRIDGE):
        return {}
    try:
        with bridge_opener().open(BRIDGE + "/health", timeout=2) as r:
            return json.loads(r.read() or b"{}")
    except Exception:
        return {}


def _poller_age() -> float | None:
    """Seconds since the extension last polled the bridge, or None if unknown."""
    return _health().get("last_poll_seconds_ago")


def _wake_dia() -> bool:
    """Bring Dia forward so Chrome revives the parked service worker.

    Manifest V3 kills an extension worker after ~30s without events, and a pending
    fetch does not count. Nothing wakes it while the browser sits in the background,
    but activating the app fires window and tab events. Off unless DIA_WAKE=1,
    because it takes the owner's screen.
    """
    # Off by default (1 Dec 2026): `open -a Dia` takes the owner's screen. The bridge now
    # re-queues work an asleep worker never took, and the 1-minute alarm wakes it.
    if os.environ.get("DIA_WAKE", "0") != "1" or sys.platform != "darwin":
        return False
    try:
        subprocess.run(
            ["open", "-a", "Dia"],
            check=False,
            timeout=10,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        return True
    except Exception:
        return False


## Commands that carry their own tab handling in the extension (mirrors TAB_AGNOSTIC there).
# Everything else is a command *about one tab* and must name it. Without the name the
# extension used whichever tab it had touched last, and Dia runs more than one service
# worker, so two MCP servers driving two tabs at once read each other's page — measured
# on 3 Dec 2026 with two servers at once (A asked page 13 and got B's tab).
_TAB_AGNOSTIC = {
    "status", "list_tabs", "claim", "release", "attach", "detach", "new_window",
    "list_windows", "close_window", "ensure_window", "tidy_windows", "create_tab",
    "close_tab", "activate_tab", "reload_extension",
}


def _tabbed(cmd: dict[str, Any]) -> dict[str, Any]:
    """Give a tab-targeted command the tab this *caller* is attached to, if it names none."""
    if cmd.get("type") in _TAB_AGNOSTIC or "tabId" in cmd:
        return cmd
    tab = _caller_tab()
    if tab is None:
        tab = _state.get("attached_tab")
    if tab is None:
        return cmd
    return {**cmd, "tabId": tab}


def _call(cmd: dict[str, Any], timeout: float | None = None) -> Any:
    cmd = _tabbed(cmd)
    window = timeout or CALL_TIMEOUT
    age = _poller_age()
    if age is None or age > 10:
        # Parked worker: waking first turns a 30s stall into a normal call.
        _wake_dia()
    res = _bridge(cmd, window)
    if (
        not res.get("ok")
        and "timeout waiting for extension" in str(res.get("error") or "")
        and res.get("started") is False
        and res.get("withdrawn")
    ):
        # Retry only what the bridge proves never started and can no longer start:
        # a second send of a click that did run would click twice.
        _wake_dia()
        res = _bridge(cmd, max(45.0, window))
    if not res.get("ok"):
        error = str(res.get("error") or "unknown bridge error")
        if "timeout waiting for extension" in error:
            state = (
                "It started, so it may still finish: check the page before repeating it."
                if res.get("started")
                else "It never started."
            )
            stale = poll_diagnosis(_health())
            if stale:
                # "Timed out" and "turned away" look identical from here unless we ask.
                raise ToolError(f"Dia's extension did not answer. {stale}")
            raise ToolError(
                f"Dia's extension did not answer in time. {state} Its worker may be parked: "
                "call status to wake it (the 1-minute alarm also does), then call again. If it "
                "never answers, reload the extension in chrome://extensions."
            )
        raise ToolError(error)
    return res.get("result")


def _cdp(method: str, params: dict[str, Any] | None = None, timeout: float | None = None) -> dict[str, Any]:
    res = _call({"type": "cdp", "method": method, "params": params or {}}, timeout)
    if isinstance(res, dict):
        error = res.get("error")
        if error:
            message = error.get("message") if isinstance(error, dict) else str(error)
            raise ToolError(f"{method} failed: {message}")
        if "result" in res:
            inner = res.get("result")
            return inner if isinstance(inner, dict) else {}
    return res or {}


def _ensure_dom() -> None:
    """Prime the DOM agent. resolveNode, getBoxModel and CSS all fail without it."""
    _cdp("DOM.getDocument", {"depth": 1})


# --------------------------------------------------------------------------
# pages and elements
# --------------------------------------------------------------------------
def _refresh_pages() -> dict[int, int]:
    global _next_page_id
    tabs = _call({"type": "list_tabs"}, timeout=20) or []
    live = {int(t["tabId"]): t for t in tabs}
    for tab_id in list(_tab_to_page):
        if tab_id not in live:
            pid = _tab_to_page.pop(tab_id)
            _pages.pop(pid, None)
    for tab_id in live:
        if tab_id not in _tab_to_page:
            _tab_to_page[tab_id] = _next_page_id
            _pages[_next_page_id] = tab_id
            _next_page_id += 1
    return _pages


def _use_page(pageId: int | None) -> int:
    """Attach to the page (default: current, else most recent) and focus it."""
    pages = _refresh_pages()
    # An id the caller *named* and that no longer exists is an error, not an invitation to
    # pick one. `pid not in pages` below cannot tell "passed nothing" from "passed a page
    # that is gone", and the fallback served such a call from `max(pages)` - measured
    # 4 Dec 2026: a read addressed to page 9999 came back with another tab's document and no
    # error, which is how two-lane runs read each other's page. `close_page` already raises.
    if pageId is not None and pageId not in pages:
        raise ToolError(
            "unknown pageId %d: that page is closed or was never opened. "
            "Call list_pages for the current ids." % pageId)
    pid = pageId if pageId is not None else _state["current"]
    if pid is None or pid not in pages:
        if not pages:
            raise ToolError("no web tabs open in Dia")
        pid = max(pages)
    tab_id = pages[pid]
    if _caller_tab() != tab_id:
        _call({"type": "attach", "tabId": tab_id}, timeout=30)
        _set_caller_tab(tab_id)
    _state["attached_tab"] = tab_id
    _call({"type": "cdp", "method": "Page.bringToFront", "params": {}}, timeout=15)
    _state["current"] = pid
    return pid


def _page_line(pid: int, tab_id: int, info: dict[str, Any]) -> str:
    mark = " [selected]" if _state["current"] == pid else ""
    return f"{pid}: {info.get('title') or '(no title)'} ({info.get('url') or ''}){mark}"


def _pages_text() -> str:
    pages = _refresh_pages()
    tabs = {int(t["tabId"]): t for t in (_call({"type": "list_tabs"}, timeout=20) or [])}
    lines = [f"{pid}: {tabs[tid].get('title') or '(no title)'} ({tabs[tid].get('url') or ''})"
             + (" [selected]" if _state["current"] == pid else "")
             for pid, tid in sorted(pages.items()) if tid in tabs]
    return "## Pages\n" + ("\n".join(lines) if lines else "(none)")


def _uid_node(uid: str) -> int:
    backend = _uids.get(uid)
    if backend is None:
        raise ToolError(f"unknown uid {uid!r}. Call take_snapshot first and use a uid from it.")
    return backend


def _resolve_object(backend_node_id: int) -> str:
    _ensure_dom()
    res = _cdp("DOM.resolveNode", {"backendNodeId": backend_node_id})
    obj = (res.get("object") or {})
    if not obj.get("objectId"):
        raise ToolError("could not resolve that element; take a fresh snapshot")
    return obj["objectId"]


def _call_on_element(backend_node_id: int, function: str, args: list[Any] | None = None) -> Any:
    object_id = _resolve_object(backend_node_id)
    params: dict[str, Any] = {
        "objectId": object_id,
        "functionDeclaration": function,
        "returnByValue": True,
        "awaitPromise": True,
    }
    if args:
        params["arguments"] = [{"value": a} for a in args]
    res = _cdp("Runtime.callFunctionOn", params)
    if res.get("exceptionDetails"):
        detail = res["exceptionDetails"]
        raise ToolError(str((detail.get("exception") or {}).get("description") or detail.get("text")))
    return (res.get("result") or {}).get("value")


def _box(backend_node_id: int) -> dict[str, float]:
    _ensure_dom()
    model = _cdp("DOM.getBoxModel", {"backendNodeId": backend_node_id}).get("model") or {}
    quad = model.get("content") or model.get("border") or []
    if len(quad) < 8:
        raise ToolError("element has no box; is it visible?")
    xs, ys = quad[0::2], quad[1::2]
    x, y = (min(xs) + max(xs)) / 2, (min(ys) + max(ys)) / 2
    return {"x": x, "y": y, "width": max(xs) - min(xs), "height": max(ys) - min(ys)}


def _mouse(event: str, x: float, y: float, button: str = "left", clicks: int = 1) -> None:
    _cdp("Input.dispatchMouseEvent", {
        "type": event, "x": x, "y": y, "button": button,
        "clickCount": clicks, "buttons": 1 if event != "mouseReleased" else 0,
    })


_KEY_CODES = {
    "Enter": (13, "\r"), "Tab": (9, "\t"), "Escape": (27, ""), "Backspace": (8, ""),
    "Delete": (46, ""), "ArrowUp": (38, ""), "ArrowDown": (40, ""),
    "ArrowLeft": (37, ""), "ArrowRight": (39, ""), "Home": (36, ""), "End": (35, ""),
    "PageUp": (33, ""), "PageDown": (34, ""), " ": (32, " "),
}
_MODIFIERS = {"Alt": 1, "Control": 2, "Meta": 4, "Shift": 8}


def _press_key(key: str) -> None:
    parts = key.split("+")
    mods = 0
    for p in parts[:-1]:
        if p in _MODIFIERS:
            mods |= _MODIFIERS[p]
    base = parts[-1]
    code, text = _KEY_CODES.get(base, (ord(base[0]) if len(base) == 1 else 0, base if len(base) == 1 else ""))
    common = {"key": base, "code": base, "windowsVirtualKeyCode": code,
              "nativeVirtualKeyCode": code, "modifiers": mods}
    if text and not mods:
        common["text"] = text
    _cdp("Input.dispatchKeyEvent", {**common, "type": "keyDown"})
    _cdp("Input.dispatchKeyEvent", {**common, "type": "keyUp"})


def _snapshot_text(page_id: int) -> str:
    global _uids
    res = _call({"type": "snapshot"}) or {}
    elements = res.get("elements") or []
    lines, index = [], 0
    for key in [k for k in _uids if k.startswith(f"{page_id}:")]:
        _uids.pop(key, None)
    lines.append(f"## Latest page snapshot")
    for el in elements:
        backend = el.get("backendNodeId")
        if backend is None:
            continue
        index += 1
        uid = f"{page_id}_{index}"
        _uids[uid] = int(backend)
        lines.append(f'uid={uid} {el.get("role", "generic")} "{str(el.get("name", ""))[:120]}"')
    return "\n".join(lines)


def _unsupported(what: str, why: str, alternative: str) -> ToolError:
    return ToolError(f"{what} is not available when driving Dia. {why} Use {alternative} instead.")


# --------------------------------------------------------------------------
# page tools
# --------------------------------------------------------------------------
@mcp.tool
def list_pages() -> str:
    """List the open pages in Dia.

    Each line is `pageId: title (url)`. Pass the pageId to the other tools.
    """
    return _pages_text()


@mcp.tool
def new_page(url: str, timeout: float = 15.0) -> str:
    """Open a URL in a new tab and switch to it.

    Args:
        url: Address to open.
        timeout: Seconds to wait for the tab to appear.
    """
    # Background, in the harness's own window (3 Dec 2026). `active:True` used to move Jay's
    # own tab selection every time any session opened a page for itself, which is also what made
    # one session able to disturb another's screen. The tab is activated below, unfocused, so
    # Dia does not park it — the freeze rule needs one activation, not the user's attention.
    created = _call({"type": "create_tab", "url": url, "active": False}, timeout=timeout) or {}
    _state["attached_tab"] = None
    _set_caller_tab(None)
    tab_id = int(created.get("tabId") or 0)
    # The new tab can take a moment to show up in the tab list.
    deadline = time.time() + max(2.0, timeout)
    page_id = None
    while time.time() < deadline:
        _refresh_pages()
        page_id = _tab_to_page.get(tab_id)
        if page_id is not None:
            break
        time.sleep(0.2)
    if page_id is None:
        raise ToolError("the new tab did not show up; call list_pages")
    try:
        _call({"type": "activate_tab", "tabId": tab_id, "focus": False}, timeout=15)
    except Exception:
        pass
    _use_page(page_id)
    return _pages_text()


@mcp.tool
def close_page(pageId: int) -> str:
    """Close a page.

    Args:
        pageId: Page to close, from list_pages.
    """
    pages = _refresh_pages()
    tab_id = pages.get(pageId)
    if tab_id is None:
        raise ToolError(f"unknown pageId {pageId}")
    _call({"type": "close_tab", "tabId": tab_id}, timeout=20)
    if _caller_tab() == tab_id:
        _set_caller_tab(None)
    if _state["attached_tab"] == tab_id:
        _state["attached_tab"] = None
        _state["current"] = None
    _tab_to_page.pop(tab_id, None)
    _pages.pop(pageId, None)
    return _pages_text()


@mcp.tool
def select_page(pageId: int, bringToFront: bool = True) -> str:
    """Make a page the current one for later calls.

    Args:
        pageId: Page to select.
        bringToFront: Show the tab in Dia.
    """
    _use_page(pageId)
    if not bringToFront:
        return f"selected page {pageId}"
    return f"selected page {pageId}"


@mcp.tool
def navigate_page(
    pageId: int | None = None,
    type: Literal["url", "back", "forward", "reload"] = "url",
    url: str | None = None,
    ignoreCache: bool = False,
    handleBeforeUnload: Literal["accept", "dismiss"] = "accept",
) -> str:
    """Navigate, go back, go forward, or reload a page.

    Args:
        pageId: Page to act on. Defaults to the selected page.
        type: What to do.
        url: Target URL, required when type is url.
        ignoreCache: Reload without the HTTP cache.
        handleBeforeUnload: How to answer an unload dialog.
    """
    pid = _use_page(pageId)
    for key in [k for k in list(_uids) if k.startswith(f"{pid}:")]:
        _uids.pop(key, None)
    if type == "url":
        if not url:
            raise ToolError("url is required when type is url")
        res = _call({"type": "navigate", "url": url}, timeout=90) or {}
        if res.get("errorText"):
            raise ToolError(f"navigation failed: {res['errorText']}")
    elif type == "reload":
        _cdp("Page.reload", {"ignoreCache": ignoreCache}, timeout=90)
    elif type in ("back", "forward"):
        expr = "history.back(); true" if type == "back" else "history.forward(); true"
        _call({"type": "eval", "expression": expr})
    else:
        raise ToolError(f"unknown navigation type {type}")
    return f"navigated page {pid} ({type})"


@mcp.tool
def take_snapshot(pageId: int | None = None, verbose: bool = False, filePath: str | None = None) -> str:
    """Capture the page as a list of elements with uids.

    Use the returned uids with click, fill, hover, upload_file and get_css_styles.

    Args:
        pageId: Page to snapshot. Defaults to the selected page.
        verbose: Include every element, not just named ones.
        filePath: Also write the snapshot here.
    """
    pid = _use_page(pageId)
    text = _snapshot_text(pid)
    if filePath:
        with open(filePath, "w") as fh:
            fh.write(text)
        return f"snapshot saved to {filePath} ({len(text)} chars)"
    return text


@mcp.tool
def click(pageId: int | None = None, uid: str = "", dblClick: bool = False, includeSnapshot: bool = False) -> str:
    """Click an element.

    Args:
        pageId: Page holding the element.
        uid: Element uid from take_snapshot.
        dblClick: Double click instead of single.
        includeSnapshot: Append a fresh snapshot to the result.
    """
    pid = _use_page(pageId)
    backend = _uid_node(uid)
    fn = (
        "function(times){ this.scrollIntoView({block:'center'}); "
        "for (let i=0;i<times;i++) this.click(); return (this.innerText||this.value||'').slice(0,80); }"
    )
    label = _call_on_element(backend, fn, [2 if dblClick else 1])
    out = f"clicked uid={uid} ({label})"
    return out + ("\n\n" + _snapshot_text(pid) if includeSnapshot else "")


@mcp.tool
def fill(pageId: int | None = None, uid: str = "", value: str = "", includeSnapshot: bool = False) -> str:
    """Type into an input, textarea, or contenteditable element.

    Args:
        pageId: Page holding the element.
        uid: Element uid from take_snapshot.
        value: Text to enter.
        includeSnapshot: Append a fresh snapshot to the result.
    """
    pid = _use_page(pageId)
    backend = _uid_node(uid)
    fn = """function(v){
      this.focus();
      if (this.isContentEditable) {
        this.textContent = v;
        this.dispatchEvent(new InputEvent('input', {bubbles: true, data: v}));
      } else {
        const proto = this.tagName === 'TEXTAREA'
          ? window.HTMLTextAreaElement.prototype
          : window.HTMLInputElement.prototype;
        const setter = Object.getOwnPropertyDescriptor(proto, 'value').set;
        setter.call(this, v);
        this.dispatchEvent(new Event('input', {bubbles: true}));
        this.dispatchEvent(new Event('change', {bubbles: true}));
      }
      return this.value !== undefined ? this.value : this.textContent;
    }"""
    result = _call_on_element(backend, fn, [value])
    out = f"filled uid={uid} with {result!r}"
    return out + ("\n\n" + _snapshot_text(pid) if includeSnapshot else "")


@mcp.tool
def fill_form(pageId: int | None = None, elements: list[dict[str, Any]] | None = None, includeSnapshot: bool = False) -> str:
    """Fill several fields in one call.

    Args:
        pageId: Page holding the elements.
        elements: List of objects with uid and value.
        includeSnapshot: Append a fresh snapshot to the result.
    """
    if not elements:
        raise ToolError("elements is required, for example [{\"uid\": \"1_3\", \"value\": \"hi\"}]")
    pid = _use_page(pageId)
    done = []
    for item in elements:
        uid = str(item.get("uid") or "")
        if not uid:
            raise ToolError("every element needs a uid")
        done.append(fill(pageId=pid, uid=uid, value=str(item.get("value", ""))))
    out = "\n".join(done)
    return out + ("\n\n" + _snapshot_text(pid) if includeSnapshot else "")


@mcp.tool
def hover(pageId: int | None = None, uid: str = "", includeSnapshot: bool = False) -> str:
    """Move the mouse over an element.

    Args:
        pageId: Page holding the element.
        uid: Element uid from take_snapshot.
        includeSnapshot: Append a fresh snapshot to the result.
    """
    pid = _use_page(pageId)
    box = _box(_uid_node(uid))
    _mouse("mouseMoved", box["x"], box["y"])
    out = f"hovered uid={uid}"
    return out + ("\n\n" + _snapshot_text(pid) if includeSnapshot else "")


@mcp.tool
def drag(pageId: int | None = None, fromUid: str = "", toUid: str = "", includeSnapshot: bool = False) -> str:
    """Drag one element onto another.

    Args:
        pageId: Page holding the elements.
        fromUid: Element to drag.
        toUid: Element to drop on.
        includeSnapshot: Append a fresh snapshot to the result.
    """
    pid = _use_page(pageId)
    start = _box(_uid_node(fromUid))
    end = _box(_uid_node(toUid))
    _mouse("mouseMoved", start["x"], start["y"])
    _mouse("mousePressed", start["x"], start["y"])
    for step in range(1, 6):
        _mouse("mouseMoved", start["x"] + (end["x"] - start["x"]) * step / 5,
               start["y"] + (end["y"] - start["y"]) * step / 5)
        time.sleep(0.02)
    _mouse("mouseReleased", end["x"], end["y"])
    out = f"dragged uid={fromUid} to uid={toUid}"
    return out + ("\n\n" + _snapshot_text(pid) if includeSnapshot else "")


@mcp.tool
def press_key(pageId: int | None = None, key: str = "Enter", includeSnapshot: bool = False) -> str:
    """Press a key or a combination like Control+A.

    Args:
        pageId: Page to send the key to.
        key: Key name, optionally with modifiers.
        includeSnapshot: Append a fresh snapshot to the result.
    """
    pid = _use_page(pageId)
    _press_key(key)
    out = f"pressed {key}"
    return out + ("\n\n" + _snapshot_text(pid) if includeSnapshot else "")


@mcp.tool
def type_text(pageId: int | None = None, text: str = "", submitKey: str | None = None, includeSnapshot: bool = False) -> str:
    """Type text into the focused element.

    Args:
        pageId: Page to type into.
        text: Text to insert.
        submitKey: Key to press afterwards, for example Enter.
        includeSnapshot: Append a fresh snapshot to the result.
    """
    pid = _use_page(pageId)
    _cdp("Input.insertText", {"text": text})
    if submitKey:
        _press_key(submitKey)
    out = f"typed {len(text)} characters"
    return out + ("\n\n" + _snapshot_text(pid) if includeSnapshot else "")


@mcp.tool
def evaluate_script(
    pageId: int | None = None,
    function: str = "",
    args: list[dict[str, Any]] | None = None,
    filePath: str | None = None,
) -> str:
    """Run a JavaScript function in the page and return its value.

    Args:
        pageId: Page to evaluate in.
        function: Function to call, for example "() => document.title".
        args: Arguments, either plain values or objects with a uid key.
        filePath: Write the JSON result here instead of returning it.
    """
    pid = _use_page(pageId)
    if not function:
        raise ToolError("function is required")
    uid_args = [a for a in (args or []) if isinstance(a, dict) and "uid" in a]
    if uid_args:
        object_id = _resolve_object(_uid_node(str(uid_args[0]["uid"])))
        res = _cdp("Runtime.callFunctionOn", {
            "objectId": object_id,
            "functionDeclaration": f"function(){{ return ({function})(this); }}",
            "returnByValue": True,
            "awaitPromise": True,
        })
        if res.get("exceptionDetails"):
            raise ToolError(str((res["exceptionDetails"].get("exception") or {}).get("description")))
        value = (res.get("result") or {}).get("value")
    else:
        plain = [a.get("value") if isinstance(a, dict) else a for a in (args or [])]
        expr = f"({function})(...{json.dumps(plain)})"
        res = _call({"type": "eval", "expression": expr, "awaitPromise": True}) or {}
        value = res.get("value")
    if filePath:
        with open(filePath, "w") as fh:
            fh.write(json.dumps(value, indent=2, default=str))
        return f"result saved to {filePath}"
    return json.dumps({"pageId": pid, "result": value}, default=str)[:12000]


@mcp.tool
def take_screenshot(
    pageId: int | None = None,
    format: Literal["png", "jpeg", "webp"] = "png",
    quality: int | None = None,
    uid: str | None = None,
    fullPage: bool = False,
    filePath: str | None = None,
) -> Any:
    """Take a screenshot of a page or of one element.

    Args:
        pageId: Page to capture.
        format: Image format.
        quality: Compression quality for jpeg and webp.
        uid: Capture only this element.
        fullPage: Capture the whole scrollable page.
        filePath: Save the image here instead of returning it inline.
    """
    _use_page(pageId)
    params: dict[str, Any] = {"format": format}
    if quality is not None and format != "png":
        params["quality"] = quality
    if uid:
        box = _box(_uid_node(uid))
        params["clip"] = {"x": box["x"], "y": box["y"], "width": box["width"],
                          "height": box["height"], "scale": 1}
    elif fullPage:
        size = (_call({"type": "eval", "expression":
                       "({w: document.documentElement.scrollWidth, h: document.documentElement.scrollHeight})"}) or {}).get("value") or {}
        if size.get("w"):
            params["clip"] = {"x": 0, "y": 0, "width": size["w"], "height": size["h"], "scale": 1}
    res = _cdp("Page.captureScreenshot", params, timeout=90)
    data = res.get("data") or ""
    if not data:
        raise ToolError("the browser returned no image data")
    raw = base64.b64decode(data)
    if filePath:
        with open(filePath, "wb") as fh:
            fh.write(raw)
        return f"screenshot saved to {filePath} ({len(raw)} bytes)"
    return Image(data=raw, format=format)


@mcp.tool
def list_network_requests(
    pageId: int | None = None,
    pageSize: int = 20,
    pageIdx: int = 0,
    types: list[str] | None = None,
) -> str:
    """List the network requests a page has made since you attached.

    Args:
        pageId: Page to read.
        pageSize: Requests per page.
        pageIdx: Zero-based page number.
        types: Only these resource types, for example ["xhr", "fetch", "document"].
    """
    pid = _use_page(pageId)
    res = _call({"type": "network", "limit": 500}) or {}
    all_reqs = res.get("requests") or []
    # reqids are full-list positions so they stay stable across filtered listings.
    _net_ids[pid] = [str(r.get("requestId")) for r in all_reqs]
    indexed = list(enumerate(all_reqs, start=1))
    if types:
        wanted = {t.lower() for t in types}
        indexed = [(i, r) for i, r in indexed if str(r.get("type") or "").lower() in wanted]
    if not indexed:
        return "## Network requests\n(none captured yet; reload the page after attaching)"
    start = max(0, pageIdx) * pageSize
    window = indexed[start:start + pageSize]
    lines = [f"## Network requests (showing {start + 1}-{start + len(window)} of {len(indexed)})"]
    for reqid, r in window:
        lines.append(
            f"reqid={reqid} {r.get('method') or 'GET'} {r.get('url')} "
            f"[{r.get('status') or 'pending'}, {r.get('type') or '?'}, {r.get('bytes') or 0} bytes]"
        )
    return "\n".join(lines)


@mcp.tool
def get_network_request(pageId: int | None = None, reqid: int | None = None) -> str:
    """Show one captured request with headers and response body.

    Args:
        pageId: Page the request belongs to.
        reqid: reqid from list_network_requests. Omit for the most recent request.
    """
    pid = _use_page(pageId)
    ids = _net_ids.get(pid) or []
    if not ids:
        list_network_requests(pageId=pid, pageSize=200)
        ids = _net_ids.get(pid) or []
    if not ids:
        raise ToolError("no requests captured yet; reload the page after attaching")
    index = (reqid or len(ids)) - 1
    if index < 0 or index >= len(ids):
        raise ToolError(f"reqid {reqid} out of range, there are {len(ids)} requests")
    request_id = ids[index]
    meta = (_call({"type": "network", "limit": 500}) or {}).get("requests") or []
    record = next((r for r in meta if str(r.get("requestId")) == request_id), {})
    try:
        body = (_call({"type": "body", "requestId": request_id, "max": 4000}) or {}).get("body", "")
    except ToolError:
        body = "(no body available: empty response, 204, or blocked request)"
    head = [f"## Request {index + 1}", f"{record.get('method')} {record.get('url')}",
            f"status: {record.get('status')}  type: {record.get('type')}  bytes: {record.get('bytes')}"]
    return "\n".join(head) + "\n\n### Response body\n" + (body or "(empty)")[:4000]


@mcp.tool
def list_console_messages(
    pageId: int | None = None,
    pageSize: int = 20,
    pageIdx: int = 0,
    types: list[str] | None = None,
) -> str:
    """List console messages and JavaScript errors.

    Args:
        pageId: Page to read.
        pageSize: Messages per page.
        pageIdx: Zero-based page number.
        types: Only these levels, for example ["error", "warning"].
    """
    pid = _use_page(pageId)
    entries = (_call({"type": "console", "limit": 500}) or {}).get("entries") or []
    # msgids are full-list positions so they stay stable across filtered listings.
    _console_ids[pid] = entries
    indexed = list(enumerate(entries, start=1))
    if types:
        wanted = {t.lower() for t in types}
        indexed = [(i, e) for i, e in indexed if str(e.get("level") or "").lower() in wanted]
    if not indexed:
        return "## Console messages\n(none)"
    start = max(0, pageIdx) * pageSize
    window = indexed[start:start + pageSize]
    lines = [f"## Console messages (showing {start + 1}-{start + len(window)} of {len(indexed)})"]
    for msgid, e in window:
        lines.append(f"msgid={msgid} [{e.get('level')}] {str(e.get('text'))[:300]}")
    return "\n".join(lines)


@mcp.tool
def get_console_message(pageId: int | None = None, msgid: int = 1) -> str:
    """Show one console message in full.

    Args:
        pageId: Page the message belongs to.
        msgid: msgid from list_console_messages.
    """
    pid = _use_page(pageId)
    entries = _console_ids.get(pid) or []
    if not entries:
        list_console_messages(pageId=pid, pageSize=500)
        entries = _console_ids.get(pid) or []
    if msgid < 1 or msgid > len(entries):
        raise ToolError(f"msgid {msgid} out of range, there are {len(entries)} messages")
    entry = entries[msgid - 1]
    return json.dumps(entry, indent=2, default=str)[:4000]


@mcp.tool
def handle_dialog(pageId: int | None = None, action: Literal["accept", "dismiss"] = "accept", promptText: str | None = None) -> str:
    """Answer a JavaScript dialog that is blocking the page.

    Args:
        pageId: Page with the dialog.
        action: Accept or dismiss it.
        promptText: Text for a prompt dialog.
    """
    _use_page(pageId)
    _call({"type": "dialog", "accept": action == "accept", "promptText": promptText}, timeout=20)
    return f"dialog {action}ed"


@mcp.tool
def wait_for(pageId: int | None = None, text: list[str] | None = None, timeout: float = 30000) -> str:
    """Wait until any of the given strings appears on the page.

    Args:
        pageId: Page to watch.
        text: Strings to look for.
        timeout: Milliseconds to wait.
    """
    if not text:
        raise ToolError("text is required, for example [\"Checkout\"]")
    pid = _use_page(pageId)
    deadline = time.time() + (timeout / 1000.0)
    needle = json.dumps(text)
    expr = (
        f"(() => {{ const t = {needle}; const body = document.body ? document.body.innerText : ''; "
        "return t.find(s => body.includes(s)) || null; })()"
    )
    while time.time() < deadline:
        hit = (_call({"type": "eval", "expression": expr}) or {}).get("value")
        if hit:
            return f"found {hit!r} on page {pid}"
        time.sleep(0.25)
    raise ToolError(f"none of {text} appeared within {timeout} ms")


@mcp.tool
def emulate(
    pageId: int | None = None,
    networkConditions: Literal["Offline", "Slow 3G", "Fast 3G", "Slow 4G", "Fast 4G"] | None = None,
    cpuThrottlingRate: float | None = None,
    geolocation: str | None = None,
    userAgent: str | None = None,
    colorScheme: Literal["dark", "light"] | None = None,
    forcedColors: Literal["active", "none"] | None = None,
    prefersContrast: Literal["more", "no-preference"] | None = None,
    prefersReducedMotion: Literal["reduce", "no-preference"] | None = None,
    viewport: str | None = None,
    extraHttpHeaders: dict[str, str] | None = None,
) -> str:
    """Emulate device and network conditions.

    Args:
        pageId: Page to emulate on.
        networkConditions: Preset throttling profile.
        cpuThrottlingRate: CPU slowdown factor, 1 is off.
        geolocation: "lat,long" to fake.
        userAgent: User agent string to report.
        colorScheme: Force dark or light mode.
        forcedColors: Force high contrast.
        prefersContrast: Contrast media feature.
        prefersReducedMotion: Reduced motion media feature.
        viewport: "WIDTHxHEIGHT", for example 390x844.
        extraHttpHeaders: Extra headers for requests from this page.
    """
    pid = _use_page(pageId)
    applied = []
    profiles = {
        "Offline": (True, 0, 0, 0),
        "Slow 3G": (False, 400, 400 * 1024 / 8, 400 * 1024 / 8),
        "Fast 3G": (False, 150, 1.6 * 1024 * 1024 / 8, 750 * 1024 / 8),
        "Slow 4G": (False, 100, 3 * 1024 * 1024 / 8, 1.5 * 1024 * 1024 / 8),
        "Fast 4G": (False, 20, 40 * 1024 * 1024 / 8, 10 * 1024 * 1024 / 8),
    }
    if networkConditions:
        if networkConditions not in profiles:
            raise ToolError(f"unknown networkConditions {networkConditions}")
        offline, latency, down, up = profiles[networkConditions]
        _cdp("Network.emulateNetworkConditions", {
            "offline": offline, "latency": latency,
            "downloadThroughput": down, "uploadThroughput": up,
        })
        applied.append(f"network={networkConditions}")
    if cpuThrottlingRate is not None:
        _cdp("Emulation.setCPUThrottlingRate", {"rate": cpuThrottlingRate})
        applied.append(f"cpu={cpuThrottlingRate}x")
    if geolocation:
        lat, _, lon = geolocation.partition(",")
        _cdp("Emulation.setGeolocationOverride", {"latitude": float(lat), "longitude": float(lon), "accuracy": 1})
        applied.append("geolocation")
    if userAgent:
        _cdp("Emulation.setUserAgentOverride", {"userAgent": userAgent})
        applied.append("userAgent")
    if extraHttpHeaders:
        _cdp("Network.setExtraHTTPHeaders", {"headers": extraHttpHeaders})
        applied.append("headers")
    media = []
    if colorScheme:
        media.append({"name": "prefers-color-scheme", "value": colorScheme})
    if forcedColors:
        media.append({"name": "forced-colors", "value": forcedColors})
    if prefersContrast:
        media.append({"name": "prefers-contrast", "value": prefersContrast})
    if prefersReducedMotion:
        media.append({"name": "prefers-reduced-motion", "value": prefersReducedMotion})
    if media:
        _cdp("Emulation.setEmulatedMedia", {"features": media})
        applied.append("media")
    if viewport:
        w, _, h = viewport.partition("x")
        _cdp("Emulation.setDeviceMetricsOverride", {
            "width": int(w), "height": int(h), "deviceScaleFactor": 1, "mobile": False,
        })
        applied.append(f"viewport={viewport}")
    return f"emulated on page {pid}: " + (", ".join(applied) if applied else "nothing")


@mcp.tool
def resize_page(pageId: int | None = None, width: int = 1280, height: int = 800) -> str:
    """Set the page viewport size.

    Dia rejects window resizing, so this emulates device metrics instead.

    Args:
        pageId: Page to resize.
        width: Viewport width in CSS pixels.
        height: Viewport height in CSS pixels.
    """
    pid = _use_page(pageId)
    _cdp("Emulation.setDeviceMetricsOverride", {
        "width": int(width), "height": int(height), "deviceScaleFactor": 1, "mobile": False,
    })
    return f"page {pid} viewport is now {width}x{height}"


@mcp.tool
def get_css_styles(pageId: int | None = None, uid: str = "") -> str:
    """Show the CSS rules that apply to an element.

    Args:
        pageId: Page holding the element.
        uid: Element uid from take_snapshot.
    """
    _use_page(pageId)
    backend = _uid_node(uid)
    _ensure_dom()
    pushed = _cdp("DOM.pushNodesByBackendIdsToFrontend", {"backendNodeIds": [backend]})
    node_ids = pushed.get("nodeIds") or []
    if not node_ids:
        raise ToolError("could not map that element to a DOM node")
    _cdp("CSS.enable")
    styles = _cdp("CSS.getMatchedStylesForNode", {"nodeId": node_ids[0]})
    lines = [f"## Styles for uid={uid}"]
    for rule in (styles.get("matchedCSSRules") or [])[:20]:
        r = rule.get("rule") or {}
        selector = (r.get("selectorList") or {}).get("text") or "?"
        lines.append(f"\n{selector} {{")
        for prop in (r.get("style") or {}).get("cssProperties", [])[:25]:
            if prop.get("value"):
                lines.append(f"  {prop.get('name')}: {prop.get('value')};")
        lines.append("}")
    if len(lines) == 1:
        lines.append("(no matched rules reported)")
    return "\n".join(lines)


@mcp.tool
def upload_file(pageId: int | None = None, uid: str = "", filePath: str = "") -> str:
    """Attach a local file to a file input element.

    Args:
        pageId: Page holding the input.
        uid: Element uid of the file input.
        filePath: Absolute path to the file on this machine.
    """
    _use_page(pageId)
    if not filePath or not os.path.exists(filePath):
        raise ToolError(f"file not found: {filePath}")
    _cdp("DOM.setFileInputFiles", {"files": [filePath], "backendNodeId": _uid_node(uid)})
    return f"attached {filePath} to uid={uid}"


# --------------------------------------------------------------------------
# tools that Dia cannot support, kept so the surface matches
# --------------------------------------------------------------------------
@mcp.tool
def lighthouse_audit(pageId: int | None = None, mode: str = "navigation") -> str:
    """Run a Lighthouse audit. Not available on Dia.

    Args:
        pageId: Page to audit.
        mode: Audit mode.
    """
    raise _unsupported(
        "lighthouse_audit",
        "Lighthouse needs to drive its own browser instance, which Dia cannot offer.",
        "chrome-devtools-mcp with Chrome, or `npx lighthouse` against the URL",
    )


@mcp.tool
def performance_start_trace(pageId: int | None = None, reload: bool = True, autoStop: bool = False) -> str:
    """Start a performance trace. Not available on Dia.

    Args:
        pageId: Page to trace.
        reload: Reload during the trace.
        autoStop: Stop automatically.
    """
    raise _unsupported(
        "performance_start_trace",
        "Trace collection needs the browser-level Tracing domain, which the extension cannot reach.",
        "dia_cdp or DevTools open on that tab",
    )


@mcp.tool
def performance_stop_trace(pageId: int | None = None) -> str:
    """Stop a performance trace. Not available on Dia.

    Args:
        pageId: Page being traced.
    """
    raise _unsupported(
        "performance_stop_trace",
        "No trace can be started without the Tracing domain.",
        "dia_cdp or DevTools open on that tab",
    )


@mcp.tool
def performance_analyze_insight(pageId: int | None = None, insightName: str = "") -> str:
    """Explain one performance insight. Not available on Dia.

    Args:
        pageId: Page the trace was taken from.
        insightName: Insight identifier.
    """
    raise _unsupported(
        "performance_analyze_insight",
        "There is no trace to analyse when driving Dia.",
        "the Chrome DevTools Performance panel",
    )


@mcp.tool
def screencast_start(pageId: int | None = None, filePath: str = "") -> str:
    """Record the page as video. Not available on Dia.

    Args:
        pageId: Page to record.
        filePath: Output path.
    """
    raise _unsupported(
        "screencast_start",
        "Frame streaming needs continuous events from the tab beyond the extension bridge.",
        "dia_screenshot in a loop, or QuickTime screen recording",
    )


@mcp.tool
def screencast_stop(pageId: int | None = None) -> str:
    """Stop a screencast. Not available on Dia.

    Args:
        pageId: Page being recorded.
    """
    raise _unsupported("screencast_stop", "No screencast can be started.", "dia_screenshot")


@mcp.tool
def take_heapsnapshot(pageId: int | None = None, filePath: str = "") -> str:
    """Capture a JS heap snapshot. Not available on Dia.

    Args:
        pageId: Page to snapshot.
        filePath: Output path.
    """
    raise _unsupported(
        "take_heapsnapshot",
        "The heap profiler streams chunks over browser-level events the bridge does not carry "
        "(it also fails on Dia when using chrome-devtools-mcp directly).",
        "the Chrome DevTools Memory panel",
    )


# --------------------------------------------------------------------------
# extras beyond the chrome-devtools-mcp surface
# --------------------------------------------------------------------------
@mcp.tool
def dia_status() -> dict[str, Any]:
    """Diagnostics: attachment state, buffered traffic, page id map.

    Not part of chrome-devtools-mcp; useful when something looks wrong.
    """
    res = _call({"type": "status"}, timeout=20) or {}
    mine = _caller_tab()
    return {
        "attached_tab": mine if mine is not None else _state["attached_tab"],
        "selected_page": _state["current"],
        "pages": _refresh_pages(),
        "bridge": res,
    }


@mcp.tool
def dia_detach() -> str:
    """Detach from the page and clear the debug banner.

    Not part of chrome-devtools-mcp. Call it when you are done so the user can
    open DevTools on that tab again.
    """
    _state["attached_tab"] = None
    _state["current"] = None
    _uids.clear()
    _set_caller_tab(None)
    _call({"type": "detach"}, timeout=20)
    return "detached"


def _num(v: Any, default: float, lo: float, hi: float) -> float:
    """A caller's number, clamped; anything not a number is the default (mirrors run-limits.js)."""
    try:
        n = float(v)
    except (TypeError, ValueError):
        return default
    return default if n != n else max(lo, min(hi, n))


_DOM_ACTIONS = ("read", "click", "fill", "key", "scroll", "collect", "open_chat", "search", "type", "send")


@mcp.tool
def dia_dom(action: str, tab_id: int, args: dict[str, Any] | None = None, timeout: float = 60.0) -> Any:
    """Drive a tab WITHOUT the debugger, for tabs where attach fails (WhatsApp Web, or any tab
    another extension's frame is in). Runs the extension's dom_<action> command.

    Actions and their args:
      read     mode: text | buttons | controls | links | wa_messages | wa_chats; selector, maxChars
      click    selector or text (+ contains, within, nth); how: click | dblclick | rightclick | hover | focus
      fill     selector or text, value; commit
      key      key (Enter, Escape, Tab, arrows, one character); mods 1 Alt 2 Ctrl 4 Cmd 8 Shift; selector
      scroll   direction up | down | top | bottom; px, steps, waitMs; selector (the list to scroll)
      collect  selector of the rows, attr; budget seconds - a full, deduplicated history in page order
      open_chat / search / type / send   WhatsApp only

    Acts (click, fill, key) run on a tab this session opened, or on the owner's tab once he named
    it for the job: pass force: true in args. A send (a Send control, Enter in a message box,
    or action send) needs confirm: true, on its own call, after the person said yes.

    Args:
        action: One of the actions above.
        tab_id: The tab to drive (from dia_list_tabs / list_pages).
        args: The action's arguments.
        timeout: Seconds to wait for the answer.
    """
    if action not in _DOM_ACTIONS:
        raise ToolError(f"action must be one of {', '.join(_DOM_ACTIONS)}")
    cmd: dict[str, Any] = {k: v for k, v in (args or {}).items() if k not in ("type", "tabId")}
    cmd.update({"type": f"dom_{action}", "tabId": int(tab_id)})
    if action == "collect":
        timeout = max(timeout, _num(cmd.get("budget"), 40, 5, 240) + 25)
    elif action == "scroll":
        steps = int(_num(cmd.get("steps"), 1, 1, 50))
        wait = _num(cmd.get("waitMs"), 600, 0, 5000) if cmd.get("waitMs") is not None else 600
        timeout = max(timeout, steps * wait / 1000 + 25)
    return _call(cmd, timeout=timeout)


@mcp.tool
def dia_claim(tab_id: int | None = None, url: str | None = None) -> dict[str, Any]:
    """Take a page of this session's own, and own it until `dia_release`.

    With `tab_id`, attach to that tab. It must already be one of ours (`dia_list_tabs` marks
    ours `ours: true`): the extension refuses a tab this server did not open, and nothing here
    sends `force`. Without `tab_id`, the extension opens a tab - on `url`, or on its own blank
    shell - inside the session's window, attaches to it, and hands back where it landed.

    Call it at the start of the work, and `dia_close_session` at the end: a page claimed and
    never released outlives the session that opened it.

    Args:
        tab_id: An existing tab of ours to attach to.
        url: Page to open when no tab_id is given.
    """
    opened: dict[str, Any] = {}
    if tab_id is not None:
        # Attach only. The refusal at extension/background.js:867-870 is the security property
        # that keeps an agent out of Jay's other windows; a claim never routes around it.
        _call({"type": "attach", "tabId": int(tab_id)}, timeout=30)
        landed = int(tab_id)
        window_id: int | None = None
        for tab in _call({"type": "list_tabs"}, timeout=20) or []:
            if int(tab.get("tabId") or 0) == landed:
                window_id = tab.get("windowId")
                break
    else:
        # One shared window by default (pagehands P5). The extension's `claim` calls
        # `chrome.tabs.create` with whatever window id it is given, and with none the browser
        # picks - measured 4 Dec: the tab lands in whichever window is in front, which can be
        # Jay's own, and two servers each got a window of their own. Asking for the shared
        # window first makes the reuse the path. Each tab still records its own agent, so a
        # release by one server closes its own pages and leaves the other's beside them.
        shared = _call({"type": "ensure_window"}, timeout=30) or {}
        cmd: dict[str, Any] = {"type": "claim", "active": False}
        shared_window = shared.get("windowId")
        if shared_window is not None:
            cmd["windowId"] = int(shared_window)
        if url:
            cmd["url"] = url
        opened = _call(cmd, timeout=30) or {}
        landed = int(opened.get("tabId") or 0)
        if not landed:
            raise ToolError("the extension opened no tab and named none; call dia_list_tabs")
        window_id = opened.get("windowId")
    if tab_id is None and window_id is not None:
        _state["window"] = int(window_id)
    _state["attached_tab"] = landed
    _set_caller_tab(landed)
    return {"tabId": landed, "windowId": window_id}


@mcp.tool
def dia_release(include_recovered: bool = False) -> dict[str, Any]:
    """Give back every page this session opened, and the window it borrowed.

    Only the caller's own tabs close: every command carries this process's agent id (stamped in
    `_bridge`), and the extension looks the tabs up by it (`extension/owners.js`). Another
    session's tab and a tab no one claimed are left alone.

    `unattributed` names owned tabs this call could not close because no live owner holds them -
    normally a leftover of a worker restart. It is returned whenever it is non-empty, including
    on a refused window, so a session never reads `closed: []` as "nothing of mine is open" while
    its tabs are still there.

    `include_recovered=True` also closes the tabs a worker restart re-owned under the reserved
    `recovered` id. It is opt-in and explicit: the default release never closes such a tab, and
    no setting of this flag reaches another live agent's tab. Only pass it when those leftovers
    in the shared window are the ones you mean to clear.

    The window is named too, and only one this session borrowed. Leaving it unnamed was the
    4 Dec measurement: `dia_claim` borrowed a window and nothing ever gave it back, so after the
    first session the shared window sat claimed with Dia's parked start page in it, skipped by
    both sweeps - the one stray window the one-window rule exists to prevent. Naming it also
    brings the extension's own answer back: `windowRemoved`, and `why` plus `sharedWith` when it
    was refused because another agent's page is still in the window. A refusal for that reason
    keeps the window; every other answer forgets it, so a later call never names a window this
    session has given up.

    Call it when the work is done. Twice is harmless - the second call closes nothing and says
    so - and a session that claimed nothing releases nothing without raising.
    """
    _state["attached_tab"] = None
    _state["current"] = None
    _uids.clear()
    _set_caller_tab(None)
    borrowed = _state.get("window")
    cmd: dict[str, Any] = {"type": "release"}
    if include_recovered is True:
        cmd["includeRecovered"] = True
    if borrowed is not None:
        cmd["windowId"] = int(borrowed)
    res = _call(cmd, timeout=30) or {}
    out: dict[str, Any] = {"closed": [int(i) for i in (res.get("closed") or [])]}
    # Tabs that are ours but owned by nobody live (or only by a worker-start adoption): reported
    # so `closed: []` is never mistaken for "nothing of mine is left open" (5 Dec 2026).
    unattributed = [int(i) for i in (res.get("unattributed") or [])]
    if unattributed:
        out["unattributed"] = unattributed
    if borrowed is not None:
        shared = [int(i) for i in (res.get("sharedWith") or [])]
        out["windowRemoved"] = res.get("windowRemoved")
        if res.get("why"):
            out["why"] = str(res["why"])
        if shared:
            out["sharedWith"] = shared
        # Another agent is still in it: the claim stays, and so does our memory of it, so a
        # later release can give it back. Any other answer means we gave it up.
        if res.get("windowRemoved") is True or not shared:
            _state["window"] = None
    return out


@mcp.tool
def dia_close_session() -> dict[str, Any]:
    """End the session's page hands: release its tabs, then detach. Call it last.

    It closes only the tabs this process opened - another session's tabs are never touched,
    because the agent id travels with every command - and then detaches so the user can open
    DevTools on the tab again. What was closed is returned. The reply is the release answer
    itself, so the caller also sees `windowRemoved`, any refusal reason (`why`, `sharedWith`)
    and `unattributed` leftovers it could not close.
    """
    released = dia_release()
    detached = dia_detach()
    return {**released, "detached": detached}


@mcp.tool
def dia_cdp(method: str, params: dict[str, Any] | None = None) -> dict[str, Any]:
    """Send a raw CDP command to the selected page.

    Not part of chrome-devtools-mcp. Escape hatch for anything the tools above do
    not cover.

    Args:
        method: CDP method, for example Page.bringToFront.
        params: Parameters for the method.
    """
    _use_page(None)
    return _cdp(method, params or {})


def main() -> None:
    """The one way in, whether by `python mcp_server.py` or the `dia-mcp` script pip installs.

    No banner: FastMCP prints it to stdout, which pollutes JSON-RPC for CLI clients such as
    `mcp-inspector --cli ... | jq`.
    """
    mcp.run(show_banner=False)


if __name__ == "__main__":
    main()
