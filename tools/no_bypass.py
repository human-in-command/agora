#!/usr/bin/env python3
"""Refuse a pull request that weakens a check instead of satisfying it (issue #1204).

The branch is compared with its base. The check fails when the change:
- raises a ceiling or adds an entry to an exception list (JSON ceilings, the frozen constants of
  `tests/front/architecture.test.mjs`, the line-1 `// typecheck-ceiling: N` of `web/js` modules,
  `tools/leak-gate-allow.txt`), or deletes a ceiling file. An existing entry never goes up; a new
  entry (a split file, a renamed file) is accepted while its category total does not go up;
- adds more test skips or linter/type silencers than it removes;
- removes more tests than it adds, unless it removes the code they cover;
- modifies or deletes a migration already present on the base;
- adds a dependency (Go module, `replace`, `tool`, GitHub Action) without a `## Dependency`
  section in the PR description;
- touches this check or the files that run or configure it.

A `## Test changes` section in the PR description accepts the two test-related cases (fewer
tests, more skips); the `guard-exception` label of a maintainer accepts anything, and is meant for
a ceiling or a migration. Agents never set it; the
label is a convention, not an access control. CI runs this script taken from the base commit, so
a pull request cannot switch it off; touching the check is itself refused without the label.
The decision functions are pure; only `collect` and `main` touch git.

Usage: python3 tools/no_bypass.py check --base <rev>   # PR_BODY and PR_LABELS (JSON list) from env
"""

from __future__ import annotations

import argparse
from dataclasses import dataclass, field
import fnmatch
import json
import os
import re
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import no_bypass_constants  # noqa: E402
import pr_title  # noqa: E402

EXCEPTION_LABEL = "guard-exception"
CEILING_JSONS = (
    "server/internal/architecture_baseline.json",
    "tests/front/architecture-ceilings.json",
    "tests/front/types/api-untyped-ceiling.json",
    "tests/front/screens-strict-ceilings.json",
    "tools/tool_name_ceilings.json",
)
EXCEPTION_LIST_FILES = ("tools/leak-gate-allow.txt",)
PROTECTED = ("tools/no_bypass*.py", "tools/pr_title.py", "tools/leak_gate.py", "tools/screens_typecheck.py",
             "tools/tool_name_guard.py",
             ".github/workflows/no-bypass.yml", ".github/workflows/ci.yml",
             ".golangci.yml")
CHECK_NAME = "Checks Not Bypassed"
CODE_EXT = (".go", ".js", ".mjs", ".cjs", ".ts", ".tsx", ".py")
ARCH_TEST = "tests/front/architecture.test.mjs"
CEILING_FILES = CEILING_JSONS + (ARCH_TEST,)
MIGRATIONS_DIR = "server/db/migrations/"
DEP_FILES = ("go.mod", "go.work")
ACTION_DIRS = (".github/workflows/", ".github/actions/")
TEST_SECTION = "Test changes"
GENERIC_STEMS = frozenset({"index", "main", "mod", "utils", "util", "helpers", "common", "types", "app", "init"})

_CEILING_LINE = re.compile(r"^// typecheck-ceiling: (\d+)")
_COMMON_SILENCER = r"\bnolint\b|@ts-ignore|@ts-nocheck|@ts-expect-error|eslint-disable|lint:ignore|\bnosec\b"
_SILENCERS = {
    (".go",): re.compile(_COMMON_SILENCER + r"|\.Skip(?:f|Now)?\s*\("),
    (".js", ".mjs", ".cjs", ".ts", ".tsx"): re.compile(
        _COMMON_SILENCER
        + r"|\b(?:xit|xdescribe|xtest)\s*\(|\b(?:test|it|describe)\.(?:skip|todo|fixme|only)\b"
        + r"|\bskip\s*:\s*(?!false\b)[^\s,}]"
    ),
    (".py",): re.compile(r"\bunittest\.skip|pytest\.mark\.(?:skip|xfail)|\.skipTest\s*\("),
}
_GO_TEST = re.compile(r"^\s*func (Test\w+)\(")
_JS_TEST = re.compile(r"""^\s*(?:test|it)\(\s*(['"`])(.+?)\1""")
_PY_TEST = re.compile(r"^\s*def (test_\w+)\(")
_GO_KIND = re.compile(r"^(require|replace|tool|use)\b\s*(\(|.*)$")
_ACTION_USE = re.compile(r"""\buses\s*:\s*["']?([\w.\-]+/[\w.\-]+)(?:/[^\s@"']*)?@""")
_DOCKER_USE = re.compile(r"""\buses\s*:\s*["']?docker://([^\s"']+)""")


