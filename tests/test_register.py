#!/usr/bin/env python3
"""Tests for tools/register.py - the shapes that broke when the registrar met real machines.

    python tests/test_register.py        # no extra dependencies
    .venv/bin/python tests/test_register.py

Every case here is a control that was first run by hand and then written down. Two of them are
regressions found by running the registrar against a *broken* config and a *clean* machine:

- `already()` used to answer "yes" for a file whose dia value was `"dia": BROKEN`, so setup.py walked
  away from a config it should have refused. A guard that says "done" for an unreadable file is worse
  than no guard.
- a parse failure used to escape as `json.JSONDecodeError`, so setup.py printed a traceback instead of
  one plain sentence and a non-zero exit.
"""
from __future__ import annotations

import contextlib
import io
import json
import pathlib
import sys
import tempfile
import unittest
import urllib.error
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent.parent / "tools"))
import register as reg  # noqa: E402

BLOCK = {"type": "local", "command": ["/x/.venv/bin/python", "/x/mcp_server.py"]}


def jsonc_ok(text: str) -> None:
    reg.validate("jsonc", text)


class AlreadyIsStructural(unittest.TestCase):
    def setUp(self) -> None:
        self.dir = tempfile.TemporaryDirectory()
        self.p = pathlib.Path(self.dir.name) / "config.jsonc"

    def tearDown(self) -> None:
        self.dir.cleanup()

    def test_broken_value_is_not_already(self) -> None:
        self.p.write_text('{ "mcp": { "servers": { "dia": BROKEN } } }\n')
        self.assertFalse(reg.already(self.p), "a file that cannot parse must never count as done")

    def test_real_entry_is_already(self) -> None:
        self.p.write_text('{ "mcp": { "servers": { "dia": ' + json.dumps(BLOCK) + " } } }\n")
        self.assertTrue(reg.already(self.p))

    def test_comment_kept_and_still_already(self) -> None:
        self.p.write_text('{\n  // mine\n  "mcp": { "servers": { "dia": '
                          + json.dumps(BLOCK) + " } }\n}\n")
        self.assertTrue(reg.already(self.p))

    def test_wrong_key_is_not_already(self) -> None:
        self.p.write_text('{ "mcp": { "servers": { "other": ' + json.dumps(BLOCK) + " } } }\n")
        self.assertFalse(reg.already(self.p))

    def test_dia_without_command_is_not_already(self) -> None:
        self.p.write_text('{ "mcp": { "servers": { "dia": { "type": "local" } } } }\n')
        self.assertFalse(reg.already(self.p), "half an entry is not a working entry")


class TomlAlready(unittest.TestCase):
    def setUp(self) -> None:
        self.dir = tempfile.TemporaryDirectory()
        self.p = pathlib.Path(self.dir.name) / "config.toml"

    def tearDown(self) -> None:
        self.dir.cleanup()

    def test_table_with_command_is_already(self) -> None:
        self.p.write_text('[mcp_servers.dia]\ncommand = "/x/py"\nargs = ["/x/mcp_server.py"]\n')
        self.assertTrue(reg.already(self.p))

    def test_table_without_command_is_not(self) -> None:
        self.p.write_text('[mcp_servers.dia]\nenabled = true\n')
        self.assertFalse(reg.already(self.p))


class SpliceCreatesTheChain(unittest.TestCase):
    def test_creates_missing_chain_and_keeps_other_keys(self) -> None:
        out = reg.splice_json('{"theme":"dark"}', ("mcp", "servers"), "dia", BLOCK)
        jsonc_ok(out)
        self.assertIn('"theme":"dark"', out)
        self.assertTrue(reg._has_dia_json(json.loads(out.replace(",}", "}"))))

    def test_empty_root(self) -> None:
        out = reg.splice_json("{}", ("mcp", "servers"), "dia", BLOCK)
        jsonc_ok(out)
        self.assertIn('"dia"', out)

    def test_comment_beside_the_insert(self) -> None:
        out = reg.splice_json('{\n  // mine\n  "theme": "dark"\n}\n', ("mcp", "servers"), "dia", BLOCK)
        jsonc_ok(out)
        self.assertIn("// mine", out)

    def test_refuses_when_parent_exists_without_child(self) -> None:
        with self.assertRaises(SystemExit) as ctx:
            reg.splice_json('{ "mcp": { } }', ("mcp", "servers"), "dia", BLOCK)
        self.assertIn("servers", str(ctx.exception))


