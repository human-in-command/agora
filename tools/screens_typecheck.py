#!/usr/bin/env python3
"""Per-file error ceilings for the JSDoc typecheck of the display modules.

`tests/front/tsconfig.screens.json` typechecks every non-pure `web/js/*.js` module with the DOM
lib. Errors are not yet at zero, so a file that still has errors carries its ceiling on its own
line 1: `// typecheck-ceiling: N` (no such line = 0). The check fails when a file has more errors
than its ceiling, and also when it has fewer: the ceiling must come down (the line is deleted at
zero) in the same change, never up. The ceiling lives in the file so two packages on disjoint
files never conflict. `*-pure.js` modules are checked without the DOM lib by `tsconfig.check.json`
and are ignored here.

Usage: python3 tools/screens_typecheck.py check   # runs tsc, compares with the line-1 ceilings
       python3 tools/screens_typecheck.py write   # rewrites the line-1 ceilings from the current errors
"""
import collections
import json
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
JS_DIR = ROOT / "web/js"
CEILING_LINE = re.compile(r"^// typecheck-ceiling: (\d+)$")
CEILING_PREFIX = "// typecheck-ceiling:"
ERROR_LINE = re.compile(r"^(web/js/[\w.-]+\.js)\(\d+,\d+\): error TS\d+")


def count_errors():
    run = subprocess.run(
        ["npx", "--yes", "-p", "typescript@5.8.3", "tsc", "-p",
         "tests/front/tsconfig.screens.json", "--noEmit"],
        cwd=ROOT, capture_output=True, text=True, check=False,
    )
    counts = collections.Counter()
    for line in run.stdout.splitlines():
        m = ERROR_LINE.match(line)
        if m and not m.group(1).endswith("-pure.js"):
            counts[m.group(1)[len("web/js/"):]] += 1
    if run.returncode not in (0, 2):
        sys.exit(f"tsc failed to run:\n{run.stdout}\n{run.stderr}")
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


def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else "check"
    counts = count_errors()
    if mode == "write":
        for name in display_modules():
            set_ceiling(name, counts.get(name, 0))
        print(f"{len(counts)} files, {sum(counts.values())} errors written")
        return 0
    ceilings, problems = read_ceilings()
    problems += compare(counts, ceilings)
    if problems:
        print("\n".join(problems))
        return 1
    print(f"screens typecheck: {sum(counts.values())} errors in {len(counts)} files, all within ceilings")
    return 0


if __name__ == "__main__":
    sys.exit(main())
