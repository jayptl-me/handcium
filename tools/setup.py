#!/usr/bin/env python3
"""One command from a fresh clone to a registered MCP server — and the one click that is left.

    python3 tools/setup.py              # do every scriptable step, then print what a human must do
    python3 tools/setup.py --check      # say what it would do, change nothing
    python3 tools/setup.py --replace    # repoint a dia entry that names another checkout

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

A harness file is written only when writing it cannot lose anything: an empty object, or an
object with no `mcpServers` (or no `mcp.servers`), is filled in with a backup beside it. A file
that is not JSON, whose top level is not an object, or whose server key holds something other
than an object, is refused and left byte-identical - that refusal is what the exit code 1 means.
A `dia` entry that already exists but names a different checkout is reported and left alone;
`--replace` is the one command that repoints it.

Stdlib only. Nothing here runs at server start.
"""
from __future__ import annotations

import argparse
import json
import os
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
TOOLS = ROOT / "tools"
EXT = ROOT / "extension"
SERVER = ROOT / "mcp_server.py"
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


def _strip_comments(text: str) -> str:
    """Read JSONC as its own readers do: drop both comment forms and a comma before `}` or `]`."""
    text = re.sub(r"/\*.*?\*/", "", text, flags=re.S)
    text = re.sub(r"(?m)^\s*//.*$", "", text)
    return re.sub(r",(\s*[}\]])", r"\1", text)


def _parse(text: str, fmt: str) -> object:
    if fmt == "json":
        return json.loads(text)
    if fmt == "jsonc":
        return json.loads(_strip_comments(text))
    import tomllib  # Python 3.11+, which main() already requires  # noqa: PLC0415

    return tomllib.loads(text)


def _unmergeable(path: pathlib.Path, fmt: str, parent: tuple[str, ...]) -> str | None:
    """Why this file cannot be merged into, or None when it can.

    The question is only ever "could this write lose something": a file that is not readable
    JSON, a top level that is not an object, or a key the entry would have to be merged into
    that holds a value of another type. An empty object, or an object without that key, costs
    nothing and is written - refusing there turned a successful install into exit 1.
    """
    try:
        text = path.read_text(encoding="utf-8", errors="replace")
    except OSError as exc:
        return f"cannot read it ({exc})"
    try:
        data = _parse(text, fmt)
    except (ValueError, TypeError) as exc:
        return f"it is not readable {fmt.upper()} ({exc})"
    if not isinstance(data, dict):
        return f"its top level is a {type(data).__name__}, not an object"
    node: object = data
    for key in parent:
        if not isinstance(node, dict) or key not in node:
            return None
        node = node[key]
        if not isinstance(node, dict):
            return (f'"{key}" holds a {type(node).__name__}, not an object, so there is nothing '
                    "safe to merge into")
    return None


def _find_dia(obj: object) -> dict | None:
    """Our entry, structurally: a `dia` object that carries a command (or a type)."""
    if isinstance(obj, dict):
        if obj.get("name") == "dia" and isinstance(obj.get("command"), (str, list)):
            return obj
        dia = obj.get("dia")
        if isinstance(dia, dict) and ("command" in dia or "type" in dia):
            return dia
        for value in obj.values():
            found = _find_dia(value)
            if found is not None:
                return found
    elif isinstance(obj, list):
        for value in obj:
            found = _find_dia(value)
            if found is not None:
                return found
    return None


def _dia_entry(path: pathlib.Path, fmt: str) -> dict | None:
    """The `dia` entry already in this file, as data, or None when there is none to read."""
    try:
        text = path.read_text(encoding="utf-8", errors="replace")
        data = _parse(text, fmt)
    except (OSError, ValueError, TypeError):
        return None
    return _find_dia(data)


def _entry_at(path: pathlib.Path, fmt: str, parent: tuple[str, ...]) -> dict | None:
    """The `dia` entry where the harness actually reads it, or None.

    `_dia_entry` searches the whole file, so a stray root-level `"dia"` counted as "already
    registered" while the harness - which reads `mcpServers.dia` - saw nothing. That read
    `RESULT: ok, 0 harness entry(ies) written` over an untouched file: the exact defect
    register.py:338 names, one layer up. This answer is path-exact.
    """
    try:
        data = _parse(path.read_text(encoding="utf-8", errors="replace"), fmt)
    except (OSError, ValueError, TypeError):
        return None
    node: object = data
    for key in parent:
        if not isinstance(node, dict):
            return None
        node = node.get(key)
    if not isinstance(node, dict):
        return None
    dia = node.get("dia")
    return dia if isinstance(dia, dict) and ("command" in dia or "type" in dia) else None


