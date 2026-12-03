#!/usr/bin/env python3
"""`tools/selftest.py` sends the bridge token, and says so when there is none.

The install walk of 3 Dec 2026 typed the README's own check on a clean machine and got
`urllib.error.HTTPError: HTTP Error 403: Forbidden` before a single `[PASS]` line: the bridge
requires `x-bridge-token` (`tools/bridge.py`), step 2 of the README makes a token mandatory,
and selftest sent `content-type` alone. The promised `18/18 checks passed` could never appear.

Two receipts, driven against a fake bridge that refuses without the header and answers with it:

  1. the request carries `x-bridge-token`, whose value is the token file's;
  2. a missing token file prints the line naming `tools/rotate-token.py --apply` and sends
     nothing - never an empty token. (Red proof: delete the header line and case 1 fails with
     the walk's own 403.)

A token that is present and wrong used to reach the screen as `urllib.error.HTTPError: HTTP
Error 403: Forbidden` with a stack trace, measured live on 3 Dec 2026 - the one case the
bridge already diagnoses (`bridge_command.poll_diagnosis`). Three more receipts:

  3. a 403 prints one line naming `rotate-token`, the extension Reload and the bridge restart,
     and never the token or its length; no `Traceback` in stderr;
  4. a port nobody listens on names 9777 and the `bridge.py serve` line;
  5. any other status is one line carrying the code.

    .venv/bin/python tests/test_selftest_token.py
"""
from __future__ import annotations

import contextlib
import io
import json
import os
import pathlib
import socket
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent.parent / "tools"))
import selftest  # noqa: E402

TOKEN = "walk-token-3dec"


class FakeBridge:
    """A /request endpoint that refuses without the exact header, and records what it saw."""

    def __init__(self, token: str, status: int | None = None) -> None:
        self.token = token
        self.status = status
        self.seen: list[str | None] = []
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self) -> None:  # noqa: N802 - stdlib name
                length = int(self.headers.get("content-length") or 0)
                self.rfile.read(length)
                outer.seen.append(self.headers.get("x-bridge-token"))
                if outer.status is not None:
                    body = json.dumps({"ok": False, "error": "bridge is unwell"}).encode()
                    self.send_response(outer.status)
                    self.send_header("content-type", "application/json")
                    self.send_header("content-length", str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                    return
                if self.headers.get("x-bridge-token") != outer.token:
                    self.send_response(403)
                    self.end_headers()
                    self.wfile.write(b'{"ok": false, "error": "forbidden"}')
                    return
                body = json.dumps({"ok": True, "result": {}}).encode()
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


class _BridgeEnv(unittest.TestCase):
    """A temp token file and a swappable BASE; bridges are started by each test."""

    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.token_file = pathlib.Path(self.tmp.name) / ".bridge-token"
        self.old_base = selftest.BASE
        self.old_env = os.environ.get("DIA_BRIDGE_TOKEN_PATH")
        os.environ["DIA_BRIDGE_TOKEN_PATH"] = str(self.token_file)
        self.bridges: list[FakeBridge] = []

    def start(self, status: int | None = None) -> FakeBridge:
        bridge = FakeBridge(TOKEN, status)
        bridge.__enter__()
        self.bridges.append(bridge)
        selftest.BASE = bridge.url()
        return bridge

    def main_exit(self) -> tuple[str, str]:
        """Run main() as the script does: (SystemExit message, stderr). Never a traceback."""
        err = io.StringIO()
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(err):
            try:
                selftest.main()
            except SystemExit as exc:
                return str(exc), err.getvalue()
            except BaseException as exc:  # the bug: a raw traceback instead of a plain line
                self.fail(f"main() raised {type(exc).__name__} instead of SystemExit: {exc}")
        raise AssertionError("main() returned instead of exiting")

    def tearDown(self) -> None:
        selftest.BASE = self.old_base
        if self.old_env is None:
            os.environ.pop("DIA_BRIDGE_TOKEN_PATH", None)
        else:
            os.environ["DIA_BRIDGE_TOKEN_PATH"] = self.old_env
        for bridge in self.bridges:
            bridge.__exit__(None, None, None)
        self.tmp.cleanup()


class SelftestSendsTheToken(_BridgeEnv):
    def setUp(self) -> None:
        super().setUp()
        self.bridge = self.start()

    def test_request_carries_the_header(self) -> None:
        self.token_file.write_text(TOKEN + "\n", encoding="utf-8")
        res = selftest.call({"type": "status"})
        self.assertTrue(res.get("ok"), "the fake bridge answered only when the token matched")
        self.assertEqual(self.bridge.seen, [TOKEN], "the request must carry x-bridge-token")

    def test_missing_token_prints_the_fix_and_sends_nothing(self) -> None:
        # No token file: the bridge would answer 403, so nothing may be sent at all.
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            rc = selftest.main()
        out = buf.getvalue()
        self.assertEqual(rc, 1)
        self.assertIn("tools/rotate-token.py --apply", out)
        self.assertIn(str(self.token_file), out, "the line names the path it looked for")
        self.assertEqual(self.bridge.seen, [], "an empty token must never be sent")


class SelftestExplainsAFailure(_BridgeEnv):
    """A present-but-wrong token, a dead bridge and a 500 each get one line, not a traceback."""

    def test_wrong_token_names_the_fix_and_never_the_token(self) -> None:
        self.start()  # this bridge expects TOKEN
        stale = "stale-token-9dec"
        self.token_file.write_text(stale + "\n", encoding="utf-8")
        message, err = self.main_exit()
        self.assertIn("rotate-token", message)
        self.assertIn("Reload", message, "the extension has to be reloaded after both sides change")
        self.assertNotIn(stale, message, "never print the token")
        self.assertNotIn(TOKEN, message, "never print the token")
        self.assertNotIn(str(len(stale)), message, "never print the token's length")
        self.assertNotIn("Traceback", err)

    def test_nothing_listening_names_the_port_and_the_start_line(self) -> None:
        self.token_file.write_text(TOKEN + "\n", encoding="utf-8")
        # A port nobody listens on: bind it, learn the number, let it go.
        sock = socket.socket()
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
        sock.close()
        selftest.BASE = f"http://127.0.0.1:{port}"
        message, err = self.main_exit()
        self.assertIn("9777", message)
        self.assertIn("bridge.py serve", message)
        self.assertNotIn("Traceback", err)

    def test_other_status_is_one_line_with_the_code(self) -> None:
        self.start(status=500)
        self.token_file.write_text(TOKEN + "\n", encoding="utf-8")
        message, err = self.main_exit()
        self.assertIn("500", message)
        self.assertNotIn("Traceback", err)


if __name__ == "__main__":
    unittest.main(verbosity=2)
