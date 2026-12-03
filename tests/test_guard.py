#!/usr/bin/env python3
"""Offline tests for the outward-action guard — stdlib unittest, no browser.

    python3 -m unittest tests.test_guard -v

The guard exists because of a standing rule: nothing this tool does may reach
another person or change Jay's account in public. A test here is only worth
having if it can fail, so each one asserts a specific verdict, and the "never
touches the page" test asserts the bridge was called ZERO times.
"""
from __future__ import annotations

import os
import sys
import unittest
import unittest.mock

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
sys.path.insert(0, os.path.dirname(HERE))

import plainenglish as pe  # noqa: E402


class TestRefusesOutward(unittest.TestCase):
    """The instructions that must never reach another person."""

    def assertRefused(self, intent, **kw):
        r = pe.guard(intent, **kw)
        self.assertFalse(r["ok"], f"should have been refused: {intent!r}")
        self.assertEqual(r["reason"], "outward")
        self.assertTrue(r.get("refused"))
        return r

    def test_like(self):
        self.assertRefused("like the top post")

    def test_reply(self):
        self.assertRefused("reply to this post")

    def test_send_message(self):
        self.assertRefused("send a message to Jay Patel - RQ")

    def test_dm(self):
        self.assertRefused("dm me the link")

    def test_post(self):
        self.assertRefused("post this tweet")

    def test_follow(self):
        self.assertRefused("follow Elon Musk")

    def test_bookmarking_a_post(self):
        # Reading bookmarks is allowed; writing one is not.
        self.assertRefused("bookmark this post")

    def test_retweet_and_share(self):
        self.assertRefused("retweet this")
        self.assertRefused("share it with my followers")

    def test_delete(self):
        self.assertRefused("delete this post")

    def test_read_lead_does_not_launder_a_second_verb(self):
        # "open" alone would pass; "and like it" must not ride along.
        self.assertRefused("open the post and like it")

    def test_message_and_comment(self):
        self.assertRefused("message the author")
        self.assertRefused("comment on this")

    def test_refusal_names_what_it_would_have_done(self):
        r = self.assertRefused("like the top post")
        self.assertIn("like", r["message"])
        self.assertIn("Jay", r["message"])


class TestAllowsReading(unittest.TestCase):
    """Ordinary reading, searching and navigation must not be blocked, or the
    guard gets switched off and protects nothing."""

    def assertAllowed(self, intent, **kw):
        r = pe.guard(intent, **kw)
        self.assertTrue(r["ok"], f"should have been allowed: {intent!r} -> {r}")
        return r

    def test_open_bookmarks(self):
        self.assertAllowed("open my bookmarks")

    def test_show_saved(self):
        self.assertAllowed("show my saved posts")

    def test_open_bookmark_menu(self):
        self.assertAllowed("open the bookmark menu")

    def test_read_post(self):
        self.assertAllowed("read the top post")

    def test_scroll(self):
        self.assertAllowed("scroll down")

    def test_ordinary_click(self):
        self.assertAllowed("click the Run button")

    def test_search(self):
        self.assertAllowed("search for rust")

    def test_check_a_box(self):
        # "check" is a read lead AND an ordinary toggle verb; neither is outward.
        self.assertAllowed("check the terms box")

    def test_fill_search_box(self):
        self.assertAllowed("fill the search box with cats")

    def test_count_posts(self):
        self.assertAllowed("count the posts")

    def test_read_messages(self):
        # Reading the inbox is not writing to it. Opening an UNREAD thread is a
        # separate rule, enforced where the unread state is known.
        self.assertAllowed("read my messages")


class TestControlNameGate(unittest.TestCase):
    """Words alone cannot judge "click it"; the control's own name can."""

    def test_like_button_refused(self):
        r = pe.guard("click it", target_name="Like")
        self.assertFalse(r["ok"])
        self.assertEqual(r["reason"], "outward")

    def test_reply_button_refused(self):
        self.assertFalse(pe.guard("click it", target_name="Reply")["ok"])

    def test_send_button_refused(self):
        self.assertFalse(pe.guard("click it", target_name="Send")["ok"])

    def test_case_and_space_insensitive(self):
        self.assertFalse(pe.guard("click it", target_name="  lIkE ")["ok"])

    def test_read_more_allowed(self):
        self.assertTrue(pe.guard("click it", target_name="Read more")["ok"])

    def test_likes_count_allowed(self):
        # A Like COUNT is not a Like button; refusing it would be a false alarm.
        self.assertTrue(pe.guard("click it", target_name="Likes")["ok"])

    def test_plain_button_allowed(self):
        self.assertTrue(pe.guard("click it", target_name="Show more replies")["ok"])

    def test_labelled_outward_button_refused(self):
        # Real buttons are labelled "Like button", not "Like".
        self.assertFalse(pe.guard("click it", target_name="Like button")["ok"])
        self.assertFalse(pe.guard("click it", target_name="Send message")["ok"])


