#!/usr/bin/env python3
"""Register this dia MCP server in the harnesses installed on this machine.

One command instead of a hand edit per harness, in a different format each time.

    python3 tools/register.py --list              # what each harness needs, and its shape
    python3 tools/register.py --check             # which harnesses are found here, and whether dia is in them
    python3 tools/register.py --doctor            # bridge / extension / interpreter, in plain words
    python3 tools/register.py --write codex       # add the entry, with a backup and a parse check
    python3 tools/register.py --write-all         # every harness found, proved ones only
    python3 tools/register.py --write zed --force-unproved
    python3 tools/register.py --write codex --dry-run

Rules this file keeps, because breaking them breaks somebody's config:
  * a file is replaced only if the result still parses (JSON / JSONC / TOML checked before writing);
  * the original is copied beside itself first, one backup per run, and the write is atomic;
  * it never reformats: entries are spliced textually, so JSONC comments survive and a
    190 KB single-line file stays a single line;
  * it never prints a secret: every line it echoes goes through `mask()`;
  * it refuses to write an entry whose interpreter cannot `import fastmcp` - the exact mistake a
    stranger makes by following an install line that names a different python.

Stdlib only. Nothing here is imported by the server.
"""
from __future__ import annotations

import argparse
import difflib
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import time

ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))  # bridge_command.py sits at the repo root, beside mcp_server.py
from bridge_command import poll_diagnosis  # noqa: E402
SERVER = ROOT / "mcp_server.py"
HOME = pathlib.Path.home()

# The interpreter that has FastMCP. Prefer the checkout's own virtualenv, because that is the one
# every existing config points at; otherwise the one running this file. Never resolved through
# symlinks: a venv's python is a symlink to a base interpreter that cannot see the venv's packages.
PY = pathlib.Path(sys.executable)

SECRET = re.compile(r"(token|key|secret|password|auth|cookie|bearer)", re.I)


def _imports_fastmcp(python: pathlib.Path) -> bool:
    try:
        return subprocess.run([str(python), "-c", "import fastmcp"], capture_output=True,
                              timeout=60).returncode == 0
    except Exception:  # noqa: BLE001
        return False


def pick_interpreter() -> pathlib.Path:
    """The project venv if it works, else this interpreter. Cached after the first call."""
    global PY  # noqa: PLW0603
    if getattr(pick_interpreter, "_done", False):
        return PY
    for cand in (ROOT / ".venv/bin/python", ROOT / ".venv/Scripts/python.exe",
                 pathlib.Path(sys.executable)):
        if cand.is_file() and _imports_fastmcp(cand):
            PY = cand
            break
    pick_interpreter._done = True  # type: ignore[attr-defined]
    return PY


def mask(text: str) -> str:
    """A secret's value becomes [REDACTED]; its key stays, so the shape is still readable."""
    def repl(m: re.Match[str]) -> str:
        return m.group(0) if not SECRET.search(m.group(1)) else f'"{m.group(1)}": "[REDACTED]"'
    return re.sub(r'"([^"]{1,40})"\s*:\s*"(?:[^"\\]|\\.){6,}"', repl, text)


def _block_stdio() -> dict:
    return {"type": "stdio", "command": str(PY), "args": [str(SERVER)]}


def _block_opencode() -> dict:
    return {"type": "local", "command": [str(PY), str(SERVER)]}


def _block_codex() -> dict:
    return {"command": str(PY), "args": [str(SERVER)]}


def _block_zed() -> dict:
    return {"command": {"path": str(PY), "args": [str(SERVER)]}}


# The path Claude Code actually reads. 2.1.335 reads `mcpServers.dia` in the user-scope config
# (~/.claude.json), so a `"dia"` at the root's own level is invisible to it: measured on a
# Linux build box, 3 Dec 2026, "No MCP servers configured" with the root key sitting right there -
# and `--check` said "dia present" because it found the key the writer had just made. Named here so the table
# below reads as where each harness looks, not as another empty tuple.
CLAUDE_USER_PARENT: tuple[str, ...] = ("mcpServers",)

