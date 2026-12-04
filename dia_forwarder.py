#!/usr/bin/env python3
"""Dia MCP forwarder — route A-zero (zero installs).

Thin stdio MCP server written against the EXISTING mcp SDK (mcp.server.Server +
mcp.server.stdio.stdio_server) in the Hermes venv. Replaces the repo's FastMCP
mcp_server.py. Every tool POSTs one command to the local bridge
(http://127.0.0.1:9777/request) with the x-bridge-token header read from
.bridge-token beside this file, and returns the bridge's JSON result.

The bridge (tools/bridge.py serve) must be running and the extension loaded in
Dia for commands to flow; otherwise tools return ok:false errors (fail closed).

Operating discipline: the bridge runs only during active browser tasks; detach
and stop it afterwards; never attach a tab Jay has not named for the task.
"""
from __future__ import annotations

import asyncio
import json
import os
import urllib.error
import urllib.request

import bridge_command
import mcp.types as types
from mcp.server import Server
from mcp.server.stdio import stdio_server

BRIDGE = "http://127.0.0.1:9777"
TOKEN_PATH = os.path.join(os.path.dirname(os.path.abspath(__file__)), ".bridge-token")
DEFAULT_TIMEOUT = 60.0

# name -> (description, properties, required)
TOOLS: list[tuple[str, str, dict, list[str]]] = [
    ("status", "Bridge/extension status: attached tab id, captured network/console counts. No tab needed.", {}, []),
    ("list_tabs", "List Dia's attachable web tabs (tabId, title, url, active). chrome:// pages are filtered out.", {}, []),
    ("attach", "Attach the debugger to ONE tab. Pass a tabId from list_tabs that Jay named for this task; omitting tabId picks the most recent web tab (avoid unless told).",
     {"tabId": {"type": "integer", "description": "tab id from list_tabs"}, "force": {"type": "boolean", "description": "only when the owner named this tab"}}, []),
    ("detach", "Detach the debugger from the attached tab. Run at the end of every browser task.", {}, []),
    ("eval", "Evaluate JavaScript in the attached tab and return the value.",
     {"expression": {"type": "string"}, "awaitPromise": {"type": "boolean"}}, ["expression"]),
    ("cdp", "Send a raw Chrome DevTools Protocol command to the attached tab.",
     {"method": {"type": "string", "description": "e.g. Page.reload"}, "params": {"type": "object"}}, ["method"]),
    ("navigate", "Navigate the attached tab to a URL (needs the debugger; tab_go works without it).", {"url": {"type": "string"}}, ["url"]),
    ("tab_go", "Navigate, reload, go back or forward in one of our tabs WITHOUT the debugger, and wait for the load. Works where another extension blocks attach.",
     {"tabId": {"type": "integer"}, "url": {"type": "string"}, "action": {"type": "string", "enum": ["reload", "back", "forward"]},
      "hard": {"type": "boolean", "description": "reload bypassing the cache"}, "wait": {"type": "number", "description": "seconds to wait for the load, default 15"},
      "force": {"type": "boolean", "description": "only when the owner named this tab"}}, ["tabId"]),
    ("snapshot", "Compact accessibility map of the attached tab: role, name, backendNodeId (max 400).", {}, []),
    ("click", "Click the first element matching a CSS selector in the attached tab.", {"selector": {"type": "string"}}, ["selector"]),
    ("click_text", "Click a visible element whose exact text matches.", {"text": {"type": "string"}}, ["text"]),
    ("fill", "Set an input/textarea value (fires input+change events).",
     {"selector": {"type": "string"}, "value": {"type": "string"}}, ["selector", "value"]),
    ("network", "Captured network requests since attach (optionally url-substring filtered).",
     {"filter": {"type": "string"}, "limit": {"type": "integer"}}, []),
    ("body", "Response body of one captured request (requestId from network).",
     {"requestId": {"type": "string"}, "max": {"type": "integer", "description": "max chars, default 4000"}}, ["requestId"]),
    ("shot", "Screenshot of the attached tab; returns the image.",
     {"format": {"type": "string", "enum": ["png", "jpeg"]}}, []),
    ("create_tab", "Open a new Dia tab in the background (never takes the owner's screen unless active:true).", {"url": {"type": "string"}, "active": {"type": "boolean"}}, ["url"]),
    ("close_tab", "Close a tab we opened. Refuses the owner's tabs unless force.", {"tabId": {"type": "integer"}, "force": {"type": "boolean"}}, ["tabId"]),
    ("activate_tab", "Make a tab the active one in its window. Raises the window over the owner's other apps only with focus:true; avoid that.", {"tabId": {"type": "integer"}, "focus": {"type": "boolean"}}, ["tabId"]),

    # ---- ownership (2026-11-26): work in our own tab, never Jay's ----
    ("claim", "Open a tab of our own (in the background unless active:true) and attach to it in one step. Use this unless Jay named the tab.",
     {"url": {"type": "string"}, "active": {"type": "boolean", "description": "bring it to the front; default false so the owner's screen is never taken"}}, ["url"]),
    ("release", "Close only the tabs we opened and detach. Never touches one of Jay's tabs.", {}, []),

    # ---- real input ----
    ("act", "Interact with anything the snapshot shows, using real mouse input: click, dblclick, rightclick, hover, focus, scroll, select, check, uncheck. Reach it by ref, selector, or role+name. Works inside closed shadow DOM and opens hover menus.",
     {"how": {"type": "string", "enum": ["click", "dblclick", "rightclick", "hover", "focus", "scroll", "select", "check", "uncheck"]},
      "ref": {"type": "string", "description": "from snapshot, e.g. e42"},
      "selector": {"type": "string"}, "role": {"type": "string"}, "name": {"type": "string"},
      "text": {"type": "string"}, "value": {"type": "string", "description": "for select"}}, []),
    ("find", "Look an element up and return its ref without acting, so a caller can decide first.",
     {"role": {"type": "string"}, "name": {"type": "string"}, "text": {"type": "string"}}, []),
    ("scroll", "Scroll the page down/up/top/bottom, or to an element.",
     {"direction": {"type": "string", "enum": ["down", "up", "top", "bottom"]}, "px": {"type": "number"}, "ref": {"type": "string"}}, []),
    ("drag", "Drag one element onto another. Set html5 for draggable= elements so the drop actually carries data.",
     {"from": {"type": "object"}, "to": {"type": "object"}, "html5": {"type": "boolean"}}, ["from", "to"]),
    ("mouse", "Raw pointer at x/y for canvases and anything with no DOM node: move, down, up, click, right.",
     {"x": {"type": "number"}, "y": {"type": "number"}, "click": {"type": "string"}, "clicks": {"type": "integer"}}, ["x", "y"]),

    # ---- speed ----
    ("batch", "Run many commands in ONE round trip; returns per-step ms. Stops on first failure unless stopOnError:false.",
     {"cmds": {"type": "array", "items": {"type": "object"}}, "stopOnError": {"type": "boolean"}}, ["cmds"]),
    ("wait_for", "Wait until text or a selector appears, instead of sleeping.",
     {"selector": {"type": "string"}, "text": {"type": "string"}, "timeout": {"type": "number"}}, []),
    ("type", "Type text into the focused element. wpm sets human speed; reports landed/dropped characters.",
     {"text": {"type": "string"}, "wpm": {"type": "number"}, "settleMs": {"type": "number"}}, ["text"]),
    ("editor_set", "Write straight into Monaco, CodeMirror, ACE or a textarea — no per-key events.",
     {"text": {"type": "string"}, "selector": {"type": "string"}}, ["text"]),
    ("press", "Press a key or shortcut. mods: 1 Alt, 2 Ctrl, 4 Cmd, 8 Shift.",
     {"key": {"type": "string"}, "mods": {"type": "integer"}}, ["key"]),

    # ---- proof kit ----
    ("env", "Set the emulated viewport, mobile, colour scheme, reduced motion or forced colours; reset clears them. Reports what the page actually became.",
     {"width": {"type": "integer"}, "height": {"type": "integer"}, "dpr": {"type": "number"},
      "mobile": {"type": "boolean"}, "scheme": {"type": "string", "enum": ["dark", "light"]},
      "reducedMotion": {"type": "string", "enum": ["reduce", "no-preference"]},
      "forcedColors": {"type": "string"}, "reset": {"type": "boolean"}}, []),
    ("pdf", "Print the page to PDF; returns base64.", {"background": {"type": "boolean"}, "landscape": {"type": "boolean"}}, []),
    ("record", "Record the page. action start/stop/status; mode video paints frames offscreen into a real .webm (base64 back), mode frames returns the raw frames with timestamps.",
     {"action": {"type": "string", "enum": ["start", "stop", "status"]}, "mode": {"type": "string", "enum": ["video", "frames"]},
      "fps": {"type": "number"}, "width": {"type": "integer"}}, []),

    # ---- session and network control ----
    ("cookies", "Read, set or clear cookies. get lists name/domain/flags only; values:true adds the values.",
     {"action": {"type": "string", "enum": ["get", "set", "clear"]}, "domain": {"type": "string"},
      "name": {"type": "string"}, "value": {"type": "string"}, "values": {"type": "boolean"}}, []),
    ("storage", "Read, set or clear localStorage / sessionStorage.",
     {"action": {"type": "string", "enum": ["get", "set", "clear"]}, "area": {"type": "string", "enum": ["local", "session"]},
      "key": {"type": "string"}, "value": {"type": "string"}}, []),
    ("throttle", "Emulate a slow or offline network (latency ms, download/upload Kbps); reset restores.",
     {"offline": {"type": "boolean"}, "latency": {"type": "number"}, "downloadKbps": {"type": "number"},
      "uploadKbps": {"type": "number"}, "reset": {"type": "boolean"}}, []),
    ("mock", "Answer a request with your own reply instead of the real one. rules: [{urlPattern, status, body, contentType, headers}]. clear removes them.",
     {"rules": {"type": "array", "items": {"type": "object"}}, "clear": {"type": "boolean"}}, []),
    ("inject", "Run a script before any page script on every load (stub something the page reads at parse time). clear removes them.",
     {"code": {"type": "string"}, "run": {"type": "boolean"}, "clear": {"type": "boolean"}}, []),

    # ---- diagnostics ----
    ("console", "Console entries with level filter, grep, stack traces and thrown exceptions. clear empties the buffer.",
     {"level": {"type": "string"}, "grep": {"type": "string"}, "limit": {"type": "integer"}, "clear": {"type": "boolean"}}, []),
    ("reload_extension", "Reload the extension after editing background.js.", {}, []),
    ("dom_read", "Read a tab WITHOUT the debugger (works when another extension's frame blocks attach, e.g. WhatsApp Web). Read-only. mode: text | buttons (every visible clickable with its label and icon: find a menu item before clicking it) | controls | links | wa_messages (open chat: sender, time, text) | wa_chats (chat list titles). scrollTopFirst jumps to the top first; use dom_collect for a full history.",
     {"tabId": {"type": "integer"}, "mode": {"type": "string", "enum": ["text", "buttons", "wa_messages", "wa_chats", "controls", "links"]}, "selector": {"type": "string"}, "maxChars": {"type": "integer"}, "scrollTopFirst": {"type": "boolean"}, "waitMs": {"type": "integer"}}, ["tabId"]),
    ("dom_open_chat", "Open one WhatsApp Web chat by its exact list title, without the debugger. Only shows the chat; never types or sends.",
     {"tabId": {"type": "integer"}, "title": {"type": "string"}}, ["tabId", "title"]),
    ("dom_search", "Type into WhatsApp Web's chat search box, without the debugger. Shows matching chats; opens nothing.",
     {"tabId": {"type": "integer"}, "text": {"type": "string"}}, ["tabId", "text"]),
    ("dom_type", "Put text in the open WhatsApp chat's message box, without the debugger. Composing only: it never sends.",
     {"tabId": {"type": "integer"}, "text": {"type": "string"}}, ["tabId", "text"]),
    ("dom_send", "Press Send in the open WhatsApp chat. A real message to real people: only with confirm:true, on its own call, after the person you act for said yes to that exact text. Never in a batch.",
     {"tabId": {"type": "integer"}, "confirm": {"type": "boolean"}}, ["tabId", "confirm"]),

    ("dom_click", "Click, double-click, right-click, hover or focus one control WITHOUT the debugger, on any web page: a tab we opened, or the owner's tab once he named it (force:true). Target by CSS selector, or by visible text / aria-label (exact, or contains:true); several matches are refused with candidates unless nth or within picks one. Hover opens hover menus; press:'down' opens a select without picking. A Send control needs confirm:true. Returns state before and after.",
     {"tabId": {"type": "integer"}, "selector": {"type": "string"}, "text": {"type": "string"},
      "how": {"type": "string", "enum": ["click", "dblclick", "rightclick", "hover", "focus"]},
      "contains": {"type": "boolean", "description": "match text as a case-insensitive substring"},
      "within": {"type": "string", "description": "CSS selector of the region to search in, e.g. a menu"},
      "nth": {"type": "integer", "description": "pick the nth (0-based) of several matches"},
      "press": {"type": "string", "enum": ["down"]},
      "force": {"type": "boolean", "description": "only when the owner named this tab for the job"},
      "confirm": {"type": "boolean", "description": "only for a Send control, after the person said yes"}}, ["tabId"]),
    ("dom_fill", "Fill one input, textarea or rich-text box WITHOUT the debugger, on any web page (ours, or the owner's once named: force:true). Target by CSS selector or visible text / placeholder. Never submits, but fires input and change, so a page that autosaves will save. commit presses Enter and leaves the field; in a message box that is a send and needs confirm:true. Returns the length only, never the value.",
     {"tabId": {"type": "integer"}, "selector": {"type": "string"}, "text": {"type": "string"}, "value": {"type": "string"},
      "within": {"type": "string"}, "nth": {"type": "integer"}, "contains": {"type": "boolean"},
      "commit": {"type": "boolean", "description": "press Enter and leave the field after filling, for pages that save on Enter or blur"},
      "force": {"type": "boolean", "description": "only when the owner named this tab for the job"},
      "confirm": {"type": "boolean", "description": "only when commit would send a message, after the person said yes"}}, ["tabId", "value"]),
    ("dom_key", "Press a key WITHOUT the debugger: Enter, Escape, Tab, Backspace, Delete, Space, arrows, Home/End, PageUp/PageDown, or one character. On the focused element, or on a selector / text target. mods: 1 Alt, 2 Ctrl, 4 Cmd, 8 Shift. Enter in a message box sends and needs confirm:true. Synthetic: the page's own key handlers see it, the browser's defaults (typing, tabbing) do not.",
     {"tabId": {"type": "integer"}, "key": {"type": "string"}, "mods": {"type": "integer"}, "selector": {"type": "string"}, "text": {"type": "string"},
      "force": {"type": "boolean", "description": "only when the owner named this tab for the job"},
      "confirm": {"type": "boolean", "description": "only when the key would send a message, after the person said yes"}}, ["tabId", "key"]),
    ("dom_scroll", "Scroll WITHOUT the debugger, step by step: up or down by px (default 80% of a screen), or top / bottom, on the scroller around selector (or the page). steps repeats with waitMs between, so lazy lists load. Read-only. Returns scrollTop, atTop, atBottom.",
     {"tabId": {"type": "integer"}, "selector": {"type": "string"}, "direction": {"type": "string", "enum": ["up", "down", "top", "bottom"]},
      "px": {"type": "number"}, "steps": {"type": "integer"}, "waitMs": {"type": "integer"}}, ["tabId"]),
    ("dom_collect", "Read a long or virtualised list in full WITHOUT the debugger: scrolls step by step and keeps every row matching selector, in page order, deduplicated. For a WhatsApp chat: selector '#main [data-pre-plain-text]', attr 'data-pre-plain-text'. Returns complete:false when the budget ran out: call again to continue (the next call starts where this one stopped; dedupe across calls by id). Rows with no text (media, stickers) are not rows of this selector. The tab must be in front: a background tab returns hidden:true. Never in a batch. Read-only.",
     {"tabId": {"type": "integer"}, "selector": {"type": "string"}, "attr": {"type": "string", "description": "attribute kept as each row's meta"},
      "direction": {"type": "string", "enum": ["up", "down"]}, "stepPx": {"type": "number"}, "waitMs": {"type": "integer"},
      "maxSteps": {"type": "integer"}, "maxItems": {"type": "integer"}, "maxChars": {"type": "integer"},
      "idAttr": {"type": "string", "description": "attribute on a row or its ancestor that names it stably; default data-id, empty string for none"},
      "settleMs": {"type": "integer", "description": "how long the end must stay quiet before complete, default 6000"},
      "budget": {"type": "number", "description": "seconds to walk before returning, default 40, max 240"}}, ["tabId", "selector"]),

    # ---- plain English (in-process, no bridge) ----
    ("plain_ask", "Do something described in English: 'click Continue', 'fill the email box with a@b.c'. A fast matcher answers first, a free model only when it cannot, and the answer is remembered per site.",
     {"intent": {"type": "string"}, "action": {"type": "string"}, "value": {"type": "string"}, "site": {"type": "string"}}, ["intent"]),
    ("plain_observe", "Pull named fields off the page as structured data: {fields: {price: 'selector', title: {selector, attr}}}.",
     {"fields": {"type": "object"}, "url": {"type": "string"}}, ["fields"]),
]
TOOL_NAMES = {t[0] for t in TOOLS}


