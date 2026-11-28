#!/usr/bin/env python3
"""Offline tests for plainenglish.py — stdlib unittest, no browser, no network.

Run from the folder holding plainenglish.py:

    python3 -m unittest -v

Every test is able to fail: each asserts a specific ref, score order, flag or
message, not "something returned".
"""
from __future__ import annotations

import json
import os
import sys
import tempfile
import unittest
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
sys.path.insert(0, os.path.dirname(HERE))

import plainenglish as pe  # noqa: E402

BUTTONS = [
    {"ref": "e1", "role": "button", "name": "Continue"},
    {"ref": "e2", "role": "button", "name": "Cancel"},
    {"ref": "e3", "role": "link", "name": "Privacy policy"},
]


class TempCacheMixin:
    """Every test that touches the cache gets its own file."""

    def setUp(self):  # noqa: N802 - unittest name
        self._tmp = tempfile.TemporaryDirectory()
        self.cache_path = os.path.join(self._tmp.name, "cache.json")

    def tearDown(self):  # noqa: N802
        self._tmp.cleanup()


class TestParsing(unittest.TestCase):
    def test_value_parsed_out_of_fill_with(self):
        parsed = pe.parse("fill the email box with jay@x.com")
        self.assertEqual(parsed["verb"], "fill")
        self.assertEqual(parsed["value"], "jay@x.com")
        self.assertEqual(parsed["target"], "email")

    def test_value_parsed_out_of_type_into(self):
        parsed = pe.parse("type hello there into the search box")
        self.assertEqual(parsed["verb"], "fill")
        self.assertEqual(parsed["value"], "hello there")
        self.assertEqual(parsed["target"], "search")

    def test_no_value_when_the_instruction_has_none(self):
        parsed = pe.parse("click the Continue button")
        self.assertIsNone(parsed["value"])

    def test_position_hint_parsed(self):
        parsed = pe.parse("click the second Continue")
        self.assertEqual(parsed["hint"], ("second", 1))
        self.assertEqual(parsed["target"], "continue")

    def test_negative_hint_parsed(self):
        parsed = pe.parse("click Continue but not Cancel")
        self.assertEqual(parsed["negatives"], ["cancel"])
        self.assertEqual(parsed["target"], "continue")

    def test_verb_found_after_politeness_words(self):
        self.assertEqual(pe.parse("please can you now click Continue")["verb"], "click")
        self.assertEqual(pe.parse("go to Settings")["verb"], "click")

    def test_empty_intent_raises(self):
        with self.assertRaises(pe.PlainEnglishError):
            pe.parse("   ")