# name -> (paths tried in order, format, parent key chain, block builder, proved, note)
HARNESSES: dict[str, tuple] = {
    "opencode": ([HOME / ".config/opencode/opencode.jsonc"], "jsonc", ("mcp", "servers"),
                 _block_opencode, True, ""),
    "kilo": ([HOME / ".config/kilo/kilo.jsonc"], "jsonc", ("mcp",),
             _block_opencode, True, ""),
    "codex": ([HOME / ".codex/config.toml"], "toml", ("mcp_servers",),
              _block_codex, True, ""),
    "claude": ([HOME / ".claude.json"], "json", CLAUDE_USER_PARENT,
               _block_stdio, True, "Claude Code; the file is large and one line - spliced, never re-serialised"),
    "antigravity": ([HOME / ".gemini/config/mcp_config.json",
                     HOME / ".gemini/antigravity/mcp_config.json"], "json", ("mcpServers",),
                    _block_stdio, True, "the central file is the documented one; the app copy is written too"),
    "hermes": ([], "cli", (), None, True,
               "delegate: `hermes mcp add dia --command <python> --args <server>` asks which tools to enable"),
    "zed": ([HOME / ".config/zed/settings.json"], "json", ("context_servers",),
            _block_zed, False, "nests command as {path,args} - read from Zed's docs, not yet run"),
    "vibe": ([HOME / ".vibe/config.toml"], "toml-array", ("mcp_servers",),
             _block_codex, False, "[[mcp_servers]] table array with name = \"dia\""),
    "cursor": ([HOME / ".cursor/mcp.json"], "json", ("mcpServers",),
               _block_stdio, False, ""),
    "sixth": ([HOME / ".config/sixth/mcp_config.json"], "json", ("mcpServers",),
              _block_stdio, False, ""),
    "muse": ([HOME / ".config/muse/settings.json"], "json", ("mcpServers",),
             _block_stdio, False, "entries carry a mode; the stdio mode's keys are unconfirmed"),
    "claude-desktop": ([HOME / "Library/Application Support/Claude/claude_desktop_config.json"],
                       "json", ("mcpServers",), _block_stdio, False, ""),
    "devin": ([], "none", (), None, False, "remote-oriented; a local command from Devin's side is unproved"),
    "goose": ([], "yaml", (), None, False, "no stdlib YAML; use goose's own extension command"),
}


# ---------------------------------------------------------------- files

def find(key: str) -> pathlib.Path | None:
    paths, fmt, _parent, _build, _proved, _note = HARNESSES[key]
    if fmt in ("cli", "none", "yaml"):
        return None
    for p in paths:
        if p.exists():
            return p
    return None


def splice_json(text: str, parent: tuple[str, ...], key: str, block: dict) -> str:
    """Insert one entry after the opening brace of the parent object, textually."""
    if not parent:
        head = text.lstrip()
        idx = text.index("{") + 1
        body = json.dumps(block, separators=(",", ":"))
        return text[:idx] + f'\n  "{key}": {body},' + text[idx:]
    anchor = re.search(r'"%s"\s*:\s*\{' % re.escape(parent[-1]), text)
    if not anchor:
        # The chain is not there yet. Create it at the root as one line, so nothing else in the file
        # is touched - but only when the first key is absent, or we would write a duplicate key.
        if re.search(r'"%s"\s*:' % re.escape(parent[0]), text):
            chain = "".join(f'"{k}": {{ ' for k in parent) + " }" * len(parent)
            raise SystemExit(
                f'refusing: the file has a "{parent[0]}" entry but no "{parent[-1]}" inside it. '
                f'Add this and run again:  {chain}')
        node: dict = {key: block}
        for k in reversed(parent):
            node = {k: node}
        idx = text.index("{") + 1
        body = json.dumps(node, separators=(",", ":"))
        return text[:idx] + f'\n  {body[1:-1]},' + text[idx:]
    body = json.dumps(block, separators=(",", ":"))
    return text[:anchor.end()] + f'\n    "{key}": {body},' + text[anchor.end():]


def _json_string_end(text: str, i: int) -> int:
    """Index just past the closing quote of a JSON string starting at `i`."""
    i += 1
    while i < len(text):
        if text[i] == "\\":
            i += 2
            continue
        if text[i] == '"':
            return i + 1
        i += 1
    raise SystemExit("refusing: an unterminated string in the config; nothing was written.")


