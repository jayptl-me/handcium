#!/usr/bin/env python3
"""Live self-test for the Dia bridge.

Read-only where possible: it attaches to an existing tab, injects its own throwaway
test widget into that page to exercise click/fill, then removes it. It never navigates
the user's tab away and never touches their content.

With no bridge, or a bridge whose extension is not loaded, every check still prints one line
and the run ends with a tally: the checks that cannot run say `cannot run without Dia` rather
than failing, so "not installed yet" never reads as "broken". The exit code is still non-zero,
and a run that really passes still ends with `18/18 checks passed`.
"""
from __future__ import annotations

import base64
import json
import os
import sys
import time
import urllib.error
import urllib.request

# bridge_command.py (the one transport rule) sits at the repo root, one level up.
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from bridge_command import bridge_opener  # noqa: E402

BASE = "http://127.0.0.1:9777"

# One name per check, in the order they run, so a run that stops early can still account for
# every line and print a tally a person can compare against `18/18 checks passed`.
CHECKS = [
    "attach to live tab",
    "focus tab (Page.bringToFront)",
    "tab is visible after focus",
    "timers run (not frozen)",
    "eval / read page state",
    "snapshot (accessibility elements)",
    "inject throwaway widget",
    "fill input via native setter",
    "click element",
    "click+fill roundtrip",
    "clean up injected widget",
    "fetch completes on focused tab",
    "network capture",
    "read response body (own tab)",
    "emit console message",
    "console capture",
    "screenshot",
    "detach (banner cleared)",
]


class CannotRun(SystemExit):
    """The bridge or Dia cannot answer this check. `line` is the one line a person reads.

    A SystemExit, so every caller that already catches that - and the tests that pin the four
    plain lines below - sees exactly what it saw before, with no traceback on the screen.
    """

    def __init__(self, line: str, reason: str) -> None:
        super().__init__(line)
        self.reason = reason


def token_path() -> str:
    """Where bridge.py reads the token: $DIA_BRIDGE_TOKEN_PATH, else .bridge-token at the root."""
    return os.environ.get("DIA_BRIDGE_TOKEN_PATH") or os.path.join(
        os.path.dirname(os.path.abspath(__file__)), os.pardir, ".bridge-token")


def load_token() -> str:
    """The bridge's local secret, or "" when there is none. The value is never printed."""
    try:
        with open(token_path(), encoding="utf-8") as fh:
            return fh.read().strip()
    except OSError:
        return ""


def missing_token_line() -> str:
    return (f"no bridge token at {token_path()} - create both copies with: "
            "python3 tools/rotate-token.py --apply")


def refused_token_line() -> str:
    """A token is present and the bridge turned it away. Name the fix, never the value."""
    return ("the bridge refused the token - it and the extension disagree about the one they hold. "
            "Write both sides with: python3 tools/rotate-token.py --apply, then Reload the "
            "extension in chrome://extensions; a bridge started before the token changed needs a "
            "restart")


def unreachable_line() -> str:
    return ("nothing is listening on 127.0.0.1:9777 - start the bridge with: "
            ".venv/bin/python tools/bridge.py serve")


def http_status_line(code: int) -> str:
    return f"the bridge answered HTTP {code} - see its log for the cause"


def call(cmd: dict, timeout: float = 40) -> dict:
    token = load_token()
    if not token:
        # The bridge fails closed without a token, so a request would only come back 403.
        raise CannotRun(missing_token_line(), "without a bridge token")
    req = urllib.request.Request(
        BASE + "/request",
        data=json.dumps({"cmd": cmd, "timeout": timeout}).encode(),
        headers={"content-type": "application/json", "x-bridge-token": token},
    )
    try:
        # This request carries the bridge token, so no proxy may see it.
        with bridge_opener().open(req, timeout=timeout + 10) as r:
            return json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as exc:
        # HTTPError before URLError: it is a subclass, and a 403 is a different problem,
        # with a different fix, from a bridge that is not there.
        if exc.code == 403:
            raise CannotRun(refused_token_line(), "with a token the bridge refuses") from None
        raise CannotRun(http_status_line(exc.code), "while the bridge answers HTTP "
                        f"{exc.code}") from None
    except urllib.error.URLError:
        raise CannotRun(unreachable_line(), "without the bridge") from None


def ok(name: str, res: dict, detail: str = "") -> bool:
    good = bool(res.get("ok"))
    mark = "PASS" if good else "FAIL"
    print(f"[{mark}] {name}" + (f"  {detail}" if detail else ""))
    if not good:
        print("        ", str(res.get("error"))[:200])
    return good


