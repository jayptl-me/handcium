#!/usr/bin/env python3
"""Live proof of the human pointer and the wheel, against the running extension.

Run on a machine that can reach the bridge (never the Mac for compute, but this
is a network client, so running it from the Mac is just I/O):

    python3 tests/live_pointer.py

It reloads the extension, opens tests/fixtures/pointer.html, and checks the two
things that were wrong or unproven on 2026-11-26:

1. A MOVE MUST NOT CLICK. The `mouse` command read `cmd.type`, which always
   holds the command name "mouse", so `type === 'move'` could never be true and
   every bare move fell through to a click. A hover would have become a press on
   a real site. This test fails against that code.
2. A MOVE MUST NOT BE A STRAIGHT LINE. The old path was one Input.dispatchMouse-
   Event at the destination. This checks a real path: many points, deviation
   from the chord, and a duration no teleport could have.

Exit code is 0 only when every check passes.
"""
import base64
import json
import pathlib
import re
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BRIDGE = "http://127.0.0.1:9777/request"
FIXTURE = ROOT / "tests" / "fixtures" / "pointer.html"

sys.path.insert(0, str(ROOT))          # bridge_command.py, the one transport rule
from bridge_command import bridge_opener  # noqa: E402

fails, notes = [], []


def check(ok, label, detail=""):
    (notes if ok else fails).append(f"{'PASS' if ok else 'FAIL'}  {label}{('  ' + detail) if detail else ''}")
    return ok


def token():
    p = ROOT / ".bridge-token"
    return p.read_text().strip() if p.exists() else ""


def call(cmd, timeout=60):
    body = json.dumps({"cmd": cmd, "timeout": timeout}).encode()
    req = urllib.request.Request(
        BRIDGE, data=body, headers={"content-type": "application/json", "x-bridge-token": token()}
    )
    with bridge_opener().open(req, timeout=timeout + 10) as r:
        return json.loads(r.read().decode())


def batch(cmds, timeout=120, tries=3):
    last = None
    for i in range(tries):
        d = call({"type": "batch", "cmds": cmds, "stopOnError": False}, timeout)
        if d.get("ok"):
            return d["result"]["steps"]
        last = d
        # The worker dozes after a reload; a refused batch is that, not a bug.
        if "timeout" in json.dumps(d).lower() or "not attached" in json.dumps(d).lower():
            time.sleep(10)
            try:
                wait_awake(tries=4)
            except SystemExit:
                pass
            continue
        break
    raise SystemExit(f"bridge refused the batch: {json.dumps(last)[:400]}")


def build_want(path=None):
    """The BUILD stamp of the extension file on disk, read when the probe runs.

    This was a literal - `2026-11-26T12:05-human-pointer` - and by 4 Dec 2026 that stamp had not
    been in the file for eight days and dozens of builds, so the probe could never pass: it ended
    at "reload the extension" every time, and the tempting repair is to type in whatever the bridge
    prints, which turns an identity check into a rubber stamp.

    Reading it from the file keeps the check's real meaning: the worker answering the bridge must
    be the code that is on disk. No line, or no file, is NOT RUN - never a pass.
    """
    src = pathlib.Path(path) if path else ROOT / "extension" / "background.js"
    try:
        text = src.read_text(encoding="utf-8", errors="replace")
    except OSError as exc:
        raise SystemExit(f"cannot read {src} for its build stamp ({exc}); NOT RUN") from None
    found = re.search(r"^const BUILD = '([^']+)';", text, re.M)
    if not found:
        raise SystemExit(f"{src} carries no `const BUILD = '...';` line, so there is no build to wait for; NOT RUN")
    return found.group(1)


def wait_awake(tries=14, gap=9):
    """Wait for a worker whose status carries the build stamp this file expects.

    A reload leaves the OLD worker answering for a while, so one answer is not
    enough: without the stamp the test can measure stale code and pass or fail
    for the wrong reason. (Bitten on 2026-11-26 during the negative control.)
    """
    want = build_want()          # read at call time: the file is the truth, not this module
    seen = None
    for _ in range(tries):
        try:
            d = call({"type": "status"}, 10)
            got = (d.get("result") or {}) if d.get("ok") else {}
            if got.get("build") == want:
                return True
            seen = got.get("build")
        except (urllib.error.URLError, urllib.error.HTTPError, TimeoutError, json.JSONDecodeError):
            pass
        time.sleep(gap)
    raise SystemExit(
        f"extension is not running build {want} (saw {seen!r}). "
        "Reload the extension in Dia, or check that the file on disk carries this stamp."
    )