def _json_value_end(text: str, start: int) -> int:
    """Index just past the JSON value that begins at `start`, whatever its shape."""
    if text[start] in "{[":
        depth = 0
        i = start
        while i < len(text):
            ch = text[i]
            if ch == '"':
                i = _json_string_end(text, i)
                continue
            if ch in "{[":
                depth += 1
            elif ch in "}]":
                depth -= 1
                if depth == 0:
                    return i + 1
            i += 1
        raise SystemExit("refusing: an unbalanced object in the config; nothing was written.")
    if text[start] == '"':
        return _json_string_end(text, start)
    i = start
    while i < len(text) and text[i] not in ",}]":
        i += 1
    while i > start and text[i - 1] in " \t\r\n":
        i -= 1
    return i


def root_key_span(text: str, key: str) -> tuple[int, int] | None:
    """The span of `key` **at the root object's own level**, or None.

    A scan, not a text search: `"dia":` inside a nested object or a comment is not the root
    entry, and a check that cannot tell them apart is how a config at the wrong path passed.
    """
    depth = 0
    i = 0
    while i < len(text):
        c = text[i]
        if c == '"':
            end = _json_string_end(text, i)
            if depth == 1:
                j = end
                while j < len(text) and text[j] in " \t\r\n":
                    j += 1
                if j < len(text) and text[j] == ":" and json.loads(text[i:end]) == key:
                    v = j + 1
                    while v < len(text) and text[v] in " \t\r\n":
                        v += 1
                    return i, _json_value_end(text, v)
            i = end
            continue
        if c in "{[":
            depth += 1
        elif c in "}]":
            depth -= 1
        i += 1
    return None


def strip_root_key(text: str, key: str) -> tuple[str, bool]:
    """Remove one root-level key textually; every other byte stays as it was.

    An older register.py wrote `"dia"` here for Claude Code. Leaving it would mean two entries,
    one of them dead, so the write migrates: the stray key goes, and the file is otherwise copied
    byte for byte (the same reason splice_json never re-serialises).
    """
    span = root_key_span(text, key)
    if span is None:
        return text, False
    start, end = span
    j = end
    while j < len(text) and text[j] in " \t\r\n":
        j += 1
    if j < len(text) and text[j] == ",":
        return text[:start] + text[j + 1:], True
    k = start - 1
    while k >= 0 and text[k] in " \t\r\n":
        k -= 1
    if k >= 0 and text[k] == ",":
        return text[:k] + text[end:], True
    return text[:start] + text[end:], True


def splice_toml(text: str, key: str, block: dict, array: bool = False) -> str:
    stamp = time.strftime("%Y-%m-%d %H:%M")
    if array:
        head = f'\n# dia - written by tools/register.py, {stamp}\n[[mcp_servers]]\nname = "{key}"\n'
    else:
        head = f'\n# dia - written by tools/register.py, {stamp}\n[mcp_servers.{key}]\n'
    scalars = "".join(f"{k} = {json.dumps(v)}\n" for k, v in block.items() if not isinstance(v, list))
    lists = "".join(f"{k} = {json.dumps(v)}\n" for k, v in block.items() if isinstance(v, list))
    return text.rstrip("\n") + "\n" + head + scalars + lists


def validate(fmt: str, text: str) -> None:
    if fmt == "json":
        try:
            json.loads(text)
        except ValueError as exc:
            raise SystemExit(f"refusing: the file would not parse after the edit ({exc}); "
                             "nothing was written.") from None
    elif fmt == "jsonc":
        stripped = re.sub(r"(?m)^\s*//.*$", "", text)
        stripped = re.sub(r"/\*.*?\*/", "", stripped, flags=re.S)
        try:
            json.loads(re.sub(r",(\s*[}\]])", r"\1", stripped))
        except ValueError as exc:
            raise SystemExit(f"refusing: the file would not parse after the edit ({exc}); "
                             "nothing was written.") from None
    elif fmt in ("toml", "toml-array"):
        try:
            import tomllib  # Python 3.11+
        except ModuleNotFoundError:
            try:
                import tomli as tomllib  # type: ignore[no-redef]
            except ModuleNotFoundError:
                raise SystemExit(
                    "refusing: this python has no TOML reader, so the result cannot be checked. "
                    "Run it with the project venv (.venv/bin/python, 3.11+).")
        try:
            tomllib.loads(text)
        except Exception as exc:  # noqa: BLE001 - any TOML error means: do not write
            raise SystemExit(f"refusing: the file would not parse after the edit ({exc}); "
                             "nothing was written.") from None
    else:
        raise SystemExit(f"refusing: cannot verify a {fmt} file")


