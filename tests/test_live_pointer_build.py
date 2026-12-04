#!/usr/bin/env python3
"""The live pointer probe must wait for the build that is on disk, not one typed in.

4 Dec 2026. `tests/live_pointer.py` waited for `BUILD_WANT = "2026-11-26T12:05-human-pointer"`
- a stamp the extension stopped carrying eight days and dozens of builds ago. So the probe
could never pass: it always ended at "reload the extension", and the honest repair looked like
editing the number to whatever the bridge happened to print, which turns an identity check into
a rubber stamp.

The rule the probe is named for is worth keeping exactly: the worker answering the bridge must
be the code on disk. That is only checkable against the file, so the file is where the stamp is
read now, and a missing file or a missing line is NOT RUN rather than a pass.

Run with the box venv's python (the file is part of that test batch):

    .venv/bin/python tests/test_live_pointer_build.py
"""
import pathlib
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tests"))

import live_pointer  # noqa: E402


def test_the_wanted_build_is_the_one_the_extension_file_carries():
    """Read the literal from the shipped file, not from this test's memory."""
    src = (ROOT / "extension" / "background.js").read_text(encoding="utf-8")
    line = [ln for ln in src.splitlines() if ln.startswith("const BUILD = '")]
    assert len(line) == 1, line
    on_disk = line[0].split("'")[1]
    assert live_pointer.build_want() == on_disk, (live_pointer.build_want(), on_disk)
    # And it is a real stamp, not an empty string that would match any worker.
    assert len(on_disk) >= 8, on_disk


def test_a_file_without_a_build_line_is_not_run_not_a_pass():
    """The negative control: no stamp on disk must stop the probe, never green it."""
    with tempfile.TemporaryDirectory() as tmp:
        bare = pathlib.Path(tmp) / "background.js"
        bare.write_text("// a build with no stamp\n", encoding="utf-8")
        try:
            live_pointer.build_want(bare)
        except SystemExit as exc:
            msg = str(exc)
            assert str(bare) in msg, msg
            assert "NOT RUN" in msg, msg
        else:
            raise AssertionError("a file with no BUILD line produced a stamp")


def test_an_unreadable_file_is_not_run_not_a_pass():
    with tempfile.TemporaryDirectory() as tmp:
        missing = pathlib.Path(tmp) / "not-here.js"
        try:
            live_pointer.build_want(missing)
        except SystemExit as exc:
            assert "NOT RUN" in str(exc), str(exc)
        else:
            raise AssertionError("a missing file produced a stamp")


def test_the_stale_literal_is_gone_and_the_waiter_asks_for_the_file():
    """A literal that comes back is the same defect in another coat."""
    src = (ROOT / "tests" / "live_pointer.py").read_text(encoding="utf-8")
    assert 'BUILD_WANT = "2026-' not in src, "a hardcoded build stamp is back"
    assert "build_want()" in src, "the waiter no longer reads the stamp from the file"
    # The wait must compare against what it asked for, not a global that could drift.
    body = src[src.index("def wait_awake"):]
    body = body[: body.index("\ndef ", 1)] if "\ndef " in body[1:] else body
    assert "want = build_want()" in body, body[:400]


if __name__ == "__main__":
    fails = 0
    for name, fn in sorted(globals().items()):
        if name.startswith("test_") and callable(fn):
            try:
                fn()
                print("PASS %s" % name)
            except AssertionError as exc:
                fails += 1
                print("FAIL %s  %s" % (name, exc))
    print("VERDICT: %s - %d of 4" % ("PASS" if not fails else "FAIL", 4 - fails))
    sys.exit(1 if fails else 0)
