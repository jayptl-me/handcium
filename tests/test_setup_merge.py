#!/usr/bin/env python3
"""`tools/setup.py` writes a harness config only when writing it cannot lose anything.

The 3 Dec 2026 stranger simulation followed the README on a clean machine and read
`RESULT: 0 written, 1 refused` with exit 1 on an **empty** `{}` config: `splice_json` always
writes `"dia": {...},`, and inside an empty object that leaves `{...,}`, so the parse check
refused a file with nothing in it to lose. The exit code stopped meaning anything.

Every case below is a real run of `python3 tools/setup.py` in a throwaway copy of the repo with
its own `HOME`, so the exit code is the one a stranger gets:

  1. `{}`                                  -> exit 0, entry written, backup, nothing lost
  2. `{"theme": "dark"}`                   -> exit 0, the theme survives, entry added
  3. a file that is not JSON               -> exit 1, byte-identical, no backup
  4. `{"mcpServers": "nope"}`              -> exit 1, byte-identical, no backup
  5. a `dia` entry naming another checkout -> exit 1, said plainly, file untouched;
     with `--replace` -> exit 0, repointed once; a second run changes nothing.
  6. no harness config at all (a stranger's empty HOME) -> exit 0, but the last line says
     nothing was wired and names the next step; it never reads as success.
  7. a second run against an already-correct config -> exit 0 and still says the work is done.
  8. only an unproved harness shape found (Cursor) -> exit 0, names it, says the shape is unproved,
     and the last line is not a success; with a proved harness beside it, that one is still
     written and the run still reads as success (the control).
  9. --check on that mixed machine -> exit 0, says what would be written, never "nothing was wired".
 10. a stray root-level `dia` (the bug register.py:338 names) -> the nested entry is written, the
     stray one is migrated rather than duplicated, and the run never reads "already".
 11. an unproved harness that already holds the right entry -> exit 0 and success, not "0 written".

Cases 3 and 4 are the negative control: the fix for 1 and 2 must not become a bulldozer.

    .venv/bin/python tests/test_setup_merge.py
"""
from __future__ import annotations

import atexit
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = pathlib.Path(os.path.dirname(HERE))
SETUP = ROOT / "tools" / "setup.py"
TOKEN = "a" * 48
CONFIG = pathlib.Path(".gemini/config/mcp_config.json")     # antigravity: `mcpServers`, plain JSON
failures: list[str] = []
WORK: list[pathlib.Path] = []


def _cleanup() -> None:
    """Remove this run's throwaway trees, even on failure.

    A run of this file left 149 of them behind and filled a 2.0G scratch disk: the checks read
    the output they already captured, so nothing after this script needs the folders.
    """
    for w in WORK:
        shutil.rmtree(w, ignore_errors=True)


atexit.register(_cleanup)


def check(label: str, ok: bool, detail: str = "") -> None:
    if not ok:
        failures.append(label + (f"  [{detail}]" if detail else ""))


def tree() -> pathlib.Path:
    """A copy of the repo, its own HOME, a real token pair and a venv python that imports."""
    work = pathlib.Path(tempfile.mkdtemp(prefix="dia-setup-merge-"))
    WORK.append(work)
    repo = work / "repo"
    shutil.copytree(ROOT, repo, ignore=shutil.ignore_patterns(
        ".venv", ".git", "__pycache__", ".bridge-token", "bridge-token.txt", "*.log", "*.png",
        "*.jsonl", ".plainenglish-cache.json"))
    (repo / "extension").mkdir(exist_ok=True)
    (repo / ".bridge-token").write_text(TOKEN + "\n", encoding="utf-8")
    (repo / "extension" / "bridge-token.txt").write_text(TOKEN + "\n", encoding="utf-8")
    venv_python = repo / ".venv" / "bin" / "python"
    venv_python.parent.mkdir(parents=True)
    venv_python.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")   # `import fastmcp` succeeds
    venv_python.chmod(0o755)
    (work / "home" / CONFIG.parent).mkdir(parents=True)
    return work


def repo_of(work: pathlib.Path) -> pathlib.Path:
    return work / "repo"


def config_of(work: pathlib.Path) -> pathlib.Path:
    return work / "home" / CONFIG


def run(work: pathlib.Path, *args: str) -> subprocess.CompletedProcess:
    return subprocess.run([sys.executable, "tools/setup.py", *args], cwd=str(repo_of(work)),
                          env=dict(os.environ, HOME=str(work / "home")),
                          capture_output=True, text=True, timeout=300)