def plan(key: str) -> tuple[pathlib.Path, str, str]:
    path = find(key)
    if path is None:
        # find() only accepts a file that already exists, so the real question is "has this
        # harness written its config yet?" - not "is it installed?". Say where we looked and
        # what creates it; the writer must never invent a config for a harness that is not here.
        looked = " or ".join(str(p) for p in HARNESSES[key][0])
        raise SystemExit(
            f"no config file at {looked}. Run {key} once so it writes its own config, "
            f"then retry this command.")
    _paths, fmt, parent, build, _proved, _note = HARNESSES[key]
    old = path.read_text(encoding="utf-8")
    new = (splice_json(old, parent, "dia", build())
           if fmt in ("json", "jsonc")
           else splice_toml(old, "dia", build(), array=(fmt == "toml-array")))
    if fmt == "json" and parent:
        # Migrate, not duplicate: a root-level "dia" written by an older register.py is invisible
        # to the harness, so it is removed while the correct entry is written.
        new, _removed = strip_root_key(new, "dia")
    if new == old:
        return path, old, old
    validate(fmt, new)
    return path, old, new


def write_with_backup(path: pathlib.Path, new: str) -> pathlib.Path:
    bak = path.with_name(f"{path.name}.bak-dia-{time.strftime('%Y%m%d-%H%M')}")
    if bak.exists():
        bak = path.with_name(f"{path.name}.bak-dia-{time.strftime('%Y%m%d-%H%M%S')}")
    shutil.copy2(path, bak)
    tmp = path.with_name(f".{path.name}.tmp-{os.getpid()}")
    tmp.write_text(new, encoding="utf-8")
    shutil.copymode(path, tmp)
    os.replace(tmp, path)
    return bak


# ---------------------------------------------------------------- checks

def verify() -> list[str]:
    problems: list[str] = []
    if not SERVER.is_file():
        problems.append(f"{SERVER} is missing - this is not a dia-mcp checkout")
    pick_interpreter()
    if not PY.is_file():
        problems.append(f"the interpreter {PY} is missing")
    if not _imports_fastmcp(PY):
        problems.append(f"{PY} cannot import fastmcp - run: {PY} -m pip install -r requirements.txt")
    return problems


_NOTED_NO_TOML = False


def _note_no_toml() -> None:
    """A 3.9 python can still read a TOML entry, but only as text. Say it once, never silently."""
    global _NOTED_NO_TOML
    if not _NOTED_NO_TOML:
        _NOTED_NO_TOML = True
        sys.stderr.write(
            "note: this python has no TOML reader, so TOML harnesses are checked as text only. "
            "For a full check run it with the project venv: .venv/bin/python tools/register.py --check\n")


def _has_dia_json(obj: object) -> bool:
    """Our entry, structurally: a `dia` mapping that carries a `command`."""
    if not isinstance(obj, dict):
        return False
    dia = obj.get("dia")
    if isinstance(dia, dict) and "command" in dia:
        return True
    for v in obj.values():                       # under mcp -> servers -> dia, etc.
        if isinstance(v, dict) and _has_dia_json(v):
            return True
    return False


def _has_dia_at(obj: object, parent: tuple[str, ...]) -> bool:
    """Our entry at exactly the path the harness reads, not anywhere else in the file.

    This is the guard the defect needed: a root-level `"dia"` parses fine and `_has_dia_json`
    finds it, so the check confirmed the mistake. Claude Code reads `mcpServers.dia`.
    """
    node = obj
    for k in parent:
        if not isinstance(node, dict):
            return False
        node = node.get(k)
    if not isinstance(node, dict):
        return False
    dia = node.get("dia")
    return isinstance(dia, dict) and "command" in dia


