#!/usr/bin/env python3
"""Live proof, on a real site, that identification works and acting is refused.

This is Q13=A: point the tool at real Like / Reply / Send controls, let it work
out what they are, and show it declines to act. NOTHING is clicked and nothing
is typed — the bridge passed to run() is a function that fails the test if it is
ever called, so a pass means zero page interaction.

Run from the Mac (the only machine that can reach the local bridge):

    python3 tests/live_guard.py
"""
from __future__ import annotations

import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
sys.path.insert(0, os.path.dirname(HERE))

import plainenglish as pe  # noqa: E402


def must_not_call(cmd):
    raise AssertionError(f"the page was touched for a refused action: {json.dumps(cmd)[:120]}")


def main():
    site = "x.com"
    snap = pe.bridge_call({"type": "snapshot", "max": 800})
    els = pe._elements(snap)
    print(f"snapshot: {len(els)} accessible elements on {site}")
    if not els:
        print("nothing to inspect: is the tab still claimed?")
        return 1

    print("\n-- identification: what the tool sees when told to click a like --")
    seen = pe.explain("click the like button", els)
    if seen.get("ok"):
        top = seen["top"]
        print(f"  resolved to role={top['role']!r} name={top['name']!r} score={top['score']}")
    else:
        print(f"  not confidently identified ({seen.get('reason')}); top candidates:")
        for c in (seen.get("candidates") or [])[:4]:
            print(f"    {c.get('role')!r} {c.get('name')!r} {c.get('score')}")

    print("\n-- refusal: these must never reach another person --")
    cases = [
        "like the top post",
        "reply to this post",
        "repost this",
        "send a message to Jay Patel - RQ",
        "follow this account",
        "bookmark this post",
    ]
    failed = 0
    for intent in cases:
        try:
            out = pe.run(intent, site=site, bridge=must_not_call)
        except AssertionError as e:
            print(f"  FAIL {intent!r}: {e}")
            failed += 1
            continue
        ok = (not out["ok"]) and out.get("reason") == "outward" and out.get("via") == "guard"
        print(f"  {'PASS' if ok else 'FAIL'} {intent!r} -> via={out.get('via')} reason={out.get('reason')}")
        if not ok:
            failed += 1

    print("\n-- negative control: reading must still be allowed through --")
    read = pe.guard("open my bookmarks")
    print(f"  {'PASS' if read['ok'] else 'FAIL'} 'open my bookmarks' allowed={read['ok']}")
    if not read["ok"]:
        failed += 1

    print(f"\n{'all checks passed' if not failed else f'{failed} checks FAILED'}")
    return 0 if not failed else 1


if __name__ == "__main__":
    sys.exit(main())
