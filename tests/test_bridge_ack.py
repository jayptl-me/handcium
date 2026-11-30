#!/usr/bin/env python3
"""Test: a command is never handed to a dead poller, and an unconfirmed one is re-queued.

The failure this guards, seen all night on 30 Nov to 1 Dec 2026: after the extension's
worker slept or reloaded, the FIRST command always came back "timeout waiting for
extension" (dropped_pollers 2), and the second worked. Cause: the old worker's /cmd
handler was still parked in cond.wait for up to QUEUE_WAIT_S. On enqueue it woke first,
popped the command, and wrote it into a socket nobody read (`_json` swallows the
broken pipe). The command vanished.

Two fixes, both pinned here:
  1. A handler whose client has closed its end never takes a command.
  2. A poller that says it confirms (`/cmd?ack=1`) must POST /ack before it runs the
     command. If no ack arrives within ACK_WAIT_S, the command never started, so it goes
     back on the queue for the next live poller. A poller that does not confirm (an older
     extension) is never replayed: a retried click is worse than a reported failure.

    python3 -m unittest tests.test_bridge_ack -v
"""
from __future__ import annotations

import json
import os
import socket
import sys
import threading
import time
import unittest
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from test_bridge_stale_poller import load_bridge, post  # noqa: E402

TOKEN = "test-token"


def raw_poll(port, path):
    s = socket.create_connection(("127.0.0.1", port), timeout=5)
    s.sendall(
        (f"GET {path} HTTP/1.1\r\nHost: 127.0.0.1\r\nx-bridge-token: {TOKEN}\r\n\r\n").encode()
    )
    return s


def get(port, path, timeout=10):
    req = urllib.request.Request(f"http://127.0.0.1:{port}{path}", headers={"x-bridge-token": TOKEN})
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return r.status, (json.loads(r.read()) if r.status == 200 else None)


