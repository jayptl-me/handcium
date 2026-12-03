#!/usr/bin/env python3
"""A reload asked for while the browser is busy is refused, not queued.

Seen live 3 Dec 2026: `reload_extension` was sent while an `eval` on a frozen Dia tab was still
outstanding. The reload could not be delivered, the reply never came, and the worker came back
silent (`pollers: 0`). A queued reload is worthless: it sits behind the very command that is
blocking it. So the bridge refuses it, with one sentence that names the wait and the override.

Proof here is three layers, because the review found the first alone was not enough:
  * the pure rule (and a `batch` carrying a reload, which used to walk straight past it),
  * a real socket: a busy `INFLIGHT` makes `/request` answer 409 with that sentence,
  * both callers in this repo (`bridge.py cmd`, `mcp_server._bridge`) surface the sentence
    instead of reporting the bridge as unreachable.

    python3 tests/test_reload_guard.py
"""
from __future__ import annotations

import importlib.util
import json
import os
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
sys.path.insert(0, ROOT)

from bridge_command import reload_refusal  # noqa: E402

BRIDGE = os.path.join(ROOT, "tools", "bridge.py")
SERVER = os.path.join(ROOT, "mcp_server.py")
failures: list[str] = []


def check(label: str, got, want) -> None:
    if got != want:
        failures.append(f"{label}: got {got!r}, want {want!r}")


# ---- the rule ---------------------------------------------------------------------------
check("busy browser, plain reload", reload_refusal({"type": "reload_extension"}, 1) is not None, True)
msg = reload_refusal({"type": "reload_extension"}, 2)
check("the message counts the work", "2 command(s)" in (msg or ""), True)
check("the message names the wait", "/health shows inflight 0" in (msg or ""), True)
check("the message names the override", "force:true" in (msg or ""), True)
check("the message names the age signal", "inflight_oldest_seconds" in (msg or ""), True)

# The three ways past it
check("idle browser reloads", reload_refusal({"type": "reload_extension"}, 0), None)
check("an explicit force is the caller's call", reload_refusal({"type": "reload_extension"}, 3, True), None)
check("every other command is untouched", reload_refusal({"type": "status"}, 5), None)
check("every other command while busy", reload_refusal({"type": "eval"}, 1), None)
check("an unknown type is not our business", reload_refusal({}, 9), None)
check("a malformed command is not a reload", reload_refusal(None, 9), None)

# A batch runs whatever steps it is given, so a reload inside one used to bypass the guard.
check("a batch carrying a reload is a reload",
      reload_refusal({"type": "batch", "cmds": [{"type": "reload_extension"}]}, 1) is not None, True)
check("a nested batch carrying a reload is a reload",
      reload_refusal({"type": "batch", "cmds": [{"type": "batch", "cmds": [{"type": "reload_extension"}]}]}, 1)
      is not None, True)
check("a batch of ordinary work is untouched",
      reload_refusal({"type": "batch", "cmds": [{"type": "status"}, {"type": "list_tabs"}]}, 3), None)
check("a forced batch reload still overrides",
      reload_refusal({"type": "batch", "cmds": [{"type": "reload_extension"}]}, 2, True), None)


# ---- a real socket ----------------------------------------------------------------------
def load_bridge():
    """Import the bridge against a temp token, never the repo root (3 Dec review, finding 10)."""
    token_path = os.path.join(tempfile.mkdtemp(), ".bridge-token")
    with open(token_path, "w") as f:
        f.write("test-token\n")
    old = os.environ.get("DIA_BRIDGE_TOKEN_PATH")
    os.environ["DIA_BRIDGE_TOKEN_PATH"] = token_path
    try:
        spec = importlib.util.spec_from_file_location("bridge_rg_under_test", BRIDGE)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
    finally:
        if old is None:
            os.environ.pop("DIA_BRIDGE_TOKEN_PATH", None)
        else:
            os.environ["DIA_BRIDGE_TOKEN_PATH"] = old
    return mod


