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

Cases 3 and 4 are the negative control: the fix for 1 and 2 must not become a bulldozer.

    .venv/bin/python tests/test_setup_merge.py
"""
from __future__ import annotations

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


def check(label: str, ok: bool, detail: str = "") -> None:
    if not ok:
        failures.append(label + (f"  [{detail}]" if detail else ""))


def tree() -> pathlib.Path:
    """A copy of the repo, its own HOME, a real token pair and a venv python that imports."""
    work = pathlib.Path(tempfile.mkdtemp(prefix="dia-setup-merge-"))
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
#    The control below it is the same run with one proved harness present: that one must still
#    write and still say ok, or the fix has become a blanket refusal.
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

if failures:
    for f in failures:
        print(f"FAIL {f}")
    raise SystemExit(1)
print("OK setup merge: empty and keyless configs are written, unsafe ones are refused byte-identical, "
      "a moved entry is reported and only --replace repoints it")