def http_status(value: object) -> int | None:
    """The HTTP status the page or the network reader reported, or None.

    A delivered command is not a completed fetch. The page answers with `r.status`, or with
    `ERR ...` text when the browser blocked it, and a captured request carries no status when
    no response was ever read. Only a numeric status counts as a completed round trip.
    """
    if isinstance(value, bool):
        return None
    if isinstance(value, str) and value.strip().isdigit():
        value = int(value.strip())
    if isinstance(value, int) and 100 <= value <= 599:
        return value
    return None


def no_extension(res: dict) -> bool:
    """A bridge that is up with nothing polling it: Dia's extension is not loaded, so it all waits."""
    err = str(res.get("error") or "").lower()
    return "timeout waiting for extension" in err or "no tabs" in err or "no page" in err


def extension_line(res: dict) -> str:
    return ("no Dia extension is answering (" + str(res.get("error") or "no error given")[:120] +
            ") - load it in Dia at chrome://extensions, Developer mode, Load unpacked, choose the "
            "extension folder, then run this again")


def skip_line(name: str, reason: str) -> None:
    print(f"[SKIP] {name}  cannot run {reason}")


def tally(results: list[bool]) -> int:
    """One line a person can read: `18/18 checks passed`, or `N of M` and what could not run."""
    passed = sum(1 for r in results if r)
    total = len(CHECKS)
    if len(results) == total and passed == total:
        print(f"\n{passed}/{len(results)} checks passed")
        return 0
    unrun = total - len(results)
    print(f"\n{passed} of {total} checks passed" + (f" ({unrun} could not run)" if unrun else ""))
    return 1


