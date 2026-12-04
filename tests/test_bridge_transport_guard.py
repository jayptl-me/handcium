#!/usr/bin/env python3
"""The bridge is this machine's, and a proxy env var never sees its token (4 Dec 2026).

Two ways the local bridge channel could leave the machine:

  * `DIA_BRIDGE_URL` accepted any URL, so pointing it at another host sent every page read,
    eval and the `x-bridge-token` header there (`mcp_server.py:39`);
  * every call used bare `urllib.request.urlopen`, which honours `http_proxy` / `https_proxy` /
    `all_proxy`, so a request to 127.0.0.1 was handed to whatever proxy was set.

What is measured here, against a real local HTTP server (not a mock of the socket):

  * a non-loopback bridge URL is refused with a sentence naming it, and nothing is sent;
  * loopback over plain http is accepted: 127.0.0.1, [::1], localhost;
  * a call still reaches a real server with a dead proxy set, which proves the proxy was
    bypassed rather than absent;
  * the same holds for the exit release, the call that runs at shutdown.

    python3 tests/test_bridge_transport_guard.py
"""
from __future__ import annotations

import json
import os
import sys
import tempfile
import threading
import unittest
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

import bridge_command  # noqa: E402
import exit_release  # noqa: E402
import mcp_server  # noqa: E402

# A port nothing listens on, so a request that goes via the proxy fails instead of hanging.
DEAD_PROXY = "http://127.0.0.1:1"
PROXY_VARS = ("http_proxy", "https_proxy", "all_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY")


class Recorder(BaseHTTPRequestHandler):
    """Answers /health and /request, and remembers the token each call carried."""

    seen: list[dict] = []

    def do_GET(self):  # noqa: N802 - http.server's own name
        Recorder.seen.append({"path": self.path, "token": self.headers.get("x-bridge-token")})
        self._answer({"ok": True, "last_poll_seconds_ago": 0})

    def do_POST(self):  # noqa: N802
        length = int(self.headers.get("content-length") or 0)
        body = self.rfile.read(length)
        Recorder.seen.append(
            {
                "path": self.path,
                "token": self.headers.get("x-bridge-token"),
                "cmd": (json.loads(body or b"{}") or {}).get("cmd"),
            }
        )
        self._answer({"ok": True, "result": {"text": "fine"}})

    def _answer(self, obj: dict) -> None:
        raw = json.dumps(obj).encode()
        self.send_response(200)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, *a):
        pass


class Guard(unittest.TestCase):
    def test_a_remote_bridge_is_refused_and_names_itself(self):
        for url in (
            "http://10.0.0.5:9777",
            "https://127.0.0.1:9777",
            "http://bridge.example.com:9777",
            "http://127.0.0.1.evil.example:9777",
        ):
            said = bridge_command.bridge_url_refusal(url)
            self.assertTrue(said, f"{url} must be refused")
            self.assertIn(url, said, "the sentence must name the value it refused")
            self.assertIn("nothing was sent", said.lower(), "and say that nothing went out")

    def test_loopback_over_plain_http_is_accepted(self):
        for url in (
            "http://127.0.0.1:9777",
            "http://[::1]:9777",
            "http://::1",
            "http://localhost:9777",
        ):
            self.assertIsNone(bridge_command.bridge_url_refusal(url), f"{url} is this machine")

    def test_a_server_command_makes_no_request(self):
        """The guard runs before any socket is opened, not after a failure."""
        boom = lambda: self.fail("a request was attempted with a remote bridge URL")  # noqa: E731
        real_url, real_opener = mcp_server.BRIDGE, mcp_server.bridge_opener
        before = len(Recorder.seen)
        mcp_server.BRIDGE, mcp_server.bridge_opener = "http://10.0.0.5:9777", boom
        try:
            with self.assertRaises(mcp_server.ToolError) as raised:
                mcp_server._bridge({"type": "status"}, timeout=1)
            self.assertIn("10.0.0.5", str(raised.exception))
            self.assertEqual(mcp_server._health(), {}, "health says nothing rather than asking")
            self.assertFalse(mcp_server._bridge_alive())
        finally:
            mcp_server.BRIDGE, mcp_server.bridge_opener = real_url, real_opener
        self.assertEqual(len(Recorder.seen), before, "nothing reached any server")

    def test_the_exit_release_refuses_a_remote_bridge(self):
        before = len(Recorder.seen)
        sent, why = exit_release.send("http://10.0.0.5:9777", "test-token", "abc123")
        self.assertFalse(sent)
        self.assertIn("10.0.0.5", why)
        self.assertEqual(len(Recorder.seen), before, "nothing reached any server")


