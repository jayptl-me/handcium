#!/usr/bin/env python3
"""Every debugger-free command the extension answers is a tool the forwarder offers (4 Dec 2026).

Agents hit a wall on WhatsApp Web because the tab blocks chrome.debugger and the dom_* path
could only read and jump to the top. The new commands are useless if the forwarder never lists
them, and a dom command missing from TAB_AGNOSTIC would try to attach the debugger first and
fail on exactly the tabs it exists for.

Stdlib only: the forwarder's TOOLS list is read with `ast`, so the mcp SDK need not be installed.

    python3 tests/test_forwarder_dom_tools.py
"""
import ast
import pathlib
import re
import sys
import unittest

ROOT = pathlib.Path(__file__).resolve().parent.parent


def forwarder_tools(src=None):
    tree = ast.parse((src or (ROOT / "dia_forwarder.py").read_text(encoding="utf-8")))
    for node in tree.body:
        target = getattr(node, "target", None) or (node.targets[0] if isinstance(node, ast.Assign) else None)
        if isinstance(target, ast.Name) and target.id == "TOOLS":
            out = {}
            for t in node.value.elts:
                name = t.elts[0].value
                props = ast.literal_eval(t.elts[2])
                out[name] = props
            return out
    raise AssertionError("no TOOLS list in dia_forwarder.py")


def extension_dom_cases(js=None):
    js = js or (ROOT / "extension" / "background.js").read_text(encoding="utf-8")
    return set(re.findall(r"case '(dom_[a-z_]+)':", js))


def tab_agnostic(js=None):
    js = js or (ROOT / "extension" / "background.js").read_text(encoding="utf-8")
    block = re.search(r"const TAB_AGNOSTIC = new Set\(\[(.*?)\]\);", js, re.S).group(1)
    return set(re.findall(r"'([a-z_]+)'", block))


class ForwarderListsDomTools(unittest.TestCase):
    def test_every_dom_command_is_a_tool(self):
        missing = extension_dom_cases() - set(forwarder_tools())
        self.assertEqual(missing, set(), f"the extension answers these but the forwarder hides them: {missing}")

    def test_new_commands_exist(self):
        for name in ("dom_key", "dom_scroll", "dom_collect"):
            self.assertIn(name, extension_dom_cases())
            self.assertIn(name, forwarder_tools())

    def test_dom_commands_never_attach_the_debugger_first(self):
        missing = extension_dom_cases() - tab_agnostic()
        self.assertEqual(missing, set(), f"these would try chrome.debugger first: {missing}")

    def test_acts_offer_force_and_confirm(self):
        tools = forwarder_tools()
        for name in ("dom_click", "dom_fill", "dom_key"):
            self.assertIn("force", tools[name], name)
            self.assertIn("confirm", tools[name], name)
        self.assertIn("how", tools["dom_click"])
        self.assertIn("buttons", tools["dom_read"]["mode"]["enum"])

    def test_no_tool_claims_devin_only_any_more(self):
        src = (ROOT / "dia_forwarder.py").read_text(encoding="utf-8")
        self.assertNotIn("app.devin.ai only", src)

    def test_long_commands_get_a_caller_wait_past_their_page_time(self):
        """The forwarder's wait mirrors run-limits.js; read the helper from source so no SDK is needed."""
        src = (ROOT / "dia_forwarder.py").read_text(encoding="utf-8")
        tree = ast.parse(src)
        ns: dict = {}
        code = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name in ("_num", "dom_wait_s")]
        self.assertEqual(len(code), 2, "dia_forwarder.py lost _num or dom_wait_s")
        exec(compile(ast.Module(body=code, type_ignores=[]), "dia_forwarder.py", "exec"), ns)
        wait = ns["dom_wait_s"]
        self.assertEqual(wait("dom_collect", {}), 65)
        self.assertEqual(wait("dom_collect", {"budget": 9999}), 265)
        self.assertEqual(wait("dom_collect", {"budget": "abc"}), 65)
        self.assertGreater(wait("dom_scroll", {"steps": 50, "waitMs": 5000}), 250)
        self.assertEqual(wait("dom_scroll", {"waitMs": "x"}), 25.6)
        self.assertEqual(wait("dom_click", {}), 0)
        self.assertIn("max(timeout, dom_wait_s(name, args))", src)

    def test_negative_control_bites(self):
        """A forwarder without dom_collect must fail the first test's check."""
        src = (ROOT / "dia_forwarder.py").read_text(encoding="utf-8")
        cut = re.sub(r'\n    \("dom_collect".*?\]\),\n', "\n", src, flags=re.S)
        self.assertNotEqual(cut, src, "the control could not remove dom_collect")
        self.assertIn("dom_collect", extension_dom_cases() - set(forwarder_tools(cut)))


if __name__ == "__main__":
    sys.exit(0 if unittest.main(exit=False).result.wasSuccessful() else 1)
