#!/usr/bin/env python3
"""Refuse a pull request that weakens a check instead of satisfying it (issue #1204).

The branch is compared with its base. The check fails when the change:
- raises a ceiling or adds an entry to an exception list (JSON ceilings, the line-1
  `// typecheck-ceiling: N` of `web/js` modules, `tools/leak-gate-allow.txt`);
- adds `t.Skip`, `test.skip`, `nolint`, `@ts-ignore` or `@ts-nocheck`;
- removes a test without removing the code it covers;
- modifies or deletes a migration already present on the base;
- adds a dependency (Go module, GitHub Action) without a `## Dependency` section in the PR body.

A maintainer accepts an exception by putting the `guard-exception` label on the pull request.
Agents never set it. The decision functions are pure; only `collect` and `main` touch git.

Usage: python3 tools/no_bypass.py check --base <rev>   # PR_BODY and PR_LABELS (JSON list) from env
"""

from __future__ import annotations

import argparse
from dataclasses import dataclass, field
import json
import os
import re
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pr_title  # noqa: E402

EXCEPTION_LABEL = "guard-exception"
CEILING_JSONS = (
    "server/internal/architecture_baseline.json",
    "tests/front/architecture-ceilings.json",
    "tests/front/types/api-untyped-ceiling.json",
)
EXCEPTION_LIST_FILES = ("tools/leak-gate-allow.txt",)
MIGRATIONS_DIR = "server/db/migrations/"
GO_MODS = ("server/go.mod", "connector/go.mod", "shared/go.mod")
SCANNED_EXT = (".go", ".js", ".mjs", ".cjs", ".ts", ".tsx")

_CEILING_LINE = re.compile(r"^// typecheck-ceiling: (\d+)")
_SKIP_RE = re.compile(
    r"\b[tb]\.Skip(?:f|Now)?\(|\b(?:test|it|describe)\.skip\(|nolint|@ts-ignore|@ts-nocheck"
)
_GO_TEST = re.compile(r"^\s*func (Test\w+)\(")
_JS_TEST = re.compile(r"""^\s*(?:test|it)\(\s*(['"`])(.+?)\1""")
_PY_TEST = re.compile(r"^\s*def (test_\w+)\(")
_GO_REQUIRE = re.compile(r"^\s*(?:require\s+)?([\w.\-~]+\.[\w.\-]+/[\w.\-/~]+)\s+v\d")
_ACTION_USE = re.compile(r"^\s*(?:-\s+)?uses:\s*([\w.\-]+/[\w.\-]+)(?:/[\w.\-/]+)?@", re.M)
_DIFF_HEADER = re.compile(r"^diff --git a/(.+) b/(.+)$")


@dataclass
class Change:
    """What the branch changed, as plain data so every rule is testable without git."""

    statuses: dict[str, str] = field(default_factory=dict)  # path -> A, M or D
    base: dict[str, str] = field(default_factory=dict)  # path -> text on the base
    head: dict[str, str] = field(default_factory=dict)  # path -> text on the branch
    added: dict[str, list[str]] = field(default_factory=dict)  # path -> added lines
    removed: dict[str, list[str]] = field(default_factory=dict)  # path -> removed lines


def is_test_path(path: str) -> bool:
    name = path.rsplit("/", 1)[-1]
    return (
        name.endswith("_test.go")
        or re.search(r"\.test\.(mjs|js|cjs|ts)$", name) is not None
        or name.endswith("_test.py")
        or name.startswith("test_")
    )


def _flatten(node: object, prefix: tuple[str, ...] = ()) -> dict[tuple[str, ...], int]:
    if isinstance(node, bool):
        return {}
    if isinstance(node, int):
        return {prefix: node}
    if isinstance(node, dict):
        out: dict[tuple[str, ...], int] = {}
        for key, value in node.items():
            out.update(_flatten(value, prefix + (str(key),)))
        return out
    if isinstance(node, list):
        return {prefix + (str(item),): 1 for item in node}
    return {}