def _num(v, default: float, lo: float, hi: float) -> float:
    try:
        n = float(v)
    except (TypeError, ValueError):
        return default
    return default if n != n else max(lo, min(hi, n))


def dom_wait_s(name: str, args: dict) -> float:
    """How long a long dom command can run in the page, plus room for the answer to come back.

    Mirrors extension/run-limits.js (collectBudgetMs, scrollSteps, scrollWaitMs): a caller that
    gives up first loses the rows, and the bridge drops the poller (4 Dec 2026).
    """
    if name == "dom_collect":
        return _num(args.get("budget"), 40, 5, 240) + 25
    if name == "dom_scroll":
        steps = int(_num(args.get("steps"), 1, 1, 50))
        wait = _num(args.get("waitMs"), 600, 0, 5000) if args.get("waitMs") is not None else 600
        return steps * wait / 1000 + 25
    return 0.0


def _read_token() -> str:
    with open(TOKEN_PATH, encoding="utf-8") as fh:
        return fh.read().strip()


def _post_request(cmd: dict, timeout: float) -> dict:
    """Blocking POST to the bridge; invoked via asyncio.to_thread."""
    try:
        token = _read_token()
    except OSError:
        return {"ok": False, "error": f"bridge token file missing: {TOKEN_PATH}"}
    if not token:
        return {"ok": False, "error": "bridge token file empty"}
    req = urllib.request.Request(
        BRIDGE + "/request",
        data=json.dumps({"cmd": cmd, "timeout": timeout}).encode(),
        headers={"content-type": "application/json", "x-bridge-token": token},
    )
    try:
        with urllib.request.urlopen(req, timeout=timeout + 10) as r:
            return json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        return {"ok": False, "error": f"bridge HTTP {e.code}", "detail": e.read().decode(errors="replace")[:300]}
    except Exception as e:
        return {"ok": False, "error": f"bridge unreachable ({e}); start tools/bridge.py serve and load the extension"}


