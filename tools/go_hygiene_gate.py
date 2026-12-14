#!/usr/bin/env python3
"""Ratchet Go source size and hexagonal boundaries without compiling the code."""
from __future__ import annotations

import argparse
import json
import re
import subprocess
import sys
from pathlib import Path
from typing import Any

ROOT = Path(__file__).resolve().parents[1]
BASELINE_PATH = Path("tools/go_hygiene_baseline.json")
SOURCE_ROOTS = ("server", "connector", "shared")
MAX_NEW_FILE_LINES = 600
PARITY_NAME = re.compile(r"parity|wave\d|_o[56]", re.IGNORECASE)
SQL_CALL = re.compile(r"\.(?:Query|QueryRow|Exec|Begin|BeginTx)\s*\(")
PORTS_ASSERTION = re.compile(r"\.\(\s*ports\.")
IMPORT_LINE = re.compile(r'^\s*import\s+(?:\w+\s+)?"([^"]+)"')
BLOCK_IMPORT = re.compile(r'^\s*(?:(?:[\w.]+)\s+)?"([^"]+)"')

DOMAIN_FORBIDDEN = ("context", "net/http", "database/sql", "github.com/jackc/pgx",
                    "agora/server/internal/ports", "agora/server/internal/adapters")
APP_FORBIDDEN = ("net/http", "github.com/jackc/pgx", "agora/server/internal/adapters")
HTTPAPI_FORBIDDEN = ("github.com/jackc/pgx",)


def production_files(root: Path) -> dict[str, Path]:
    files: dict[str, Path] = {}
    for source_root in SOURCE_ROOTS:
        directory = root / source_root
        if not directory.is_dir():
            continue
        for path in directory.rglob("*.go"):
            relative = path.relative_to(root).as_posix()
            if ".worktrees/" in relative or path.name.endswith("_test.go"):
                continue
            files[relative] = path
    return files


def line_count(path: Path) -> int:
    return len(path.read_text(encoding="utf-8").splitlines())


def imports(path: Path) -> list[str]:
    found: list[str] = []
    in_block = False
    for line in path.read_text(encoding="utf-8").splitlines():
        stripped = line.strip()
        if in_block:
            if stripped == ")":
                in_block = False
                continue
            match = BLOCK_IMPORT.match(line)
        else:
            if stripped.startswith("import ("):
                in_block = True
                continue
            match = IMPORT_LINE.match(line)
        if match:
            found.append(match.group(1))
    return found


def is_forbidden(import_path: str, forbidden: tuple[str, ...]) -> bool:
    return any(import_path == item or import_path.startswith(item + "/") for item in forbidden)


def snapshot(root: Path) -> dict[str, Any]:
    files = production_files(root)
    counts = {name: line_count(path) for name, path in files.items()}
    httpapi = {name: len(SQL_CALL.findall(path.read_text(encoding="utf-8")))
               for name, path in files.items() if name.startswith("server/internal/adapters/httpapi/")}
    app_assertions = {name: len(PORTS_ASSERTION.findall(path.read_text(encoding="utf-8")))
                      for name, path in files.items() if name.startswith("server/internal/app/")}
    forbidden_imports: dict[str, dict[str, int]] = {}
    for name, path in files.items():
        forbidden: tuple[str, ...] = ()
        if name.startswith("server/internal/domain/"):
            forbidden = DOMAIN_FORBIDDEN
        elif name.startswith("server/internal/app/"):
            forbidden = APP_FORBIDDEN
        elif name.startswith("server/internal/adapters/httpapi/"):
            forbidden = HTTPAPI_FORBIDDEN
        if forbidden:
            violations = [item for item in imports(path) if is_forbidden(item, forbidden)]
            if violations:
                forbidden_imports[name] = {item: violations.count(item) for item in sorted(set(violations))}
    return {
        "large_files": {name: count for name, count in sorted(counts.items()) if count > MAX_NEW_FILE_LINES},
        "legacy_parity_files": sorted(name for name in files if PARITY_NAME.search(Path(name).name)),
        "httpapi_sql_calls": dict(sorted(httpapi.items())),
        "httpapi_sql_total": sum(httpapi.values()),
        "app_ports_assertions": dict(sorted(app_assertions.items())),
        "app_ports_assertions_total": sum(app_assertions.values()),
        "forbidden_imports": forbidden_imports,
    }


