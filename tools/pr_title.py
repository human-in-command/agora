#!/usr/bin/env python3
"""Validate and parse Odea pull request titles and breaking-change sections.

Convention (issue #49):
    <type>[!]: <summary> (#<issue>)

Allowed types: feat, fix, perf, refactor, docs, ci, chore, test.
- `!` after <type> marks a breaking change and requires a non-empty
  `## Breaking` section in the PR description.
- `(#<issue>)` is required only for `feat`, `fix`, and `perf`
  (optional for `refactor`, `docs`, `ci`, `chore`, and `test`).
"""

from __future__ import annotations

import argparse
from collections.abc import Sequence
from dataclasses import dataclass
import os
import re
import sys

ALLOWED_TYPES: tuple[str, ...] = (
    "feat",
    "fix",
    "perf",
    "refactor",
    "docs",
    "ci",
    "chore",
    "test",
)
ISSUE_REQUIRED_TYPES: frozenset[str] = frozenset({"feat", "fix", "perf"})

_STRICT_TITLE_RE = re.compile(r"^(?P<type>[a-z]+)(?P<breaking>!)?:\s(?P<rest>.+)$")
_LENIENT_TITLE_RE = re.compile(
    r"^(?P<type>[a-z]+)(?:\([^)]+\))?(?P<breaking>!)?:\s+(?P<rest>.+)$"
)
_TRAILING_ISSUE_RE = re.compile(r"^(?P<summary>.+?)\s+\(#(?P<issue>\d+)\)$")
_NEXT_HEADING_RE = re.compile(r"(?m)^#{1,6}[ \t]+")
_HTML_COMMENT_RE = re.compile(r"<!--.*?-->", re.DOTALL)
_UNIT_TEST_SUFFIXES: tuple[str, ...] = (
    "_test.go",
    ".test.mjs",
    ".test.js",
    "_test.py",
)


@dataclass(frozen=True)
class ParsedTitle:
    type: str
    breaking: bool
    summary: str
    issue: int | None


def parse_title(title: str, *, allow_scope: bool = False) -> ParsedTitle | None:
    """Parse a PR title. Returns None if it does not match the convention."""
    if not title or "\n" in title or "\r" in title:
        return None
    if not allow_scope and title != title.strip():
        return None

    pattern = _LENIENT_TITLE_RE if allow_scope else _STRICT_TITLE_RE
    match = pattern.match(title.strip() if allow_scope else title)
    if not match:
        return None

    pr_type = match.group("type")
    if pr_type not in ALLOWED_TYPES:
        return None

    breaking = bool(match.group("breaking"))
    rest = match.group("rest")
    if not allow_scope and (rest != rest.strip() or rest.startswith(" ")):
        return None
    rest = rest.strip()
    if not rest:
        return None

    issue: int | None = None
    summary = rest
    issue_match = _TRAILING_ISSUE_RE.match(rest)
    if issue_match:
        summary = issue_match.group("summary").strip()
        issue = int(issue_match.group("issue"))

    if not summary:
        return None

    return ParsedTitle(
        type=pr_type,
        breaking=breaking,
        summary=summary,
        issue=issue,
    )


def extract_section(body: str, heading: str) -> str:
    """Return the cleaned text under `## <heading>`, or empty string if absent/empty."""
    if not body:
        return ""
    match = re.search(rf"(?im)^##[ \t]+{re.escape(heading)}[ \t]*\r?$", body)
    if not match:
        return ""

    after = body[match.end() :]
    next_heading = _NEXT_HEADING_RE.search(after)
    section = after[: next_heading.start()] if next_heading else after
    return _HTML_COMMENT_RE.sub("", section).strip()


def extract_breaking_section(body: str) -> str:
    """Return the cleaned text under `## Breaking`, or empty string if absent/empty."""
    return extract_section(body, "Breaking")