async def on_list_tools(ctx, params) -> types.ListToolsResult:
    tools = []
    for name, desc, props, required in TOOLS:
        schema = {
            "type": "object",
            "properties": {
                **props,
                "timeout": {"type": "number", "description": "seconds to wait for the extension (default 60)"},
            },
            "required": required,
        }
        tools.append(types.Tool(name=name, description=desc, input_schema=schema))
    return types.ListToolsResult(tools=tools)


async def on_call_tool(ctx, params) -> types.CallToolResult:
    name = params.name
    args = dict(params.arguments or {})
    if name not in TOOL_NAMES:
        return types.CallToolResult(
            content=[types.TextContent(text=json.dumps({"ok": False, "error": f"unknown tool: {name}"}))],
            is_error=True,
        )
    timeout = float(args.pop("timeout", DEFAULT_TIMEOUT))
    timeout = max(timeout, dom_wait_s(name, args))
    if name == "wait_for":
        # wait_for's own timeout is the page wait; keep it, and give the call room for it.
        args["timeout"] = timeout
        timeout = timeout + 10

    # The plain-English tools run in this process: they compose bridge commands
    # and never need the bridge to know they exist.
    if name in ("plain_ask", "plain_observe"):
        try:
            import plainenglish  # local module beside this file
        except Exception as e:  # pragma: no cover - import error is a setup fault
            return types.CallToolResult(
                content=[types.TextContent(text=json.dumps({"ok": False, "error": f"plainenglish.py not importable: {e}"}))],
                is_error=True,
            )
        try:
            if name == "plain_ask":
                res = await asyncio.to_thread(
                    lambda: plainenglish.run(
                        args.get("intent", ""),
                        action=args.get("action") or "click",
                        value=args.get("value"),
                        site=args.get("site"),
                    )
                )
            else:
                res = await asyncio.to_thread(
                    lambda: plainenglish.observe(args.get("url"), args.get("fields") or {})
                )
        except Exception as e:
            res = {"ok": False, "error": f"{type(e).__name__}: {e}"}
        return types.CallToolResult(
            content=[types.TextContent(text=json.dumps(res))],
            is_error=not bool(res.get("ok")),
        )

    # The type comes from the tool name, never from an argument (28 Nov 2026): the old
    # `{"type": name, **args}` let a caller run any bridge command through any tool.
    cmd, why = bridge_command.build_command(name, args, TOOL_NAMES)
    if cmd is None:
        return types.CallToolResult(
            content=[types.TextContent(text=json.dumps({"ok": False, "error": why}))],
            is_error=True,
        )
    res = await asyncio.to_thread(_post_request, cmd, timeout)
    if (not res.get("ok") and "timeout waiting for extension" in str(res.get("error") or "")
            and res.get("started") is False and res.get("withdrawn")):
        # The worker was asleep and the bridge says the command never started and was
        # withdrawn, so one retry cannot repeat it. A started command is never retried.
        res = await asyncio.to_thread(_post_request, cmd, timeout)
        if not res.get("ok") and "timeout waiting for extension" in str(res.get("error") or ""):
            res["next"] = ("The extension did not answer twice. It wakes on its own within a minute; "
                           "call status, then retry. Do not bring Dia to the front.")
    if name == "shot" and res.get("ok"):
        r = res.get("result") or {}
        if r.get("base64"):
            return types.CallToolResult(
                content=[types.ImageContent(data=r["base64"], mime_type=f"image/{r.get('format') or 'png'}")]
            )
    return types.CallToolResult(
        content=[types.TextContent(text=json.dumps(res))],
        is_error=not bool(res.get("ok")),
    )


def build_server() -> Server:
    return Server(
        "dia-mcp",
        version="0.1.0",
        instructions=(
            "Control Jay's daily Dia browser through the local extension bridge. "
            "Discipline: the bridge runs only during active browser tasks; detach and stop it after; "
            "never attach a tab Jay has not named for the task. "
            "Flow: list_tabs -> attach(tabId) -> work -> detach. "
            "Never bring Dia or a tab to the front unless the owner asks: tabs open in the background. "
            "When attach fails because another extension is in the tab, use the dom_* tools: dom_read (mode buttons to find a control), "
            "dom_click (click, hover, right-click), dom_fill, dom_key, dom_scroll, dom_collect (a full chat history), tab_go. "
            "Acts run on our tabs, or the owner's tab with force:true once he named it; a send needs confirm:true on its own call. "
            "dom_read returns 8000 characters by default; use selector or mode controls/links to read less."
        ),
        on_list_tools=on_list_tools,
        on_call_tool=on_call_tool,
    )


async def main() -> None:
    server = build_server()
    async with stdio_server() as (read_stream, write_stream):
        await server.run(read_stream, write_stream, server.create_initialization_options())


if __name__ == "__main__":
    asyncio.run(main())
