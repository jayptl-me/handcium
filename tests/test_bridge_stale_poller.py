#!/usr/bin/env python3
"""Test: a poller that takes a command and dies must not eat every later command.

The failure this guards, seen live on 26 Nov 2026: the extension's long-poll
connection went half-open (browser end gone, no FIN). The bridge handed it a
command, `queue` emptied, and the command vanished — the caller waited out its
timeout, and every command after it went to the same dead socket. /health still
said `pollers: 1`, because that counter measured a handler sitting on a
connection, not a poller that was polling. The real tell was `polls` frozen.

The fix must be: on a request timeout, close the pollers, so the extension's next
fetch fails fast and re-polls. Nothing is replayed — a retried click is worse than
a reported failure.

    python3 -m unittest tests.test_bridge_stale_poller -v
"""
from __future__ import annotations

import importlib.util
import json
import os
import socket
import sys
import tempfile
import threading
import time
import unittest
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
BRIDGE = os.path.join(os.path.dirname(HERE), "tools", "bridge.py")


def load_bridge():
    # bridge.py refuses to import without a token file; make one in a temp dir, never in the
    # repo root, so a clean clone does not grow a guessable credential (3 Dec review).
    token_path = os.path.join(tempfile.mkdtemp(), ".bridge-token")
    with open(token_path, "w") as f:
        f.write("test-token\n")
    old = os.environ.get("DIA_BRIDGE_TOKEN_PATH")
    os.environ["DIA_BRIDGE_TOKEN_PATH"] = token_path
    try:
        spec = importlib.util.spec_from_file_location("bridge_under_test", BRIDGE)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
    finally:
        if old is None:
            os.environ.pop("DIA_BRIDGE_TOKEN_PATH", None)
        else:
            os.environ["DIA_BRIDGE_TOKEN_PATH"] = old
    return mod


def post(port, path, payload, token, timeout=10):
    req = urllib.request.Request(
        f"http://127.0.0.1:{port}{path}",
        data=json.dumps(payload).encode(),
        headers={"content-type": "application/json", "x-bridge-token": token},
    )
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read() or b"{}")


class TestStalePoller(unittest.TestCase):
    def setUp(self):
        self.bridge = load_bridge()
        b = self.bridge
        b.TOKEN = "test-token"
        b.queue.clear()
        b.results.clear()
        # A short queue wait keeps the test quick.
        b.QUEUE_WAIT_S = 0.3
        self.server = b.ThreadingHTTPServer(("127.0.0.1", 0), b.Handler)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        time.sleep(0.1)

    def tearDown(self):
        try:
            self.server.shutdown()
            self.server.server_close()
        except Exception:
            pass

    def _stale_poller(self):
        """Open a poll that will take one command and then never answer it."""
        s = socket.create_connection(("127.0.0.1", self.port), timeout=5)
        s.sendall(
            b"GET /cmd HTTP/1.1\r\nHost: 127.0.0.1\r\n"
            b"x-bridge-token: test-token\r\n\r\n"
        )
        return s

    def test_command_is_not_swallowed_without_a_trace(self):
        stale = self._stale_poller()
        try:
            # The stale poller takes this command and goes silent.
            out = post(self.port, "/request", {"cmd": {"type": "status"}, "timeout": 1.0},
                       "test-token", timeout=10)
            self.assertFalse(out["ok"])
            self.assertEqual(out["error"], "timeout waiting for extension")

            # The fix: the bridge must not keep believing that poller is alive.
            # Within the next command the stale socket has to be closed, so the
            # extension's fetch fails and it re-polls instead of the bridge
            # posting every future command into a void.
            post(self.port, "/request", {"cmd": {"type": "status"}, "timeout": 0.6},
                 "test-token", timeout=10)

            stale.settimeout(2.0)
            # The reply to the first command is already in this socket's buffer,
            # so a single recv proves nothing. Read until the socket ends: a
            # closed socket returns b'', a still-open one times out.
            closed = False
            deadline = time.time() + 3.0
            while time.time() < deadline:
                try:
                    chunk = stale.recv(4096)
                except socket.timeout:
                    break
                if chunk == b"":
                    closed = True
                    break
            self.assertTrue(closed, "the stale poller was never closed; the bridge will keep feeding it commands")
        finally:
            try:
                stale.close()
            except Exception:
                pass

    def test_a_fresh_poller_still_gets_work(self):
        # Negative control: whatever the fix does, a good poller must still be served.
        stale = self._stale_poller()
        try:
            post(self.port, "/request", {"cmd": {"type": "status"}, "timeout": 1.0},
                 "test-token", timeout=10)

            fresh = self._stale_poller()
            try:
                threading.Thread(
                    target=lambda: post(self.port, "/request", {"cmd": {"type": "ping"}},
                                        "test-token", timeout=10),
                    daemon=True,
                ).start()
                fresh.settimeout(5)
                head = fresh.recv(4096)
                self.assertIn(b"200", head, "a live poller was refused work")
            finally:
                fresh.close()
        finally:
            stale.close()


if __name__ == "__main__":
    unittest.main(verbosity=2)