def _paths_in(entry: dict) -> list[str]:
    """Every path the entry names: the command (a string or a list) and the args."""
    out: list[str] = []
    cmd = entry.get("command")
    if isinstance(cmd, str):
        out.append(cmd)
    elif isinstance(cmd, list):
        out.extend(c for c in cmd if isinstance(c, str))
    args = entry.get("args")
    if isinstance(args, list):
        out.extend(a for a in args if isinstance(a, str))
    return out


def _points_here(entry: dict) -> bool:
    paths = _paths_in(entry)
    return str(PY) in paths and str(SERVER) in paths


def _other_path(entry: dict) -> str:
    """What to name in `already, but it points at ...`: the server path this entry names."""
    for path in _paths_in(entry):
        if os.path.basename(path) == "mcp_server.py":
            return path
    cmd = entry.get("command")
    if isinstance(cmd, str):
        return cmd
    return " ".join(_paths_in(entry)) or "another path"


def _insert(text: str, idx: int, body: str, indent: str) -> str:
    """Insert `body` just after the `{` at `idx - 1`, with no comma when that object is empty.

    `register.splice_json` always writes `"dia": {...},`; inside an empty `{}` that leaves
    `{...,}`, which JSONC accepts and JSON refuses, so the parse check turned a config with
    nothing in it to lose into a refusal.
    """
    if text[idx:].lstrip().startswith("}"):
        return text[:idx] + f"\n{indent}{body}" + text[idx:]
    return text[:idx] + f"\n{indent}{body}," + text[idx:]


def _splice_json(text: str, parent: tuple[str, ...], key: str, block: dict) -> str:
    """`register.splice_json`, plus the empty object and the missing inner key it gave up on."""
    body = json.dumps(block, separators=(",", ":"))
    if not parent:
        return _insert(text, text.index("{") + 1, f'"{key}": {body}', "  ")
    anchor = re.search(r'"%s"\s*:\s*\{' % re.escape(parent[-1]), text)
    if anchor:
        return _insert(text, anchor.end(), f'"{key}": {body}', "    ")
    node: dict = {key: block}
    for k in reversed(parent[1:]):
        node = {k: node}
    inner = json.dumps(node, separators=(",", ":"))[1:-1]
    root = re.search(r'"%s"\s*:\s*\{' % re.escape(parent[0]), text)
    if root:                       # the outer key is there, the rest of the chain is not
        return _insert(text, root.end(), inner, "    ")
    node = {key: block}
    for k in reversed(parent):
        node = {k: node}
    return _insert(text, text.index("{") + 1, json.dumps(node, separators=(",", ":"))[1:-1], "  ")


def _json_span(text: str) -> tuple[int, int] | None:
    """The `dia` object's offsets: the `{` after `"dia":` and its matching brace."""
    match = re.search(r'"dia"\s*:\s*\{', text)
    if not match:
        return None
    start = match.end() - 1
    depth = 0
    in_string = False
    escaped = False
    for i in range(start, len(text)):
        char = text[i]
        if in_string:
            if escaped:
                escaped = False
            elif char == "\\":
                escaped = True
            elif char == '"':
                in_string = False
            continue
        if char == '"':
            in_string = True
        elif char == "{":
            depth += 1
        elif char == "}":
            depth -= 1
            if depth == 0:
                return start, i + 1
    return None


def _toml_span(text: str) -> tuple[int, int] | None:
    """The `[mcp_servers.dia]` table's offsets: its header line to the next table."""
    match = re.search(r"(?m)^\s*\[mcp_servers\.dia\]\s*$", text)
    if not match:
        return None
    following = re.search(r"(?m)^\s*\[", text[match.end():])
    end = match.end() + following.start() if following else len(text)
    return match.start(), end


