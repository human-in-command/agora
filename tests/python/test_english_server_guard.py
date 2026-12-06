"""Regression guard ensuring server prose under sentinel_agora/v2/ stays English.

Pure AST-based check (no database, no application startup, no subprocess).
Scans all non-docstring string literals in `sentinel_agora/v2/{routes,services,domain}/`
and top-level `sentinel_agora/v2/*.py`, and fails if accented French prose strings
are reintroduced outside the explicit protocol/parser allowlist.
"""

from __future__ import annotations

import ast
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
V2_DIR = ROOT / "sentinel_agora" / "v2"

# French accented characters that indicate non-English prose in server strings.
FRENCH_ACCENTS = re.compile(r"[àâäçéèêëîïôöùûüÿœæÀÂÄÇÉÈÊËÎÏÔÖÙÛÜŸŒÆ]")

# Tightly-scoped allowlist of intentional wire/DB/parser literals.
ALLOWLIST: frozenset[tuple[str, str]] = frozenset({
    ("admin.py", "Général"),
    ("domain/people.py", "Général"),
    ("domain/repository_import.py", r"^(?:dépôt|depot|socle)\s+"),
    ("domain/wakeups.py", "ouvrés"),
})


def _target_files() -> list[Path]:
    files = sorted(V2_DIR.glob("*.py"))
    for subdir in ("routes", "services", "domain"):
        files.extend(sorted((V2_DIR / subdir).rglob("*.py")))
    return files


def _non_docstring_accented_literals(path: Path) -> list[tuple[int, str]]:
    source = path.read_text(encoding="utf-8")
    tree = ast.parse(source, filename=str(path))
    doc_ids: set[int] = set()
    for node in ast.walk(tree):
        if isinstance(node, (ast.Module, ast.ClassDef, ast.FunctionDef, ast.AsyncFunctionDef)):
            if (
                node.body
                and isinstance(node.body[0], ast.Expr)
                and isinstance(node.body[0].value, ast.Constant)
                and isinstance(node.body[0].value.value, str)
            ):
                doc_ids.add(id(node.body[0].value))

    rel = path.relative_to(V2_DIR).as_posix()
    findings: list[tuple[int, str]] = []
    for node in ast.walk(tree):
        if (
            isinstance(node, ast.Constant)
            and isinstance(node.value, str)
            and id(node) not in doc_ids
            and FRENCH_ACCENTS.search(node.value)
        ):
            if (rel, node.value) in ALLOWLIST:
                continue
            findings.append((node.lineno, node.value))
    return findings


class EnglishServerGuard(unittest.TestCase):
    def test_no_accented_french_prose_in_v2_server(self):
        violations: list[str] = []
        for path in _target_files():
            rel = path.relative_to(V2_DIR).as_posix()
            for lineno, text in _non_docstring_accented_literals(path):
                preview = repr(text)
                if len(preview) > 120:
                    preview = preview[:120] + "..."
                violations.append(f"{rel}:{lineno}: {preview}")
        self.assertEqual(
            violations,
            [],
            "Accented non-English string literals found in sentinel_agora/v2/:\n"
            + "\n".join(violations),
        )


if __name__ == "__main__":
    unittest.main()
