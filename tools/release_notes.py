#!/usr/bin/env python3
"""Generate changelog.json and apply PR type/breaking labels at release time.

Invoked by `.github/workflows/release.yml` on tag pushes (`v*`).
Writes nothing to `main`.
"""

from __future__ import annotations

import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import urllib.error
import urllib.request

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

from pr_title import extract_breaking_section, parse_title  # noqa: E402

_FALLBACK_ISSUE_RE = re.compile(r"^(?P<summary>.+?)\s+\(#(?P<issue>\d+)\)$")

LABEL_SPECS: dict[str, tuple[str, str]] = {
    "breaking": ("e11d21", "Breaking change: needs migration notes"),
    "type:feat": ("0e8a16", "New feature"),
    "type:fix": ("d73a4a", "Bug fix"),
    "type:perf": ("fbca04", "Performance improvement"),
    "type:refactor": ("5319e7", "Code refactoring"),
    "type:docs": ("0075ca", "Documentation"),
    "type:ci": ("bfd4f2", "Continuous integration"),
    "type:chore": ("fef2c0", "Maintenance / chore"),
    "type:test": ("c2e0c6", "Tests"),
}


def strip_v(tag: str) -> str:
    return tag[1:] if tag.startswith("v") else tag


def pr_to_entry(pr: dict) -> dict:
    """Convert a GitHub PR object into a changelog.json entry."""
    raw_title = (pr.get("title") or "").strip()
    pr_number = int(pr["number"])
    body = pr.get("body") or ""

    parsed = parse_title(raw_title, allow_scope=True)
    if parsed is not None:
        issue = parsed.issue
        if issue == pr_number:
            issue = None
        entry: dict = {
            "type": parsed.type,
            "breaking": parsed.breaking,
            "title": parsed.summary,
            "pr": pr_number,
            "issue": issue,
        }
        if parsed.breaking:
            notes = extract_breaking_section(body)
            if notes:
                entry["breaking_notes"] = notes
        return entry

    issue = None
    summary = raw_title
    match = _FALLBACK_ISSUE_RE.match(raw_title)
    if match:
        candidate = int(match.group("issue"))
        if candidate != pr_number:
            issue = candidate
            summary = match.group("summary").strip()

    return {
        "type": "other",
        "breaking": False,
        "title": summary,
        "pr": pr_number,
        "issue": issue,
    }


def labels_for_entry(entry: dict) -> list[str]:
    """Return the GitHub labels to apply to a PR for `.github/release.yml`."""
    labels: list[str] = []
    entry_type = entry.get("type", "")
    if entry_type and entry_type != "other":
        labels.append(f"type:{entry_type}")
    if entry.get("breaking"):
        labels.append("breaking")
    return labels


def build_changelog(
    version: str,
    date_str: str,
    previous_version: str | None,
    prs: list[dict],
) -> dict:
    """Build the changelog.json payload."""
    return {
        "version": strip_v(version),
        "date": date_str,
        "previous_version": strip_v(previous_version) if previous_version else None,
        "entries": [pr_to_entry(pr) for pr in prs],
    }


def _run_git(args: list[str]) -> str:
    proc = subprocess.run(
        ["git", *args],
        check=True,
        capture_output=True,
        text=True,
    )
    return proc.stdout


def find_previous_tag(tag: str) -> str | None:
    """Find the nearest `v*` tag before `<tag>`, in history order.

    A stable tag (no `-`) skips the `-rc.N` tags, so its notes cover everything
    since the previous stable. A pre-release tag compares with the nearest tag
    of any kind.
    """
    args = ["describe", "--tags", "--abbrev=0", "--match", "v[0-9]*"]
    if "-" not in tag:
        args += ["--exclude", "v*-*"]
    args.append(f"{tag}^")
    try:
        out = _run_git(args)
    except subprocess.CalledProcessError:
        return None
    candidate = out.strip()
    return candidate if candidate and candidate != tag else None


def list_commits(prev_tag: str | None, tag: str) -> list[str]:
    """List first-parent commit SHAs in `(prev_tag, tag]`."""
    rev_range = f"{prev_tag}..{tag}" if prev_tag else tag
    out = _run_git(["rev-list", "--first-parent", rev_range])
    return [line.strip() for line in out.splitlines() if line.strip()]


