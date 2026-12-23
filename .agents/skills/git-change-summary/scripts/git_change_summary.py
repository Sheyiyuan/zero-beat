#!/usr/bin/env python3
"""Summarize Git commits and net changes for a closed date interval."""

from __future__ import annotations

import argparse
import datetime as dt
import json
import re
import subprocess
from collections import Counter
from pathlib import Path, PurePosixPath


def run_git(repo: Path, *args: str) -> str:
    completed = subprocess.run(
        ["git", *args],
        cwd=repo,
        check=True,
        text=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    return completed.stdout


def parse_date(value: str) -> dt.date:
    try:
        return dt.date.fromisoformat(value)
    except ValueError as error:
        raise argparse.ArgumentTypeError("date must use YYYY-MM-DD") from error


def commit_rows(
    repo: Path,
    ref: str,
    since: str,
    until: str,
    path: str,
    no_merges: bool,
) -> list[dict[str, str]]:
    args = [
        "log",
        ref,
        f"--since={since}",
        f"--until={until}",
        "--date=short",
        "--format=%H%x1f%h%x1f%ad%x1f%an%x1f%s%x1e",
    ]
    if no_merges:
        args.append("--no-merges")
    args.extend(["--", path])
    output = run_git(repo, *args)
    rows: list[dict[str, str]] = []
    for record in output.split("\x1e"):
        record = record.strip()
        if not record:
            continue
        full_sha, short_sha, date, author, subject = record.split("\x1f", 4)
        rows.append(
            {
                "sha": full_sha,
                "short_sha": short_sha,
                "date": date,
                "author": author,
                "subject": subject,
            }
        )
    return rows


def parse_shortstat(value: str) -> dict[str, int]:
    fields = {"files_changed": 0, "insertions": 0, "deletions": 0}
    patterns = {
        "files_changed": r"(\d+) files? changed",
        "insertions": r"(\d+) insertions?\(\+\)",
        "deletions": r"(\d+) deletions?\(-\)",
    }
    for key, pattern in patterns.items():
        match = re.search(pattern, value)
        if match:
            fields[key] = int(match.group(1))
    return fields


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--since", required=True, type=parse_date)
    parser.add_argument("--until", required=True, type=parse_date)
    parser.add_argument("--repo", type=Path, default=Path.cwd())
    parser.add_argument("--ref", default="HEAD")
    parser.add_argument("--path", help="limit the summary to a path (default: whole repository)")
    parser.add_argument("--timezone", default="+0800")
    args = parser.parse_args()

    if args.until < args.since:
        parser.error("--until must not be earlier than --since")

    repo = args.repo.resolve()
    root = Path(run_git(repo, "rev-parse", "--show-toplevel").removesuffix("\n"))
    pathspec = args.path if args.path is not None else "."
    if args.path is None:
        repo = root
    since_stamp = f"{args.since.isoformat()} 00:00:00 {args.timezone}"
    until_stamp = f"{args.until.isoformat()} 23:59:59 {args.timezone}"
    previous_day_stamp = (
        f"{(args.since - dt.timedelta(days=1)).isoformat()} 23:59:59 "
        f"{args.timezone}"
    )

    all_records = commit_rows(
        repo, args.ref, since_stamp, until_stamp, pathspec, no_merges=False
    )
    commits = commit_rows(
        repo, args.ref, since_stamp, until_stamp, pathspec, no_merges=True
    )
    base = run_git(
        repo, "rev-list", "-1", f"--before={previous_day_stamp}", args.ref
    ).strip()
    end = run_git(
        repo, "rev-list", "-1", f"--before={until_stamp}", args.ref
    ).strip()

    net = {"files_changed": 0, "insertions": 0, "deletions": 0}
    test_status: Counter[str] = Counter()
    if base and end:
        net = parse_shortstat(
            run_git(repo, "diff", "--shortstat", f"{base}..{end}", "--", pathspec)
        )
        path = PurePosixPath(pathspec)
        test_paths = [str(path / "test"), str(path / "integration_test")]
        for line in run_git(
            repo, "diff", "--name-status", f"{base}..{end}", "--", *test_paths
        ).splitlines():
            if line:
                test_status[line.split("\t", 1)[0]] += 1

    result = {
        "period": {
            "since": args.since.isoformat(),
            "until": args.until.isoformat(),
            "timezone": args.timezone,
        },
        "ref": args.ref,
        "path": pathspec,
        "record_count": len(all_records),
        "commit_count": len(commits),
        "merge_count": len(all_records) - len(commits),
        "date_counts": dict(sorted(Counter(row["date"] for row in commits).items())),
        "author_counts": dict(Counter(row["author"] for row in commits).most_common()),
        "commits": commits,
        "net_diff": net,
        "test_files": {
            "added": test_status["A"],
            "modified": test_status["M"],
            "deleted": test_status["D"],
            "renamed": sum(
                count for status, count in test_status.items() if status.startswith("R")
            ),
        },
        "base_commit": base,
        "end_commit": end,
    }
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
