#!/usr/bin/env python3
"""One command from a fresh clone to a registered MCP server — and the one click that is left.

    python3 tools/setup.py              # do every scriptable step, then print what a human must do
    python3 tools/setup.py --check      # say what it would do, change nothing

What it does, in order, skipping each step that is already done:

  1. a virtualenv at `.venv` (`.venv\\Scripts\\python.exe` on Windows) — the interpreter every
     harness entry must name, and the one a bare `pip install` never reaches;
  2. FastMCP into it, from `requirements.txt`;
  3. the bridge token, through `tools/rotate-token.py --apply` — both files, `0600`, value never printed;
  4. the `dia` entry in every harness found on this machine, through `tools/register.py`
     (backup first, parse-check before replacing, refuses an interpreter that cannot import fastmcp).

Then it stops and tells you the one thing a script must not do for you: load the extension in the
browser, because that is a click inside the app.

It is idempotent: run it twice and the second run does nothing. It never prints a secret, never
overwrites an existing `.venv`, and never replaces a harness file that would stop parsing.

Stdlib only. Nothing here runs at server start.
"""
from __future__ import annotations

import argparse
import os
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
TOOLS = ROOT / "tools"
EXT = ROOT / "extension"
VENV = ROOT / ".venv"
PY = VENV / ("Scripts/python.exe" if os.name == "nt" else "bin/python")
TOTAL = 4
HEX48 = re.compile(r"[0-9a-f]{48}")


def say(n: int, text: str) -> None:
    print(f"[{n}/{TOTAL}] {text}", flush=True)


def run(cmd: list[str], **kw) -> int:
    return subprocess.run(cmd, **kw).returncode


def has_fastmcp(python: pathlib.Path) -> bool:
    try:
        return run([str(python), "-c", "import fastmcp"],
                   capture_output=True, timeout=120) == 0
    except Exception:  # noqa: BLE001
        return False


def make_venv(dry: bool) -> bool:
    if has_fastmcp(PY):
        say(1, f"venv          already there: {PY}")
        return True
    if dry:
        say(1, f"venv          would create {VENV} and install requirements.txt")
        return True
    if not PY.is_file():
        say(1, f"venv          creating {VENV}")
        if run([sys.executable, "-m", "venv", str(VENV)]) != 0:
            print("              FAILED to create the venv - is `venv` available for this python?")
            return False
    say(1, f"venv          installing requirements.txt into {PY}")
    ok = run([str(PY), "-m", "pip", "install", "--quiet", "-r",
              str(ROOT / "requirements.txt")]) == 0 and has_fastmcp(PY)
    if not ok:
        print("              FAILED: FastMCP did not import after the install")
        return False
    return True


def token_state() -> str:
    """`ok` only when both files hold the same 48-hex value that `rotate-token.py` writes.

    The bridge reads `.bridge-token`, the extension reads `extension/bridge-token.txt`, and a
    missing one reads as blank: a stub or a half pair is a permanent 403, not a token.
    """
    repo, ext = ROOT / ".bridge-token", EXT / "bridge-token.txt"
    values = []
    for path in (repo, ext):
        try:
            values.append(path.read_text(encoding="utf-8").strip())
        except OSError:
            values.append("")
    if values[0] == values[1] and HEX48.fullmatch(values[0]):
        return "ok"
    return "missing" if not any(values) else "bad"


def make_token(dry: bool) -> bool:
    state = token_state()
    if state == "ok":
        say(2, "token         already there (both files, the same 48-hex value)")
        return True
    why = "no token yet" if state == "missing" else "a stub or a mismatched pair"
    if dry:
        say(2, f"token         {why}: would create both copies "
               "(.bridge-token and extension/bridge-token.txt)")
        return True
    say(2, f"token         {why}: writing both copies (value never printed)")
    rc = run([str(PY), str(TOOLS / "rotate-token.py"), "--apply"])
    if rc != 0 or token_state() != "ok":
        print("              FAILED to create the token")
        return False
    return True


def register(dry: bool) -> tuple[int, list[str], int]:
    """Write the dia entry into every harness found here. Returns (written, names, refused)."""
    sys.path.insert(0, str(TOOLS))
    import register as reg  # noqa: PLC0415  (deliberate: only needed here)

    reg.PY = PY
    found = [k for k in reg.HARNESSES if reg.find(k) is not None]
    if not found:
        say(3, "harness       none found on this machine - add one by hand, `register.py --list` shows the shapes")
        return 0, [], 0
    names: list[str] = []
    written = 0
    refused = 0
    for key in found:
        if key in ("hermes", "devin", "goose") or reg.HARNESSES[key][1] in ("cli", "none", "yaml"):
            continue
        if not reg.HARNESSES[key][4]:     # unproved shape: never written automatically
            continue
        path = reg.find(key)
        if path is not None and reg.already(path):
            names.append(f"{key} (already)")
            continue
        if dry:
            names.append(f"{key} (would write)")
            continue
        try:
            p, old, new = reg.plan(key)
            if old != new:
                reg.write_with_backup(p, new)
                written += 1
                names.append(key)
        except (SystemExit, ValueError) as exc:
            refused += 1
            names.append(f"{key} (refused)")
            print(f"              {key}: {exc}")
    say(3, "harness       " + (", ".join(names) if names else "nothing to change"))
    return written, names, refused


def bridge_state(dry: bool) -> None:
    if dry:
        say(4, "bridge        would report health")
        return
    import json
    import urllib.request
    try:
        with urllib.request.urlopen("http://127.0.0.1:9777/health", timeout=4) as r:
            h = json.loads(r.read().decode())
        ago = h.get("last_poll_seconds_ago")
        when = f"last poll {ago:.0f}s ago" if isinstance(ago, (int, float)) else "no poll since start"
        state = "polling" if h.get("pollers") else f"parked ({when})"
        say(4, f"bridge        up, extension {state}")
    except Exception:  # noqa: BLE001
        say(4, "bridge        not running yet (it starts on first tool call, or: "
               f"{PY} {TOOLS / 'bridge.py'} serve)")


def human_step() -> None:
    ext = ROOT / "extension"
    print()
    print("Done. Two things are yours to do, because a script cannot click inside an app:")
    print()
    print(f"  1. Open your browser's extensions page (chrome://extensions), turn on Developer mode,")
    print(f"     click Load unpacked, and choose:  {ext}")
    print("  2. Say `dia_status` (or `python3 tools/register.py --doctor`) in a new agent session.")
    print()
    print("If you made the token just now and the extension was already loaded, press Reload on its card.")


def main() -> int:
    ap = argparse.ArgumentParser(prog="setup.py", description="One command to a registered dia server.")
    ap.add_argument("--check", action="store_true", help="say what would happen; change nothing")
    a = ap.parse_args()

    if sys.version_info < (3, 11):
        print(f"this python is {sys.version.split()[0]}; 3.11 or newer is needed for the TOML check.")
        print("Run it with a newer python, or your harness's own python.")
        return 2

    print(f"repo {ROOT}\npython under test {PY}\n")
    if not make_venv(a.check):
        return 1
    if not make_token(a.check):
        return 1
    written, names, refused = register(a.check)
    bridge_state(a.check)
    human_step()
    if refused:
        print(f"\nRESULT: {written} written, {refused} refused and left untouched (see above)")
        return 1
    print(f"\nRESULT: {'checked only, nothing changed' if a.check else f'ok, {written} harness entry(ies) written'}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