def github_api(
    method: str,
    path: str,
    token: str,
    payload: dict | None = None,
) -> tuple[int, object]:
    url = f"https://api.github.com{path}"
    data = json.dumps(payload).encode("utf-8") if payload is not None else None
    req = urllib.request.Request(
        url,
        data=data,
        method=method,
        headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/vnd.github+json",
            "X-GitHub-Api-Version": "2022-11-28",
            "User-Agent": "odea-release-notes",
            **({"Content-Type": "application/json"} if data is not None else {}),
        },
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            raw = resp.read().decode("utf-8")
            return resp.status, json.loads(raw) if raw else None
    except urllib.error.HTTPError as err:
        raw = err.read().decode("utf-8", errors="replace")
        try:
            body = json.loads(raw)
        except json.JSONDecodeError:
            body = raw
        return err.code, body


def fetch_merged_prs(repo: str, commits: list[str], token: str) -> list[dict]:
    """Resolve merged PRs associated with the given commit SHAs."""
    seen: set[int] = set()
    prs: list[dict] = []
    for sha in commits:
        status, data = github_api("GET", f"/repos/{repo}/commits/{sha}/pulls", token)
        if status != 200 or not isinstance(data, list):
            print(
                f"WARN: GET /repos/{repo}/commits/{sha}/pulls returned HTTP {status}",
                file=sys.stderr,
            )
            continue
        for pr in data:
            if not pr.get("merged_at"):
                continue
            num = int(pr["number"])
            if num in seen:
                continue
            seen.add(num)
            prs.append(pr)
    return prs


def ensure_labels_exist(repo: str, label_names: set[str], token: str) -> None:
    """Ensure every label in `label_names` exists in the repository."""
    for name in sorted(label_names):
        color, desc = LABEL_SPECS.get(name, ("ededed", "Release category"))
        status, body = github_api(
            "POST",
            f"/repos/{repo}/labels",
            token,
            {"name": name, "color": color, "description": desc},
        )
        if status in (200, 201, 422):
            continue
        print(
            f"WARN: could not ensure label {name!r} (HTTP {status}): {body}",
            file=sys.stderr,
        )


def apply_pr_labels(repo: str, pr_number: int, labels: list[str], token: str) -> None:
    if not labels:
        return
    status, body = github_api(
        "POST",
        f"/repos/{repo}/issues/{pr_number}/labels",
        token,
        {"labels": labels},
    )
    if status not in (200, 201):
        print(
            f"WARN: could not apply labels {labels} to PR #{pr_number} (HTTP {status}): {body}",
            file=sys.stderr,
        )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Generate changelog.json and apply PR labels for a release tag."
    )
    parser.add_argument("--tag", required=True, help="Release tag (e.g. v0.3.0)")
    parser.add_argument("--repo", required=True, help="GitHub repo (owner/name)")
    parser.add_argument(
        "--output", required=True, help="Output path for changelog.json"
    )
    parser.add_argument(
        "--apply-labels",
        action="store_true",
        help="Ensure type:* / breaking labels exist and apply them to merged PRs",
    )
    parser.add_argument(
        "--github-output",
        default=os.environ.get("GITHUB_OUTPUT", ""),
        help="Optional GITHUB_OUTPUT file to write previous_tag",
    )
    args = parser.parse_args(argv)

    token = os.environ.get("GITHUB_TOKEN", "")
    if not token:
        print("ERROR: GITHUB_TOKEN is required", file=sys.stderr)
        return 1

    prev_tag = find_previous_tag(args.tag)
    commits = list_commits(prev_tag, args.tag)
    prs = fetch_merged_prs(args.repo, commits, token)

    date_str = datetime.now(timezone.utc).strftime("%Y-%m-%d")
    changelog = build_changelog(args.tag, date_str, prev_tag, prs)

    if args.apply_labels:
        needed_labels: set[str] = set()
        pr_label_plan: list[tuple[int, list[str]]] = []
        for entry in changelog["entries"]:
            labels = labels_for_entry(entry)
            if labels:
                needed_labels.update(labels)
                pr_label_plan.append((entry["pr"], labels))
        ensure_labels_exist(args.repo, needed_labels, token)
        for pr_number, labels in pr_label_plan:
            apply_pr_labels(args.repo, pr_number, labels, token)

    out_path = Path(args.output)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text(json.dumps(changelog, indent=2) + "\n", encoding="utf-8")

    if args.github_output:
        with open(args.github_output, "a", encoding="utf-8") as fh:
            fh.write(f"previous_tag={prev_tag or ''}\n")

    print(
        f"Generated {out_path} for {args.tag} "
        f"(previous={prev_tag or 'none'}, entries={len(changelog['entries'])})"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
