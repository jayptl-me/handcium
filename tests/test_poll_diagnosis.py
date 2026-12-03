#!/usr/bin/env python3
"""A stale token is named, not left looking like "Dia is closed".

The state this catches, seen the hard way on 3 Dec 2026: one side gets a new token and the other
keeps the old one. The extension then polls and is turned away, so the bridge reports what a
closed browser reports — no pollers, nothing queued, no reply. Only the bridge can tell the
difference, because the refused polls arrive. So it counts them, publishes the count on /health,
and one sentence turns that into the fix.

Proof here is both halves: the pure rule, and a real bridge on a real socket refusing a real
poll with a wrong token.

    python3 tests/test_poll_diagnosis.py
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

from bridge_command import poll_diagnosis  # noqa: E402

BRIDGE = os.path.join(ROOT, "tools", "bridge.py")
failures: list[str] = []


def check(label: str, got, want) -> None:
    if got != want:
        failures.append(f"{label}: got {got!r}, want {want!r}")


# ---- the rule ---------------------------------------------------------------------------
# The extension is knocking with a token we refuse, and nothing has polled since.
busy = {"refused_polls": 3, "last_refused_seconds_ago": 4.0, "refused_since_poll": True,
        "pollers": 0, "last_poll_seconds_ago": None}
note = poll_diagnosis(busy)
check("a refusal with no poll after it is named", note is not None, True)
check("the sentence counts them", "3 poll(s)" in (note or ""), True)
check("the sentence names the fix", "rotate-token.py --apply" in (note or ""), True)
check("the sentence names the Reload", "Reload the extension" in (note or ""), True)
check("the sentence names the other possibility", "or Dia is not running" in (note or ""), True)

# A good poll happened AFTER the refusal: the Reload worked, the refusals are history.
check("a good poll after the refusal is not a fault",
      poll_diagnosis({**busy, "refused_since_poll": False, "last_poll_seconds_ago": 1.0}), None)
# A refusal long past and nothing since: the browser is closed, not mismatched.
check("an old refusal with nothing since is not named",
      poll_diagnosis({**busy, "last_refused_seconds_ago": 900.0}), None)
# A poller that is polling now and has been for a while is fine.
check("a live poller is not a fault",
      poll_diagnosis({"refused_polls": 1, "last_refused_seconds_ago": 5.0, "refused_since_poll": True,
                      "pollers": 1, "last_poll_seconds_ago": 2.0}), None)
# Never refused: the ordinary closed-browser state keeps its old wording.
check("no refusals is silence", poll_diagnosis({"refused_polls": 0, "pollers": 0}), None)
check("a missing health is not a fault", poll_diagnosis(None), None)
check("an empty health is not a fault", poll_diagnosis({}), None)


# ---- the real thing ---------------------------------------------------------------------
def load_bridge():
    # A temp token, never the repo root: a clean clone must not grow a guessable credential
    # file just because the suite ran (3 Dec review, finding 10).
    token_path = os.path.join(tempfile.mkdtemp(), ".bridge-token")
    with open(token_path, "w") as f:
        f.write("test-token\n")
    old = os.environ.get("DIA_BRIDGE_TOKEN_PATH")
    os.environ["DIA_BRIDGE_TOKEN_PATH"] = token_path
    try:
        spec = importlib.util.spec_from_file_location("bridge_pd_under_test", BRIDGE)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
    finally:
        if old is None:
            os.environ.pop("DIA_BRIDGE_TOKEN_PATH", None)
        else:
            os.environ["DIA_BRIDGE_TOKEN_PATH"] = old
    return mod


def get(port: int, path: str, token: str = "") -> tuple[int, dict]:
    req = urllib.request.Request(f"http://127.0.0.1:{port}{path}")
    if token:
        req.add_header("x-bridge-token", token)
    try:
        with urllib.request.urlopen(req, timeout=10) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as exc:
        return exc.code, json.loads(exc.read() or b"{}")


b = load_bridge()
b.TOKEN = "test-token"
b.QUEUE_WAIT_S = 0.2
b.queue.clear()
server = b.ThreadingHTTPServer(("127.0.0.1", 0), b.Handler)
port = server.server_address[1]
threading.Thread(target=server.serve_forever, daemon=True).start()
time.sleep(0.1)

try:
    check("the test bridge reads its token from a temp path",
          os.path.abspath(b.TOKEN_PATH) != os.path.join(ROOT, ".bridge-token"), True)

    # Anyone on loopback can send a bare GET /cmd (no custom header, no preflight). That is
    # not the extension and must not be able to fabricate the stale-token state.
    code, _ = get(port, "/cmd")
    check("a bare GET is refused on /cmd", code, 403)
    status, health = get(port, "/health")
    check("a bare GET does not move the counter", health.get("refused_polls"), 0)
    check("a bare GET cannot fake the diagnosis", poll_diagnosis(health), None)

    code, _ = get(port, "/cmd", token="wrong-token")
    check("a wrong token is refused on /cmd", code, 403)

    status, health = get(port, "/health")
    check("/health answers", status, 200)
    check("the refusal is counted", health.get("refused_polls"), 1)
    check("its age is published", isinstance(health.get("last_refused_seconds_ago"), float), True)
    check("the refusal is the last thing that happened", health.get("refused_since_poll"), True)
    check("and the refusal is named from the real health",
          poll_diagnosis(health) is not None, True)

    # The control: with the right token the bridge hands back nothing (204) and the state is
    # no longer a mismatch - the count stays, the diagnosis goes.
    code, _ = get(port, "/cmd", token="test-token")
    check("a right token is not refused", code, 204)
    status, health = get(port, "/health")
    check("the count does not grow on a good poll", health.get("refused_polls"), 1)
    check("a good poll clears the diagnosis", poll_diagnosis(health), None)
finally:
    try:
        server.shutdown()
        server.server_close()
    except Exception:
        pass

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - a stale token is counted, published and named; a good poll clears it"
      if not failures else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
