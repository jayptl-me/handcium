#!/usr/bin/env python3
"""`tools/setup.py` writes a real token pair, or nothing — never half of one, never a stub.

The state this catches, found by the 3 Dec 2026 audit (findings 4, 6, 9, 12, 13): a stub
`.bridge-token` holding `test-token` (what a test that forgot to isolate its token leaves
behind) made setup print "already there" and never create `extension/bridge-token.txt`. The
extension reads that second file as blank and every call is a permanent 403, with setup
reporting success.

Four checks, each a receipt:

  1. the token step requires BOTH files and a plausible value (48 hex, what rotate-token.py
     writes); a stub, a missing half or a drifted pair is replaced and said out loud;
  2. the fail-closed message points at `tools/rotate-token.py --apply`, not at `openssl rand`,
     which writes only one of the two files;
  3. the stated Python floor and licence match the code and the LICENSE file;
  4. an installed copy imports: the wheel is built, installed with --no-deps into a temp dir,
     and `import mcp_server` runs from there with no repo root on the path.

Everything runs in throwaway trees with its own HOME, so nothing real is rotated.

    .venv/bin/python tests/test_setup_token.py
"""
from __future__ import annotations

import contextlib
import glob
import importlib.util
import io
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import tomllib

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = pathlib.Path(os.path.dirname(HERE))
SETUP = ROOT / "tools" / "setup.py"
ROTATE = ROOT / "tools" / "rotate-token.py"
BRIDGE = ROOT / "tools" / "bridge.py"
HEX48 = re.compile(r"[0-9a-f]{48}")
failures: list[str] = []


def check(label: str, ok: bool) -> None:
    if not ok:
        failures.append(label)


def load_setup():
    spec = importlib.util.spec_from_file_location("setup_under_test", SETUP)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def point_at(mod, tree: pathlib.Path) -> None:
    """Run the token step against `tree` with this interpreter, so no venv is needed."""
    mod.ROOT = tree
    mod.TOOLS = tree / "tools"
    mod.VENV = tree / ".venv"
    mod.EXT = tree / "extension"
    mod.PY = pathlib.Path(sys.executable)


def tree_with(*, repo_token: str | None = None, ext_token: str | None = None) -> pathlib.Path:
    work = pathlib.Path(tempfile.mkdtemp(prefix="dia-setup-token-"))
    (work / "tools").mkdir()
    (work / "extension").mkdir()
    shutil.copy2(SETUP, work / "tools" / "setup.py")
    shutil.copy2(ROTATE, work / "tools" / "rotate-token.py")
    for name, value in ((".bridge-token", repo_token), ("extension/bridge-token.txt", ext_token)):
        if value is not None:
            (work / name).write_text(value + "\n", encoding="utf-8")
    return work


def read(path: pathlib.Path) -> str:
    return path.read_text(encoding="utf-8").strip() if path.exists() else ""


def run_step(tree: pathlib.Path, dry: bool = False) -> tuple[bool, str]:
    mod = load_setup()
    point_at(mod, tree)
    buf = io.StringIO()
    # rotate-token.py archives the old value under $HOME/.local/state; keep that in the tree.
    old_home = os.environ.get("HOME")
    os.environ["HOME"] = str(tree / "home")
    try:
        with contextlib.redirect_stdout(buf):
            ok = mod.make_token(dry)
    finally:
        if old_home is None:
            os.environ.pop("HOME", None)
        else:
            os.environ["HOME"] = old_home
    return ok, buf.getvalue()


def assert_pair(tree: pathlib.Path, label: str) -> None:
    repo = read(tree / ".bridge-token")
    ext = read(tree / "extension" / "bridge-token.txt")
    check(f"{label}: .bridge-token is a 48-hex value", bool(HEX48.fullmatch(repo)))
    check(f"{label}: bridge-token.txt is a 48-hex value", bool(HEX48.fullmatch(ext)))
    check(f"{label}: the two files hold the same value", repo == ext and repo != "")


# 1. a stub at the repo root: the audit's exact state --------------------------------
stub = tree_with(repo_token="test-token")
ok, out = run_step(stub)
check("stub: the step reports success", ok)
assert_pair(stub, "stub")
check("stub: the run says it replaced something", "writing both copies" in out)
check("stub: the run never prints the value", read(stub / ".bridge-token") not in out)

# the dry run must not write anything
dry_tree = tree_with(repo_token="test-token")
ok, out = run_step(dry_tree, dry=True)
check("dry on a stub: reports success", ok)
check("dry on a stub: changed nothing", read(dry_tree / ".bridge-token") == "test-token")
check("dry on a stub: says it would write both", "would create both copies" in out)

