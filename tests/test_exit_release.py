#!/usr/bin/env python3
"""A dying server process gives its own lease back (pagehands P3, 4 Dec 2026).

Measured 4 Dec: 14 live `mcp_server.py` processes share the extension's `ownedTabs` set, and
`dia_detach` closes nothing, so every closed harness session leaves its pages behind. P1 gave a
process an identity and P2 gave the caller tools; this is the half that does not depend on an
agent remembering anything - a release sent at exit, naming only this process.

What is measured here, against a real local HTTP server (not a mock of urllib):

  * the command says `release` and carries this process's id, and nothing else;
  * a bridge that is gone costs the exit a short wait and no exception (`unreachable`);
  * a bridge that answers gets **exactly one** release, not a retry storm;
  * a refusal is reported, never raised (an atexit traceback lands on the harness's shutdown);
  * arming twice registers one handler.

Negative control, in the same file: `python3 tests/test_exit_release.py --control` builds the
same command with the agent dropped, and the id rows must go red. A control that cannot fail is
not a control.

    python3 tests/test_exit_release.py
"""
from __future__ import annotations

import json
import os
import re
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

import exit_release  # noqa: E402

CONTROL = "--control" in sys.argv
AGENT = "abc123def456"
TOKEN = "test-token"
failures: list[str] = []


def check(label: str, got, want) -> None:
    if got != want:
        failures.append(f"{label}: got {got!r}, want {want!r}")


if CONTROL:
    # The bug this unit exists to stop: a release with no owner on it closes every session's tabs.
    exit_release.payload = lambda agent, timeout=exit_release.EXIT_TIMEOUT: {
        "cmd": {"type": "release"}, "timeout": timeout}


class Recorder(BaseHTTPRequestHandler):
    """One request is enough: what it carried, and whether it was answered."""

    seen: list[dict] = []
    mode = "ok"          # ok | refuse | hang | silence

    def do_POST(self):  # noqa: N802 - http.server's name
        length = int(self.headers.get("content-length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        try:
            Recorder.seen.append({"path": self.path, "token": self.headers.get("x-bridge-token"),
                                  "body": json.loads(raw)})
        except Exception:
            Recorder.seen.append({"path": self.path, "token": None, "body": raw})
        mode = Recorder.mode
        if mode == "hang":
            time.sleep(5.0)          # accepted, never answered: the read timeout is the test
            return
        if mode == "silence":
            return                   # closed without a response
        code = 409 if mode == "refuse" else 200
        body = b'{"ok": false, "error": "no lease"}' if mode == "refuse" else b'{"ok": true}'
        self.send_response(code)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):    # keep the verdict line readable
        pass


def serve(mode: str):
    Recorder.seen = []
    Recorder.mode = mode
    srv = ThreadingHTTPServer(("127.0.0.1", 0), Recorder)
    srv.daemon_threads = True
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv, f"http://127.0.0.1:{srv.server_address[1]}"


# --- 1. the command names this process and nothing else ----------------------------
cmd = exit_release.payload(AGENT)["cmd"]
check("the exit command is a release", cmd.get("type"), "release")
check("and it names this process", cmd.get("agent"), AGENT)
check("no other agent can be swept by it", cmd, {"type": "release", "agent": AGENT})
check("the deadline is short", exit_release.payload(AGENT)["timeout"] <= 1.5, True)

# --- 2. a live bridge gets exactly one release ------------------------------------
srv, url = serve("ok")
try:
    sent, why = exit_release.send(url, TOKEN, AGENT)
finally:
    srv.shutdown()
    srv.server_close()
check("a live bridge is told", sent, True)
check("and says so", why, "released")
check("the request path is the bridge's own", [r["path"] for r in Recorder.seen], ["/request"])
check("the token travels with it", [r["token"] for r in Recorder.seen], [TOKEN])
check("one release, not a retry storm", len(Recorder.seen), 1)
if Recorder.seen:
    check("the body is the command that was built", Recorder.seen[0]["body"]["cmd"].get("agent"), AGENT)

# --- 3. a bridge that accepts and never answers cannot hang the exit ---------------
srv, url = serve("hang")
started = time.time()
try:
    sent, why = exit_release.send(url, TOKEN, AGENT)
finally:
    took = time.time() - started
    srv.shutdown()
    srv.server_close()
check("a hung bridge is not reported as released", sent, False)
check("and the reason says the bridge, not us", why.startswith("unreachable"), True)
check("inside the deadline the plan names (1.5 s) plus a margin", took < 2.5, True)

# --- 4. a refusal is reported, never raised ---------------------------------------
srv, url = serve("refuse")
try:
    sent, why = exit_release.send(url, TOKEN, AGENT)
finally:
    srv.shutdown()
    srv.server_close()
check("a refusal is not a release", sent, False)
check("and it is named as a refusal", why, "refused (HTTP 409)")

# --- 5. nothing at all on the port is the ordinary case at exit -------------------
closed = "http://127.0.0.1:9"
sent, why = exit_release.send(closed, TOKEN, AGENT, timeout=0.3)
check("a dead bridge does not raise", sent, False)
check("and is named as unreachable", why.startswith("unreachable"), True)

# --- 6. arming twice registers one handler ----------------------------------------
registered: list = []
exit_release._registered["armed"] = False
first = exit_release.arm(lambda: None, register=registered.append)
second = exit_release.arm(lambda: None, register=registered.append)
check("the first arm registers", first, True)
check("the second does not", second, False)
check("exactly one handler is on the way out", len(registered), 1)

# --- 7. the wiring: the server arms it from the one path every command takes ------
SERVER = os.path.join(ROOT, "mcp_server.py")
with open(SERVER, encoding="utf-8") as fh:
    source = fh.read()
if "import exit_release" not in source:
    failures.append("mcp_server.py must import exit_release")

body = re.search(r"^def _bridge\(.*?(?=^def |\Z)", source, re.S | re.M)
if not body:
    failures.append("mcp_server.py has no def _bridge(...) to arm it from")
elif "exit_release.arm(" not in body.group(0):
    failures.append("_bridge must arm the exit release: it is the single path every command takes")
elif "AGENT_ID" not in body.group(0).split("exit_release.arm(", 1)[1][:200]:
    failures.append("the exit release must name AGENT_ID, not a literal")

# --- verdict ----------------------------------------------------------------------
if CONTROL:
    # The control must bite: the id rows above can only pass if the agent is really on the command.
    if len(failures) < 2:
        print("  FAIL the control did not redden the id rows - this test cannot fail")
        raise SystemExit(1)
    print(f"negative control: {len(failures)} row(s) red when the agent is dropped from the release")
    print("VERDICT: PASS - the control bites")
    raise SystemExit(0)

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - a dying process gives back only what it owns"
      if not failures else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