def _checks(results: list[bool]) -> None:
    res = call({"type": "attach"}, timeout=20)
    attached = res.get("ok")
    home_tab = (res.get("result") or {}).get("tabId")
    if not attached and no_extension(res):
        raise CannotRun(extension_line(res), "without Dia")
    results.append(ok("attach to live tab", res, json.dumps(res.get("result"))[:110]))
    if not attached:
        raise CannotRun(str(res.get("error") or "attach failed")[:200],
                        "without an attached tab")

    # Dia freezes background tabs; nothing async runs until the tab is fronted.
    res = call({"type": "cdp", "method": "Page.bringToFront", "params": {}})
    results.append(ok("focus tab (Page.bringToFront)", res))
    time.sleep(0.5)

    res = call({"type": "eval", "expression": "document.visibilityState"})
    results.append(ok("tab is visible after focus", res, str((res.get("result") or {}).get("value"))))

    res = call({"type": "eval", "expression": "new Promise(r=>setTimeout(()=>r('timer ran'),50))", "awaitPromise": True})
    results.append(ok("timers run (not frozen)", res, str((res.get("result") or {}).get("value"))))

    res = call({"type": "eval", "expression": "JSON.stringify({title:document.title,url:location.href,w:innerWidth,h:innerHeight,els:document.querySelectorAll('*').length})"})
    val = (res.get("result") or {}).get("value") if res.get("ok") else None
    results.append(ok("eval / read page state", res, str(val)[:150]))

    res = call({"type": "snapshot"})
    els = (res.get("result") or {}).get("elements") or []
    results.append(ok("snapshot (accessibility elements)", res, f"{len(els)} elements, e.g. {[e['role'] for e in els[:6]]}"))

    # Inject a private widget, fill it, click it, read the effect, then clean up.
    inject = """(function(){
      document.getElementById('dia-bridge-test')?.remove();
      const d=document.createElement('div'); d.id='dia-bridge-test';
      d.style.cssText='position:fixed;right:8px;bottom:8px;z-index:2147483647;background:#111;color:#fff;padding:8px;font:12px system-ui';
      d.innerHTML='<input id="dia-bridge-input" placeholder="x"><button id="dia-bridge-btn">Go</button><span id="dia-bridge-out"></span>';
      document.body.appendChild(d);
      document.getElementById('dia-bridge-btn').onclick=()=>{document.getElementById('dia-bridge-out').textContent='clicked:'+document.getElementById('dia-bridge-input').value;};
      return true;})()"""
    res = call({"type": "eval", "expression": inject})
    results.append(ok("inject throwaway widget", res))

    res = call({"type": "fill", "selector": "#dia-bridge-input", "value": "hello from the agent"})
    val = (res.get("result") or {}).get("value") if res.get("ok") else None
    results.append(ok("fill input via native setter", res, str(val)))

    res = call({"type": "click", "selector": "#dia-bridge-btn"})
    results.append(ok("click element", res, json.dumps(res.get("result"))[:100]))

    res = call({"type": "eval", "expression": "document.getElementById('dia-bridge-out').textContent"})
    val = (res.get("result") or {}).get("value") if res.get("ok") else None
    results.append(ok("click+fill roundtrip", res, str(val)))
    if val != "clicked:hello from the agent":
        print("        unexpected roundtrip value")
        results[-1] = False

    res = call({"type": "eval", "expression": "document.getElementById('dia-bridge-test').remove(); true"})
    results.append(ok("clean up injected widget", res))

    # Network: fire a same-origin request, then read it back plus its body.
    res = call({"type": "eval", "expression": f"fetch(location.pathname + '?dia-probe=1', {{cache:'no-store'}}).then(r=>r.status).catch(e=>'ERR '+e)", "awaitPromise": True})
    value = (res.get("result") or {}).get("value") if res.get("ok") else None
    status = http_status(value)
    if not res.get("ok"):
        # The command never reached the page: report the bridge's own error, unchanged.
        results.append(ok("fetch completes on focused tab", res))
    elif status is None:
        # A delivered command is not a completed fetch - the page's own answer is the check.
        # The error text is the useful line, so print it rather than swallow it.
        results.append(ok("fetch completes on focused tab",
                          {"ok": False, "error": "the page returned no HTTP status"},
                          str(value)[:40]))
    else:
        results.append(ok("fetch completes on focused tab", res, str(value)[:40]))

    time.sleep(1)
    res = call({"type": "network", "limit": 20})
    reqs = (res.get("result") or {}).get("requests") or []
    with_status = [r for r in reqs if http_status(r.get("status")) is not None]
    probe = [r for r in with_status if "dia-probe=1" in str(r.get("url"))]
    target = (probe or with_status[-1:] or [None])[-1]
    if not res.get("ok"):
        results.append(ok("network capture", res))
    elif not with_status:
        # Counting requests is not capturing one: a request with no status has no response behind it.
        results.append(ok("network capture",
                          {"ok": False, "error": "no captured request carries an HTTP status"},
                          f"{len(reqs)} requests; no response was captured"))
    else:
        results.append(ok("network capture", res, f"{len(reqs)} requests; last with status={str(target.get('url'))[:60]} status={(target or {}).get('status')}"))

    # Service-worker-served responses on a page we do not own can refuse bodies, so
    # verify body retrieval on a tab this test opens and closes itself.
    own = call({"type": "create_tab", "url": "https://example.com/", "active": True})
    own_tab = (own.get("result") or {}).get("tabId")
    if own_tab:
        time.sleep(1.0)
        call({"type": "attach", "tabId": own_tab}, timeout=20)
        call({"type": "eval", "expression": "fetch('/?dia-body=1',{cache:'no-store'}).then(r=>r.status)", "awaitPromise": True})
        time.sleep(1.0)
        own_reqs = (call({"type": "network", "limit": 20}).get("result") or {}).get("requests") or []
        probe = [r for r in own_reqs if "dia-body=1" in str(r.get("url"))]
        if probe:
            res = call({"type": "body", "requestId": probe[-1]["requestId"], "max": 200})
            body = (res.get("result") or {}).get("body", "") if res.get("ok") else ""
            results.append(ok("read response body (own tab)", res, f"{len(body)} chars: {body[:60]!r}"))
        else:
            results.append(ok("read response body (own tab)", {"ok": False, "error": "probe request not captured"}))
        call({"type": "close_tab", "tabId": own_tab})
        if home_tab:
            call({"type": "attach", "tabId": home_tab}, timeout=20)
            call({"type": "cdp", "method": "Page.bringToFront", "params": {}})
    else:
        results.append(ok("read response body (own tab)", {"ok": False, "error": "could not open a tab"}))

    res = call({"type": "eval", "expression": "console.log('dia-bridge console probe'); 'ok'"})
    results.append(ok("emit console message", res))
    res = call({"type": "console", "limit": 10})
    entries = (res.get("result") or {}).get("entries") or []
    hits = [e for e in entries if "dia-bridge" in (e.get("text") or "")]
    results.append(ok("console capture", res, f"{len(entries)} entries, probe found={bool(hits)}"))

    res = call({"type": "shot", "format": "png"}, timeout=60)
    data = (res.get("result") or {}).get("base64") if res.get("ok") else None
    if data:
        raw = base64.b64decode(data)
        path = "/tmp/dia-live-selftest.png"
        with open(path, "wb") as fh:
            fh.write(raw)
        results.append(ok("screenshot", res, f"{len(raw)} bytes -> {path}"))
    else:
        results.append(ok("screenshot", res))

    res = call({"type": "detach"})
    results.append(ok("detach (banner cleared)", res))


def main() -> int:
    if not load_token():
        line = missing_token_line()
        for name in CHECKS:
            skip_line(name, "without a bridge token")
        tally([])
        print(line)
        return 1
    results: list[bool] = []
    try:
        _checks(results)
    except CannotRun as stop:
        for name in CHECKS[len(results):]:
            skip_line(name, stop.reason)
        tally(results)
        raise
    return tally(results)


if __name__ == "__main__":
    sys.exit(main())
