#!/usr/bin/env python3
"""Build a clean target-specific release bundle; never copy local token files."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--os", required=True, choices=("linux", "darwin", "windows"))
parser.add_argument("--arch", required=True, choices=("amd64", "arm64"))
parser.add_argument("--output", type=Path, default=ROOT / "dist")
args = parser.parse_args()
args.output.mkdir(parents=True, exist_ok=True)
version = json.loads((ROOT / "extension/manifest.json").read_text())["version"]
# An artifact identifies its exact source, even before a release is tagged.
commit = subprocess.check_output(
    ["git", "rev-parse", "HEAD"], cwd=ROOT, text=True
).strip()
if subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT, text=True):
    raise SystemExit("Refusing release packaging from a dirty checkout")
name = f"handcium-{version}-{args.os}-{args.arch}"
archive = args.output / f"{name}.zip"
with tempfile.TemporaryDirectory(prefix="handcium-package-") as scratch:
    bundle = Path(scratch) / name
    bundle.mkdir()
    exe = bundle / ("handcium.exe" if args.os == "windows" else "handcium")
    env = dict(os.environ, GOOS=args.os, GOARCH=args.arch, CGO_ENABLED="0")
    subprocess.run(
        ["go", "build", "-buildvcs=false", "-trimpath", "-o", str(exe), "./cmd/handcium"],
        cwd=ROOT, env=env, check=True
    )
    for filename in ("LICENSE", "README.md", "SECURITY.md", "CHANGELOG.md", "CONTRIBUTING.md"):
        shutil.copy2(ROOT / filename, bundle / filename)
    # Only ship extension files from Git, never a locally generated token.
    tracked = subprocess.check_output(
        ["git", "ls-files", "-z", "extension"], cwd=ROOT
    ).decode().split("\0")
    for filename in filter(None, tracked):
        path = Path(filename)
        if "token" in path.name.lower() or path.suffix not in {".js", ".json", ".html", ".css", ".png", ".svg"}:
            raise SystemExit(f"Unexpected extension asset: {filename}")
        destination = bundle / path
        destination.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(ROOT / path, destination)
    (bundle / "BUILD.json").write_text(json.dumps(
        {"version": version, "commit": commit, "os": args.os, "arch": args.arch},
        indent=2
    ) + "\n")
    with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as z:
        for path in sorted(bundle.rglob("*")):
            if path.is_file():
                z.write(path, path.relative_to(bundle.parent))
digest = hashlib.sha256(archive.read_bytes()).hexdigest()
archive.with_suffix(".zip.sha256").write_text(f"{digest}  {archive.name}\n")
print(archive)