@dataclass
class Change:
    """What the branch changed, as plain data so every rule is testable without git."""

    statuses: dict[str, str] = field(default_factory=dict)  # path -> A, M, D or R
    renamed: dict[str, str] = field(default_factory=dict)  # new path -> old path
    base: dict[str, str] = field(default_factory=dict)  # path -> text on the base (old path for a rename)
    head: dict[str, str] = field(default_factory=dict)  # path -> text on the branch
    added: dict[str, list[str]] = field(default_factory=dict)  # path -> added lines
    removed: dict[str, list[str]] = field(default_factory=dict)  # path -> removed lines
    known_actions: set[str] = field(default_factory=set)  # actions already used somewhere on the base


def is_test_path(path: str) -> bool:
    name = path.rsplit("/", 1)[-1]
    return (
        name.endswith("_test.go")
        or re.search(r"\.test\.(mjs|js|cjs|ts)$", name) is not None
        or name.endswith("_test.py")
        or name.startswith("test_")
    )


def is_protected(path: str) -> bool:
    return any(fnmatch.fnmatchcase(path, pattern) for pattern in PROTECTED)


def _basename(path: str) -> str:
    return path.rsplit("/", 1)[-1]


# --- ceilings and exception lists -----------------------------------------------------------


def _flatten(node: object, prefix: tuple[str, ...] = ()) -> dict[tuple[str, ...], float]:
    """Numbers by path; lists count one per item. Any other leaf is refused, never skipped."""
    if isinstance(node, bool) or not isinstance(node, (int, float, dict, list)):
        raise ValueError(f"unsupported value at {'/'.join(prefix)}")
    if isinstance(node, (int, float)):
        return {prefix: node}
    if isinstance(node, dict):
        out: dict[tuple[str, ...], float] = {}
        for key, value in node.items():
            out.update(_flatten(value, prefix + (str(key),)))
        return out
    return {prefix + (str(item),): 1 for item in node}


PAIR_CATEGORIES = {"forbidden_imports"}  # (file, import) entries counted as distinct (folder, import) pairs


def _pair(key: tuple[str, ...]) -> tuple[str, str]:
    return key[1].rpartition("/")[0], key[-1]


def compare_ceilings(path: str, base: dict[tuple[str, ...], int], head: dict[tuple[str, ...], int]) -> list[str]:
    """An existing entry never goes up; a new entry is accepted while its category total does not.

    For a pair category, a new (file, import) entry is accepted when its (folder, import) pair is
    already allowed on the base: copying an allowed import into a split file adds nothing."""
    errors = []
    new_by_category: dict[str, list[tuple[str, ...]]] = {}
    base_pairs = {_pair(k) for k in base if k[0] in PAIR_CATEGORIES and len(k) == 3}
    for key, value in sorted(head.items()):
        if key in base:
            if value > base[key]:
                errors.append(f"{path}: ceiling or exception {'/'.join(key)} goes from {base[key]} to {value}")
        elif key[0] in PAIR_CATEGORIES and len(key) == 3:
            if value > 0 and _pair(key) not in base_pairs:
                errors.append(f"{path}: new allowed {key[0]} pair {key[2]} in {_pair(key)[0]}")
        else:
            new_by_category.setdefault(key[0], []).append(key)
    for category, keys in sorted(new_by_category.items()):
        before = sum(v for k, v in base.items() if k[0] == category)
        after = sum(v for k, v in head.items() if k[0] == category)
        if after > before:
            errors.append(f"{path}: {category} total goes from {before} to {after} "
                          f"(new: {', '.join('/'.join(k[1:]) or category for k in keys[:3])})")
    return errors