def check_json_ceiling(path: str, base_text: str | None, head_text: str | None) -> list[str]:
    """A number may go down, never up; a new key counts from zero; a list may not grow."""
    if head_text is None:
        return []
    base = _flatten(json.loads(base_text)) if base_text else {}
    errors = []
    for key, value in sorted(_flatten(json.loads(head_text)).items()):
        before = base.get(key, 0)
        if value > before:
            errors.append(f"{path}: ceiling or exception {'/'.join(key)} goes from {before} to {value}")
    return errors


def _line_ceiling(text: str | None) -> int:
    match = _CEILING_LINE.match((text or "").split("\n", 1)[0])
    return int(match.group(1)) if match else 0


def check_typecheck_ceiling(path: str, base_text: str | None, head_text: str | None) -> list[str]:
    before, after = _line_ceiling(base_text), _line_ceiling(head_text)
    if after > before:
        return [f"{path}: typecheck ceiling goes from {before} to {after}"]
    return []


def check_exception_list(path: str, added: list[str]) -> list[str]:
    entries = [line for line in added if line.strip() and not line.lstrip().startswith("#")]
    return [f"{path}: adds exception entry {line.strip()!r}" for line in entries]


def check_silencers(path: str, added: list[str]) -> list[str]:
    if not path.endswith(SCANNED_EXT):
        return []
    return [f"{path}: adds {m.group(0).rstrip('(')!r} ({line.strip()[:60]})"
            for line in added if (m := _SKIP_RE.search(line))]


def check_migrations(statuses: dict[str, str]) -> list[str]:
    return [f"{path}: released migration {'deleted' if st == 'D' else 'modified'}; add a new numbered one"
            for path, st in sorted(statuses.items())
            if path.startswith(MIGRATIONS_DIR) and st in ("M", "D")]


def _test_names(path: str, lines: list[str]) -> set[str]:
    names = set()
    for line in lines:
        for regex, group in ((_GO_TEST, 1), (_JS_TEST, 2), (_PY_TEST, 1)):
            match = regex.match(line)
            if match:
                names.add(match.group(group))
    return names


def _covered_by_deletion(test_path: str, base_text: str, deleted: list[str]) -> bool:
    """True when a source file this test covers is deleted in the same change."""
    directory, _, name = test_path.rpartition("/")
    for source in deleted:
        src_dir, _, src_name = source.rpartition("/")
        stem = src_name.rsplit(".", 1)[0]
        if test_path.endswith("_test.go"):
            if src_dir == directory and src_name == name[: -len("_test.go")] + ".go":
                return True
        elif re.search(r"(?<![\w-])" + re.escape(src_name if src_name.endswith(".js") else stem) + r"(?![\w-])", base_text):
            return True
    return False


def check_removed_tests(change: Change) -> list[str]:
    deleted = [p for p, st in change.statuses.items() if st == "D" and not is_test_path(p)]
    readded = set().union(*(_test_names(p, ls) for p, ls in change.added.items())) if change.added else set()
    errors = []
    for path, status in sorted(change.statuses.items()):
        if not is_test_path(path) or path not in change.removed and status != "D":
            continue
        lost = _test_names(path, change.removed.get(path, [])) - readded
        if status == "D" and not lost:
            lost = {"(whole file)"}
        if lost and not _covered_by_deletion(path, change.base.get(path, ""), deleted):
            errors.append(f"{path}: removes test(s) {', '.join(sorted(lost))} without removing the code they cover")
    return errors


def _go_modules(text: str | None) -> set[str]:
    return {m.group(1) for line in (text or "").splitlines() if (m := _GO_REQUIRE.match(line))}


def added_dependencies(change: Change) -> list[str]:
    found = []
    for path in change.head:
        if path in GO_MODS:
            found += [f"{path}: {m}" for m in sorted(_go_modules(change.head[path]) - _go_modules(change.base.get(path)))]
        elif path.startswith(".github/workflows/") and path.endswith((".yml", ".yaml")):
            old = set(_ACTION_USE.findall(change.base.get(path, "")))
            found += [f"{path}: action {a}" for a in sorted(set(_ACTION_USE.findall(change.head[path])) - old)]
    return found


