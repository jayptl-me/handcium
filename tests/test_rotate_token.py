#!/usr/bin/env python3
"""The rotator must write both copies, keep the old one, and never print the value.

Runs in a throwaway tree with its own HOME, so nothing real is rotated.

    python3 tests/test_rotate_token.py
"""
from __future__ import annotations

import os
import re
import shutil
import subprocess
import sys
import tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SCRIPT = os.path.join(ROOT, "tools", "rotate-token.py")
HEX48 = re.compile(r"[0-9a-f]{48}")
failures: list[str] = []

work = tempfile.mkdtemp(prefix="dia-rotate-")
home = os.path.join(work, "home")
tree = os.path.join(work, "repo")
os.makedirs(os.path.join(tree, "tools"))
os.makedirs(os.path.join(tree, "extension"))
os.makedirs(home)
shutil.copy2(SCRIPT, os.path.join(tree, "tools", "rotate-token.py"))
bridge_token = os.path.join(tree, ".bridge-token")
old_value = "a" * 48
with open(bridge_token, "w", encoding="utf-8") as fh:
    fh.write(old_value + "\n")
os.chmod(bridge_token, 0o600)

env = dict(os.environ, HOME=home)
dry = subprocess.run([sys.executable, os.path.join(tree, "tools", "rotate-token.py")],
                     capture_output=True, text=True, env=env)
if dry.returncode != 0:
    failures.append(f"dry run failed: {dry.stderr.strip()[:200]}")
with open(bridge_token, encoding="utf-8") as fh:
    if fh.read().strip() != old_value:
        failures.append("the dry run wrote the token")

done = subprocess.run([sys.executable, os.path.join(tree, "tools", "rotate-token.py"), "--apply"],
                      capture_output=True, text=True, env=env)
if done.returncode != 0:
    failures.append(f"apply failed: {done.stderr.strip()[:200]}")

values = {}
for rel in (".bridge-token", os.path.join("extension", "bridge-token.txt")):
    path = os.path.join(tree, rel)
    if not os.path.exists(path):
        failures.append(f"{rel} was not written")
        continue
    with open(path, encoding="utf-8") as fh:
        value = fh.read().strip()
    values[rel] = value
    if not HEX48.fullmatch(value):
        failures.append(f"{rel} is not a 48-character hex token")
    mode = os.stat(path).st_mode & 0o777
    if mode != 0o600:
        failures.append(f"{rel} has mode {oct(mode)}, want 0o600")
    if value == old_value:
        failures.append(f"{rel} still holds the old value")

if len(set(values.values())) > 1:
    failures.append("the two copies disagree")

archive = os.path.join(home, ".local", "state", "retired", "dia-agent-20261128")
kept = [n for n in os.listdir(archive)] if os.path.isdir(archive) else []
if not kept:
    failures.append("the old value was not archived")
else:
    with open(os.path.join(archive, kept[0]), encoding="utf-8") as fh:
        if fh.read().strip() != old_value:
            failures.append("the archived copy does not hold the old value")

for stream in (dry.stdout, dry.stderr, done.stdout, done.stderr):
    if HEX48.search(stream):
        failures.append("the output printed a 48-character token")

# The verb is the promise. A dry run writes nothing and says so; an `--apply` that still
# says "would write" is the line a careful reader stops at, and a stranger installing this
# is exactly that reader.
if "would write" not in dry.stdout:
    failures.append("the dry run does not say 'would write'")
if "would write" in done.stdout:
    failures.append("the --apply run says 'would write' while it writes")
if "writing a new 48-character token" not in done.stdout:
    failures.append("the --apply run never says it is writing")

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - both files rotate together, the old one is kept, nothing is printed"
      if not failures else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
