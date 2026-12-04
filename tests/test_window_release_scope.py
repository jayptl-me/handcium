#!/usr/bin/env python3
"""The window release is scoped to the caller, and the wiring says so (pagehands P6, 4 Dec 2026).

WHY: `tests/window_lease.test.ts` holds the rule down with a fake browser. What it cannot see is
whether the extension actually tells the rule who is asking - a perfect predicate that is never
passed an agent is the same as no fix. That is a wiring fact, so it is read off the source here
(the same shape `test_no_toplevel_await.py` uses, and for the same reason: there is no importable
seam).

What is checked:
  * `background.js` hands `agent: cmd.agent` to `releaseWindow` - without it the release is
    legacy and closes a window another agent's page is in;
  * `window-lease.js` destructures `agent` in `releaseWindow`;
  * the shell-branch of `releaseDecision` asks `isShellYours` instead of trusting the URL, because
    another agent's just-claimed tab shows our own shell.html;
  * the legacy answer is still there for a caller that names nobody.

Negative control: `--control` removes `agent: cmd.agent` from a copy of the call and the first row
must go red. A test that cannot see the omission cannot claim to guard it.

    python3 tests/test_window_release_scope.py
    python3 tests/test_window_release_scope.py --control
"""
from __future__ import annotations

import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
BACKGROUND = os.path.join(ROOT, "extension", "background.js")
LEASE = os.path.join(ROOT, "extension", "window-lease.js")

CONTROL = "--control" in sys.argv
failures: list[str] = []


def check(label: str, ok: bool, detail: str = "") -> None:
    if not ok:
        failures.append(f"{label}" + (f" ({detail})" if detail else ""))


def read(path: str) -> str:
    with open(path, encoding="utf-8") as fh:
        return fh.read()


background = read(BACKGROUND)
lease = read(LEASE)

if CONTROL:
    # The bug, on a copy: the call is unchanged except that it never says who is asking.
    background = background.replace("agent: cmd.agent,", "")

# 1. the caller is named on the call itself
call = re.search(r"releaseWindow\(chrome,\s*cmd\.windowId,\s*\{(?P<obj>[^}]*)\}", background, re.S)
check("background.js calls releaseWindow with the window id", call is not None)
body = call.group("obj") if call else ""
check("and hands it the agent that is asking", "agent: cmd.agent" in body, body.strip()[:120])
check("and the owners map the predicate needs", "owners" in body, body.strip()[:120])

# 2. the callee takes it
sig = re.search(r"export async function releaseWindow\((?P<args>[^)]*)\)", lease, re.S)
check("releaseWindow exists", sig is not None)
args = sig.group("args") if sig else ""
check("releaseWindow takes the agent", re.search(r"\bagent\b", args) is not None, args[:160])

# 3. the shell branch asks about ownership instead of trusting the URL
branch = re.search(r"pageKind\(t\.url, ourOrigin\) === 'ours'\s*&&\s*isShellYours\(t\.id\)", lease)
check("a shell page is only a shell when it is the caller's", branch is not None)
check("the decision still skips a tab we own", re.search(r"if \(isOurs\(t\.id\)\) continue;", lease)
      is not None)
check("and still skips Dia's parked start page",
      re.search(r"if \(isDiaStartPage\(t\.url\)\) continue;", lease) is not None)

# 4. the legacy path survives for a caller that names nobody
check("the legacy answer is kept for a caller with no agent",
      re.search(r"if \(!named\) return true;", lease) is not None
      and re.search(r"const named = typeof agent === 'string' && agent !== '';", lease) is not None)

if CONTROL:
    if not failures:
        print("  FAIL the control removed the agent and every row still passed - this cannot fail")
        raise SystemExit(1)
    print(f"negative control: {len(failures)} row(s) red when the call stops naming the caller")
    print("VERDICT: PASS - the control bites")
    raise SystemExit(0)

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - the release names its caller, and a shell is only a shell if it is theirs"
      if not failures else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
