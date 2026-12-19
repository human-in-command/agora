#!/usr/bin/env python3
"""Guard against branching on tool, provider, or model names outside adapters.

Axiom 3 (AGENT_GUIDES/axioms.md): no special case for a tool, provider, or model.
Code outside `connector/internal/tools/` and `connector/internal/providers/` must
read declared capabilities or adapter interfaces instead of comparing names.

Existing occurrences are frozen in `tools/tool_name_ceilings.json` with
descending ceilings: adding a new comparison fails, and removing one requires
lowering the ceiling (`python3 tools/tool_name_guard.py write`).
"""

from __future__ import annotations

import argparse
import collections
from dataclasses import dataclass
import json
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
CEILINGS_PATH = pathlib.Path(__file__).resolve().parent / "tool_name_ceilings.json"

SCAN_ROOTS: tuple[str, ...] = ("server", "connector", "shared", "web/js")
ADAPTER_PREFIXES: tuple[str, ...] = (
    "connector/internal/tools/",
    "connector/internal/providers/",
)
CODE_EXTENSIONS: frozenset[str] = frozenset({".go", ".js", ".mjs"})
TEST_SUFFIXES: tuple[str, ...] = ("_test.go", ".test.mjs", ".test.js")

KNOWN_NAMES: frozenset[str] = frozenset(
    {
        # Tools
        "claude",
        "claude-code",
        "codex",
        "cursor",
        "cursor-agent",
        "cursor-ide",
        "dsh",
        "gemini",
        "grok",
        "opencode",
        "pi",
        "vibe",
        "zcode",
        # Providers & local runtimes
        "anthropic",
        "openai",
        "google",
        "mistral",
        "xai",
        "zai",
        "kilo",
        "openrouter",
        "requesty",
        "ollama",
        "vllm",
        "llama.cpp",
        # Model families
        "opus",
        "sonnet",
        "haiku",
    }
)
KNOWN_MODEL_PREFIXES: tuple[str, ...] = (
    "claude-",
    "gemini-",
    "gpt-",
    "glm-",
    "opus-",
    "sonnet-",
    "haiku-",
    "grok-",
    "mistral-",
    "deepseek-",
    "qwen-",
    "llama-",
)

_COMPARE_RE = re.compile(
    r"""(?:[!=]==?\s*|strings\.EqualFold\([^,]+,\s*)["']([A-Za-z0-9._-]+)["']"""
)
_CASE_LINE_RE = re.compile(r"""^\s*case\s+(.+?):(?:\s|$)""")
_QUOTED_LITERAL_RE = re.compile(r"""["']([A-Za-z0-9._-]+)["']""")


@dataclass(frozen=True)
class Finding:
    path: str
    line: int
    name: str
    text: str


def is_known_name(literal: str) -> bool:
    """Return True if literal names a known tool, provider, or model."""
    low = literal.strip().lower()
    if low in KNOWN_NAMES:
        return True
    return any(low.startswith(prefix) for prefix in KNOWN_MODEL_PREFIXES)


def is_scanned_path(rel_path: str) -> bool:
    """Return True when rel_path is non-adapter, non-test code under SCAN_ROOTS."""
    norm = rel_path.replace("\\", "/").lstrip("./")
    if not any(norm == root or norm.startswith(f"{root}/") for root in SCAN_ROOTS):
        return False
    if any(norm.startswith(prefix) for prefix in ADAPTER_PREFIXES):
        return False
    if norm.endswith(TEST_SUFFIXES):
        return False
    return any(norm.endswith(ext) for ext in CODE_EXTENSIONS)


def strip_line_comment(line: str) -> str:
    """Strip // line comments outside string literals (best-effort)."""
    in_quote: str | None = None
    escaped = False
    for idx, ch in enumerate(line):
        if escaped:
            escaped = False
            continue
        if ch == "\\" and in_quote is not None:
            escaped = True
            continue
        if ch in ('"', "'", "`"):
            if in_quote is None:
                in_quote = ch
            elif in_quote == ch:
                in_quote = None
            continue
        if in_quote is None and ch == "/" and idx + 1 < len(line) and line[idx + 1] == "/":
            return line[:idx]
    return line


