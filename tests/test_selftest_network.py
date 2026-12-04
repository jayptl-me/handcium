#!/usr/bin/env python3
"""The self-test's two network rows check the page, not the delivered command.

`tools/selftest.py` printed this on 4 Dec 2026, on a `file://` scratch page:

    [PASS] fetch completes on focused tab  ERR TypeError: Failed to fetch

The row passed while saying the fetch failed, because `ok()` reads only `res["ok"]` (did the
command reach the extension) and never the value the page returned. The next row was the same
shape: `1 requests; last with status=None` passed because it counted requests and never asked
one to carry a status. A passing row that cannot fail is not evidence.

Four receipts here, each by row name, against a bridge stub so no browser is needed:

  1. a fetch value of `ERR TypeError: Failed to fetch` makes the fetch row FAIL, and the
     error text is on the line;
  2. a fetch value of `200` makes it PASS;
  3. a network reply whose only request has `status` None makes `network capture` FAIL,
     naming that no response was captured;
  4. one request at `status 200` makes `network capture` PASS.

Red proof: against the code of `649e522`, cases 1 and 3 fail with the row line itself - the
row says PASS over an error.

    .venv/bin/python tests/test_selftest_network.py
"""
from __future__ import annotations

import contextlib
import io
import os
import pathlib
import re
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent.parent / "tools"))
import selftest  # noqa: E402

FETCH_ROW = "fetch completes on focused tab"
NETWORK_ROW = "network capture"

# Both probe requests, so the third-party-body row keeps working from the same stub.
REQUESTS_OK = [
    {"requestId": "r1", "url": "https://example.com/?dia-probe=1", "status": 200},
    {"requestId": "r2", "url": "https://example.com/?dia-body=1", "status": 200},
]


def row(out: str, name: str) -> str:
    """The one line a person reads for that row, or a failure naming the whole output."""
    found = re.search(rf"^\[(?:PASS|FAIL|SKIP)\] {re.escape(name)}(?:  .*)?$", out, re.M)
    if not found:
        raise AssertionError(f"no row line for {name!r} in:\n{out}")
    return found.group(0)


class FakeDia:
    """A bridge that answers every command the self-test sends, so no browser is needed.

    `fetch_value` is what the page's own fetch returned - the value under test.
    `requests` is what the network reader hands back.
    """

    def __init__(self, fetch_value, requests) -> None:
        self.fetch_value = fetch_value
        self.requests = requests
        self.opened_own_tab = False
        self.sent: list[dict] = []

    def call(self, cmd: dict, timeout: float = 40) -> dict:  # noqa: ARG002 - mirrors selftest.call
        self.sent.append(cmd)
        kind = cmd.get("type")
        expr = cmd.get("expression") or ""
        ok = {"ok": True, "result": {}}
        if kind == "attach":
            return {"ok": True, "result": {"tabId": cmd.get("tabId") or 1}}
        if kind == "snapshot":
            return {"ok": True, "result": {"elements": [{"role": "button"}, {"role": "link"}]}}
        if kind == "fill":
            return {"ok": True, "result": {"value": "hello from the agent"}}
        if kind == "network":
            # The own-tab body row reads the network of a tab this stub opened, so that
            # call gets its own request whatever the row under test was given.
            replies = list(self.requests)
            if self.opened_own_tab:
                replies.append({"requestId": "own", "url": "https://example.com/?dia-body=1",
                                "status": 200})
            return {"ok": True, "result": {"requests": replies}}
        if kind == "body":
            return {"ok": True, "result": {"body": "<html>example</html>"}}
        if kind == "create_tab":
            self.opened_own_tab = True
            return {"ok": True, "result": {"tabId": 2}}
        if kind == "console":
            return {"ok": True, "result": {"entries": [{"text": "dia-bridge console probe"}]}}
        if kind == "shot":
            return {"ok": True, "result": {"base64": "aGVsbG8="}}
        if kind == "eval":
            if "dia-probe=1" in expr:
                return {"ok": True, "result": {"value": self.fetch_value}}
            if "dia-body=1" in expr:
                return {"ok": True, "result": {"value": 200}}
            if "visibilityState" in expr:
                return {"ok": True, "result": {"value": "visible"}}
            if "setTimeout" in expr:
                return {"ok": True, "result": {"value": "timer ran"}}
            if "JSON.stringify" in expr:
                return {"ok": True, "result": {"value": '{"title":"Example"}'}}
            if "dia-bridge-test" in expr:
                return {"ok": True, "result": {"value": True}}
            if "dia-bridge-out" in expr:
                return {"ok": True, "result": {"value": "clicked:hello from the agent"}}
            if "console.log" in expr:
                return {"ok": True, "result": {"value": "ok"}}
            return {"ok": True, "result": {"value": True}}
        return ok