def check_json_ceiling(path: str, base_text: str | None, head_text: str | None) -> list[str]:
    """Ceilings of a JSON file; lists count one per item."""
    if head_text is None:
        return []
    try:
        base = _flatten(json.loads(base_text)) if base_text else {}
        head = _flatten(json.loads(head_text))
    except ValueError:
        return [f"{path}: not valid JSON of numbers, lists and objects, the ceilings cannot be compared"]
    return compare_ceilings(path, base, head)


def check_js_constants(path: str, base_text: str | None, head_text: str | None) -> list[str]:
    """Frozen constants of the architecture test: same rule as the JSON ceilings, read strictly."""
    if head_text is None:
        return []
    base, head, problems = no_bypass_constants.compare(base_text, head_text)
    return [f"{path}: {problem}" for problem in problems] + compare_ceilings(path, base, head)


def _line_ceiling(text: str | None) -> int:
    match = _CEILING_LINE.match((text or "").split("\n", 1)[0])
    return int(match.group(1)) if match else 0


def check_typecheck_ceiling(change: Change) -> list[str]:
    """A module's own ceiling never goes up; new modules are accepted while the total does not."""
    errors = []
    before = after = 0
    for path, status in sorted(change.statuses.items()):
        if not (path.startswith("web/js/") and path.endswith(".js")):
            continue
        old = _line_ceiling(change.base.get(path)) if status != "A" else 0
        new = _line_ceiling(change.head.get(path)) if status != "D" else 0
        before, after = before + old, after + new
        if status in ("M", "R") and new > old:
            errors.append(f"{path}: typecheck ceiling goes from {old} to {new}")
    if after > before:
        errors.append(f"web/js: typecheck ceilings total goes from {before} to {after}")
    return errors


def check_exception_list(path: str, added: list[str]) -> list[str]:
    entries = [line for line in added if line.strip() and not line.lstrip().startswith("#")]
    return [f"{path}: adds exception entry {line.strip()!r}" for line in entries]


def check_deleted_ceilings(statuses: dict[str, str], renamed: dict[str, str]) -> list[str]:
    """A ceiling or exception file deleted or moved away loses its history."""
    gone = {p for p, st in statuses.items() if st == "D"} | set(renamed.values())
    return [f"{p}: ceiling or exception file deleted or moved" for p in CEILING_FILES + EXCEPTION_LIST_FILES if p in gone]


# --- silencers, protected files, migrations ------------------------------------------------


def _silencer_regex(path: str) -> re.Pattern[str] | None:
    if is_protected(path):
        return None
    for exts, regex in _SILENCERS.items():
        if path.endswith(exts):
            return regex
    return None


def _silencer_lines(lines_by_path: dict[str, list[str]]) -> list[str]:
    found = []
    for path, lines in sorted(lines_by_path.items()):
        regex = _silencer_regex(path)
        found += [f"{path}: {line.strip()[:60]}" for line in lines if regex and regex.search(line)]
    return found


def check_silencers(change: Change, body: str) -> list[str]:
    """More skips or silencers than the change removes, unless the PR explains them."""
    added, removed = _silencer_lines(change.added), _silencer_lines(change.removed)
    if len(added) <= len(removed) or pr_title.extract_section(body, TEST_SECTION):
        return []
    return [f"adds {len(added) - len(removed)} more test skip(s) or linter silencer(s) than it removes "
            f"(describe them in a '## {TEST_SECTION}' section): {', '.join(added[:3])}"]


_WORKFLOW_WEAKENING = re.compile(
    r"""continue-on-error\s*:\s*(?:["']?true["']?|\$\{\{\s*true\s*\}\})"""
    r"""|\bif\s*:\s*(?:["']?false["']?|\$\{\{\s*false\s*\}\})\s*(?:#.*)?$""", re.I)


def check_workflows(change: Change) -> list[str]:
    """A workflow may not reuse the check's name, nor gain `continue-on-error: true` or `if: false`."""
    errors = []
    for path, lines in sorted(change.added.items()):
        if not (path.startswith(".github/workflows/") and path.endswith((".yml", ".yaml"))):
            continue
        if path != ".github/workflows/no-bypass.yml" and any(CHECK_NAME in line for line in lines):
            errors.append(f"{path}: reuses the name of the '{CHECK_NAME}' check")
        errors += [f"{path}: adds {line.strip()!r}" for line in lines if _WORKFLOW_WEAKENING.search(line)]
    return errors