def backups(work: pathlib.Path) -> list[pathlib.Path]:
    return sorted(config_of(work).parent.glob("mcp_config.json.bak-dia-*"))


def entry_of(work: pathlib.Path) -> dict:
    data = json.loads(config_of(work).read_text(encoding="utf-8"))
    servers = data.get("mcpServers")
    return servers.get("dia", {}) if isinstance(servers, dict) else {}


def points_here(work: pathlib.Path) -> bool:
    repo = repo_of(work)
    entry = entry_of(work)
    paths = []
    command = entry.get("command")
    paths.extend(command if isinstance(command, list) else [command])
    paths.extend(entry.get("args") or [])
    return (str(repo / ".venv" / "bin" / "python") in paths
            and str(repo / "mcp_server.py") in paths)


# 1. an empty object: the simulation's exact config -----------------------------------
w = tree()
config_of(w).write_text("{}", encoding="utf-8")
r = run(w)
check("empty {}: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("empty {}: writes the dia entry", config_of(w).read_text(encoding="utf-8") != "{}",
      config_of(w).read_text(encoding="utf-8")[:120])
check("empty {}: the entry names this checkout", points_here(w),
      config_of(w).read_text(encoding="utf-8")[:200])
check("empty {}: a backup exists and holds the original", any(
    b.read_text(encoding="utf-8") == "{}" for b in backups(w)), str(backups(w)))
check("empty {}: ends with a success RESULT", "ok, 1 harness entry(ies) written" in r.stdout,
      r.stdout.strip().splitlines()[-1] if r.stdout.strip() else "no output")
check("empty {}: still says Done", "Done." in r.stdout)
check("empty {}: does not say refused", "refused" not in r.stdout)