class TestScoring(unittest.TestCase):
    def test_role_for_click_prefers_button_over_textbox(self):
        elements = [
            {"ref": "e1", "role": "textbox", "name": "Continue"},
            {"ref": "e2", "role": "button", "name": "Continue"},
        ]
        top = pe.explain("click Continue", elements)["top"]
        self.assertEqual(top["ref"], "e2")

    def test_role_for_fill_prefers_textbox(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "Email"},
            {"ref": "e2", "role": "textbox", "name": "Email"},
        ]
        top = pe.explain("fill the Email box with x", elements)["top"]
        self.assertEqual(top["ref"], "e2")
        self.assertEqual(top["role"], "textbox")

    def test_role_for_check_prefers_checkbox(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "terms"},
            {"ref": "e2", "role": "checkbox", "name": "terms"},
        ]
        top = pe.explain("check the terms box", elements)["top"]
        self.assertEqual(top["ref"], "e2")

    def test_typo_still_finds_the_element(self):
        result = pe.explain("click Contineu", BUTTONS)
        self.assertTrue(result["ok"], result)
        self.assertEqual(result["top"]["ref"], "e1")

    def test_exact_name_beats_merely_containing_name(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "Save all changes"},
            {"ref": "e2", "role": "button", "name": "Save"},
        ]
        result = pe.explain("click Save", elements)
        self.assertEqual(result["top"]["ref"], "e2")
        self.assertGreater(result["candidates"][0]["score"], result["candidates"][1]["score"])

    def test_second_picks_by_list_order(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "Continue"},
            {"ref": "e2", "role": "button", "name": "Continue"},
            {"ref": "e3", "role": "button", "name": "Cancel"},
        ]
        result = pe.explain("click the second Continue", elements)
        self.assertTrue(result["ok"], result)
        self.assertEqual(result["top"]["ref"], "e2")

    def test_last_picks_the_final_candidate(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "Continue"},
            {"ref": "e2", "role": "button", "name": "Continue"},
            {"ref": "e3", "role": "button", "name": "Continue"},
        ]
        result = pe.explain("click the last Continue", elements)
        self.assertTrue(result["ok"], result)
        self.assertEqual(result["top"]["ref"], "e3")

    def test_ambiguity_is_refused_not_guessed(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "Continue"},
            {"ref": "e2", "role": "button", "name": "Continue"},
        ]
        result = pe.explain("click the Continue button", elements)
        self.assertFalse(result["ok"])
        self.assertEqual(result["reason"], "ambiguous")
        self.assertEqual(len(result["candidates"]), 2)

    def test_negative_hint_pushes_a_name_down(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "Cancel order"},
            {"ref": "e2", "role": "button", "name": "Cancel"},
        ]
        result = pe.explain("click cancel but not the order", elements)
        self.assertEqual(result["top"]["ref"], "e2")
        ruled_out = [c for c in result["candidates"] if c["ref"] == "e1"][0]
        self.assertTrue(any("ruled out" in w for w in ruled_out["why"]), ruled_out["why"])

    def test_candidates_are_sorted_descending(self):
        scores = [c["score"] for c in pe.explain("click Continue", BUTTONS)["candidates"]]
        self.assertEqual(scores, sorted(scores, reverse=True))

    def test_no_elements_says_so(self):
        result = pe.explain("click Continue", [])
        self.assertFalse(result["ok"])
        self.assertEqual(result["reason"], "no elements")

    def test_levenshtein_is_real(self):
        self.assertEqual(pe.levenshtein("contimue", "continue"), 1)  # one substitution
        self.assertEqual(pe.levenshtein("contineu", "continue"), 2)  # a transposition is two edits
        self.assertEqual(pe.levenshtein("continue", "continue"), 0)
        self.assertGreater(pe.levenshtein("continue", "cancel"), 3)


class TestSelectTargets(unittest.TestCase):
    """A dropdown's choice must resolve to the control, not to the option.

    Proved live 2026-11-26: "choose Gamma in the dropdown" resolved to the
    <option> and the action failed with "not a <select>: OPTION".
    """

    def test_role_table_prefers_the_control_over_its_option(self):
        scores = pe.VERB_ROLE_SCORES["select"]
        self.assertGreater(scores["combobox"], scores["option"])
        self.assertLess(scores["option"], 0)

    def test_identical_names_resolve_to_the_combobox(self):
        elements = [
            {"ref": "e1", "role": "combobox", "name": "Gamma"},
            {"ref": "e2", "role": "option", "name": "Gamma"},
        ]
        out = pe.explain("choose Gamma from the dropdown", elements)
        self.assertTrue(out["ok"], out)
        self.assertEqual(out["top"]["ref"], "e1")
        self.assertEqual(out["top"]["role"], "combobox")


class TestDuplicates(unittest.TestCase):
    """One label listed twice is one label; two buttons are still a fork.

    Proved live 2026-11-26: LeetCode's Editorial tab appears twice in the
    accessibility tree as StaticText "Editorial", so the matcher refused it as
    "ambiguous" and a real tab click never happened. Two identical buttons must
    keep refusing — clicking either can do something different.
    """

    def test_the_same_label_twice_collapses_to_one_answer(self):
        elements = [
            {"ref": "e1", "role": "StaticText", "name": "Editorial"},
            {"ref": "e2", "role": "StaticText", "name": "Editorial"},
        ]
        out = pe.explain("click the Editorial tab", elements)
        self.assertTrue(out["ok"], out)
        self.assertEqual(out["top"]["ref"], "e1")
        self.assertEqual(out["top"]["alternates"], ["e2"])

    def test_the_same_button_twice_still_refuses(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "Continue"},
            {"ref": "e2", "role": "button", "name": "Continue"},
        ]
        out = pe.explain("click the Continue button", elements)
        self.assertFalse(out["ok"])
        self.assertEqual(out["reason"], "ambiguous")

    def test_a_button_beside_its_label_does_not_collapse(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "Save"},
            {"ref": "e2", "role": "StaticText", "name": "Save"},
        ]
        out = pe.explain("click Save", elements)
        self.assertTrue(out["ok"], out)
        self.assertEqual(out["top"]["role"], "button")
        self.assertNotIn("e2", out["top"].get("alternates") or [])