def scan_text(rel_path: str, text: str) -> list[Finding]:
    """Scan a single source file's text for tool/provider/model comparisons."""
    findings: list[Finding] = []
    in_block_comment = False
    for lineno, raw_line in enumerate(text.splitlines(), start=1):
        line = raw_line
        if in_block_comment:
            end_idx = line.find("*/")
            if end_idx == -1:
                continue
            line = line[end_idx + 2 :]
            in_block_comment = False
        while "/*" in line:
            start_idx = line.index("/*")
            end_idx = line.find("*/", start_idx + 2)
            if end_idx == -1:
                line = line[:start_idx]
                in_block_comment = True
                break
            line = line[:start_idx] + " " + line[end_idx + 2 :]

        code = strip_line_comment(line)
        matched_names: list[str] = []
        for match in _COMPARE_RE.finditer(code):
            literal = match.group(1)
            if is_known_name(literal):
                matched_names.append(literal)
        case_match = _CASE_LINE_RE.match(code)
        if case_match:
            for lit_match in _QUOTED_LITERAL_RE.finditer(case_match.group(1)):
                literal = lit_match.group(1)
                if is_known_name(literal) and literal not in matched_names:
                    matched_names.append(literal)
        for name in matched_names:
            findings.append(
                Finding(path=rel_path, line=lineno, name=name, text=raw_line.strip())
            )
    return findings


def scan_repo(root: pathlib.Path = ROOT) -> list[Finding]:
    """Scan all eligible files in the repository."""
    findings: list[Finding] = []
    for scan_root in SCAN_ROOTS:
        base = root / scan_root
        if not base.exists():
            continue
        for file_path in sorted(base.rglob("*")):
            if not file_path.is_file():
                continue
            rel = file_path.relative_to(root).as_posix()
            if not is_scanned_path(rel):
                continue
            text = file_path.read_text(encoding="utf-8", errors="replace")
            findings.extend(scan_text(rel, text))
    return findings


def load_ceilings(path: pathlib.Path = CEILINGS_PATH) -> dict[str, int]:
    """Load frozen per-file ceilings from JSON."""
    if not path.exists():
        return {}
    data = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(data, dict):
        raise ValueError(f"Expected JSON object in {path}")
    return {str(k): int(v) for k, v in data.items()}


def check_findings(
    findings: list[Finding],
    ceilings: dict[str, int],
) -> list[str]:
    """Compare findings against frozen ceilings; return human-readable errors."""
    counts = collections.Counter(f.path for f in findings)
    by_path: dict[str, list[Finding]] = collections.defaultdict(list)
    for f in findings:
        by_path[f.path].append(f)

    errors: list[str] = []
    for path in sorted(set(counts) | set(ceilings)):
        actual = counts.get(path, 0)
        ceiling = ceilings.get(path, 0)
        if actual > ceiling:
            lines = "\n".join(
                f"  {f.path}:{f.line}: {f.text} (compares to {f.name!r})"
                for f in by_path[path]
            )
            errors.append(
                f"Rule: no comparison with a tool, provider, or model name outside adapters.\n"
                f"File: {path} (found {actual}, ceiling {ceiling})\n"
                f"{lines}\n"
                f"What to do: declare a capability or adapter method in connector/internal/tools/ "
                f"or connector/internal/providers/ and read it instead of branching on a name.\n"
                f"Guide: AGENT_GUIDES/axioms.md (axiom 3) and AGENT_GUIDES/objects.md."
            )
        elif actual < ceiling:
            errors.append(
                f"Rule: descending ceilings must be lowered when occurrences are removed.\n"
                f"File: {path} (found {actual}, ceiling {ceiling})\n"
                f"What to do: run `python3 tools/tool_name_guard.py write` to update "
                f"tools/tool_name_ceilings.json.\n"
                f"Guide: AGENT_GUIDES/axioms.md (axiom 13)."
            )
    return errors


def write_ceilings(findings: list[Finding], path: pathlib.Path = CEILINGS_PATH) -> None:
    """Write sorted per-file ceilings from current findings."""
    counts = collections.Counter(f.path for f in findings)
    ordered = {k: counts[k] for k in sorted(counts) if counts[k] > 0}
    path.write_text(json.dumps(ordered, indent=2) + "\n", encoding="utf-8")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Check for tool/provider/model name comparisons outside adapters."
    )
    parser.add_argument("cmd", choices=("check", "write"))
    args = parser.parse_args(argv)

    findings = scan_repo(ROOT)
    if args.cmd == "write":
        write_ceilings(findings, CEILINGS_PATH)
        print(f"Wrote {len(set(f.path for f in findings))} file ceilings to {CEILINGS_PATH.name}.")
        return 0

    ceilings = load_ceilings(CEILINGS_PATH)
    errors = check_findings(findings, ceilings)
    if errors:
        for err in errors:
            print(f"ERROR: {err}\n", file=sys.stderr)
        return 1
    print(f"OK: tool/provider/model name guard clean ({len(findings)} frozen occurrence(s)).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
