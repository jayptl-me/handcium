#!/usr/bin/env python3
"""A refused token reaches the agent as the repair, not as the bridge's own short sentence.

Measured on the install path, 3 Dec 2026: a stranger whose two copies of the token disagree gets
`forbidden: missing or bad x-bridge-token` from the bridge, and the MCP server passed that sentence
straight through - no traceback any more, but nothing that says what to do. The one failure a
stranger meets most often (a token made after the extension was loaded, or copied on one side only)
read as a dead end.

Two receipts, driven against a fake bridge:

  1. a 403 naming the token comes out as one sentence naming `tools/rotate-token.py --apply`, the
     extension Reload and the bridge restart - and never the token or its length;
  2. a 409 refusal keeps its own sentence exactly (`wait until inflight 0`), because that one is
     already the repair and a token hint there would be a wrong instruction.

And two against the real bridge, because the sentence lives at its source (`bridge_command.TOKEN_REPAIR`)
so the CLI, the MCP server and the extension's own 403s cannot drift apart:

  3. a wrong token on `/request` answers with the repair in its body;
  4. `token_refusal` adds it once - twice through is the same sentence.

Red proof: against the commit before the fix, cases 1 and 3 fail with the bridge's own bare sentence.

    .venv/bin/python tests/test_bridge_token_refusal.py
"""
from __future__ import annotations

import json
import importlib.util
import os
import pathlib
import sys
import tempfile
import threading
import unittest
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from fastmcp.exceptions import ToolError

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent.parent))
import mcp_server  # noqa: E402
from bridge_command import TOKEN_REPAIR, token_refusal, bridge_opener  # noqa: E402

ROOT = pathlib.Path(__file__).resolve().parent.parent
BRIDGE = str(ROOT / "tools" / "bridge.py")


def load_bridge():
    """The real bridge with a temp token, never the repo root (the same shape as tests/test_poll_diagnosis.py)."""
    token_path = os.path.join(tempfile.mkdtemp(), ".bridge-token")
    with open(token_path, "w") as f:
        f.write("test-token\n")
    old = os.environ.get("DIA_BRIDGE_TOKEN_PATH")
    os.environ["DIA_BRIDGE_TOKEN_PATH"] = token_path
    try:
        spec = importlib.util.spec_from_file_location("bridge_token_refusal_under_test", BRIDGE)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
    finally:
        if old is None:
            os.environ.pop("DIA_BRIDGE_TOKEN_PATH", None)
        else:
            os.environ["DIA_BRIDGE_TOKEN_PATH"] = old
    return mod

TOKEN = "walk-token-5dec"


class FakeBridge:
    """A /request endpoint that always refuses, with the status and body a test asks for."""

    def __init__(self, status: int, error: str) -> None:
        self.status = status
        self.error = error
        self.seen: list[str | None] = []
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self) -> None:  # noqa: N802 - stdlib name
                length = int(self.headers.get("content-length") or 0)
                self.rfile.read(length)
                outer.seen.append(self.headers.get("x-bridge-token"))
                body = json.dumps({"ok": False, "error": outer.error}).encode()
                self.send_response(outer.status)
                self.send_header("content-type", "application/json")
                self.send_header("content-length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args) -> None:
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


class BridgeTokenRefusal(unittest.TestCase):
    def setUp(self) -> None:
        self.old = (mcp_server.BRIDGE, mcp_server._bridge_alive, mcp_server._bridge_token,
                    mcp_server.exit_release.arm)
        mcp_server._bridge_alive = lambda: True          # a bridge is there; never spawn one
        mcp_server._bridge_token = lambda: TOKEN
        mcp_server.exit_release.arm = lambda *a, **k: None
        self.bridges: list[FakeBridge] = []

    def tearDown(self) -> None:
        (mcp_server.BRIDGE, mcp_server._bridge_alive, mcp_server._bridge_token,
         mcp_server.exit_release.arm) = self.old
        for b in self.bridges:
            b.__exit__()

    def call(self, status: int, error: str) -> tuple[str, FakeBridge]:
        bridge = FakeBridge(status, error)
        bridge.__enter__()
        self.bridges.append(bridge)
        mcp_server.BRIDGE = bridge.url()
        with self.assertRaises(ToolError) as caught:
            mcp_server._bridge({"cmd": {"type": "status"}})
        return str(caught.exception), bridge

    def test_a_token_refusal_names_the_repair(self) -> None:
        message, bridge = self.call(403, "forbidden: missing or bad x-bridge-token")
        self.assertIn("tools/rotate-token.py --apply", message)
        self.assertIn("Reload", message)
        self.assertIn("restart", message)
        self.assertNotIn(TOKEN, message)
        self.assertNotIn(str(len(TOKEN)), message)
        self.assertEqual(bridge.seen, [TOKEN], "the call still carried the token it was given")

    def test_a_409_keeps_its_own_sentence(self) -> None:
        message, _ = self.call(409, "a lease is held: wait until inflight 0")
        self.assertEqual(message, "a lease is held: wait until inflight 0")
        self.assertNotIn("rotate-token", message)


    def test_the_bridge_body_carries_the_repair(self) -> None:
        # The one sentence lives at its source (`bridge_command.TOKEN_REPAIR`), so the CLI, the
        # MCP server and the extension's own 403s all show the same three steps. This is the
        # real bridge's handler, not a fake: a wrong token on /request answers with it.
        b = load_bridge()
        b.TOKEN = "right-token"
        server = b.ThreadingHTTPServer(("127.0.0.1", 0), b.Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            port = server.server_address[1]
            req = urllib.request.Request(
                f"http://127.0.0.1:{port}/request",
                data=json.dumps({"cmd": {"type": "status"}}).encode(),
                headers={"content-type": "application/json", "x-bridge-token": "wrong-token"},
            )
            try:
                # The repo's own opener: no proxy, so this request - a token-shaped header, even a
                # fake one - never leaves the machine (tests/test_bridge_transport_guard.py).
                with bridge_opener().open(req, timeout=10) as r:
                    code, body = r.status, json.loads(r.read() or b"{}")
            except urllib.error.HTTPError as exc:
                code, body = exc.code, json.loads(exc.read() or b"{}")
        finally:
            server.shutdown()
            server.server_close()
        said = str(body.get("error") or "")
        self.assertEqual(code, 403)
        self.assertIn("hold different tokens", said)
        self.assertIn("tools/rotate-token.py --apply", said)
        self.assertIn("Reload", said)

    def test_the_repair_is_added_once(self) -> None:
        once = token_refusal("forbidden: missing or bad x-bridge-token")
        self.assertEqual(token_refusal(once), once)
        self.assertEqual(token_refusal(""), TOKEN_REPAIR)


if __name__ == "__main__":
    unittest.main(verbosity=2)