class TestCache(TempCacheMixin, unittest.TestCase):
    def test_round_trip(self):
        pe.remember("https://example.com/a", "click Continue", "e12", "button", "Continue", path=self.cache_path)
        hit = pe.recall("https://example.com/a", "click Continue", path=self.cache_path)
        self.assertEqual(hit, {"ref": "e12", "role": "button", "name": "Continue"})

    def test_site_key_normalises(self):
        self.assertEqual(pe.site_key("https://Example.com/path/?q=1#frag"), "https://example.com/path")
        self.assertEqual(pe.site_key("https://example.com/path/"), "https://example.com/path")
        pe.remember("https://Example.com/path/?q=1#frag", "click  Continue ", "e12", "button", "Continue", path=self.cache_path)
        self.assertIsNotNone(pe.recall("https://example.com/path", "click continue", path=self.cache_path))

    def test_different_site_misses(self):
        pe.remember("https://example.com/a", "click Continue", "e12", "button", "Continue", path=self.cache_path)
        self.assertIsNone(pe.recall("https://other.test/a", "click Continue", path=self.cache_path))

    def test_newest_entry_wins_for_the_same_key(self):
        pe.remember("https://example.com/a", "click Continue", "e12", "button", "Continue", path=self.cache_path)
        pe.remember("https://example.com/a", "click Continue", "e99", "button", "Continue", path=self.cache_path)
        hit = pe.recall("https://example.com/a", "click Continue", path=self.cache_path)
        self.assertEqual(hit["ref"], "e99")
        with open(self.cache_path, encoding="utf-8") as fh:
            self.assertEqual(len(json.load(fh)["entries"]), 1)

    def test_capped_at_500_newest_kept(self):
        for i in range(520):
            pe.remember("https://example.com/a", f"click thing {i}", f"e{i}", "button", "thing", path=self.cache_path)
        with open(self.cache_path, encoding="utf-8") as fh:
            entries = json.load(fh)["entries"]
        self.assertEqual(len(entries), 500)
        self.assertEqual(entries[-1]["intent"], "click thing 519")
        self.assertIsNone(pe.recall("https://example.com/a", "click thing 0", path=self.cache_path))
        self.assertIsNotNone(pe.recall("https://example.com/a", "click thing 519", path=self.cache_path))

    def test_write_is_atomic_leaves_no_tmp_file(self):
        pe.remember("https://example.com/a", "click Continue", "e12", "button", "Continue", path=self.cache_path)
        leftovers = [n for n in os.listdir(self._tmp.name) if ".tmp-" in n]
        self.assertEqual(leftovers, [])
        self.assertTrue(os.path.exists(self.cache_path))