class _StubbedSelftest(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.token_file = pathlib.Path(self.tmp.name) / ".bridge-token"
        self.token_file.write_text("stub-token\n", encoding="utf-8")
        self.old_env = os.environ.get("DIA_BRIDGE_TOKEN_PATH")
        os.environ["DIA_BRIDGE_TOKEN_PATH"] = str(self.token_file)

    def tearDown(self) -> None:
        if self.old_env is None:
            os.environ.pop("DIA_BRIDGE_TOKEN_PATH", None)
        else:
            os.environ["DIA_BRIDGE_TOKEN_PATH"] = self.old_env
        self.tmp.cleanup()

    def run_with(self, fetch_value, requests) -> tuple[str, int]:
        fake = FakeDia(fetch_value, requests)
        old_call = selftest.call
        selftest.call = fake.call  # type: ignore[assignment]
        buf = io.StringIO()
        try:
            with contextlib.redirect_stdout(buf):
                rc = selftest.main()
        finally:
            selftest.call = old_call  # type: ignore[assignment]
        return buf.getvalue(), rc


class FetchRowChecksThePage(_StubbedSelftest):
    def test_a_failed_fetch_fails_the_row(self) -> None:
        out, rc = self.run_with("ERR TypeError: Failed to fetch", REQUESTS_OK)
        line = row(out, FETCH_ROW)
        self.assertTrue(line.startswith("[FAIL]"),
                        f"the row passed on an error the page reported: {line}")
        self.assertIn("TypeError: Failed to fetch", line, "the error text is the useful line")
        self.assertEqual(rc, 1)

    def test_a_http_status_passes_the_row(self) -> None:
        out, rc = self.run_with(200, REQUESTS_OK)
        line = row(out, FETCH_ROW)
        self.assertTrue(line.startswith("[PASS]"), line)
        self.assertIn("200", line)
        self.assertEqual(rc, 0)
        self.assertIn("18/18 checks passed", out, "the whole stub run must still be green")


class NetworkRowNeedsAResponse(_StubbedSelftest):
    def test_no_status_on_any_request_fails_the_row(self) -> None:
        requests = [{"requestId": "r1", "url": "https://example.com/?dia-probe=1", "status": None}]
        out, rc = self.run_with(200, requests)
        line = row(out, NETWORK_ROW)
        self.assertTrue(line.startswith("[FAIL]"),
                        f"the row passed while every request had no status: {line}")
        self.assertIn("no response was captured", line)
        self.assertEqual(rc, 1)

    def test_one_request_at_200_passes_the_row(self) -> None:
        out, rc = self.run_with(200, [REQUESTS_OK[0]])
        line = row(out, NETWORK_ROW)
        self.assertTrue(line.startswith("[PASS]"), line)
        self.assertIn("200", line)
        self.assertEqual(rc, 0)


class RowCountIsUnchanged(unittest.TestCase):
    def test_still_eighteen_rows(self) -> None:
        self.assertEqual(len(selftest.CHECKS), 18, "the tally line and the README promise 18")


if __name__ == "__main__":
    unittest.main(verbosity=2)