class Transport(unittest.TestCase):
    """With a dead proxy set, the call must still reach the server on loopback."""

    @classmethod
    def setUpClass(cls):
        cls.server = ThreadingHTTPServer(("127.0.0.1", 0), Recorder)
        cls.url = f"http://127.0.0.1:{cls.server.server_address[1]}"
        threading.Thread(target=cls.server.serve_forever, daemon=True).start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()

    def setUp(self):
        Recorder.seen.clear()
        self._env = {name: os.environ.get(name) for name in PROXY_VARS}
        for name in PROXY_VARS:
            os.environ[name] = DEAD_PROXY
        os.environ.pop("no_proxy", None)
        os.environ.pop("NO_PROXY", None)
        # urllib builds one global opener the first time urlopen is called and keeps whatever
        # proxies existed then. Resetting it measures the case that matters: a process that
        # started with this environment. Without the reset, an earlier test's call decides.
        self._opener = urllib.request._opener
        urllib.request._opener = None
        # Do not let a red run start a real bridge: the transport is what this test measures.
        self._tried = mcp_server._bridge_spawn["tried"]
        mcp_server._bridge_spawn["tried"] = True

    def tearDown(self):
        urllib.request._opener = self._opener
        mcp_server._bridge_spawn["tried"] = self._tried
        for name, value in self._env.items():
            if value is None:
                os.environ.pop(name, None)
            else:
                os.environ[name] = value

    def test_a_command_reaches_the_bridge_through_a_dead_proxy(self):
        real_url, real_token = mcp_server.BRIDGE, mcp_server._bridge_token
        mcp_server.BRIDGE, mcp_server._bridge_token = self.url, lambda: "test-token"
        try:
            answer = mcp_server._bridge({"type": "status"}, timeout=2)
        finally:
            mcp_server.BRIDGE, mcp_server._bridge_token = real_url, real_token
        self.assertEqual(answer, {"ok": True, "result": {"text": "fine"}})
        self.assertIn("/request", [hit["path"] for hit in Recorder.seen])
        self.assertEqual(Recorder.seen[-1]["token"], "test-token", "the call was the real one")

    def test_the_exit_release_reaches_the_bridge_through_a_dead_proxy(self):
        sent, why = exit_release.send(self.url, "test-token", "abc123", timeout=1.5)
        self.assertEqual((sent, why), (True, "released"))
        self.assertEqual(Recorder.seen[-1]["cmd"], {"type": "release", "agent": "abc123"})

    def test_plainenglish_reaches_the_bridge_through_a_dead_proxy(self):
        """The answerer module carries the same token, so it gets the same transport."""
        import plainenglish

        token_file = tempfile.NamedTemporaryFile("w", prefix="dia-guard-token-", delete=False)
        token_file.write("test-token\n")
        token_file.close()
        real_bridge, real_token = plainenglish.BRIDGE, plainenglish.TOKEN_PATH
        plainenglish.BRIDGE, plainenglish.TOKEN_PATH = self.url, token_file.name
        try:
            answer = plainenglish.bridge_call({"type": "status"}, timeout=2)
        finally:
            plainenglish.BRIDGE, plainenglish.TOKEN_PATH = real_bridge, real_token
            os.unlink(token_file.name)
        self.assertTrue(answer.get("ok"), answer)
        self.assertEqual(Recorder.seen[-1]["token"], "test-token",
                         "the call reached the bridge itself, token and all")


class NoBareUrlopen(unittest.TestCase):
    """The shipped modules may not call `urlopen` directly - the opener is the seam.

    A static read, and deliberately so: this defect is a *call site*, it was fixed in six
    places on 4 Dec while four more went unnoticed in the same tree, and the cheapest way to
    keep the next one out is to fail on the text. The two allowed files ask `/health`, which
    carries no token, so a proxy there is a privacy nit rather than a leaked credential.
    """

    ALLOWED = {"tools/register.py", "tools/setup.py"}

    def test_no_shipped_module_calls_urlopen_directly(self):
        offenders = []
        for name in sorted(os.listdir(ROOT)):
            if name.endswith(".py"):
                path = os.path.join(ROOT, name)
                rel = name
                offenders.extend(self._scan(path, rel))
        tools = os.path.join(ROOT, "tools")
        if os.path.isdir(tools):
            for name in sorted(os.listdir(tools)):
                if name.endswith(".py"):
                    offenders.extend(self._scan(os.path.join(tools, name),
                                                os.path.join("tools", name)))
        self.assertEqual(offenders, [], "these call urlopen directly and may carry a token: "
                         + "; ".join(offenders))

    def _scan(self, path: str, rel: str) -> list[str]:
        if rel in self.ALLOWED:
            return []
        found = []
        with open(path, encoding="utf-8") as fh:
            for number, line in enumerate(fh, 1):
                if "urlopen(" in line and not line.lstrip().startswith("#"):
                    found.append(f"{rel}:{number}")
        return found


if __name__ == "__main__":
    unittest.main(verbosity=2)