def extract_no_unit_test_section(body: str) -> str:
    """Return the cleaned text under `## No unit test`, or empty string if absent/empty."""
    return extract_section(body, "No unit test")


def is_unit_test_file(path: str) -> bool:
    """Return True when path is a unit test file (Go, frontend MJS/JS, or Python)."""
    normalized = path.strip().replace("\\", "/").lstrip("./")
    if not normalized or normalized.startswith("tests/contract/"):
        return False
    name = normalized.rsplit("/", 1)[-1]
    if name.endswith(_UNIT_TEST_SUFFIXES):
        return True
    return name.startswith("test_") and name.endswith(".py")


def validate_pr(
    title: str,
    body: str,
    *,
    changed_files: Sequence[str] | None = None,
) -> list[str]:
    """Validate PR title and description; returns a list of error messages."""
    errors: list[str] = []
    parsed = parse_title(title, allow_scope=False)
    if parsed is None:
        allowed = ", ".join(ALLOWED_TYPES)
        errors.append(
            f"Invalid PR title: {title!r}\n"
            f"  Expected: <type>[!]: <summary> (#<issue>)\n"
            f"  Allowed types: {allowed}\n"
            f"  Issue number is required for: {', '.join(sorted(ISSUE_REQUIRED_TYPES))}"
        )
        return errors

    if parsed.type in ISSUE_REQUIRED_TYPES and parsed.issue is None:
        errors.append(
            f"PR title of type '{parsed.type}' must end with an issue number '(#<issue>)': {title!r}\n"
            f"  Issue number is required for: {', '.join(sorted(ISSUE_REQUIRED_TYPES))}"
        )

    if parsed.breaking:
        breaking_notes = extract_breaking_section(body)
        if not breaking_notes:
            errors.append(
                f"Breaking PR ('{parsed.type}!:') must include a non-empty '## Breaking' "
                "section in the PR description explaining what callers or operators must change."
            )

    if parsed.type == "fix" and changed_files is not None:
        if not any(is_unit_test_file(path) for path in changed_files):
            if not extract_no_unit_test_section(body):
                errors.append(
                    "Fix PR must add or change a unit test "
                    "(*_test.go, *.test.mjs, *.test.js, *_test.py), "
                    "or include a non-empty '## No unit test' section explaining why no unit test is possible.\n"
                    "  See AGENT_GUIDES/axioms.md (axiom 14) and AGENT_GUIDES/testing.md."
                )

    return errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Validate Odea PR title and breaking-change description."
    )
    sub = parser.add_subparsers(dest="cmd", required=True)
    check_cmd = sub.add_parser("check", help="Validate PR title and body")
    check_cmd.add_argument(
        "--title",
        default=None,
        help="PR title (defaults to PR_TITLE environment variable)",
    )
    check_cmd.add_argument(
        "--body",
        default=None,
        help="PR description body (defaults to PR_BODY environment variable)",
    )
    check_cmd.add_argument(
        "--changed-files",
        default=None,
        help="Newline-separated list of changed files (defaults to PR_CHANGED_FILES env var)",
    )

    args = parser.parse_args(argv)
    if args.cmd == "check":
        title = args.title if args.title is not None else os.environ.get("PR_TITLE", "")
        body = args.body if args.body is not None else os.environ.get("PR_BODY", "")
        raw_changed = (
            args.changed_files
            if args.changed_files is not None
            else os.environ.get("PR_CHANGED_FILES")
        )
        changed_files = (
            [line for line in raw_changed.splitlines() if line.strip()]
            if raw_changed is not None
            else None
        )
        errors = validate_pr(title, body, changed_files=changed_files)
        if errors:
            for err in errors:
                print(f"ERROR: {err}", file=sys.stderr)
            return 1
        parsed = parse_title(title, allow_scope=False)
        assert parsed is not None
        print(
            f"OK: type={parsed.type} breaking={parsed.breaking} "
            f"issue={parsed.issue} summary={parsed.summary!r}"
        )
        return 0
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
