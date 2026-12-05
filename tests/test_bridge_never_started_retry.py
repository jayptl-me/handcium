#!/usr/bin/env python3
"""Test: the CLI re-sends exactly the commands the bridge proves nobody started.

Dia suspends the extension's background worker when the app is not in front; the one-minute
`keepalive` alarm brings it back. Measured 5 Dec 2026, `/health` read `pollers: 0` with
`last_poll_seconds_ago: 265.9`, and a command sent in that window was refused with nothing but

    timeout waiting for extension

A short recycle is normal (72 samples over six minutes: two single 5s samples with `pollers: 0`)
and is worth waiting out. The bridge publishes `started` and `withdrawn` with that timeout, and
`started: False` + `withdrawn: True` is its proof that no poller took the command — so sending it
again is a new command, not a replay. A command that MAY have run (`started: True`) is never
re-sent: a second click is a second click.

The three controls are the point. Without them a `_call` that always retried would pass the first
row and double every click the day Dia got slow.

    python3 -m unittest tests.test_bridge_never_started_retry -v
"""
from __future__ import annotations

import importlib.util
import json
import os
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
BRIDGE = os.path.join(os.path.dirname(HERE), "tools", "bridge.py")

TIMEOUT = "timeout waiting for extension"
NEVER_STARTED = {"ok": False, "error": TIMEOUT, "started": False, "withdrawn": True}
MAY_HAVE_RUN = {"ok": False, "error": TIMEOUT, "started": True, "withdrawn": False}
OK = {"ok": True, "result": {"value": 1}}


def load_bridge():
    token_path = os.path.join(tempfile.mkdtemp(), ".bridge-token")
    with open(token_path, "w") as fh:
        fh.write("test-token\n")
    old = os.environ.get("DIA_BRIDGE_TOKEN_PATH")
    os.environ["DIA_BRIDGE_TOKEN_PATH"] = token_path
    try:
        spec = importlib.util.spec_from_file_location("bridge_under_test", BRIDGE)
        mod = importlib.util.module_from_spec(spec)
        sys.modules["bridge_under_test"] = mod
        spec.loader.exec_module(mod)
        return mod
    finally:
        if old is None:
            os.environ.pop("DIA_BRIDGE_TOKEN_PATH", None)
        else:
            os.environ["DIA_BRIDGE_TOKEN_PATH"] = old


class NeverStartedRetry(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.mod = load_bridge()

    def run_call(self, answers):
        """Patch `_post` to answer from `answers` in order; return (result, call count)."""
        calls = []

        def fake_post(path, payload, timeout):
            calls.append(json.loads(json.dumps(payload)))
            return answers[min(len(calls) - 1, len(answers) - 1)]

        real = self.mod._post
        self.mod._post = fake_post
        try:
            res = self.mod._call({"type": "status"}, timeout=1)
        finally:
            self.mod._post = real
        return res, calls

    def test_never_started_is_sent_again(self):
        res, calls = self.run_call([NEVER_STARTED, OK])
        self.assertTrue(res.get("ok"))
        self.assertEqual(len(calls), 2)
        # The same command, so the second send is the same work, not a different one.
        self.assertEqual(calls[0]["cmd"], calls[1]["cmd"])

    def test_control_maybe_ran_is_never_sent_again(self):
        res, calls = self.run_call([MAY_HAVE_RUN, OK])
        self.assertFalse(res.get("ok"))
        self.assertEqual(len(calls), 1, "a command that may have run must not be re-sent")

    def test_control_success_is_sent_once(self):
        res, calls = self.run_call([OK])
        self.assertTrue(res.get("ok"))
        self.assertEqual(len(calls), 1)

    def test_control_two_timeouts_is_two_sends_not_a_loop(self):
        res, calls = self.run_call([NEVER_STARTED, NEVER_STARTED])
        self.assertFalse(res.get("ok"))
        self.assertEqual(len(calls), 2, "the retry is one, never a loop")


if __name__ == "__main__":
    unittest.main(verbosity=2)