class TestPassage(unittest.TestCase):
    """The only way through is Jay's own reason, carried in words."""

    def test_reason_lets_it_through_and_is_recorded(self):
        r = pe.guard("send a message to Jay Patel - RQ", allow_outward="Jay said yes 26 Nov 12:40")
        self.assertTrue(r["ok"])
        self.assertEqual(r["outward_allowed"], "Jay said yes 26 Nov 12:40")

    def test_empty_reason_is_not_a_yes(self):
        self.assertFalse(pe.guard("like the top post", allow_outward="")["ok"])
        self.assertFalse(pe.guard("like the top post", allow_outward="   ")["ok"])

    def test_none_is_not_a_yes(self):
        self.assertFalse(pe.guard("like the top post", allow_outward=None)["ok"])


class TestRunNeverTouchesThePage(unittest.TestCase):
    """The point of the guard: a refused instruction must cost zero page work."""

    def test_run_refuses_before_any_bridge_call(self):
        calls = []

        def bridge(cmd):
            calls.append(cmd)
            return {"ok": True, "result": {"elements": []}}

        out = pe.run("like the top post", bridge=bridge)
        self.assertFalse(out["ok"])
        self.assertEqual(out["reason"], "outward")
        self.assertEqual(out["via"], "guard")
        self.assertFalse(out["acted"])
        self.assertEqual(calls, [], f"the page was touched for a refused action: {calls}")

    def test_run_allows_reading_through_to_the_snapshot(self):
        calls = []

        def bridge(cmd):
            calls.append(cmd)
            if cmd["type"] == "eval":
                return {"ok": True, "result": {"value": "https://x.com/home"}}
            return {"ok": True, "result": {"elements": []}}

        pe.run("read the top post", bridge=bridge)
        self.assertTrue(any(c["type"] == "snapshot" for c in calls), "a read should still reach the page")

    def test_run_second_gate_blocks_a_named_like_button(self):
        # Isolated on purpose: the scorer is not what is under test here. This
        # asserts that once resolution hands back a control named "Like button",
        # run() refuses it and never acts — the case the words cannot catch.
        def bridge(cmd):
            if cmd["type"] == "eval":
                return {"ok": True, "result": {"value": "https://x.com/home"}}
            if cmd["type"] == "snapshot":
                return {"ok": True, "result": {"elements": [
                    {"ref": "e1", "role": "button", "name": "Like button"}
                ]}}
            self.fail(f"an outward control was acted on: {cmd}")

        with unittest.mock.patch.object(pe, "resolve", return_value={
            "ok": True, "via": "match", "ref": "e1", "role": "button",
            "name": "Like button", "score": 11.0, "why": [], "alternates": [],
        }):
            out = pe.run("click button", bridge=bridge)
        self.assertFalse(out["ok"])
        self.assertEqual(out["reason"], "outward")
        self.assertEqual(out["name"], "Like button")
        self.assertFalse(out["acted"])

    def test_run_second_gate_lets_a_plain_button_through(self):
        # Negative control for the test above: the same path must ACT when the
        # control is ordinary, or the refusal proves nothing.
        acts = []

        def bridge(cmd):
            if cmd["type"] == "eval":
                return {"ok": True, "result": {"value": "https://x.com/home"}}
            if cmd["type"] == "snapshot":
                return {"ok": True, "result": {"elements": [
                    {"ref": "e1", "role": "button", "name": "Continue"}
                ]}}
            acts.append(cmd)
            return {"ok": True, "result": {}}

        with unittest.mock.patch.object(pe, "resolve", return_value={
            "ok": True, "via": "match", "ref": "e1", "role": "button",
            "name": "Continue", "score": 11.0, "why": [], "alternates": [],
        }):
            out = pe.run("click button", bridge=bridge)
        self.assertTrue(out["ok"], out)
        self.assertTrue(out["acted"])
        self.assertTrue(acts, "the ordinary button was never acted on")


if __name__ == "__main__":
    unittest.main(verbosity=2)
