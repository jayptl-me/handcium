#!/usr/bin/env python3
"""`tools/selftest.py` accounts for every check, with or without Dia.

The simulation ran the README's last check on a machine with no extension loaded and got one
`FAIL` line and an exit code: "expected, because there is no Dia" and "broken" looked identical.
The run must print one line per check either way, end with a tally, and say `cannot run without
Dia` where that is the truth - never a bare FAIL.

Receipts:

  1. no bridge at all: 18 lines, `0 of 18 checks passed (18 could not run)`, exit non-zero, and
     the one line naming 9777 and `bridge.py serve` still reaches the screen;
  2. a bridge with no extension behind it: 18 lines, `cannot run without Dia`, same tally, exit
     non-zero;
  3. no token: 18 lines, the tally, and the rotate-token line, exit 1;
  4. a bridge that answers every check: still exactly `18/18 checks passed`, exit 0 - the green
     line a working install has always printed is untouched.

    .venv/bin/python tests/test_selftest_nodia.py
"""
from __future__ import annotations

import contextlib
import io
import json
import os
import pathlib
import re
import socket
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent.parent / "tools"))
import selftest  # noqa: E402

TOKEN = "nodia-token-3dec"
CHECKS = 18


class FakeBridge:
    """A /request endpoint that answers with whatever `reply(cmd)` returns."""

    def __init__(self, reply) -> None:
        self.reply = reply
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self) -> None:  # noqa: N802 - stdlib name
                length = int(self.headers.get("content-length") or 0)
                posted = json.loads(self.rfile.read(length) or b"{}")
                body = json.dumps(outer.reply(posted.get("cmd") or {})).encode()
                self.send_response(200)
                self.send_header("content-type", "application/json")
                self.send_header("content-length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args) -> None:  # keep the test output clean
                pass

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)

    def url(self) -> str:
        return f"http://127.0.0.1:{self.server.server_address[1]}"

    def __enter__(self) -> "FakeBridge":
        self.thread.start()
        return self

    def __exit__(self, *exc) -> None:
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)


def no_extension(cmd: dict) -> dict:
    return {"ok": False, "error": "timeout waiting for extension"}


def everything_works(cmd: dict) -> dict:
    """What a healthy bridge answers, so the old green line can be asserted unchanged."""
    kind = cmd.get("type")
    expr = str(cmd.get("expression") or "")
    if kind == "attach":
        return {"ok": True, "result": {"tabId": 7}}
    if kind == "create_tab":
        return {"ok": True, "result": {"tabId": 8}}
    if kind == "network":
        return {"ok": True, "result": {"requests": [
            {"requestId": "r1", "url": "https://example.com/?dia-body=1", "status": 200}]}}
    if kind == "console":
        return {"ok": True, "result": {"entries": []}}
    if kind == "snapshot":
        return {"ok": True, "result": {"elements": []}}
    if kind == "eval":
        if "dia-probe=1" in expr:
            # A healthy page answers its own fetch with a status; before the fix this row
            # passed on the catch-all `True` below, because nothing read the value.
            return {"ok": True, "result": {"value": 200}}
        if "visibilityState" in expr:
            return {"ok": True, "result": {"value": "visible"}}
        if "timer ran" in expr:
            return {"ok": True, "result": {"value": "timer ran"}}
        if "dia-bridge-out" in expr:
            return {"ok": True, "result": {"value": "clicked:hello from the agent"}}
        if "JSON.stringify" in expr:
            return {"ok": True, "result": {"value": "{}"}}
        return {"ok": True, "result": {"value": True}}
    return {"ok": True, "result": {}}


class SelftestWithoutDia(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.token_file = pathlib.Path(self.tmp.name) / ".bridge-token"
        self.old_base = selftest.BASE
        self.old_env = os.environ.get("DIA_BRIDGE_TOKEN_PATH")
        os.environ["DIA_BRIDGE_TOKEN_PATH"] = str(self.token_file)
        self.bridges: list[FakeBridge] = []

    def tearDown(self) -> None:
        selftest.BASE = self.old_base
        if self.old_env is None:
            os.environ.pop("DIA_BRIDGE_TOKEN_PATH", None)
        else:
            os.environ["DIA_BRIDGE_TOKEN_PATH"] = self.old_env
        for bridge in self.bridges:
            bridge.__exit__(None, None, None)
        self.tmp.cleanup()

    def start(self, reply) -> FakeBridge:
        bridge = FakeBridge(reply)
        bridge.__enter__()
        self.bridges.append(bridge)
        selftest.BASE = bridge.url()
        return bridge

    def run_main(self) -> tuple[int, str, str]:
        """main() as the script runs it: (exit code, stdout, the SystemExit line it raised)."""
        out = io.StringIO()
        message = ""
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(io.StringIO()):
            try:
                code = selftest.main()
            except SystemExit as exc:
                message = str(exc or "")
                code = exc.code if isinstance(exc.code, int) else 1
        return code, out.getvalue(), message

    def assert_accounted(self, out: str) -> None:
        lines = [ln for ln in out.splitlines()
                 if ln.startswith(("[PASS]", "[FAIL]", "[SKIP]"))]
        self.assertEqual(len(lines), CHECKS, "one line per check:\n" + out)
        self.assertRegex(out, r"\n0 of 18 checks passed \(18 could not run\)\n")

    def test_no_bridge_accounts_for_every_check(self) -> None:
        self.token_file.write_text(TOKEN + "\n", encoding="utf-8")
        sock = socket.socket()
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
        sock.close()
        selftest.BASE = f"http://127.0.0.1:{port}"
        code, out, message = self.run_main()
        self.assertNotEqual(code, 0)
        self.assert_accounted(out)
        self.assertIn("cannot run without the bridge", out)
        # the fix still reaches the screen, as it did before
        self.assertIn("9777", message)
        self.assertIn("bridge.py serve", message)

    def test_no_dia_says_cannot_run_without_dia(self) -> None:
        self.token_file.write_text(TOKEN + "\n", encoding="utf-8")
        self.start(no_extension)
        code, out, message = self.run_main()
        self.assertNotEqual(code, 0)
        self.assert_accounted(out)
        self.assertEqual(out.count("cannot run without Dia"), CHECKS,
                         "every check names Dia as the reason, not a bare FAIL:\n" + out)
        self.assertNotIn("[FAIL]", out, "a missing extension is not a broken check")
        self.assertIn("chrome://extensions", message, "the line says what to do")

    def test_no_token_accounts_for_every_check(self) -> None:
        code, out, _message = self.run_main()          # no token file at all
        self.assertEqual(code, 1)
        self.assert_accounted(out)
        self.assertIn("tools/rotate-token.py --apply", out)
        self.assertIn("cannot run without a bridge token", out)

    def test_green_run_still_prints_18_of_18(self) -> None:
        self.token_file.write_text(TOKEN + "\n", encoding="utf-8")
        self.start(everything_works)
        code, out, _message = self.run_main()
        self.assertEqual(code, 0, out)
        self.assertIn("\n18/18 checks passed\n", out)
        self.assertIsNone(re.search(r"of 18 checks passed", out),
                          "the green line keeps its old shape")


if __name__ == "__main__":
    unittest.main(verbosity=2)