class TestLadder(TempCacheMixin, unittest.TestCase):
    def test_cache_hit_answers_first(self):
        pe.remember("https://example.com/a", "click Continue", "e1", "button", "Continue", path=self.cache_path)
        result = pe.resolve("click Continue", BUTTONS, "https://example.com/a", cache_path=self.cache_path)
        self.assertTrue(result["ok"])
        self.assertEqual(result["via"], "cache")
        self.assertEqual(result["ref"], "e1")

    def test_stale_cached_ref_falls_through_to_scoring(self):
        pe.remember("https://example.com/a", "click Continue", "e99", "button", "Continue", path=self.cache_path)
        result = pe.resolve("click Continue", BUTTONS, "https://example.com/a", cache_path=self.cache_path)
        self.assertEqual(result["via"], "match")

    def test_scorer_answers_without_a_model(self):
        result = pe.resolve("click Continue", BUTTONS, "https://example.com/a", cache_path=self.cache_path)
        self.assertTrue(result["ok"])
        self.assertEqual(result["via"], "match")
        self.assertEqual(result["ref"], "e1")

    def test_model_is_not_called_when_scoring_succeeds(self):
        calls = []

        def model(intent, candidates):
            calls.append(intent)
            return {"ref": "e3"}

        result = pe.resolve("click Continue", BUTTONS, "https://example.com/a", model, cache_path=self.cache_path)
        self.assertEqual(result["via"], "match")
        self.assertEqual(calls, [])

    def test_model_is_called_when_scoring_fails(self):
        model = _Recorder({"ref": "e2", "role": "button", "name": "Cancel"})
        result = pe.resolve("click Continue", BUTTONS[:2] + BUTTONS[:1], "https://example.com/a", model, cache_path=self.cache_path)
        self.assertEqual(model.calls, 1)
        self.assertTrue(result["ok"])
        self.assertEqual(result["via"], "model")
        self.assertEqual(result["ref"], "e2")

    def test_model_returning_string_ref_is_accepted(self):
        model = _Recorder("e99")
        result = pe.resolve("do the ambiguous thing", BUTTONS[:2] + BUTTONS[:1], "https://example.com/a", model, cache_path=self.cache_path)
        self.assertEqual(result["via"], "model")
        self.assertEqual(result["ref"], "e99")

    def test_rung_none_when_no_model_and_scoring_fails(self):
        result = pe.resolve("do the ambiguous thing", BUTTONS[:2] + BUTTONS[:1], "https://example.com/a", cache_path=self.cache_path)
        self.assertFalse(result["ok"])
        self.assertEqual(result["via"], "none")
        self.assertEqual(result["reason"], "ambiguous")
        self.assertTrue(result["candidates"])

    def test_model_that_raises_falls_to_rung_none(self):
        def model(intent, candidates):
            raise RuntimeError("upstream 500")

        result = pe.resolve("do the ambiguous thing", BUTTONS[:2] + BUTTONS[:1], "https://example.com/a", model, cache_path=self.cache_path)
        self.assertFalse(result["ok"])
        self.assertEqual(result["via"], "none")

    def test_unconfigured_model_client_is_rung_none_not_a_crash(self):
        with mock.patch.dict(os.environ, {"PLAINENGLISH_API_KEY": "sk-should-never-appear"}, clear=True):
            with self.assertRaises(pe.PlainEnglishError) as ctx:
                pe.ModelClient()
            self.assertIn("no model configured", str(ctx.exception))
            self.assertIn("PLAINENGLISH_BASE_URL", str(ctx.exception))
            self.assertNotIn("sk-should-never-appear", str(ctx.exception))
            result = pe.resolve("do the ambiguous thing", BUTTONS[:2] + BUTTONS[:1], "https://example.com/a", cache_path=self.cache_path)
            self.assertEqual(result["via"], "none")

    def test_model_client_repr_hides_the_key(self):
        client = pe.ModelClient(base_url="https://llm.test/v1", api_key="sk-secret-value", model="m1")
        self.assertNotIn("sk-secret-value", repr(client))
        self.assertIn("***", repr(client))

    def test_model_client_prompt_lists_candidates(self):
        client = pe.ModelClient(base_url="https://llm.test/v1", api_key="k", model="m1")
        prompt = client.prompt("click Continue", BUTTONS[:2])
        self.assertIn("1. role=button name=Continue", prompt)
        self.assertIn("2. role=button name=Cancel", prompt)

    def test_model_client_reads_number_from_text(self):
        answer = pe.ModelClient._from_text("2", BUTTONS[:2])
        self.assertEqual(answer["ref"], "e2")
        self.assertIsNone(pe.ModelClient._from_text("none", BUTTONS[:2]))
        self.assertIsNone(pe.ModelClient._from_text("9", BUTTONS[:2]))


class _Recorder:
    """A model callable that records calls and returns a fixed answer."""

    def __init__(self, answer):
        self.answer = answer
        self.calls = 0

    def __call__(self, intent, candidates):
        self.calls += 1
        return self.answer


class FakeBridge:
    """Stands in for bridge_call: records commands, replays scripted replies."""

    def __init__(self, small, big=None, act_ok=True):
        self.small = small
        self.big = big if big is not None else small
        self.act_ok = act_ok
        self.cmds = []

    def __call__(self, cmd):
        self.cmds.append(cmd)
        kind = cmd.get("type")
        if kind == "snapshot":
            elements = self.small if cmd.get("max") == 400 else self.big
            return {"ok": True, "result": {"elements": elements}}
        if kind in ("act", "fill", "type"):
            if not self.act_ok:
                return {"ok": False, "error": "no such node"}
            return {"ok": True, "result": {"done": True}}
        if kind == "eval":
            return {"ok": True, "result": {"value": "https://example.com/a"}}
        return {"ok": False, "error": f"unexpected {kind}"}


