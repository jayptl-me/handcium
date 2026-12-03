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

    .venv/bin/python tests/test_selftest_token.py
"""
from __future__ import annotations

import contextlib
import io
import json
import os
import pathlib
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

    def __init__(self, token: str) -> None:
        self.token = token
        self.seen: list[str | None] = []
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self) -> None:  # noqa: N802 - stdlib name
                length = int(self.headers.get("content-length") or 0)
                self.rfile.read(length)
                outer.seen.append(self.headers.get("x-bridge-token"))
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


class SelftestSendsTheToken(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.token_file = pathlib.Path(self.tmp.name) / ".bridge-token"
        self.bridge = FakeBridge(TOKEN)
        self.bridge.__enter__()
        self.old_base = selftest.BASE
        self.old_env = os.environ.get("DIA_BRIDGE_TOKEN_PATH")
        selftest.BASE = self.bridge.url()
        os.environ["DIA_BRIDGE_TOKEN_PATH"] = str(self.token_file)

    def tearDown(self) -> None:
        selftest.BASE = self.old_base
        if self.old_env is None:
            os.environ.pop("DIA_BRIDGE_TOKEN_PATH", None)
        else:
            os.environ["DIA_BRIDGE_TOKEN_PATH"] = self.old_env
        self.bridge.__exit__(None, None, None)
        self.tmp.cleanup()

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


if __name__ == "__main__":
    unittest.main(verbosity=2)
