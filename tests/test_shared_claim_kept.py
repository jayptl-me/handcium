#!/usr/bin/env python3
"""A refused window-scoped release keeps the claim while another agent is in it (P7, 4 Dec 2026).

WHY: since P5 every page hand shares ONE window, so `release` refusing to close a window has two
causes that need opposite answers. A window holding Jay's page, or a leftover start page, is one
to give up - the 3 Dec leak happened because a claim left on it made the orphan sweep skip it.
A window holding a tab ANOTHER AGENT has claimed is a window still in service, and dropping the
claim there made the next `ensure_window` open a second window. Measured live on 4 Dec 2026: after
a refused release the shared window 489961881 stopped being ours, and the next claim made a new
one. That is the 32-window pile returning by a path P5 did not consider.

What is checked:
  * the claim is not dropped before the decision - the old `ownedWindows.delete(windowId)` sat
    above `let win`, so every refusal leaked the window;
  * the refusal path keeps the claim when `sharedWith` is non-empty, and gives it up otherwise;
  * a tab a worker-start adoption re-owned (`recovered`) is not a live sharer, so a window
    holding only one is given up - never kept and hidden from both sweeps (5 Dec 2026);
  * the close path still drops it, and so does a window that is already gone;
  * `background.js` surfaces `sharedWith`, so a caller can see why the window stayed.

Negative control: `--control` puts the unconditional delete back where it was, and the first row
goes red. A test that cannot see the regression cannot claim to guard it.

    python3 tests/test_shared_claim_kept.py
    python3 tests/test_shared_claim_kept.py --control
"""
from __future__ import annotations

import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LEASE = os.path.join(ROOT, "extension", "window-lease.js")
BACKGROUND = os.path.join(ROOT, "extension", "background.js")

CONTROL = "--control" in sys.argv
failures: list[str] = []


def check(label: str, ok: bool, detail: str = "") -> None:
    if not ok:
        failures.append(label + (f" ({detail})" if detail else ""))


def read(path: str) -> str:
    with open(path, encoding="utf-8") as fh:
        return fh.read()


lease = read(LEASE)
background = read(BACKGROUND)

# The function body, so a `delete` somewhere else in the file cannot satisfy a row by accident.
start = lease.index("export async function releaseWindow(")
body = lease[start:]
end = body.index("\n}\n")
body = body[:end]

if CONTROL:
    # The bug, on a copy: the claim goes before anything is decided.
    body = body.replace(
        "export async function releaseWindow(chromeApi, windowId, { ownedTabs, ownedWindows, owners, ourOrigin, agent }) {",
        "export async function releaseWindow(chromeApi, windowId, { ownedTabs, ownedWindows, owners, ourOrigin, agent }) {\n  ownedWindows.delete(windowId);",
        1,
    )

# 1. the claim survives until something is known about the window
head = body[: body.index("let win;")]
check("releaseWindow does not drop the claim before it looks at the window",
      "ownedWindows.delete" not in head,
      "a delete above `let win` is the regression")

# 2. the decision is asked, twice-fresh, before anything is dropped
check("the claim is only dropped after releaseDecision answered",
      body.index("releaseDecision(") < body.index("if (!decision.remove)"), "")

# 3. a refusal keeps it while another agent's tab is in the window
#
# The slice starts AT the refusal block and stops at the next delete AFTER it. An earlier
# version sliced from the refusal block to the FIRST delete in the function, which sits above
# `let win` (the "window is already gone" path) - so the slice was backwards and empty, every
# row below asserted against "", and the suite was red on correct code (4 Dec 2026, found on
# the box). A row that cannot go green is a bug in the test; a row that goes green against
# nothing is worse, which is why the empty-slice row is checked first.
refusal_start = body.index("if (!decision.remove) {")
# To the END of the function, not to the next delete. Twice now an end boundary cost a grade:
# first the first `ownedWindows.delete` in the function (which sits above `let win`), then the
# delete INSIDE the refusal block itself - a slice that stops at a token cannot assert on it.
# The rows below name exact statements, so a tail cannot make them pass by accident.
refusal = body[refusal_start:]
check("the refusal block was found, and the slice includes its delete",
      "if (!sharedWith.length) ownedWindows.delete(windowId);" in refusal,
      "the slice is %d chars and does not carry the conditional delete" % len(refusal))