def _repoint(span: str, entry: dict) -> tuple[str, bool]:
    """Swap the interpreter and server paths inside one entry, and leave every other byte."""
    changed = False
    for old in _paths_in(entry):
        base = os.path.basename(old)
        if base in ("python", "python.exe", "python3"):
            new = str(PY)
        elif base == "mcp_server.py":
            new = str(SERVER)
        else:
            continue
        if old != new and json.dumps(old) in span:
            span = span.replace(json.dumps(old), json.dumps(new))
            changed = True
    return span, changed


def _plan(key: str) -> tuple[pathlib.Path, str, str]:
    """register.plan, with `_unmergeable` as the only refusal and `_splice_json` doing the edit."""
    import register as reg  # noqa: PLC0415  (deliberate: only needed here)

    path = reg.find(key)
    if path is None:
        raise SystemExit(f"no config file for {key}. Run {key} once so it writes its own config, "
                         "then retry this command.")
    _paths, fmt, parent, build, _proved, _note = reg.HARNESSES[key]
    reason = _unmergeable(path, fmt, parent)
    if reason:
        raise SystemExit(f"refusing: {reason}; nothing was written.")
    old = path.read_text(encoding="utf-8")
    new = (_splice_json(old, parent, "dia", build())
           if fmt in ("json", "jsonc")
           else reg.splice_toml(old, "dia", build(), array=(fmt == "toml-array")))
    if fmt == "json" and parent:
        # Migrate, not duplicate: a root-level `"dia"` written by an older register.py is
        # invisible to the harness, so it goes while the entry the harness reads is written.
        new, _removed = reg.strip_root_key(new, "dia")
    if new == old:
        return path, old, old
    reg.validate(fmt, new)
    return path, old, new


def _replace(key: str) -> tuple[pathlib.Path, str, str]:
    """Repoint the `dia` entry already in the file, and touch nothing else in it."""
    import register as reg  # noqa: PLC0415

    path = reg.find(key)
    if path is None:
        raise SystemExit(f"no config file for {key}. Run {key} once so it writes its own config, "
                         "then retry this command.")
    _paths, fmt, _parent, _build, _proved, _note = reg.HARNESSES[key]
    old = path.read_text(encoding="utf-8")
    span = _toml_span(old) if fmt.startswith("toml") else _json_span(old)
    if span is None:
        raise SystemExit("refusing: its dia entry is not in a shape this reader can place, so "
                         "nothing was written; edit that entry by hand.")
    start, end = span
    entry = _dia_entry(path, fmt) or {}
    body, changed = _repoint(old[start:end], entry)
    if not changed:
        raise SystemExit("refusing: no interpreter or mcp_server.py path inside the dia entry could "
                         "be identified, so nothing was written; edit that entry by hand.")
    new = old[:start] + body + old[end:]
    reg.validate(fmt, new)
    return path, old, new