# 2. an object with no mcpServers: same, and the other keys survive ---------------------
w = tree()
config_of(w).write_text('{"theme": "dark", "other": {"keep": 1}}', encoding="utf-8")
r = run(w)
kept = json.loads(config_of(w).read_text(encoding="utf-8"))
check("no mcpServers: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("no mcpServers: the entry is written", points_here(w))
check("no mcpServers: nothing already in the file is lost",
      kept.get("theme") == "dark" and kept.get("other") == {"keep": 1}, json.dumps(kept)[:160])
check("no mcpServers: a backup holds the original",
      any(b.read_text(encoding="utf-8").startswith('{"theme"') for b in backups(w)))

# 3. not JSON: refused, exit 1, byte-identical, no backup (negative control) -----------
w = tree()
raw = b"# my notes\nmcpServers = nothing here\n"
config_of(w).write_bytes(raw)
r = run(w)
check("not JSON: exits 1", r.returncode == 1, f"exit {r.returncode}")
check("not JSON: the file is byte-identical", config_of(w).read_bytes() == raw)
check("not JSON: no backup was written", backups(w) == [])
check("not JSON: says refusing and nothing was written",
      "refusing:" in r.stdout and "nothing was written" in r.stdout, r.stdout[-300:])
check("not JSON: does not say Done", "Done." not in r.stdout)

# 4. mcpServers is a string: refused, exit 1, byte-identical (negative control) --------
w = tree()
raw = b'{"mcpServers": "nope", "theme": "dark"}'
config_of(w).write_bytes(raw)
r = run(w)
check("mcpServers is a string: exits 1", r.returncode == 1, f"exit {r.returncode}")
check("mcpServers is a string: the file is byte-identical", config_of(w).read_bytes() == raw)
check("mcpServers is a string: no backup was written", backups(w) == [])
check("mcpServers is a string: the RESULT line keeps its wording",
      re.search(r"RESULT: 0 written, 1 refused and left untouched", r.stdout) is not None,
      r.stdout[-300:])

# 5. an entry pointing at another checkout: said plainly, left alone, then --replace ---
w = tree()
old = ("/old/clone/.venv/bin/python", "/old/clone/mcp_server.py")
config_of(w).write_text(json.dumps({"mcpServers": {"dia": {
    "type": "stdio", "command": old[0], "args": [old[1]],
    "env": {"KEEP": "me"}}}}, indent=2), encoding="utf-8")
before = config_of(w).read_bytes()
r = run(w)
check("moved folder: exits 1", r.returncode == 1, f"exit {r.returncode}")
check("moved folder: says it points at the other path",
      f"already, but it points at {old[1]}" in r.stdout, r.stdout[-400:])
check("moved folder: names the one command that repoints it",
      "python3 tools/setup.py --replace" in r.stdout)
check("moved folder: the file is byte-identical", config_of(w).read_bytes() == before)
check("moved folder: no backup was written", backups(w) == [])
check("moved folder: does not say Done", "Done." not in r.stdout)

r = run(w, "--replace")
check("--replace: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("--replace: the entry now names this checkout", points_here(w),
      config_of(w).read_text(encoding="utf-8")[:260])
check("--replace: the rest of the entry survives",
      entry_of(w).get("env") == {"KEEP": "me"}, json.dumps(entry_of(w)))
check("--replace: one backup, holding the old entry",
      len(backups(w)) == 1 and old[1].encode() in backups(w)[0].read_bytes(), str(backups(w)))
replaced = config_of(w).read_bytes()
r = run(w, "--replace")
check("--replace twice: still exits 0", r.returncode == 0, f"exit {r.returncode}")
check("--replace twice: the file is unchanged", config_of(w).read_bytes() == replaced)
check("--replace twice: no second backup", len(backups(w)) == 1, str(backups(w)))
check("--replace twice: says it is already right", "already" in r.stdout, r.stdout[-300:])

# 6. no harness config at all: a stranger's first problem, and never a success line -------
w = tree()
shutil.rmtree(w / "home" / ".gemini")          # the only config `tree()` made: HOME is now empty
r = run(w)
final = r.stdout.strip().splitlines()[-1] if r.stdout.strip() else "no output"
check("no harness: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("no harness: the last line does not read as success", "RESULT: ok" not in final, final)
check("no harness: says nothing was wired", "nothing wired" in final, final)
check("no harness: keeps the register.py --list pointer", "register.py --list" in final, final)
check("no harness: does not say Done", "Done." not in r.stdout)
left = [p for p in (w / "home").rglob("*") if p.is_file()]
check("no harness: wrote nothing into HOME", left == [], str(left))

# 7. a second run against an already-correct config: still a success (idempotency) --------
w = tree()
config_of(w).write_text("{}", encoding="utf-8")
run(w)
r = run(w)
final = r.stdout.strip().splitlines()[-1] if r.stdout.strip() else "no output"
check("already correct: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("already correct: the last line still reads as success", "RESULT: ok" in final, final)
check("already correct: still says the work is done", "Done." in r.stdout)
check("already correct: says the entry is already right", "already" in r.stdout, r.stdout[-300:])

# 8. only an unproved harness shape: found, not written, and never a success line ---------
#    A machine whose only agent config is one we have not run (Cursor, Zed, Vibe) was told
#    "RESULT: ok, 0 harness entry(ies) written" - a success line for a run that wired nothing.
#    8b is the control for the MAIN early-return only: it proves a proved harness beside the
#    unproved one still writes and still reads as success. It does not guard the per-skip report
#    line - reverting that print alone leaves 8b green, and case 8 is what bites there.
CURSOR = pathlib.Path(".cursor/mcp.json")

w = tree()
shutil.rmtree(w / "home" / ".gemini")
(w / "home" / CURSOR.parent).mkdir(parents=True)
(w / "home" / CURSOR).write_text("{}", encoding="utf-8")
before = (w / "home" / CURSOR).read_bytes()
r = run(w)
final = r.stdout.strip().splitlines()[-1] if r.stdout.strip() else "no output"
check("unproved only: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("unproved only: the last line does not read as success", "RESULT: ok" not in final, final)
check("unproved only: names the harness it skipped", "cursor" in r.stdout, r.stdout[-400:])
check("unproved only: says the shape is unproved", "unproved" in final, final)
check("unproved only: gives the one command that writes it anyway",
      "--force-unproved" in r.stdout, r.stdout[-400:])
check("unproved only: the config is byte-identical", (w / "home" / CURSOR).read_bytes() == before)
check("unproved only: does not say Done", "Done." not in r.stdout)

# 8b. the control: a proved harness beside the unproved one is still written and called ok --
w = tree()
(w / "home" / CURSOR).parent.mkdir(parents=True)
(w / "home" / CURSOR).write_text("{}", encoding="utf-8")
config_of(w).write_text("{}", encoding="utf-8")
r = run(w)
final = r.stdout.strip().splitlines()[-1] if r.stdout.strip() else "no output"
check("proved + unproved: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("proved + unproved: the proved one is written", points_here(w))
check("proved + unproved: the last line still reads as success", "RESULT: ok" in final, final)
check("proved + unproved: the unproved one is still named as skipped",
      "cursor" in r.stdout and "unproved" in r.stdout, r.stdout[-400:])

# 9. a DRY run on a mixed machine: the proved harness counts as wired ------------------------
#    `wired` counted only real writes and "(already)", so `--check` on a machine with antigravity
#    (would write) beside cursor (unproved) printed "0 written ... nothing was wired" under the
#    line naming the entry it would write, and blamed cursor. It also skipped "checked only".
w = tree()
config_of(w).write_text("{}", encoding="utf-8")
(w / "home" / CURSOR).parent.mkdir(parents=True)
(w / "home" / CURSOR).write_text("{}", encoding="utf-8")
cursor_before = (w / "home" / CURSOR).read_bytes()
config_before = config_of(w).read_bytes()
r = run(w, "--check")
final = r.stdout.strip().splitlines()[-1] if r.stdout.strip() else "no output"
check("dry mixed: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("dry mixed: names the proved one as would-write", "antigravity (would write)" in r.stdout,
      r.stdout[-400:])
check("dry mixed: does not claim nothing was wired", "nothing was wired" not in r.stdout,
      r.stdout[-400:])
check("dry mixed: the last line says checked only", "checked only" in final, final)
check("dry mixed: wrote nothing to the proved config", config_of(w).read_bytes() == config_before)
check("dry mixed: wrote nothing to the unproved config", (w / "home" / CURSOR).read_bytes() == cursor_before)

# 10. a stray root-level `dia` is not "already": the harness reads mcpServers.dia -----------
#     `_find_dia` searched the whole file, so a root-level `"dia"` read "(already)" -> Done. and
#     "RESULT: ok, 0 harness entry(ies) written" over a file Claude Code could not see an entry in.
#     This is the exact bug register.py:338 names ("Migrate, not duplicate"), one layer up.
w = tree()
here = {"type": "stdio", "command": str(repo_of(w) / ".venv" / "bin" / "python"),
        "args": [str(repo_of(w) / "mcp_server.py")]}
config_of(w).write_text(json.dumps({"dia": here}), encoding="utf-8")
r = run(w)
check("stray root dia: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("stray root dia: the entry the harness reads is written", points_here(w),
      config_of(w).read_text(encoding="utf-8")[:300])
check("stray root dia: says the stray one was found where it is not read", "does not read it" in r.stdout,
      r.stdout[-400:])
check("stray root dia: the entry is MIGRATED, not duplicated",
      "dia" not in json.loads(config_of(w).read_text(encoding="utf-8")),
      config_of(w).read_text(encoding="utf-8")[:300])
check("stray root dia: the harness is not reported as already registered",
      "antigravity (already" not in r.stdout, r.stdout[-400:])

# 11. an unproved harness that is already wired correctly reads as success -------------------
#     The skip branch `continue`d before any entry check, so a Cursor config holding exactly the
#     entry line 406 told the stranger to write still printed "0 written ... nothing was wired"
#     on every later run.
w = tree()
shutil.rmtree(w / "home" / ".gemini")
(w / "home" / CURSOR).parent.mkdir(parents=True)
(w / "home" / CURSOR).write_text(json.dumps({"mcpServers": {"dia": {
    "command": str(repo_of(w) / ".venv" / "bin" / "python"),
    "args": [str(repo_of(w) / "mcp_server.py")]}}}), encoding="utf-8")
cursor_before = (w / "home" / CURSOR).read_bytes()
r = run(w)
final = r.stdout.strip().splitlines()[-1] if r.stdout.strip() else "no output"
check("unproved wired: exits 0", r.returncode == 0, f"exit {r.returncode}")
check("unproved wired: the last line reads as success", "RESULT: ok" in final, final)
check("unproved wired: names it as already right, unproved shape",
      "already, unproved shape" in r.stdout, r.stdout[-400:])
check("unproved wired: does not say nothing was wired", "nothing was wired" not in r.stdout,
      r.stdout[-400:])
check("unproved wired: the config is byte-identical", (w / "home" / CURSOR).read_bytes() == cursor_before)

if failures:
    for f in failures:
        print(f"FAIL {f}")
    raise SystemExit(1)
print("OK setup merge: empty and keyless configs are written, unsafe ones are refused byte-identical, "
      "a moved entry is reported and only --replace repoints it")
