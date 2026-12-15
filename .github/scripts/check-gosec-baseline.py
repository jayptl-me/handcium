#!/usr/bin/env python3
"""Compare gosec JSON output against a checked-in baseline.

- Emits GitHub Actions ::warning annotations for pre-existing MEDIUM findings.
- Fails (exit 1) if any new HIGH finding or any regression above the checked-in
  baseline (for HIGH or MEDIUM severity) is detected.
- Supports --generate to create/refresh the baseline file from a gosec JSON run.
"""

from __future__ import annotations

import argparse
import collections
import json
import os
import sys
from pathlib import Path
from typing import Any


TRACKED_SEVERITIES = ("HIGH", "MEDIUM")


def normalize_path(raw_path: str, repo_root: Path) -> str:
    p = Path(raw_path)
    if p.is_absolute():
        try:
            rel = p.relative_to(repo_root)
        except ValueError:
            rel = Path(os.path.relpath(p, repo_root))
    else:
        rel = p
    return rel.as_posix().lstrip("./")


def load_gosec_issues(report_path: Path, repo_root: Path) -> list[dict[str, Any]]:
    with report_path.open("r", encoding="utf-8") as fh:
        data = json.load(fh)
    issues = data.get("Issues") or []
    normalized: list[dict[str, Any]] = []
    for issue in issues:
        severity = str(issue.get("severity", "")).upper()
        if severity not in TRACKED_SEVERITIES:
            continue
        normalized.append(
            {
                "severity": severity,
                "rule_id": str(issue.get("rule_id", "")),
                "file": normalize_path(str(issue.get("file", "")), repo_root),
                "line": str(issue.get("line", "1")).split("-", 1)[0],
                "details": str(issue.get("details", "")),
            }
        )
    return normalized


def issue_key(issue: dict[str, Any]) -> tuple[str, str, str, str]:
    return (
        issue["severity"],
        issue["rule_id"],
        issue["file"],
        issue["details"],
    )


def generate_baseline(issues: list[dict[str, Any]], baseline_path: Path) -> None:
    counts = collections.Counter(issue_key(i) for i in issues)
    entries = [
        {
            "severity": sev,
            "rule_id": rule_id,
            "file": file_path,
            "details": details,
            "count": count,
        }
        for (sev, rule_id, file_path, details), count in sorted(counts.items())
    ]
    summary = {
        sev: sum(c for (s, _, _, _), c in counts.items() if s == sev)
        for sev in TRACKED_SEVERITIES
    }
    payload = {
        "summary": summary,
        "entries": entries,
    }
    baseline_path.parent.mkdir(parents=True, exist_ok=True)
    with baseline_path.open("w", encoding="utf-8") as fh:
        json.dump(payload, fh, indent=2)
        fh.write("\n")
    print(f"Wrote baseline to {baseline_path} ({summary})")


def load_baseline(baseline_path: Path) -> dict[tuple[str, str, str, str], int]:
    with baseline_path.open("r", encoding="utf-8") as fh:
        data = json.load(fh)
    counts: dict[tuple[str, str, str, str], int] = {}
    for entry in data.get("entries") or []:
        key = (
            str(entry["severity"]).upper(),
            str(entry["rule_id"]),
            str(entry["file"]),
            str(entry["details"]),
        )
        counts[key] = int(entry["count"])
    return counts


def check_against_baseline(
    issues: list[dict[str, Any]], baseline_path: Path
) -> int:
    baseline_counts = load_baseline(baseline_path)
    current_counts = collections.Counter(issue_key(i) for i in issues)

    issues_by_key: dict[tuple[str, str, str, str], list[dict[str, Any]]] = (
        collections.defaultdict(list)
    )
    for issue in issues:
        issues_by_key[issue_key(issue)].append(issue)

    regressions: list[tuple[tuple[str, str, str, str], int, int]] = []
    for key, cur_count in sorted(current_counts.items()):
        base_count = baseline_counts.get(key, 0)
        if cur_count > base_count:
            regressions.append((key, base_count, cur_count))

    # Report existing MEDIUM findings as GitHub Actions warnings so contributors
    # see them as annotations without failing the PR on pre-existing debt.
    for issue in sorted(
        (i for i in issues if i["severity"] == "MEDIUM"),
        key=lambda i: (i["file"], int(i["line"]) if i["line"].isdigit() else 0, i["rule_id"]),
    ):
        print(
            f"::warning file={issue['file']},line={issue['line']},"
            f"title=gosec {issue['rule_id']} (MEDIUM)::{issue['details']}"
        )

    cur_summary = {
        sev: sum(c for (s, _, _, _), c in current_counts.items() if s == sev)
        for sev in TRACKED_SEVERITIES
    }
    base_summary = {
        sev: sum(c for (s, _, _, _), c in baseline_counts.items() if s == sev)
        for sev in TRACKED_SEVERITIES
    }
    print(
        f"gosec summary: HIGH={cur_summary['HIGH']} (baseline {base_summary['HIGH']}), "
        f"MEDIUM={cur_summary['MEDIUM']} (baseline {base_summary['MEDIUM']})"
    )

    if regressions:
        print("\ngosec baseline gate FAILED — new or regressed findings detected:", file=sys.stderr)
        for key, base_count, cur_count in regressions:
            sev, rule_id, file_path, details = key
            sample = issues_by_key[key][0]
            print(
                f"::error file={file_path},line={sample['line']},"
                f"title=gosec {rule_id} ({sev} regression)::"
                f"{details} (count {cur_count} > baseline {base_count})"
            )
            print(
                f"  - [{sev}] {rule_id} in {file_path}:{sample['line']} — "
                f"{details} (current={cur_count}, baseline={base_count})",
                file=sys.stderr,
            )
        return 1

    print("gosec baseline gate PASSED — no new HIGH findings or regressions above baseline.")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("report", type=Path, help="Path to gosec JSON report")
    parser.add_argument("baseline", type=Path, help="Path to checked-in baseline JSON")
    parser.add_argument(
        "--repo-root",
        type=Path,
        default=Path.cwd(),
        help="Repository root for normalizing file paths (default: cwd)",
    )
    parser.add_argument(
        "--generate",
        action="store_true",
        help="Generate/overwrite the baseline file from the gosec JSON report",
    )
    args = parser.parse_args()

    issues = load_gosec_issues(args.report, args.repo_root.resolve())
    if args.generate:
        generate_baseline(issues, args.baseline)
        return 0
    return check_against_baseline(issues, args.baseline)


if __name__ == "__main__":
    raise SystemExit(main())