def check_protected(change: Change) -> list[str]:
    touched = set(change.statuses) | set(change.renamed.values())
    return [f"{p}: changes the check itself or its configuration" for p in sorted(touched) if is_protected(p)]


def check_migrations(statuses: dict[str, str], renamed: dict[str, str] | None = None) -> list[str]:
    errors = [f"{p}: released migration {'deleted' if st == 'D' else 'modified'}; add a new numbered one"
              for p, st in sorted(statuses.items()) if p.startswith(MIGRATIONS_DIR) and st in ("M", "D", "T")]
    errors += [f"{old}: released migration moved away; add a new numbered one"
               for old in sorted((renamed or {}).values()) if old.startswith(MIGRATIONS_DIR)]
    return errors


# --- removed tests ----------------------------------------------------------------------------


def _test_count(lines: list[str]) -> int:
    return sum(1 for line in lines if _GO_TEST.match(line) or _JS_TEST.match(line) or _PY_TEST.match(line))


def _covered_by_deletion(test_path: str, base_text: str, deleted: list[str]) -> bool:
    """True when a source file this test covers is deleted in the same change."""
    directory = test_path.rpartition("/")[0]
    for source in deleted:
        if not source.endswith(CODE_EXT):
            continue
        src_dir, _, src_name = source.rpartition("/")
        stem = src_name.rsplit(".", 1)[0]
        if test_path.endswith("_test.go"):
            if src_dir == directory and src_name == _basename(test_path)[: -len("_test.go")] + ".go":
                return True
        elif stem not in GENERIC_STEMS:
            token = src_name if src_name.endswith((".js", ".mjs", ".ts")) else stem
            if re.search(r"(?<![\w-])" + re.escape(token) + r"(?![\w-])", base_text):
                return True
    return False


def check_removed_tests(change: Change, body: str) -> list[str]:
    """Tests are counted, not named: a renamed or moved test is neither removed nor added."""
    # (path counted, its removed lines, its base text, covering code deleted?) per vanished test file
    gone: dict[str, tuple[list[str], str]] = {}
    for path, status in change.statuses.items():
        if is_test_path(path) and (status == "D" or path in change.removed):
            gone[path] = (change.removed.get(path, []), change.base.get(path, ""))
    # A test file renamed to a name that is no longer a test file is a deleted test file.
    for new, old in change.renamed.items():
        if is_test_path(old) and not is_test_path(new):
            text = change.base.get(new, "")
            gone[old] = (text.splitlines(), text)
    deleted = [p for p, st in change.statuses.items() if st == "D" and not is_test_path(p)]
    added = sum(_test_count(ls) for p, ls in change.added.items() if is_test_path(p))
    removed, lost = 0, []
    for path, (lines, text) in sorted(gone.items()):
        count = _test_count(lines)
        if count and not _covered_by_deletion(path, text, deleted):
            removed += count
            lost.append(path)
    if removed <= added or pr_title.extract_section(body, TEST_SECTION):
        return []
    return [f"removes {removed - added} more test(s) than it adds without removing the code they cover "
            f"(in {', '.join(lost[:3])}); describe it in a '## {TEST_SECTION}' section"]


# --- dependencies -----------------------------------------------------------------------------


def _go_entries(text: str | None) -> dict[tuple[str, str], bool]:
    """(kind, name) -> is_indirect for require, replace, tool and use directives."""
    entries: dict[tuple[str, str], bool] = {}
    block = None
    for raw in (text or "").splitlines():
        line = raw.split("//")[0].strip()
        if not line:
            continue
        if block and line == ")":
            block = None
            continue
        if block:
            kind, rest = block, line
        else:
            match = _GO_KIND.match(line)
            if not match:
                continue
            if match.group(2) == "(":
                block = match.group(1)
                continue
            kind, rest = match.group(1), match.group(2).strip()
        name = rest if kind == "replace" else rest.split()[0]
        entries[(kind, name)] = "// indirect" in raw
    return entries