class TestRun(TempCacheMixin, unittest.TestCase):
    def test_run_clicks_and_remembers(self):
        bridge = FakeBridge(BUTTONS)
        out = pe.run(
            "click the Continue button",
            site="https://example.com/a",
            bridge=bridge,
            cache_path=self.cache_path,
        )
        self.assertTrue(out["ok"], out)
        self.assertEqual(out["via"], "match")
        self.assertEqual(out["ref"], "e1")
        self.assertTrue(out["acted"])
        self.assertIn({"type": "act", "how": "click", "ref": "e1"}, bridge.cmds)
        self.assertIsNotNone(pe.recall("https://example.com/a", "click the Continue button", path=self.cache_path))

    def test_second_run_uses_the_cache(self):
        pe.run("click the Continue button", site="https://example.com/a", bridge=FakeBridge(BUTTONS), cache_path=self.cache_path)
        second = pe.run(
            "click the Continue button",
            site="https://example.com/a",
            bridge=FakeBridge(BUTTONS),
            cache_path=self.cache_path,
        )
        self.assertEqual(second["via"], "cache")
        self.assertTrue(second["acted"])

    def test_run_fills_the_parsed_value(self):
        elements = [{"ref": "e7", "role": "textbox", "name": "Email"}]
        bridge = FakeBridge(elements)
        out = pe.run("fill the email box with jay@x.com", action="fill", site="https://example.com/a", bridge=bridge, cache_path=self.cache_path)
        self.assertTrue(out["ok"], out)
        self.assertIn({"type": "fill", "ref": "e7", "value": "jay@x.com"}, bridge.cmds)

    def test_retries_with_bigger_snapshot(self):
        small = [{"ref": "e1", "role": "button", "name": "Zzzz"}]
        bridge = FakeBridge(small, big=BUTTONS)
        out = pe.run("click the Continue button", site="https://example.com/a", bridge=bridge, cache_path=self.cache_path)
        self.assertTrue(out["ok"], out)
        self.assertEqual(out["ref"], "e1")
        maxes = [c.get("max") for c in bridge.cmds if c.get("type") == "snapshot"]
        self.assertEqual(maxes, [400, 1500])

    def test_failure_returns_candidates_not_a_guess(self):
        elements = [
            {"ref": "e1", "role": "button", "name": "Continue"},
            {"ref": "e2", "role": "button", "name": "Continue"},
        ]
        out = pe.run("click the Continue button", site="https://example.com/a", bridge=FakeBridge(elements), cache_path=self.cache_path)
        self.assertFalse(out["ok"])
        self.assertFalse(out["acted"])
        self.assertEqual(out["reason"], "ambiguous")
        self.assertEqual(len(out["candidates"]), 2)

    def test_bridge_rejection_is_reported_not_hidden(self):
        out = pe.run(
            "click the Continue button",
            site="https://example.com/a",
            bridge=FakeBridge(BUTTONS, act_ok=False),
            cache_path=self.cache_path,
        )
        self.assertFalse(out["ok"])
        self.assertEqual(out["error"], "no such node")
        self.assertIsNone(pe.recall("https://example.com/a", "click the Continue button", path=self.cache_path))

    def test_unknown_action_raises(self):
        with self.assertRaises(pe.PlainEnglishError):
            pe.run("click Continue", action="teleport", site="https://example.com/a", bridge=FakeBridge(BUTTONS), cache_path=self.cache_path)