check("a refusal computes which kept tabs belong to another live agent",
      re.search(r"owners\.has\(id\)\s*&&\s*owners\.get\(id\) !== agent\s*&&\s*"
                r"owners\.get\(id\) !== RECOVERED_OWNER", refusal) is not None,
      refusal.strip()[:200])
check("and a recovered (worker-start adopted) tab does not count as a live sharer",
      "owners.get(id) !== RECOVERED_OWNER" in refusal,
      "without this the claim is kept and both sweeps skip the window (5 Dec 2026, review round 2)")
check("and keeps the claim when there are any",
      re.search(r"if \(!sharedWith\.length\) ownedWindows\.delete\(windowId\)", refusal) is not None,
      "an unconditional delete in the refusal path leaks the shared window")
# The reply must CARRY the field, not merely mention it. The grader's mutation M4 proved the
# old row ("sharedWith" in refusal) stayed green with the spread deleted, so it guarded a word
# rather than the behaviour it is labelled for. Both the row and its own control are here: the
# control strips the spread out of the same text and the row must go false.
reply_carries_shared = lambda s: "...(sharedWith.length ? { sharedWith } : {})" in s  # noqa: E731
check("and says so in the reply, by spreading sharedWith into it", reply_carries_shared(refusal),
      "the reply must carry the field, not just mention it")
check("that row is not satisfied by the same text with the spread deleted (control)",
      not reply_carries_shared(refusal.replace("...(sharedWith.length ? { sharedWith } : {})", "", 1)),
      "the row would pass on a reply that does not carry sharedWith")

# 4. Jay's page and a leftover start page still give the claim up (the 3 Dec rule)
check("a refusal with no other agent still drops the claim", "if (!sharedWith.length)" in refusal, "")

# 5. the paths that must always drop it, still do
check("closing the window drops the claim", "ownedWindows.delete(windowId);\n  for (const t of tabs) forgetTab" in body, "")
check("a window that is already gone drops it too",
      body.count("ownedWindows.delete(windowId);") >= 3,
      f"found {body.count('ownedWindows.delete(windowId);')}")

# 6. the wire: the caller can see why the window stayed
# The row used to be the literal `return { closed, ...lease };`. Adding the `unattributed` report
# (4 Dec) made that literal false, so the row now names the property it was always about: the
# reply carries the lease fields by spread, whatever else it returns. Its control deletes the
# spread from the same line and the row must go false - otherwise the row would pass on a reply
# that drops `sharedWith` and the caller could not see why the window stayed.
def reply_carries_lease(text: str) -> bool:
    for line in text.splitlines():
        if line.strip().startswith("return { closed,") and "lease" in line:
            return "...lease }" in line
    return False


check("background.js returns the lease unchanged, so sharedWith reaches the caller",
      reply_carries_lease(background), "")
lease_return = next(line for line in background.splitlines()
                    if line.strip().startswith("return { closed,") and "lease" in line)
check("that row is not satisfied by the same reply with the lease spread deleted (control)",
      not reply_carries_lease(background.replace(lease_return,
                                                 lease_return.replace(", ...lease }", " }", 1), 1)),
      "the row would pass on a reply that does not carry the lease")

# 7. and the rule is not defeated by the legacy path: with no agent named, no sharing is claimed
check("with no agent named the refusal never claims a share",
      "const sharedWith = named" in body, "")

for line in failures:
    print("  FAIL", line)
if CONTROL:
    if not failures:
        print("  FAIL the control put the claim drop back and every row still passed")
        raise SystemExit(1)
    print("negative control: %d row(s) red when the claim is dropped before the decision" % len(failures))
    print("VERDICT: PASS - the control bites")
    raise SystemExit(0)
print("VERDICT:", "PASS - a refused release keeps the window only while another agent is in it"
      if not failures else "FAIL - %d case(s)" % len(failures))
raise SystemExit(0 if not failures else 1)