def post(port: int, path: str, payload: dict, token: str = "test-token", timeout: float = 10) -> tuple[int, dict]:
    req = urllib.request.Request(
        f"http://127.0.0.1:{port}{path}",
        data=json.dumps(payload).encode(),
        headers={"content-type": "application/json", "x-bridge-token": token},
    )
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as exc:
        return exc.code, json.loads(exc.read() or b"{}")


def get(port: int, path: str) -> tuple[int, dict]:
    try:
        with urllib.request.urlopen(f"http://127.0.0.1:{port}{path}", timeout=10) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as exc:
        return exc.code, json.loads(exc.read() or b"{}")


b = load_bridge()
b.TOKEN = "test-token"
b.QUEUE_WAIT_S = 0.2
b.queue.clear()
b.results.clear()
b.INFLIGHT.clear()
server = b.ThreadingHTTPServer(("127.0.0.1", 0), b.Handler)
port = server.server_address[1]
base = f"http://127.0.0.1:{port}"
threading.Thread(target=server.serve_forever, daemon=True).start()
time.sleep(0.1)

try:
    # One fake command in flight: a worker took it and has not answered.
    b.INFLIGHT["busy-1"] = (object(), time.time() - 61)

    status, health = get(port, "/health")
    check("/health answers", status, 200)
    check("/health publishes the count", health.get("inflight"), 1)
    check("/health publishes the oldest age",
          isinstance(health.get("inflight_oldest_seconds"), float)
          and health["inflight_oldest_seconds"] >= 60, True)

    code, body = post(port, "/request", {"cmd": {"type": "reload_extension"}, "timeout": 0.2})
    check("a busy browser refuses a bare reload", code, 409)
    check("the 409 carries the wait", "/health shows inflight 0" in str(body.get("error") or ""), True)
    check("the 409 names the corpse signal",
          "inflight_oldest_seconds" in str(body.get("error") or ""), True)

    code, body = post(port, "/request",
                      {"cmd": {"type": "batch", "cmds": [{"type": "reload_extension"}]}, "timeout": 0.2})
    check("a batch carrying a reload is refused", code, 409)
    check("the batch refusal carries the wait",
          "/health shows inflight 0" in str(body.get("error") or ""), True)

    # force is still the caller's deliberate override: the request is accepted (it then times
    # out with no poller, which is a different answer from a refusal).
    code, body = post(port, "/request",
                      {"cmd": {"type": "batch", "cmds": [{"type": "reload_extension"}], "force": True},
                       "timeout": 0.2})
    check("force still overrides a batch reload", code, 200)

    # ---- the CLI caller (`bridge.py cmd reload_extension`) ----
    b.BASE = base
    try:
        res = b._post("/request", {"cmd": {"type": "reload_extension"}, "timeout": 0.2}, 5)
    except Exception as exc:  # noqa: BLE001 - the old caller raised exactly this
        failures.append(
            f"the CLI caller threw the refusal away: {type(exc).__name__}: {exc}"
        )
    else:
        said = str(res.get("error") or "")
        check("the CLI surfaces the refusal sentence", "/health shows inflight 0" in said, True)
        check("the CLI does not blame a missing bridge", "unreachable" in said, False)

    # ---- the MCP caller (`mcp_server._bridge`) ----
    try:
        spec = importlib.util.spec_from_file_location("dia_mcp_server_under_test", SERVER)
        mcp = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mcp)
        mcp.BRIDGE = base
        mcp._bridge_alive = lambda: True
        mcp._bridge_token = lambda: "test-token"
        try:
            mcp._bridge({"type": "reload_extension"}, 1)
            failures.append("mcp_server._bridge accepted a refused reload")
        except Exception as exc:  # noqa: BLE001 - ToolError when fastmcp is installed
            check("the MCP caller surfaces the refusal sentence",
                  "/health shows inflight 0" in str(exc), True)
            check("the MCP caller does not blame a missing bridge", "bridge unreachable" in str(exc), False)
    except ImportError:
        failures.append("fastmcp is missing: the mcp_server caller was NOT checked")
finally:
    try:
        server.shutdown()
        server.server_close()
    except Exception:
        pass

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - a busy browser refuses a reload (bare or in a batch), and every caller says why"
      if not failures else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