class TestLostReplyOnNavigation(unittest.TestCase):
    """A click that navigates can lose its reply. That is not a failure.

    Live on X, 26 Nov 2026: clicking the Likes tab moved the page to
    /i/history/likes, but the act reply came back "timeout waiting for
    extension" because the document was replaced mid-call. Reporting acted:false
    there is a false negative, and RETRYING it would click twice.
    """

    def _bridge(self, before, after, act_ok):
        calls = {"eval": 0}

        def bridge(cmd):
            if cmd["type"] == "eval":
                calls["eval"] += 1
                return {"ok": True, "result": {"value": before if calls["eval"] == 1 else after}}
            if cmd["type"] == "snapshot":
                return {"ok": True, "result": {"elements": [
                    {"ref": "e1", "role": "tab", "name": "Likes"},
                ]}}
            if cmd["type"] == "act":
                return {"ok": act_ok, "error": None if act_ok else "timeout waiting for extension"}
            return {"ok": False, "error": "unexpected"}

        return bridge

    def test_lost_reply_with_a_moved_page_counts_as_acted(self):
        bridge = self._bridge("https://x.com/i/history", "https://x.com/i/history/likes", act_ok=False)
        out = pe.run("open the Likes tab", site="x.com", bridge=bridge, use_cache=False)
        self.assertTrue(out["acted"], out)
        self.assertIsNone(out.get("error"))
        self.assertEqual(out.get("verified"), "url changed")

    def test_lost_reply_without_a_moved_page_is_still_a_failure(self):
        # Negative control: same timeout, page unchanged -> report the failure.
        bridge = self._bridge("https://x.com/i/history", "https://x.com/i/history", act_ok=False)
        out = pe.run("open the Likes tab", site="x.com", bridge=bridge, use_cache=False)
        self.assertFalse(out["acted"])
        self.assertFalse(out["ok"])
        self.assertEqual(out["error"], "timeout waiting for extension")

    def test_a_successful_act_is_not_marked_verified(self):
        bridge = self._bridge("https://x.com/i/history", "https://x.com/i/history", act_ok=True)
        out = pe.run("open the Likes tab", site="x.com", bridge=bridge, use_cache=False)
        self.assertTrue(out["acted"])
        self.assertIsNone(out.get("verified"))


class TestObserve(unittest.TestCase):
    def test_reads_fields_through_the_evaluator(self):
        seen = {}

        def evaluate(expression):
            seen["expr"] = expression
            return json.dumps({"title": "Widget", "price": "9.99"})

        out = pe.observe(
            "https://shop.test/item/1",
            {"title": "h1", "price": {"selector": "[data-price]", "attr": "data-price"}},
            evaluate=evaluate,
        )
        self.assertTrue(out["ok"], out)
        self.assertEqual(out["data"], {"title": "Widget", "price": "9.99"})
        self.assertEqual(out["fields"], ["title", "price"])
        self.assertIn("[data-price]", seen["expr"])

    def test_evaluator_failure_is_reported(self):
        def evaluate(expression):
            raise RuntimeError("no tab attached")

        out = pe.observe("https://shop.test/item/1", {"title": "h1"}, evaluate=evaluate)
        self.assertFalse(out["ok"])
        self.assertIn("eval failed", out["error"])
        self.assertIn("RuntimeError", out["error"])

    def test_bad_field_spec_raises(self):
        with self.assertRaises(pe.PlainEnglishError):
            pe.observe("https://shop.test/x", {"title": 42}, evaluate=lambda e: "{}")


class TestRoleWordWins(unittest.TestCase):
    """When the instruction names the kind of control, that kind wins.

    Live on X, 26 Nov 2026: "open the Likes tab" picked the right element (a tab
    named "Likes", 16.0) but a post's "894 Likes. Like" button scored 15.0, so
    the two-point margin refused a request no human would call ambiguous.
    """

    def setUp(self):
        self.els = [
            {"ref": "e1", "role": "tab", "name": "Likes"},
            {"ref": "e2", "role": "button", "name": "894 Likes. Like"},
            {"ref": "e3", "role": "button", "name": "337 Likes. Liked"},
        ]

    def test_tab_word_picks_the_tab(self):
        r = pe.explain("open the Likes tab", self.els)
        self.assertTrue(r["ok"], r)
        self.assertEqual(r["top"]["ref"], "e1")
        self.assertEqual(r["top"]["role"], "tab")

    def test_button_word_still_picks_a_button(self):
        rules = [
            {"ref": "e1", "role": "button", "name": "Like"},
            {"ref": "e2", "role": "tab", "name": "Like"},
        ]
        r = pe.explain("click the Like button", rules)
        self.assertTrue(r["ok"], r)
        self.assertEqual(r["top"]["role"], "button")

    def test_no_role_word_leaves_scoring_alone(self):
        # Without a role word the tab and the button stay close, and the tool
        # must keep refusing rather than guessing.
        r = pe.explain("open Likes", self.els)
        self.assertFalse(r["ok"], r)


if __name__ == "__main__":
    unittest.main(verbosity=2)