class TestBridgeAck(unittest.TestCase):
    def setUp(self):
        b = self.bridge = load_bridge()
        b.TOKEN = TOKEN
        b.queue.clear()
        b.results.clear()
        b.QUEUE_WAIT_S = 3.0
        b.ACK_WAIT_S = 0.5
        self.server = b.ThreadingHTTPServer(("127.0.0.1", 0), b.Handler)
        self.port = self.server.server_address[1]
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        time.sleep(0.1)
        self.seen = []

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()

    def _live_poller(self, ack=True, delay=0.0):
        """Poll once, confirm, answer with the command's own type."""
        def go():
            time.sleep(delay)
            code, cmd = get(self.port, "/cmd?ack=1" if ack else "/cmd")
            if code != 200:
                return
            self.seen.append(cmd["id"])
            if ack:
                r = self._ack(cmd["id"], cmd.get("lease"))
                if not r.get("ok"):
                    return  # the bridge took it back: never run it
            post(self.port, "/result", {"id": cmd["id"], "ok": True, "result": cmd["type"]}, TOKEN)
        t = threading.Thread(target=go, daemon=True)
        t.start()
        return t

    def test_closed_poller_never_takes_the_command(self):
        # Neither poller confirms, so only the liveness check can save this command.
        dead = raw_poll(self.port, "/cmd")
        time.sleep(0.2)
        dead.close()  # the old worker is gone: FIN sent, handler still parked
        time.sleep(0.1)
        self._live_poller(ack=False, delay=0.3)
        res = post(self.port, "/request", {"cmd": {"type": "status"}, "timeout": 4}, TOKEN)
        self.assertTrue(res.get("ok"), res)
        self.assertEqual(res.get("result"), "status")

    def test_unconfirmed_command_is_requeued_to_a_live_poller(self):
        # A half-open confirming poller: takes the command, never acks, never answers.
        silent = raw_poll(self.port, "/cmd?ack=1")
        time.sleep(0.2)
        self._live_poller(delay=0.3)
        res = post(self.port, "/request", {"cmd": {"type": "list_tabs"}, "timeout": 5}, TOKEN)
        silent.close()
        self.assertTrue(res.get("ok"), res)
        self.assertEqual(res.get("result"), "list_tabs")

    def test_a_poller_that_does_not_confirm_is_never_replayed(self):
        silent = raw_poll(self.port, "/cmd")  # old extension: no ack=1
        time.sleep(0.2)
        self._live_poller(ack=False, delay=0.3)
        res = post(self.port, "/request", {"cmd": {"type": "click"}, "timeout": 2}, TOKEN)
        silent.close()
        self.assertFalse(res.get("ok"), res)
        self.assertEqual(self.seen, [], "the command must not reach a second poller")


    def test_a_timed_out_command_that_never_started_is_withdrawn(self):
        # No poller at all: the command must not sit in the queue and run later.
        res = post(self.port, "/request", {"cmd": {"type": "click"}, "timeout": 0.6}, TOKEN)
        self.assertFalse(res.get("ok"))
        self.assertIs(res.get("started"), False)
        self.assertTrue(res.get("withdrawn"), res)
        self.assertEqual(self.bridge.queue, [])

    def _ack(self, cid, lease):
        try:
            return post(self.port, "/ack", {"id": cid, "lease": lease}, TOKEN)
        except Exception as e:  # urllib raises on 409
            return {"ok": False, "code": getattr(e, "code", None)}

    def _take(self):
        s = raw_poll(self.port, "/cmd?ack=1")
        s.settimeout(5)
        data = b""
        while b"\r\n\r\n" not in data or not data.rstrip().endswith(b"}"):
            data += s.recv(65536)
        return s, json.loads(data.split(b"\r\n\r\n", 1)[1])

    def test_a_late_ack_after_requeue_is_rejected(self):
        # Poller A takes the command and stalls past ACK_WAIT_S; it is re-queued to B.
        # A's late ack must be refused, or the command runs twice.
        out = {}
        threading.Thread(
            target=lambda: out.update(post(self.port, "/request", {"cmd": {"type": "click"}, "timeout": 4}, TOKEN)),
            daemon=True,
        ).start()
        a, cmd_a = self._take()
        time.sleep(1.2)  # past ACK_WAIT_S and one requeue sweep
        b, cmd_b = self._take()
        self.assertEqual(cmd_a["id"], cmd_b["id"])
        self.assertNotEqual(cmd_a.get("lease"), cmd_b.get("lease"))
        late = self._ack(cmd_a["id"], cmd_a.get("lease"))
        self.assertFalse(late.get("ok"), "a late ack for an old lease must be refused")
        self.assertTrue(self._ack(cmd_b["id"], cmd_b.get("lease")).get("ok"))
        a.close(); b.close()

    def test_a_timeout_while_unacked_rejects_the_late_ack(self):
        out = {}
        t = threading.Thread(
            target=lambda: out.update(post(self.port, "/request", {"cmd": {"type": "click"}, "timeout": 0.3}, TOKEN)),
            daemon=True,
        )
        self.bridge.ACK_WAIT_S = 5.0  # no requeue: the caller's deadline comes first
        t.start()
        s, cmd = self._take()
        t.join(3)
        self.assertIs(out.get("started"), False, out)
        self.assertTrue(out.get("withdrawn"), out)
        self.assertFalse(self._ack(cmd["id"], cmd.get("lease")).get("ok"), "withdrawn means it must never run")
        s.close()

    def test_a_caller_chosen_id_is_ignored(self):
        # A reused id would hand call 2 the stale result of call 1 while call 2 runs unseen.
        self.bridge.results["x"] = {"id": "x", "ok": True, "result": "stale"}
        self._live_poller(delay=0.2)
        res = post(self.port, "/request", {"cmd": {"type": "status", "id": "x"}, "timeout": 4}, TOKEN)
        self.assertEqual(res.get("result"), "status", res)
        self.assertNotEqual(res.get("id"), "x")

    def test_ack_without_id_is_refused(self):
        self.assertFalse(self._ack(None, None).get("ok"))


if __name__ == "__main__":
    unittest.main()