def check_dependencies(change: Change, body: str) -> list[str]:
    added = added_dependencies(change)
    if added and not pr_title.extract_section(body, "Dependency"):
        return [f"dependency added without a '## Dependency' section in the PR description: {d}" for d in added]
    return []


def run_checks(change: Change, body: str) -> list[str]:
    errors = check_migrations(change.statuses)
    for path, status in sorted(change.statuses.items()):
        if status == "D":
            continue
        if path in CEILING_JSONS:
            errors += check_json_ceiling(path, change.base.get(path), change.head.get(path))
        if path.startswith("web/js/") and path.endswith(".js"):
            errors += check_typecheck_ceiling(path, change.base.get(path), change.head.get(path))
        if path in EXCEPTION_LIST_FILES:
            errors += check_exception_list(path, change.added.get(path, []))
        errors += check_silencers(path, change.added.get(path, []))
    return errors + check_removed_tests(change) + check_dependencies(change, body)


def decide(errors: list[str], labels: list[str]) -> int:
    """Exit code: 0 when clean or when a maintainer put the exception label, else 1."""
    if errors and EXCEPTION_LABEL in labels:
        print(f"Exception accepted by the '{EXCEPTION_LABEL}' label; findings:", file=sys.stderr)
        for err in errors:
            print(f"  accepted: {err}", file=sys.stderr)
        return 0
    for err in errors:
        print(f"ERROR: {err}", file=sys.stderr)
    if errors:
        print(f"Fix the cause, not the check. Only a maintainer may accept it with the '{EXCEPTION_LABEL}' label.",
              file=sys.stderr)
        return 1
    print("OK: no check weakened")
    return 0


def parse_diff(diff_text: str) -> tuple[dict[str, list[str]], dict[str, list[str]]]:
    added: dict[str, list[str]] = {}
    removed: dict[str, list[str]] = {}
    path, in_hunk = None, False
    for line in diff_text.splitlines():
        header = _DIFF_HEADER.match(line)
        if header:
            path, in_hunk = header.group(2), False
        elif line.startswith("@@"):
            in_hunk = True
        elif in_hunk and path and line[:1] == "+":
            added.setdefault(path, []).append(line[1:])
        elif in_hunk and path and line[:1] == "-":
            removed.setdefault(path, []).append(line[1:])
    return added, removed


def _git(*args: str) -> str:
    return subprocess.run(["git", *args], check=True, capture_output=True, text=True).stdout


def _show(rev: str, path: str) -> str | None:
    run = subprocess.run(["git", "show", f"{rev}:{path}"], capture_output=True, text=True)
    return run.stdout if run.returncode == 0 else None


def collect(base_rev: str) -> Change:
    mb = _git("merge-base", base_rev, "HEAD").strip()
    change = Change()
    for line in _git("diff", "--name-status", "--no-renames", mb, "HEAD").splitlines():
        status, _, path = line.partition("\t")
        change.statuses[path] = status[:1]
    change.added, change.removed = parse_diff(_git("diff", "-U0", "--no-renames", "--no-color", mb, "HEAD"))
    for path, status in change.statuses.items():
        if status != "A":
            text = _show(mb, path)
            if text is not None and (is_test_path(path) or path in CEILING_JSONS or path in GO_MODS
                                     or path.startswith((".github/workflows/", "web/js/"))):
                change.base[path] = text
        if status != "D":
            text = _show("HEAD", path)
            if text is not None and (path in CEILING_JSONS or path in GO_MODS
                                     or path.startswith((".github/workflows/", "web/js/"))):
                change.head[path] = text
    return change


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Refuse a pull request that weakens a check.")
    sub = parser.add_subparsers(dest="cmd", required=True)
    check = sub.add_parser("check", help="Compare HEAD with the base revision")
    check.add_argument("--base", required=True, help="Base revision (e.g. github/main, or HEAD^1 in CI)")
    args = parser.parse_args(argv)
    labels = json.loads(os.environ.get("PR_LABELS") or "[]")
    return decide(run_checks(collect(args.base), os.environ.get("PR_BODY", "")), labels)


if __name__ == "__main__":
    raise SystemExit(main())