def already(path: pathlib.Path, parent: tuple[str, ...] | None = None) -> bool:
    """True only when the dia entry is really there and the file still parses.

    The first version of this searched for the text `"dia":` anywhere, so a config whose value was
    `"dia": BROKEN` reported "already present" and setup.py walked away from a file it should have
    refused. A guard that answers "done" for an unreadable file is worse than no guard.

    `parent` is the chain the harness actually reads. Pass it (as `--check`, `--doctor` and the
    writer do) and the answer is exact - so a root-level `"dia"` no longer counts. Leave it out
    and the old any-depth search runs, which is what a caller without a harness key gets.
    """
    try:
        text = path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return False
    try:
        if text.lstrip().startswith("{"):
            stripped = re.sub(r"(?m)^\s*//.*$", "", text)
            stripped = re.sub(r"/\*.*?\*/", "", stripped, flags=re.S)
            obj = json.loads(re.sub(r",(\s*[}\]])", r"\1", stripped))
            return _has_dia_at(obj, parent) if parent is not None else _has_dia_json(obj)
        if re.search(r"(?m)^\[\[?mcp_servers", text):
            try:
                import tomllib  # Python 3.11+
            except ModuleNotFoundError:
                try:
                    import tomli as tomllib  # type: ignore[no-redef]
                except ModuleNotFoundError:
                    # No TOML reader (a 3.9 python): read the block as text and say so once.
                    _note_no_toml()
                    block = re.search(r"(?ms)^\[\[?mcp_servers[.\]]*dia[^\n]*\n(.*?)(?=^\[|\Z)", text)
                    return bool(block and re.search(r"(?m)^\s*command\s*=", block.group(1)))
            data = tomllib.loads(text)
            servers = data.get("mcp_servers", {})
            if isinstance(servers, dict) and isinstance(servers.get("dia"), dict):
                return "command" in servers["dia"]
            if isinstance(servers, list):
                return any(isinstance(s, dict) and s.get("name") == "dia" and "command" in s
                           for s in servers)
            return False
    except Exception:  # noqa: BLE001  - a file that cannot be read is not "already done"
        return False
    return bool(re.search(r'"dia"\s*:', text)) or bool(re.search(r'name\s*=\s*"dia"', text))


def cmd_list() -> int:
    print(f"interpreter: {PY}")
    print(f"server:      {SERVER}\n")
    for key, (_paths, fmt, _parent, _build, proved, note) in HARNESSES.items():
        where = find(key)
        state = f"found {where}" if where else ("no file" if fmt not in ("cli", "none", "yaml") else "-")
        print(f"{key:15} {fmt:10} {'PROVED' if proved else 'unproved':9} {state}")
        if note:
            print(f"{'':15} {note}")
    print("\nunproved shapes need --force-unproved; nothing is written without it.")
    return 0


def cmd_check() -> int:
    bad = verify()
    for b in bad:
        print(f"REFUSED {b}")
    rc = 1 if bad else 0
    for key, (_p, fmt, parent, _build, proved, _note) in HARNESSES.items():
        where = find(key)
        if where is None:
            if fmt in ("cli", "none", "yaml"):
                print(f"{key:15} skipped ({fmt})")
            else:
                print(f"{key:15} not installed")
            continue
        print(f"{key:15} {'dia present' if already(where, parent) else 'NO dia entry'}")
    return rc