def register(dry: bool, replace: bool) -> tuple[int, list[str], int, int, bool, list[str], int]:
    """Write the dia entry into every harness found here.

    Returns (written, names, refused, mismatched, found_any, skipped, already_wired). `found_any`
    is False when this machine has no harness config at all: then nothing could be wired, and the
    caller must not print the success line - a run that wrote nothing is not a run that did
    everything. `skipped` names the harnesses that WERE found and were not written because their
    shape is unproved (Cursor, Zed, Vibe): leaving those out of the report let an unproved-only
    machine read "RESULT: ok, 0 harness entry(ies) written" - a success line for a run that wired
    nothing. `already_wired` counts the ones that already hold the right entry, proved or not, so
    a machine that is genuinely wired still reads as success.

    A `dia` entry that is already here but names another checkout is counted, not rewritten: a
    moved folder is the one case where "already" is the dangerous answer, so it takes --replace.
    """
    sys.path.insert(0, str(TOOLS))
    import register as reg  # noqa: PLC0415  (deliberate: only needed here)

    reg.PY = PY
    reg.SERVER = SERVER
    found = [k for k in reg.HARNESSES if reg.find(k) is not None]
    if not found:
        say(3, "harness       none found on this machine - add one by hand, `register.py --list` shows the shapes")
        return 0, [], 0, 0, False, [], 0
    names: list[str] = []
    written = 0
    refused = 0
    mismatched = 0
    skipped: list[str] = []
    already_wired = 0
    for key in found:
        if key in ("hermes", "devin", "goose") or reg.HARNESSES[key][1] in ("cli", "none", "yaml"):
            continue
        path = reg.find(key)
        fmt = reg.HARNESSES[key][1]
        parent = reg.HARNESSES[key][2]
        entry = _entry_at(path, fmt, parent) if path is not None else None
        if not reg.HARNESSES[key][4]:     # unproved shape: never written automatically
            if entry is not None and _points_here(entry):
                # Written once with --force-unproved, and right. Saying "skipped" here told a
                # correctly wired machine its run had done nothing.
                already_wired += 1
                names.append(f"{key} (already, unproved shape)")
                continue
            skipped.append(key)
            print(f"              {key}: shape unproved ({reg.HARNESSES[key][5] or 'not run yet'}), "
                  "so nothing was written for it")
            print(f"              to write it anyway: {PY} tools/register.py --write {key} --force-unproved")
            continue
        if entry is not None and _points_here(entry):
            already_wired += 1
            names.append(f"{key} (already)")
            continue
        if entry is None and path is not None:
            stray = _dia_entry(path, fmt)
            if stray is not None:
                # A readable `dia` entry somewhere the harness does not read it (the root-level
                # "dia" register.py:338 migrates). Writing the one it does read is what makes the
                # harness work; "already" left Claude Code with nothing while the run read ok.
                print(f"              {key}: a `dia` entry sits where this harness does not read it; "
                      "writing the one it does read, and not duplicating the stray one")
            elif reg.already(path):
                # It holds an entry this reader cannot parse. A second one would duplicate the key,
                # which is a lost setting in every reader that keeps the last one.
                refused += 1
                names.append(f"{key} (refused)")
                print(f"              {key}: refusing: it already holds a dia entry that cannot be read, "
                      "and a second one would duplicate it; nothing was written.")
                continue
        if entry is not None and not replace:
            mismatched += 1
            other = _other_path(entry)
            names.append(f"{key} (already, but it points at {other})")
            print(f"              {key}: already registered, but it points at {other}")
            print("              to point it here instead: python3 tools/setup.py --replace")
            continue
        if dry:
            names.append(f"{key} (would {'repoint' if entry is not None else 'write'})")
            continue
        try:
            p, old, new = _replace(key) if entry is not None else _plan(key)
            if old != new:
                reg.write_with_backup(p, new)
                written += 1
                names.append(f"{key} (repointed)" if entry is not None else key)
        except (SystemExit, ValueError) as exc:
            refused += 1
            names.append(f"{key} (refused)")
            print(f"              {key}: {exc}")
    say(3, "harness       " + (", ".join(names) if names else "nothing to change"))
    return written, names, refused, mismatched, True, skipped, already_wired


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
    ap.add_argument("--replace", action="store_true",
                    help="repoint a dia entry that names another checkout (never done without this)")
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
    written, names, refused, mismatched, found_any, skipped, already_wired = register(a.check, a.replace)
    bridge_state(a.check)
    if not found_any:
        print("\nRESULT: nothing wired - this machine has no harness config, so no entry was written; "
              "`python3 tools/register.py --list` shows the shapes, add one and run this again")
        return 0
    # A dry run reports what WOULD happen, so "(would write)" counts as wired: a machine with a
    # proved harness beside an unproved one read "nothing was wired" directly under the line
    # naming the entry it would write, and blamed the wrong harness.
    would = sum(1 for n in names if n.endswith("(would write)") or n.endswith("(would repoint)"))
    wired = written + already_wired + would
    if skipped and not wired and not refused and not mismatched:
        fate = "would be written" if a.check else "was wired"
        print(f"\nRESULT: 0 written - the harness(es) here ({', '.join(skipped)}) were found, but their "
              f"shape is unproved, so nothing {fate}")
        print(f"        write one anyway: {PY} tools/register.py --write {skipped[0]} --force-unproved")
        return 0
    if not refused and not mismatched:
        human_step()
    if refused:
        print(f"\nRESULT: {written} written, {refused} refused and left untouched (see above)")
    if mismatched:
        print(("\n" if not refused else "") +
              f"RESULT: {written} written, {mismatched} already registered at another path "
              "- repoint with: python3 tools/setup.py --replace")
    if refused or mismatched:
        return 1
    print(f"\nRESULT: {'checked only, nothing changed' if a.check else f'ok, {written} harness entry(ies) written'}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