def _actions(text: str) -> set[str]:
    return set(_ACTION_USE.findall(text)) | {f"docker://{m}" for m in _DOCKER_USE.findall(text)}


def added_dependencies(change: Change) -> list[str]:
    found = []
    for path in sorted(change.head):
        if _basename(path) in DEP_FILES:
            old = _go_entries(change.base.get(path))
            new = _go_entries(change.head[path])
            known = change.base.get(path[: -len("go.mod")] + "go.sum", "") if path.endswith("go.mod") else ""  # modules the base already hashes
            for (kind, name), indirect in sorted(new.items()):
                if (kind, name) in old or (indirect and re.search(r"^" + re.escape(name) + r" ", known, re.M)):
                    continue
                found.append(f"{path}: {kind} {name}")
        elif path.startswith(ACTION_DIRS) and path.endswith((".yml", ".yaml")):
            old_actions = _actions(change.base.get(path, "")) | change.known_actions
            found += [f"{path}: action {a}" for a in sorted(_actions(change.head[path]) - old_actions)]
    return found


def check_dependencies(change: Change, body: str) -> list[str]:
    added = added_dependencies(change)
    if added and not pr_title.extract_section(body, "Dependency"):
        return [f"dependency added without a '## Dependency' section in the PR description: {d}" for d in added]
    return []


# --- orchestration ----------------------------------------------------------------------------


def run_checks(change: Change, body: str) -> list[str]:
    errors = check_migrations(change.statuses, change.renamed) + check_protected(change)
    errors += check_deleted_ceilings(change.statuses, change.renamed) + check_typecheck_ceiling(change)
    errors += check_workflows(change)
    for path, status in sorted(change.statuses.items()):
        if status == "D":
            continue
        if status == "A" and path in CEILING_JSONS:
            continue  # a ceiling file created from scratch freezes the current state
        if path in CEILING_JSONS:
            errors += check_json_ceiling(path, change.base.get(path), change.head.get(path))
        if path == ARCH_TEST:
            errors += check_js_constants(path, change.base.get(path), change.head.get(path))
        if path in EXCEPTION_LIST_FILES:
            errors += check_exception_list(path, change.added.get(path, []))
    errors += check_silencers(change, body)
    return errors + check_removed_tests(change, body) + check_dependencies(change, body)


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
        print(f"Fix the cause, not the check. Only a maintainer may accept it with the '{EXCEPTION_LABEL}' "
              "label, then re-run this job.", file=sys.stderr)
        return 1
    print("OK: no check weakened")
    return 0


_ESCAPES = {"t": "\t", "n": "\n", "r": "\r", '"': '"', "\\": "\\", "a": "\a", "b": "\b", "f": "\f", "v": "\v"}


def _unquote(raw: str) -> str:
    """Decode a C-style quoted path as git prints it (`"a/x\\ty"`, octal bytes included)."""
    if not (len(raw) >= 2 and raw.startswith('"') and raw.endswith('"')):
        return raw
    body, out, i = raw[1:-1], bytearray(), 0
    while i < len(body):
        ch = body[i]
        if ch == "\\" and i + 1 < len(body):
            nxt = body[i + 1]
            if nxt in "01234567":
                digits = re.match(r"[0-7]{1,3}", body[i + 1:]).group(0)  # type: ignore[union-attr]
                out.append(int(digits, 8) & 0xFF)
                i += 1 + len(digits)
                continue
            out += _ESCAPES.get(nxt, nxt).encode()
            i += 2
            continue
        out += ch.encode()
        i += 1
    return out.decode("utf-8", "replace")


