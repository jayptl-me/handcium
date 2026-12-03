#!/usr/bin/env python3
"""Rotate the local bridge token in one move, and never print it.

Two files hold the same secret and must never drift:
  .bridge-token                 the bridge and the forwarder read it (repo root, 0600)
  extension/bridge-token.txt    the extension reads it (gitignored, 0600)

The old value is archived first (nothing is deleted), then both files are written with the
same new value, then this script says which processes need a nudge. The value is never
printed by anything in this file.

    python3 tools/rotate-token.py             # show what would happen
    python3 tools/rotate-token.py --apply     # do it
"""
from __future__ import annotations

import argparse
import os
import secrets
import shutil
import stat
import time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TARGETS = (
    os.path.join(ROOT, ".bridge-token"),
    os.path.join(ROOT, "extension", "bridge-token.txt"),
)
# Where the previous pair is kept after a rotation. Generic on purpose: a stranger's machine gets
# the same folder, and the stamp inside each filename is what dates the copy.
ARCHIVE = os.path.expanduser("~/.local/state/dia-mcp/retired-tokens")


def write_secret(path: str, value: str) -> None:
    os.makedirs(os.path.dirname(path), exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as fh:
        fh.write(value + "\n")
    os.chmod(path, 0o600)


def main() -> int:
    parser = argparse.ArgumentParser(description="rotate the dia-mcp bridge token")
    parser.add_argument("--apply", action="store_true", help="write the new token (default: dry run)")
    args = parser.parse_args()

    stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
    new = secrets.token_hex(24)
    plan = []
    for path in TARGETS:
        rel = os.path.relpath(path, ROOT)
        exists = os.path.exists(path)
        plan.append((path, rel, exists))

    # The tense is the promise: a dry run writes nothing, and an `--apply` that still says
    # "would write" is the line a careful reader stops at. Both are printed before the work,
    # so the verb has to be right at that moment, not after it.
    verb = "writing" if args.apply else "would write"
    print(f"{verb} a new 48-character token to {len(TARGETS)} files:")
    for _path, rel, exists in plan:
        print(f"  {rel} ({'replaces the current value' if exists else 'missing, would be created'})")
    if not args.apply:
        print("dry run: nothing written. Re-run with --apply.")
        return 0

    os.makedirs(ARCHIVE, exist_ok=True)
    os.chmod(ARCHIVE, 0o700)
    for path, rel, exists in plan:
        if exists:
            kept = os.path.join(ARCHIVE, rel.replace(os.sep, "-") + f".{stamp}")
            shutil.copy2(path, kept)
            os.chmod(kept, stat.S_IRUSR | stat.S_IWUSR)
            print(f"archived the old {rel} at {kept}")
    for path, rel, _exists in plan:
        write_secret(path, new)
        print(f"wrote {rel} (0600)")
    print("next: restart the bridge so it re-reads .bridge-token, then reload the Dia extension")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