def cmd_doctor() -> int:
    """Print the install's state and return non-zero when it is really broken.

    OK and the honest non-faults (`WAIT the extension is not polling`, `[--] not checked`) are
    success: an extension the human has not loaded yet is not a broken install. A real fault -
    PROBLEM, MISSING, DOWN, or a FAIL diagnosis - must reach a caller that pipes it into `&&`
    or a CI step (3 Dec 2026: DOWN printed with exit 0).
    """
    faults: list[str] = []
    print("interpreter")
    problems = verify()
    print(f"  {'OK' if not problems else 'PROBLEM'}  {PY}")
    for b in problems:
        print(f"    - {b}")
    faults.extend(problems)
    print("bridge")
    token = ROOT / ".bridge-token"
    tok_state = "present" if token.is_file() else "MISSING"
    print(f"  {tok_state}  token file .bridge-token")
    if not token.is_file():
        faults.append(f"the bridge token is missing: {token}")
        print(f"        create it first: {PY} {ROOT / 'tools/rotate-token.py'} --apply")
    try:
        import urllib.request
        with urllib.request.urlopen("http://127.0.0.1:9777/health", timeout=4) as r:
            health = json.loads(r.read().decode())
        print(f"  OK  listening, {health.get('polls', '?')} polls so far")
        ago = health.get("last_poll_seconds_ago")
        stale = poll_diagnosis(health)
        if stale:
            # Not "closed": the extension is knocking and being turned away. Say which.
            print(f"  FAIL  {stale}")
            faults.append(stale)
        elif health.get("pollers") == 0 or (isinstance(ago, (int, float)) and ago > 30):
            when = f"last poll {ago:.0f}s ago" if isinstance(ago, (int, float)) else "no poll since it started"
            print(f"  WAIT  the extension is not polling ({when}).")
            print("        Dia must be open with the extension loaded; a parked worker wakes on use.")
        else:
            print("  OK  the extension is polling")
    except Exception as exc:  # noqa: BLE001
        faults.append("the bridge is not running")
        print(f"  DOWN  no bridge on 127.0.0.1:9777 ({exc.__class__.__name__})")
        print(f"        start it: {PY} {ROOT / 'tools/bridge.py'} serve")
    print("extension")
    print("  [--] not checked from here: it is a click in Dia (chrome://extensions, Developer mode, Load unpacked)")
    print("harnesses")
    for key, (_p, fmt, parent, _build, _proved, _note) in HARNESSES.items():
        where = find(key)
        if where is not None:
            print(f"  {'OK ' if already(where, parent) else 'NONE'}  {key}")
    return 1 if faults else 0


def cmd_write(keys: list[str], dry: bool, force: bool) -> int:
    problems = verify()
    if problems:
        for p in problems:
            print(f"REFUSED {p}")
        return 1
    rc = 0
    for key in keys:
        if key not in HARNESSES:
            print(f"unknown harness {key}; --list shows the names")
            rc = 2
            continue
        fmt = HARNESSES[key][1]
        parent = HARNESSES[key][2]
        proved = HARNESSES[key][4]
        note = HARNESSES[key][5]
        if fmt == "cli":
            print(f"{key}: run this yourself, it asks which tools to enable:")
            print(f"  hermes mcp add dia --command {PY} --args {SERVER}")
            continue
        if fmt in ("none", "yaml"):
            print(f"{key}: not writable from here - {note}")
            continue
        if not proved and not force:
            print(f"{key}: shape unproved ({note}); add --force-unproved if you want it anyway")
            rc = 1
            continue
        path = find(key)
        if path is not None and already(path, parent):
            print(f"{key}: already registered in {path}")
            continue
        try:
            path, old, new = plan(key)
        except SystemExit as exc:
            print(f"{key}: {exc}")
            rc = 1
            continue
        if old == new:
            print(f"{key}: already registered in {path}")
            continue
        # A root-level "dia" left by an older register.py: the write migrates it away.
        migrated = fmt == "json" and bool(parent) and root_key_span(old, "dia") is not None
        if dry:
            print(f"{key}: would write {path}")
            if migrated:
                print(f'{key}: would also remove a stray root-level "dia" - '
                      f'this harness reads it under {".".join(parent)}')
            for line in difflib.unified_diff(old.splitlines(), new.splitlines(),
                                             "before", "after", lineterm="", n=1):
                print("  " + mask(line))
            continue
        bak = write_with_backup(path, new)
        print(f"{key}: registered in {path} (backup {bak.name})")
        if migrated:
            print(f'{key}: removed a stray root-level "dia" - '
                  f'this harness reads it under {".".join(parent)}')
    return rc


def main() -> int:
    ap = argparse.ArgumentParser(prog="register.py", description="Register the dia MCP server in a harness.")
    ap.add_argument("--list", action="store_true")
    ap.add_argument("--check", action="store_true")
    ap.add_argument("--doctor", action="store_true")
    ap.add_argument("--write", action="append", metavar="HARNESS", default=[])
    ap.add_argument("--write-all", action="store_true")
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--force-unproved", action="store_true")
    a = ap.parse_args()

    if a.list:
        return cmd_list()
    if a.check:
        return cmd_check()
    if a.doctor:
        return cmd_doctor()
    if a.write_all:
        keys = [k for k, v in HARNESSES.items() if find(k) is not None]
        return cmd_write(keys, a.dry_run, a.force_unproved)
    if a.write:
        return cmd_write(a.write, a.dry_run, a.force_unproved)
    ap.print_help()
    return 0


if __name__ == "__main__":
    sys.exit(main())
