#!/usr/bin/env python3
"""Every debugger-free command the extension answers is reachable through mcp_server.dia_dom (4 Dec 2026).

Agents hit a wall on WhatsApp Web because the tab blocks chrome.debugger and the dom_* path
could only read and jump to the top. A dom command the server cannot name is a wall again: it
is useless if dia_dom refuses it, and a command missing from TAB_AGNOSTIC would try to attach
the debugger first and fail on exactly the tabs it exists for.

This used to be held against `dia_forwarder.py`, an unwired second server retired on 4 Dec
2026 (retired/2026-12-04/MANIFEST.md). `mcp_server.py` is the one server, so the same fact is
held against its closed action list and its dispatch.

Both tables are read from source text with `ast`, so the mcp SDK need not be installed.

    python3 tests/test_dom_actions_cover_extension.py
"""
import ast
import pathlib
import re
import sys
import unittest

ROOT = pathlib.Path(__file__).resolve().parent.parent


def _source(name):
    return (ROOT / name).read_text(encoding="utf-8")


def server_dom_commands(src=None):
    """The dom_<action> commands mcp_server.dia_dom can dispatch, from its closed action list."""
    src = src or _source("mcp_server.py")
    for node in ast.parse(src).body:
        target = getattr(node, "target", None)
        if isinstance(node, ast.Assign):
            target = node.targets[0]
        if isinstance(target, ast.Name) and target.id == "_DOM_ACTIONS":
            return {f"dom_{action}" for action in ast.literal_eval(node.value)}
    raise AssertionError("mcp_server.py has no _DOM_ACTIONS list")


def dia_dom_source(src=None):
    """The body of dia_dom itself, so the list is proved to be what dispatches the command."""
    src = src or _source("mcp_server.py")
    for node in ast.parse(src).body:
        if isinstance(node, ast.FunctionDef) and node.name == "dia_dom":
            return ast.get_source_segment(src, node)
    raise AssertionError("mcp_server.py has no dia_dom function")


def extension_dom_cases(js=None):
    js = js or _source("extension/background.js")
    cases = set(re.findall(r"case '(dom_[a-z_]+)':", js))
    if len(cases) < 5:
        raise AssertionError(f"the extension's command table could not be read (found {sorted(cases)})")
    return cases


def tab_agnostic(js=None):
    js = js or _source("extension/background.js")
    match = re.search(r"const TAB_AGNOSTIC = new Set\(\[(.*?)\]\);", js, re.S)
    if match is None:
        raise AssertionError("extension/background.js has no TAB_AGNOSTIC set")
    return {name for name in re.findall(r"'([a-z_]+)'", match.group(1)) if name.startswith("dom_")}


class DomActionsReachTheServer(unittest.TestCase):
    def test_every_dom_command_is_reachable(self):
        missing = extension_dom_cases() - server_dom_commands()
        self.assertEqual(
            missing,
            set(),
            f"the extension runs these but mcp_server.dia_dom refuses them: {sorted(missing)}",
        )

    def test_the_server_offers_no_action_the_extension_lacks(self):
        extra = server_dom_commands() - extension_dom_cases()
        self.assertEqual(
            extra,
            set(),
            f"dia_dom accepts these but the extension has no case for them: {sorted(extra)}",
        )

    def test_the_list_gates_the_action_and_builds_its_type(self):
        body = dia_dom_source()
        self.assertIn("if action not in _DOM_ACTIONS", body, "the closed list no longer gates the action")
        self.assertIn('f"dom_{action}"', body, "dia_dom no longer builds the command type from the action")

    def test_dom_commands_never_attach_the_debugger_first(self):
        missing = extension_dom_cases() - tab_agnostic()
        self.assertEqual(missing, set(), f"these would try chrome.debugger first: {sorted(missing)}")

    def test_the_two_extension_tables_agree(self):
        self.assertEqual(extension_dom_cases(), tab_agnostic(), "one dom_* command is in only one table")

    def test_a_missing_action_is_named(self):
        """A server without `collect` must fail the first test, naming dom_collect."""
        cut = server_dom_commands() - {"dom_collect"}
        self.assertEqual(extension_dom_cases() - cut, {"dom_collect"})


if __name__ == "__main__":
    sys.exit(0 if unittest.main(exit=False).result.wasSuccessful() else 1)
