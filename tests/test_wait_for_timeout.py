#!/usr/bin/env python3
"""wait_for's timeout is its own page wait and must reach the extension; other tools drop it.

    python3 -m unittest tests.test_wait_for_timeout -v
"""
import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from bridge_command import build_command  # noqa: E402


class TestWaitForTimeout(unittest.TestCase):
    def test_wait_for_keeps_its_timeout(self):
        cmd, why = build_command("wait_for", {"text": "Saved", "timeout": 30}, {"wait_for"})
        self.assertIsNone(why)
        self.assertEqual(cmd["timeout"], 30)

    def test_other_tools_drop_the_callers_timeout(self):
        cmd, why = build_command("dom_read", {"tabId": 1, "timeout": 30}, {"dom_read"})
        self.assertIsNone(why)
        self.assertNotIn("timeout", cmd)


if __name__ == "__main__":
    unittest.main()
