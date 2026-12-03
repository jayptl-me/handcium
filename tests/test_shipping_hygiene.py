#!/usr/bin/env python3
"""What a stranger's clone must not contain: our machines, our home folders, our other work.

The repo is going public. A comment that says "measured on <a machine of mine>" is a small
thing that tells a reader where the author works and what else he runs; a stray absolute home
path breaks nothing but knits the code to one laptop. Both were removed by hand on 4 Dec 2026
and can come back with the next helpful comment, so this test walks **the files a clone would
carry** - `git ls-files`, not the working tree, because `research/` and `pm/` are gitignored
local notes and correctly full of both - and names the file and line.

Nothing here is about secrets: that is `test_no_secret_in_history.py`, which reads the history.

The patterns are assembled from fragments so this file does not match itself, and the third
test is the negative control that proves the needles bite.
"""
import fnmatch
import re
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

# Built in pieces: a guard that contained its own needles would fail on itself.
NEEDLES = [
    ("a machine name", re.compile("mini" + "-arm|compute" + "-mini|insta" + "box", re.I)),
    # A real home folder has a name. `/Users/x/notes.md` in a URL fixture is not one.
    ("a home folder", re.compile("/Users/" + r"[A-Za-z][\w.-]{2,}|/home/" + r"[a-z][\w.-]{2,}/")),
    ("another product", re.compile("nudgi" + "fi", re.I)),
]

SKIP_SUFFIXES = {".png", ".jpg", ".jpeg", ".gif", ".ico", ".woff", ".woff2", ".zip", ".wasm",
                 ".pyc", ".pdf"}


BUILD_DIRS = {".git", ".venv", "venv", "node_modules", "__pycache__", "build", "dist",
              ".pytest_cache", ".idea", ".vscode"}


def _gitignore_rules():
    """The names and globs `.gitignore` refuses, so a tree without `.git` is read the same way.

    A graded tree is `git archive`d and has no `.git`, and neither does a copy handed to a
    build box, so `git ls-files` is unavailable exactly where this test most needs to run.
    Falling back to a bare walk read the local notes (`HARDENING-PROOF.md`, `research/`,
    `pm/`) and failed a clean archive on lines that never ship.
    """
    rules = []
    path = ROOT / ".gitignore"
    if not path.is_file():
        return rules
    for raw in path.read_text(encoding="utf-8", errors="replace").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or line.startswith("!"):
            continue
        rules.append(line.rstrip("/").lstrip("/"))
    return rules


def _ignored(name, rules):
    parts = name.split("/")
    if set(parts) & BUILD_DIRS:
        return True
    for rule in rules:
        if "/" in rule:
            if name == rule or name.startswith(rule + "/"):
                return True
        elif any(fnmatch.fnmatchcase(part, rule) for part in parts[:-1]):
            return True
        elif fnmatch.fnmatchcase(parts[-1], rule):
            return True
    return False


def shipped_files():
    """Every file `git clone` would write, or - outside a checkout - every file but ignored ones."""
    listed = subprocess.run(["git", "-C", str(ROOT), "ls-files", "-z"],
                            capture_output=True, text=True)
    if listed.returncode == 0 and listed.stdout:
        names = [n for n in listed.stdout.split("\0") if n]
    else:
        rules = _gitignore_rules()
        names = [p.relative_to(ROOT).as_posix() for p in ROOT.rglob("*")
                 if p.is_file() and not _ignored(p.relative_to(ROOT).as_posix(), rules)]
    for name in names:
        path = ROOT / name
        if path.is_file() and path.suffix.lower() not in SKIP_SUFFIXES:
            yield path


class WhatShips(unittest.TestCase):
    def test_the_shipped_tree_names_nothing_private(self):
        hits = []
        for path in shipped_files():
            try:
                text = path.read_text(encoding="utf-8", errors="replace")
            except OSError:
                continue
            for label, pattern in NEEDLES:
                for match in pattern.finditer(text):
                    line = text.count("\n", 0, match.start()) + 1
                    hits.append("%s:%d names %s (%r)"
                                % (path.relative_to(ROOT), line, label, match.group(0)))
        self.assertEqual(hits, [], "shipped files name something private:\n" + "\n".join(hits))

    def test_the_scan_actually_reads_the_tree(self):
        """A guard that walked nothing would pass forever. These must be seen, by path."""
        seen = {p.relative_to(ROOT).as_posix() for p in shipped_files()}
        for name in ("README.md", "tools/setup.py", "extension/background.js",
                     "tests/test_shipping_hygiene.py"):
            self.assertIn(name, seen, "the scan missed %s" % name)

    def test_the_fallback_reads_the_gitignore_it_cannot_ask_git(self):
        """A graded tree has no `.git`. The walk must still skip the local notes by rule.

        This is the defect the first live run found: `git archive` (and a box copy) has no
        `.git`, so the fallback walked `HARDENING-PROOF.md` and failed a clean tree on four
        home paths that never ship.
        """
        rules = _gitignore_rules()
        self.assertTrue(rules, "no .gitignore rules were read")
        for skipped in ("HARDENING-PROOF.md", "research/2026-12-03/PLAN-oss.md",
                        "pm/2026-11-26-where-we-stopped.md", "shot1.png",
                        ".venv/lib/python3.12/site-packages/x.py"):
            self.assertTrue(_ignored(skipped, rules), "%s would be walked" % skipped)
        for kept in ("README.md", "tools/setup.py", "extension/background.js",
                     "tests/test_shipping_hygiene.py"):
            self.assertFalse(_ignored(kept, rules), "%s would be skipped" % kept)

    def test_a_known_bad_line_would_be_caught(self):
        """The negative control: the needles do bite, on text built here rather than on disk."""
        machine = "measured on " + "mini" + "-arm last night"
        home = "python in /Users/" + "sam/.venv/bin/python"
        product = "a lane on " + "nudgi" + "fi"
        self.assertTrue(NEEDLES[0][1].search(machine))
        self.assertTrue(NEEDLES[1][1].search(home))
        self.assertTrue(NEEDLES[2][1].search(product))
        self.assertIsNone(NEEDLES[1][1].search("file:///Users/x/notes.md"),
                          "a one-letter URL fixture must not be read as a home folder")


if __name__ == "__main__":
    unittest.main(verbosity=2)