def value_of(steps, kind):
    for s in steps:
        if s.get("type") == kind and s.get("ok"):
            return (s.get("result") or {}).get("value")
    return None


def main():
    # A reload is what puts a changed background.js into the worker.
    try:
        call({"type": "reload_extension"}, 30)
    except (urllib.error.URLError, TimeoutError):
        pass
    time.sleep(12)
    wait_awake()

    reset = "(function(){window.__pts.length=0;window.__wheel.length=0;window.__clicks.length=0;window.__t0=Date.now();return 1;})()"
    steps = batch(
        [
            {"type": "release"},
            {"type": "claim", "url": FIXTURE.as_uri(), "active": True},
            # 1. a bare move must not click
            {"type": "eval", "expression": reset},
            {"type": "mouse", "x": 200, "y": 450, "action": "move"},
            {"type": "eval", "expression": "window.__analyse()"},
            {"type": "mouse", "x": 200, "y": 450},
            # 2. the teleport switch still teleports, and still must not click
            {"type": "eval", "expression": reset},
            {"type": "mouse", "x": 900, "y": 600, "action": "move", "human": False},
            {"type": "eval", "expression": "window.__analyse()"},
            # 3. a click on a real control still lands on it
            {"type": "eval", "expression": reset},
            {"type": "click", "selector": "#a"},
            {"type": "eval", "expression": "window.__analyse()"},
            # 4. the wheel emits real wheel events
            {"type": "eval", "expression": reset},
            {"type": "scroll", "direction": "down", "px": 800},
            {"type": "eval", "expression": "window.__analyse()"},
            # 5. the old behaviour is still reachable, for the side-by-side
            {"type": "eval", "expression": reset},
            {"type": "scroll", "direction": "down", "px": 400, "human": False},
            {"type": "eval", "expression": "window.__analyse()"},
            {"type": "release"},
        ]
    )

    vals = [value_of([s], "eval") for s in steps if s.get("type") == "eval"]
    vals = [v for v in vals if isinstance(v, dict) and "maxDev" in v]
    if len(vals) < 4:
        raise SystemExit(f"fixture did not report back: {json.dumps([s.get('result') for s in steps])[:600]}")

    moved, teleported, clicked, wheeled, jumped = vals[:5]

    # A missing key must fail, never read as an empty list: the fixture once
    # omitted `clicks` on a short path and four checks passed for the wrong
    # reason (found 2026-11-26).
    for name, v in (("move", moved), ("teleport", teleported), ("click", clicked), ("wheel", wheeled), ("jump", jumped)):
        check("clicks" in v and "wheel" in v, f"{name} result reports clicks and wheel")

    # 1. the bug: a move must never produce a click
    check(moved.get("clicks") == [], "a bare move does not click", f"clicks={moved.get('clicks')}")
    # 2. the teleport switch is honest: exactly one point, zero clicks
    check(teleported.get("n") == 1, "human:false moves in a single point", f"points={teleported.get('n')}")
    check(teleported.get("clicks") == [], "human:false does not click either", f"clicks={teleported.get('clicks')}")
    # 3. a click on a control still lands on that control
    ids = [c.get("id") for c in (clicked.get("clicks") or [])]
    check(ids == ["a"], "click by selector lands on the control", f"landed on {ids}")
    # 4. the human path is a path: many points, off the chord, and it took time
    check(moved.get("n", 0) >= 8, "a human move emits many points", f"points={moved.get('n')}")
    check(moved.get("straight") is False, "a human move is not a straight line", f"off chord {moved.get('maxDev')}px")
    check((moved.get("ms") or 0) >= 150, "a human move takes human time", f"{moved.get('ms')}ms")
    check(moved.get("maxJump", 0) <= 160, "no single step is an impossible leap", f"biggest step {moved.get('maxJump')}px")
    # 5. the wheel is real wheel events, not a scrollTo
    check(wheeled.get("wheel", 0) >= 2, "scroll emits real wheel events", f"events={wheeled.get('wheel')}")
    check(wheeled.get("wheelSum", 0) > 0, "the wheel actually moves the page", f"sum={wheeled.get('wheelSum')}px")
    check(jumped.get("wheel", 0) == 0, "human:false scrolls without wheel events", f"events={jumped.get('wheel')}")

    print("\n".join(notes))
    if fails:
        print("\n".join(fails))
        print(f"\n{len(fails)} of {len(fails) + len(notes)} checks FAILED")
        return 1
    print(f"\nall {len(notes)} checks passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