def check(root: Path, baseline: dict[str, Any]) -> list[str]:
    failures: list[str] = []
    files = production_files(root)
    large = baseline.get("large_files", {})
    legacy_names = set(baseline.get("legacy_parity_files", []))

    import_baseline = baseline.get("forbidden_imports", {})
    for name, path in sorted(files.items()):
        count = line_count(path)
        if name in large:
            if count > int(large[name]):
                failures.append(f"{name}: {count} lines exceeds frozen baseline {large[name]}")
        elif count > MAX_NEW_FILE_LINES:
            failures.append(f"{name}: production file has {count} lines (maximum {MAX_NEW_FILE_LINES})")
        if name not in legacy_names and PARITY_NAME.search(path.name):
            failures.append(f"{name}: new production filename matches a legacy parity pattern")

    httpapi_now: dict[str, int] = {}
    for name, path in files.items():
        if name.startswith("server/internal/adapters/httpapi/"):
            text = path.read_text(encoding="utf-8")
            current = len(SQL_CALL.findall(text))
            httpapi_now[name] = current
            old = baseline.get("httpapi_sql_calls", {}).get(name)
            if old is None and current:
                failures.append(f"{name}: new httpapi file contains {current} direct SQL/Tx calls")
            elif old is not None and current > int(old):
                failures.append(f"{name}: {current} direct SQL/Tx calls exceeds baseline {old}")
    current_total = sum(httpapi_now.values())
    total_limit = int(baseline.get("httpapi_sql_total", sum(baseline.get("httpapi_sql_calls", {}).values())))
    if current_total > total_limit:
        failures.append(f"httpapi direct SQL/Tx calls: {current_total} exceeds baseline total {total_limit}")

    assertion_counts: dict[str, int] = {}
    for name, path in files.items():
        if not name.startswith("server/internal/app/"):
            continue
        current = len(PORTS_ASSERTION.findall(path.read_text(encoding="utf-8")))
        assertion_counts[name] = current
        old = baseline.get("app_ports_assertions", {}).get(name)
        if old is None and current:
            failures.append(f"{name}: new app file contains {current} ports type assertions")
        elif old is not None and current > int(old):
            failures.append(f"{name}: {current} ports type assertions exceeds baseline {old}")
    current_assertions = sum(assertion_counts.values())
    assertion_limit = int(baseline.get("app_ports_assertions_total", sum(baseline.get("app_ports_assertions", {}).values())))
    if current_assertions > assertion_limit:
        failures.append(f"app ports type assertions: {current_assertions} exceeds baseline total {assertion_limit}")

    for name, path in sorted(files.items()):
        forbidden: tuple[str, ...] = ()
        if name.startswith("server/internal/domain/"):
            forbidden = DOMAIN_FORBIDDEN
        elif name.startswith("server/internal/app/"):
            forbidden = APP_FORBIDDEN
        elif name.startswith("server/internal/adapters/httpapi/"):
            forbidden = HTTPAPI_FORBIDDEN
        if forbidden:
            for imported in imports(path):
                if is_forbidden(imported, forbidden):
                    current_count = imports(path).count(imported)
                    baseline_count = int(import_baseline.get(name, {}).get(imported, 0))
                    if current_count > baseline_count:
                        failures.append(f"{name}: forbidden import {imported} exceeds baseline count {baseline_count}")
    return failures


def load_baseline(root: Path) -> dict[str, Any]:
    path = root / BASELINE_PATH
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as error:
        raise ValueError(f"cannot read baseline {path}: {error}") from error
    if not isinstance(data, dict):
        raise ValueError("baseline must be a JSON object")
    return data


def write_baseline(root: Path) -> None:
    files = production_files(root)
    current = snapshot(root)
    current["files"] = sorted(files)
    current["source_revision"] = subprocess.check_output(
        ["git", "rev-parse", "HEAD"], cwd=root, text=True
    ).strip()
    path = root / BASELINE_PATH
    path.write_text(json.dumps(current, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    print(f"Updated {path.relative_to(root)} from {len(files)} production Go files.")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("check", "update-baseline"))
    args = parser.parse_args(argv)
    root = Path(__file__).resolve().parents[1]
    try:
        if args.command == "update-baseline":
            write_baseline(root)
            return 0
        failures = check(root, load_baseline(root))
    except (OSError, ValueError) as error:
        print(f"Go hygiene gate error: {error}", file=sys.stderr)
        return 2
    if failures:
        for failure in failures:
            print(f"FAIL: {failure}", file=sys.stderr)
        return 1
    print("Go hygiene gate passed.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
