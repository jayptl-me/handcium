#!/usr/bin/env python3
"""No long hex literal may sit in the shipped extension code, or in any commit that touched it.

The bridge token lived in extension/background.js as a 48-character hex string for eleven
commits. This test states the invariant instead of the value: a secret-shaped run of hex is
refused in the working tree and in every historical version of the file. It prints the
commit and a length, never the characters.

    python3 tests/test_no_secret_in_history.py
"""
from __future__ import annotations

import os
import re
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WATCHED = ("extension/background.js", "extension/whatsapp-guard.js")
HEX_RUN = re.compile(r"[0-9a-fA-F]{32,}")
failures: list[str] = []


def git(*args: str) -> str:
    return subprocess.run(["git", "-C", ROOT, *args], capture_output=True, text=True).stdout


for rel in WATCHED:
    path = os.path.join(ROOT, rel)
    if not os.path.exists(path):
        failures.append(f"{rel} is missing")
        continue
    with open(path, encoding="utf-8") as fh:
        for match in HEX_RUN.finditer(fh.read()):
            failures.append(f"{rel} (working tree) carries a {len(match.group(0))}-character hex literal")

if not os.path.isdir(os.path.join(ROOT, ".git")):
    failures.append("no .git here: the history half cannot run (NOT RUN is not a pass)")

# The shipped history is what HEAD reaches. The pre-rewrite commits are kept on purpose at
# refs/archive/dia-mcp-pre-token-rewrite-20261128 (nothing is deleted), so an --all scan would
# always find them and teach nobody anything; the archive ref is checked in the REVIEW row,
# where it can be read against the real repo, not inside a clone that never carried it.
if not failures:
    for rel in WATCHED:
        shas = git("log", "--format=%H", "--", rel).split()
        for sha in shas:
            text = git("show", f"{sha}:{rel}")
            if "does not exist" in text and not text.strip():
                continue
            for match in HEX_RUN.finditer(text):
                failures.append(f"{rel} at {sha[:9]} carries a {len(match.group(0))}-character hex literal")

# The token must come from a file beside the extension, never from the source.
with open(os.path.join(ROOT, "extension/background.js"), encoding="utf-8") as fh:
    source = fh.read()
if "bridge-token.txt" not in source:
    failures.append("extension/background.js does not read bridge-token.txt")

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - no secret in the shipped code or its history" if not failures
      else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