def parse_diff(diff_text: str) -> tuple[dict[str, list[str]], dict[str, list[str]]]:
    """Added and removed lines per file; paths come from the ---/+++ headers (spaces are safe)."""
    added: dict[str, list[str]] = {}
    removed: dict[str, list[str]] = {}
    old_path: str | None = None
    path: str | None = None
    in_hunk = False

    def name(raw: str) -> str | None:
        raw = raw.rstrip("\t")
        if raw == "/dev/null":
            return None
        return _unquote(raw)[2:]

    for line in diff_text.split("\n"):
        if line.startswith("diff --git "):
            old_path, path, in_hunk = None, None, False
        elif not in_hunk and line.startswith("--- "):
            old_path = name(line[4:])
        elif not in_hunk and line.startswith("+++ "):
            path = name(line[4:]) or old_path
        elif line.startswith("@@"):
            in_hunk = True
        elif in_hunk and path and line[:1] == "+":
            added.setdefault(path, []).append(line[1:])
        elif in_hunk and path and line[:1] == "-":
            removed.setdefault(path, []).append(line[1:])
    return added, removed


def parse_name_status(raw: str) -> tuple[dict[str, str], dict[str, str]]:
    """Parse `git diff --name-status -z -M`: statuses by path, and new path -> old path."""
    tokens = raw.split("\0")
    statuses: dict[str, str] = {}
    renamed: dict[str, str] = {}
    i = 0
    while i < len(tokens) and tokens[i]:
        status = tokens[i][:1]
        if status in ("R", "C"):
            old, new = tokens[i + 1], tokens[i + 2]
            statuses[new] = "R" if status == "R" else "A"
            if status == "R":
                renamed[new] = old
            i += 3
        else:
            statuses[tokens[i + 1]] = status
            i += 2
    return statuses, renamed


def _wants_text(path: str) -> bool:
    return (is_test_path(path) or path in CEILING_JSONS or path == ARCH_TEST or _basename(path) in DEP_FILES
            or path.startswith(ACTION_DIRS + ("web/js/",)))


def _git(cwd: str | None, *args: str) -> str:
    return subprocess.run(["git", "-c", "core.quotepath=off", *args], check=True, capture_output=True,
                          text=True, errors="replace", cwd=cwd).stdout


def _show(cwd: str | None, rev: str, path: str) -> str | None:
    run = subprocess.run(["git", "show", f"{rev}:{path}"], capture_output=True, text=True, errors="replace", cwd=cwd)
    return run.stdout if run.returncode == 0 else None


def collect(base_rev: str, cwd: str | None = None, head: str = "HEAD") -> Change:
    mb = _git(cwd, "merge-base", base_rev, head).strip()
    change = Change()
    change.statuses, change.renamed = parse_name_status(
        _git(cwd, "diff", "--name-status", "-z", "-M", mb, head))
    change.added, change.removed = parse_diff(_git(cwd, "diff", "-U0", "-M", "--no-color", "--text", "--no-ext-diff", "--no-textconv",
              "--src-prefix=a/", "--dst-prefix=b/", mb, head))
    grep = subprocess.run(["git", "grep", "-h", "-E", "uses *:", mb, "--", ".github"], capture_output=True, text=True,
                          errors="replace", cwd=cwd)
    change.known_actions = _actions(grep.stdout)
    for path, status in change.statuses.items():
        if not (_wants_text(path) or _wants_text(change.renamed.get(path, path))):
            continue
        if status != "A":
            text = _show(cwd, mb, change.renamed.get(path, path))
            if text is not None:
                change.base[path] = text
        if path.endswith("go.mod"):
            sum_path = path[: -len("go.mod")] + "go.sum"
            sum_text = _show(cwd, mb, sum_path)
            if sum_text is not None:
                change.base[sum_path] = sum_text
        if status != "D" and _wants_text(path):
            text = _show(cwd, head, path)
            if text is not None:
                change.head[path] = text
    return change


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Refuse a pull request that weakens a check.")
    sub = parser.add_subparsers(dest="cmd", required=True)
    check = sub.add_parser("check", help="Compare HEAD with the base revision")
    check.add_argument("--base", required=True, help="Base revision (e.g. github/main, or HEAD in CI)")
    check.add_argument("--head", default="HEAD", help="Revision to check (the fetched pull request head in CI)")
    args = parser.parse_args(argv)
    labels = json.loads(os.environ.get("PR_LABELS") or "[]")
    return decide(run_checks(collect(args.base, head=args.head), os.environ.get("PR_BODY", "")), labels)


if __name__ == "__main__":
    raise SystemExit(main())
