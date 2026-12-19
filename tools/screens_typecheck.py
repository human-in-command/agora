#!/usr/bin/env python3
"""Per-file error ceilings for the JSDoc typecheck of the display modules.

`tests/front/tsconfig.screens.json` typechecks every non-pure `web/js/*.js` module with the DOM
lib. Errors are not yet at zero, so each file has a ceiling in
`tests/front/screens-typecheck-ceilings.json` (absent = 0). The check fails when a file has more
errors than its ceiling, and also when it has fewer: the ceiling must come down in the same
change, never up. `*-pure.js` modules are checked without the DOM lib by `tsconfig.check.json`
and are ignored here.

Usage: python3 tools/screens_typecheck.py check   # runs tsc, compares with the ceilings
       python3 tools/screens_typecheck.py write   # rewrites the ceilings from the current errors
"""
import collections
import json
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
CEILINGS = ROOT / "tests/front/screens-typecheck-ceilings.json"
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
    if not counts and run.returncode not in (0, 2):
        sys.exit(f"tsc failed to run:\n{run.stdout}\n{run.stderr}")
    return counts


def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else "check"
    counts = count_errors()
    if mode == "write":
        CEILINGS.write_text(json.dumps(dict(sorted(counts.items())), indent=2) + "\n")
        print(f"{len(counts)} files, {sum(counts.values())} errors written")
        return 0
    ceilings = json.loads(CEILINGS.read_text())
    problems = []
    for name in sorted(set(counts) | set(ceilings)):
        have, cap = counts.get(name, 0), ceilings.get(name, 0)
        if have > cap:
            problems.append(f"{name}: {have} errors, ceiling {cap}")
        elif have < cap:
            problems.append(f"{name}: {have} errors, ceiling {cap} — lower the ceiling to {have}")
    if problems:
        print("\n".join(problems))
        return 1
    print(f"screens typecheck: {sum(counts.values())} errors in {len(counts)} files, all within ceilings")
    return 0


if __name__ == "__main__":
    sys.exit(main())
