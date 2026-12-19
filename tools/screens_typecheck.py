#!/usr/bin/env python3
"""Per-file error ceilings for the JSDoc typecheck of web/js modules.

`tests/front/tsconfig.screens.json` typechecks every non-pure `web/js/*.js` module with the DOM
lib. Errors are compared against line 1 (`// typecheck-ceiling: N`, absent = 0).

In addition, both `tests/front/tsconfig.check.json` (`*-pure.js`) and
`tests/front/tsconfig.screens.json` (display modules) are checked with `--noImplicitAny` and
`--strictNullChecks` against `tests/front/screens-strict-ceilings.json` (absent = 0). A file over
its ceiling fails, and a file under its ceiling fails until its ceiling is lowered (deleted at 0).

Usage: python3 tools/screens_typecheck.py check         # runs both checks against ceilings
       python3 tools/screens_typecheck.py write         # rewrites line-1 ceilings (non-strict)
       python3 tools/screens_typecheck.py write-strict  # rewrites tests/front/screens-strict-ceilings.json
"""
import collections
import json
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
JS_DIR = ROOT / "web/js"
STRICT_CEILINGS_PATH = ROOT / "tests/front/screens-strict-ceilings.json"
CEILING_LINE = re.compile(r"^// typecheck-ceiling: (\d+)$")
CEILING_PREFIX = "// typecheck-ceiling:"
ERROR_LINE = re.compile(r"^(web/js/[\w.-]+\.js)\(\d+,\d+\): error TS\d+")


def count_errors(tsconfig="tests/front/tsconfig.screens.json", strict=False, pure_only=False):
    cmd = ["npx", "--yes", "-p", "typescript@5.8.3", "tsc", "-p", tsconfig, "--noEmit"]
    if strict:
        cmd.extend(["--noImplicitAny", "--strictNullChecks"])
    run = subprocess.run(cmd, cwd=ROOT, capture_output=True, text=True, check=False)
    counts = collections.Counter()
    for line in run.stdout.splitlines():
        m = ERROR_LINE.match(line)
        if not m:
            continue
        is_pure = m.group(1).endswith("-pure.js")
        if is_pure == pure_only:
            counts[m.group(1)[len("web/js/"):]] += 1
    if run.returncode not in (0, 2):
        sys.exit(f"tsc failed to run:\n{run.stdout}\n{run.stderr}")
    return counts


def count_strict_errors():
    counts = count_errors("tests/front/tsconfig.check.json", strict=True, pure_only=True)
    counts += count_errors("tests/front/tsconfig.screens.json", strict=True, pure_only=False)
    return counts


def parse_ceiling(first_line):
    """Ceiling declared on a file's first line: 0 when absent, ValueError when malformed or nul."""
    first_line = first_line.rstrip("\r\n")
    if not first_line.startswith(CEILING_PREFIX):
        return 0
    m = CEILING_LINE.match(first_line)
    if not m or int(m.group(1)) == 0:
        raise ValueError(f"malformed ceiling line (want '// typecheck-ceiling: N', N >= 1): {first_line!r}")
    return int(m.group(1))


def display_modules():
    return sorted(p.name for p in JS_DIR.glob("*.js") if not p.name.endswith("-pure.js"))


def read_ceilings():
    ceilings, problems = {}, []
    for name in display_modules():
        with open(JS_DIR / name, encoding="utf-8") as f:
            first = f.readline()
        try:
            ceilings[name] = parse_ceiling(first)
        except ValueError as err:
            problems.append(f"{name}: {err}")
    return ceilings, problems


def set_ceiling(name, count):
    path = JS_DIR / name
    lines = path.read_text(encoding="utf-8").splitlines(keepends=True)
    if lines and lines[0].startswith(CEILING_PREFIX):
        lines = lines[1:]
    if count:
        lines.insert(0, f"{CEILING_PREFIX} {count}\n")
    path.write_text("".join(lines), encoding="utf-8")


def compare(counts, ceilings):
    problems = []
    for name in sorted(set(counts) | set(ceilings)):
        have, cap = counts.get(name, 0), ceilings.get(name, 0)
        if have > cap:
            problems.append(f"{name}: {have} errors, ceiling {cap}")
        elif have < cap:
            problems.append(f"{name}: {have} errors, ceiling {cap} — lower the ceiling to {have}")
    return problems


def read_strict_ceilings(path=STRICT_CEILINGS_PATH):
    """Load per-file strict ceilings from JSON; absent entries mean 0."""
    if not path.exists():
        return {}, [f"{path.name}: missing strict ceilings file"]
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as err:
        return {}, [f"{path.name}: {err}"]
    if not isinstance(data, dict):
        return {}, [f"{path.name}: expected a JSON object mapping filename to positive integer"]
    ceilings, problems = {}, []
    for name, cap in data.items():
        if not isinstance(name, str) or not name.endswith(".js") or "/" in name:
            problems.append(f"{path.name}: invalid module key {name!r}")
            continue
        if isinstance(cap, bool) or not isinstance(cap, int) or cap <= 0:
            problems.append(f"{path.name}: {name}: ceiling must be a positive integer, got {cap!r}")
            continue
        ceilings[name] = cap
    return ceilings, problems


def write_strict_ceilings(counts, path=STRICT_CEILINGS_PATH):
    """Write sorted non-zero strict error counts to JSON."""
    payload = {name: counts[name] for name in sorted(counts) if counts[name] > 0}
    path.write_text(json.dumps(payload, indent=2) + "\n", encoding="utf-8")


def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else "check"
    if mode == "write":
        counts = count_errors()
        for name in display_modules():
            set_ceiling(name, counts.get(name, 0))
        print(f"{len(counts)} files, {sum(counts.values())} errors written")
        return 0
    if mode == "write-strict":
        strict_counts = count_strict_errors()
        write_strict_ceilings(strict_counts)
        non_zero = sum(1 for v in strict_counts.values() if v > 0)
        print(f"strict: {non_zero} files, {sum(strict_counts.values())} errors written to {STRICT_CEILINGS_PATH.name}")
        return 0
    if mode != "check":
        sys.exit(f"unknown mode: {mode!r} (expected check, write, or write-strict)")

    counts = count_errors()
    ceilings, problems = read_ceilings()
    problems += compare(counts, ceilings)

    strict_counts = count_strict_errors()
    strict_ceilings, strict_problems = read_strict_ceilings()
    strict_problems += compare(strict_counts, strict_ceilings)
    problems += [f"[strict] {p}" for p in strict_problems]

    if problems:
        print("\n".join(problems))
        return 1
    print(
        f"screens typecheck: {sum(counts.values())} errors in {len(counts)} files; "
        f"strict: {sum(strict_counts.values())} errors in {len(strict_counts)} files, all within ceilings"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