class ValidateRaisesOnePlainError(unittest.TestCase):
    def test_garbage_jsonc_raises_systemexit_not_jsondecodeerror(self) -> None:
        with self.assertRaises(SystemExit) as ctx:
            reg.validate("jsonc", '{ "dia": BROKEN }')
        self.assertIn("nothing was written", str(ctx.exception))


class DoctorExitCode(unittest.TestCase):
    """`--doctor` must redden a `&&` chain only for a real fault (3 Dec 2026, install walk W5).

    Reverting `cmd_doctor` to `return 0` makes the DOWN case fail here with 0 != 1 — which is
    exactly what the walk measured: `DOWN  no bridge on 127.0.0.1:9777 (URLError)` and exit 0.
    """

    def _run(self, bridge, token: bool = True) -> tuple[int, str]:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = pathlib.Path(tmp.name)
        if token:
            (root / ".bridge-token").write_text("x" * 48 + "\n", encoding="utf-8")
        out = io.StringIO()
        with mock.patch.object(reg, "ROOT", root), \
                mock.patch.object(reg, "verify", return_value=[]), \
                mock.patch("urllib.request.urlopen", bridge), \
                contextlib.redirect_stdout(out):
            rc = reg.cmd_doctor()
        return rc, out.getvalue()

    def _health(self, **fields) -> mock.Mock:
        body = json.dumps({"ok": True, "polls": 1, "last_poll_seconds_ago": 1, **fields}).encode()
        return mock.Mock(return_value=io.BytesIO(body))

    def test_bridge_down_is_a_fault(self) -> None:
        rc, out = self._run(mock.Mock(side_effect=urllib.error.URLError("refused")))
        self.assertIn("DOWN", out)
        self.assertEqual(rc, 1, "DOWN must not exit 0")

    def test_extension_not_polling_yet_is_not_a_fault(self) -> None:
        rc, out = self._run(self._health(pollers=0, last_poll_seconds_ago=None))
        self.assertIn("WAIT", out)
        self.assertEqual(rc, 0, "the human has not clicked yet - that is not a broken install")

    def test_polling_is_ok(self) -> None:
        rc, out = self._run(self._health(pollers=1))
        self.assertIn("OK  the extension is polling", out)
        self.assertEqual(rc, 0)

    def test_missing_token_is_a_fault(self) -> None:
        rc, out = self._run(self._health(pollers=1), token=False)
        self.assertIn("MISSING", out)
        self.assertEqual(rc, 1)


class WriteRefusalPointsTheWay(unittest.TestCase):
    """`--write opencode` on a machine with no config must say where it looked and what to do."""

    def test_refusal_names_the_path_and_the_next_step(self) -> None:
        looked = reg.HARNESSES["opencode"][0][0]
        out = io.StringIO()
        with mock.patch.object(reg, "verify", return_value=[]), \
                mock.patch.object(reg, "find", return_value=None), \
                contextlib.redirect_stdout(out):
            rc = reg.cmd_write(["opencode"], dry=False, force=False)
        text = out.getvalue()
        self.assertEqual(rc, 1)
        self.assertIn(str(looked), text, "the message names the exact file it looked for")
        self.assertIn(".config/opencode", text)
        self.assertIn("Run opencode once", text, "and one line a stranger can act on")
        self.assertNotIn("is opencode installed", text)


if __name__ == "__main__":
    unittest.main(verbosity=2)