# 2. a clean copy: no token at all -----------------------------------------------
clean = tree_with()
ok, out = run_step(clean)
check("clean: the step reports success", ok)
assert_pair(clean, "clean")

# 3. a real pair: the step writes nothing ----------------------------------------
good = tree_with(repo_token="b" * 48, ext_token="b" * 48)
before = (good / ".bridge-token").stat().st_mtime_ns
ok, out = run_step(good)
check("good pair: the step reports success", ok)
check("good pair: the value is untouched", read(good / ".bridge-token") == "b" * 48)
check("good pair: the file is not rewritten", (good / ".bridge-token").stat().st_mtime_ns == before)
check("good pair: the run says it is already there", "already there" in out)

# 4. a drifted pair: the two files disagree --------------------------------------
drifted = tree_with(repo_token="c" * 48, ext_token="d" * 48)
ok, out = run_step(drifted)
check("drifted pair: the step reports success", ok)
assert_pair(drifted, "drifted")

# 5. the fail-closed message names the script that writes BOTH files (finding 13) --
missing = pathlib.Path(tempfile.mkdtemp(prefix="dia-no-token-")) / ".bridge-token"
run = subprocess.run([sys.executable, str(BRIDGE)], cwd=str(missing.parent),
                     env=dict(os.environ, DIA_BRIDGE_TOKEN_PATH=str(missing)),
                     capture_output=True, text=True, timeout=60)
said = run.stdout + run.stderr
check("bridge without a token: refuses to start", run.returncode != 0)
check("bridge message: names rotate-token.py --apply", "rotate-token.py --apply" in said)
check("bridge message: drops the half-token openssl recipe", "openssl" not in said)

# 6. the floor and the licence are stated once, and match the code (findings 4, 12)
text = (ROOT / "pyproject.toml").read_text(encoding="utf-8")
project = tomllib.loads(text)["project"]
check("pyproject: the floor is 3.11", project["requires-python"].strip(">=") == "3.11")
check("pyproject: the licence is MIT",
      project.get("license") in ({"text": "MIT"}, "MIT"))
setup_text = SETUP.read_text(encoding="utf-8")
check("setup.py: refuses below 3.11", "sys.version_info < (3, 11)" in setup_text)
check("LICENSE: is the MIT text", "MIT License" in (ROOT / "LICENSE").read_text(encoding="utf-8"))

# the tool setup tells you to say must exist (finding 8: it said `dia_doctor`, which never did)
check("setup.py: names dia_status", "`dia_status`" in setup_text)
check("setup.py: no dead tool name", "dia_doctor" not in setup_text)
check("mcp_server.py: registers dia_status",
      "def dia_status(" in (ROOT / "mcp_server.py").read_text(encoding="utf-8"))

# 7. an installed copy imports (finding 9): the wheel carries every module it needs --
if subprocess.run([sys.executable, "-c", "import fastmcp"], capture_output=True).returncode != 0:
    print("SKIP wheel import: fastmcp is not importable here (run with .venv/bin/python)")
else:
    work = pathlib.Path(tempfile.mkdtemp(prefix="dia-wheel-"))
    wheels = work / "wheels"
    target = work / "site"
    built = subprocess.run([sys.executable, "-m", "pip", "wheel", "--quiet", "--no-deps",
                            "-w", str(wheels), str(ROOT)],
                           capture_output=True, text=True, timeout=300)
    check("wheel: built", built.returncode == 0)
    if built.returncode != 0:
        failures.append(f"wheel build said: {(built.stderr or built.stdout).strip()[-400:]}")
    else:
        wheel = glob.glob(str(wheels / "*.whl"))
        check("wheel: exactly one file", len(wheel) == 1)
        installed = subprocess.run([sys.executable, "-m", "pip", "install", "--quiet",
                                    "--no-deps", "--target", str(target), wheel[0]],
                                   capture_output=True, text=True, timeout=300)
        check("wheel: installed with --no-deps", installed.returncode == 0)
        check("wheel: ships bridge_command.py", (target / "bridge_command.py").exists())
        got = subprocess.run(
            [sys.executable, "-c", "import mcp_server; print(mcp_server.__file__)"],
            cwd=str(work), capture_output=True, text=True, timeout=120,
            env=dict(os.environ, PYTHONPATH=str(target)))
        check("wheel: import mcp_server succeeds from the install", got.returncode == 0)
        if got.returncode != 0:
            failures.append(f"import from the wheel said: {(got.stderr or '').strip()[-400:]}")
        else:
            check("wheel: the import came from the install",
                  str(target) in got.stdout.strip())

if failures:
    for f in failures:
        print(f"FAIL {f}")
    raise SystemExit(1)
print("OK setup token, floor, licence and wheel import")
