#!/usr/bin/env python3
"""The extension's background.js must have no top-level await.

The manifest loads it as a module service worker, and those refuse top-level await:
Dia then will not start the extension at all ("Service worker registration failed.
Status code: 3"). This scans the file and fails on any `await` outside every function
body. A top-level block (try, if, a bare { }) is still top level, so it counts.

    python3 tests/test_no_toplevel_await.py
"""
from __future__ import annotations

import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TARGET = os.path.join(ROOT, "extension", "background.js")

BLOCK_WORDS = {"if", "for", "while", "switch", "catch", "with", "return", "typeof", "await"}
REGEX_AFTER = set("(,=:[!&|?{};+-*%<>~^")
REGEX_AFTER_WORDS = {"return", "typeof", "case", "do", "else", "in", "of", "new", "delete", "void", "yield", "await"}
IDENT = re.compile(r"[A-Za-z_$][A-Za-z0-9_$]*")


def tokens(src: str):
    """Yield (kind, text, line) with strings, comments and regex literals skipped.

    Template literals yield their ${ ... } contents as code.
    """
    i, n, line = 0, len(src), 1
    stack: list[str] = []  # 'tpl' for an open ${ inside a template, '{' for a code brace
    prev = ""  # last significant token text

    def scan_template(j: int) -> tuple[int, bool]:
        # Called just after a backtick or a closing } of ${ }. Returns (index, opened_expr).
        nonlocal line
        while j < n:
            c = src[j]
            if c == "\\":
                j += 2
                continue
            if c == "\n":
                line += 1
            if c == "`":
                return j + 1, False
            if c == "$" and j + 1 < n and src[j + 1] == "{":
                return j + 2, True
            j += 1
        return j, False

    while i < n:
        c = src[i]
        if c == "\n":
            line += 1
            i += 1
            continue
        if c.isspace():
            i += 1
            continue
        if src.startswith("//", i):
            while i < n and src[i] != "\n":
                i += 1
            continue
        if src.startswith("/*", i):
            end = src.find("*/", i + 2)
            end = n if end < 0 else end + 2
            line += src.count("\n", i, end)
            i = end
            continue
        if c in "'\"":
            j = i + 1
            while j < n and src[j] != c:
                if src[j] == "\\":
                    j += 1
                j += 1
            i = j + 1
            prev = "str"
            continue
        if c == "`":
            i, opened = scan_template(i + 1)
            if opened:
                stack.append("tpl")
                prev = "("
            else:
                prev = "str"
            continue
        if c == "/" and (prev == "" or prev in REGEX_AFTER or prev in REGEX_AFTER_WORDS):
            j, in_class = i + 1, False
            while j < n and src[j] != "\n":
                ch = src[j]
                if ch == "\\":
                    j += 2
                    continue
                if ch == "[":
                    in_class = True
                elif ch == "]":
                    in_class = False
                elif ch == "/" and not in_class:
                    break
                j += 1
            j += 1
            while j < n and src[j].isalpha():
                j += 1
            i = j
            prev = "re"
            continue
        m = IDENT.match(src, i)
        if m:
            word = m.group(0)
            yield ("id", word, line)
            prev = word
            i = m.end()
            continue
        if src.startswith("=>", i):
            yield ("p", "=>", line)
            prev = "=>"
            i += 2
            continue
        if c == "{":
            stack.append("{")
        elif c == "}":
            if stack and stack[-1] == "tpl":
                stack.pop()
                i, opened = scan_template(i + 1)
                if opened:
                    stack.append("tpl")
                    prev = "("
                else:
                    prev = "str"
                continue
            if stack:
                stack.pop()
        yield ("p", c, line)
        prev = c
        i += 1


def toplevel_awaits(src: str) -> list[int]:
    toks = list(tokens(src))
    found: list[int] = []
    braces: list[bool] = []  # True when that { opens a function body
    parens: list[int] = []  # token index of each open (
    paren_open_of: dict[int, int] = {}  # index of ) -> index of its (
    for k, (kind, text, line) in enumerate(toks):
        if kind == "p" and text == "(":
            parens.append(k)
        elif kind == "p" and text == ")":
            if parens:
                paren_open_of[k] = parens.pop()
        elif kind == "p" and text == "{":
            is_fn = False
            if k > 0:
                pk, pt, _ = toks[k - 1]
                if pt == "=>":
                    is_fn = True
                elif pt == ")" and (k - 1) in paren_open_of:
                    o = paren_open_of[k - 1]
                    before = toks[o - 1] if o > 0 else None
                    if before is not None:
                        bk, bt, _ = before
                        if bk == "id" and bt not in BLOCK_WORDS:
                            is_fn = True  # function name(...) {, method(...) {, function(...) {
                        elif bt == "*":
                            is_fn = True  # function* (...) {
            braces.append(is_fn)
        elif kind == "p" and text == "}":
            if braces:
                braces.pop()
        elif kind == "id" and text == "await":
            if not any(braces):
                found.append(line)
    return found


def main() -> int:
    with open(TARGET, encoding="utf-8") as fh:
        src = fh.read()
    failures: list[str] = []

    # Negative controls: the scanner must catch the shape that broke Dia, and pass a clean one.
    bad = "let t='';\ntry {\n  const r = await fetch('x');\n} catch {}\n"
    good = "let p=null;\nasync function g(){ return p ??= await fetch('x'); }\nconst f = async () => { await g(); };\n"
    if toplevel_awaits(bad) != [3]:
        failures.append(f"scanner missed a top-level await in a try block: {toplevel_awaits(bad)}")
    if toplevel_awaits(good):
        failures.append(f"scanner flagged awaits inside functions: {toplevel_awaits(good)}")

    lines = toplevel_awaits(src)
    if lines:
        failures.append(f"top-level await in extension/background.js at line(s) {lines}")

    if failures:
        for f in failures:
            print("FAIL:", f)
        print(f"RESULT: FAIL ({len(failures)})")
        return 1
    print("RESULT: PASS (no top-level await in extension/background.js)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
