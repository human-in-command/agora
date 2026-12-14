"""Unit tests for the Go source hygiene ratchet."""
from __future__ import annotations

import importlib.util
import tempfile
import unittest
from pathlib import Path

GATE_PATH = Path(__file__).resolve().with_name("go_hygiene_gate.py")
SPEC = importlib.util.spec_from_file_location("go_hygiene_gate", GATE_PATH)
assert SPEC is not None and SPEC.loader is not None
GATE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(GATE)
check = GATE.check
snapshot = GATE.snapshot


class GoHygieneGateTest(unittest.TestCase):
    def setUp(self) -> None:
        self.temporary = tempfile.TemporaryDirectory()
        self.root = Path(self.temporary.name)
        for directory in ("server/internal/domain", "server/internal/app",
                          "server/internal/adapters/httpapi", "connector", "shared"):
            (self.root / directory).mkdir(parents=True, exist_ok=True)
        (self.root / "server/internal/domain/value.go").write_text("package domain\n", encoding="utf-8")
        self.baseline = self._baseline()

    def tearDown(self) -> None:
        self.temporary.cleanup()

    def _baseline(self) -> dict:
        baseline = snapshot(self.root)
        baseline["files"] = sorted(
            path.relative_to(self.root).as_posix()
            for path in self.root.rglob("*.go")
            if not path.name.endswith("_test.go")
        )
        return baseline

    def _write(self, relative: str, content: str) -> None:
        path = self.root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")

    def test_new_small_file_passes(self) -> None:
        self._write("connector/new.go", "package connector\n")
        self.assertEqual([], check(self.root, self.baseline))

    def test_new_file_over_600_lines_fails(self) -> None:
        self._write("connector/large.go", "package connector\n" + "// line\n" * 600)
        self.assertTrue(any("maximum 600" in item for item in check(self.root, self.baseline)))

    def test_legacy_large_file_growth_fails(self) -> None:
        path = self.root / "connector/legacy.go"
        path.write_text("package connector\n" + "// line\n" * 600, encoding="utf-8")
        baseline = self._baseline()
        path.write_text("package connector\n" + "// line\n" * 601, encoding="utf-8")
        self.assertTrue(any("frozen baseline" in item for item in check(self.root, baseline)))

    def test_new_parity_filename_fails(self) -> None:
        self._write("connector/legacy_parity.go", "package connector\n")
        self.assertTrue(any("legacy parity pattern" in item for item in check(self.root, self.baseline)))

    def test_new_httpapi_sql_call_fails(self) -> None:
        self._write("server/internal/adapters/httpapi/new.go",
                    'package httpapi\nfunc call(db DB) { db.Query("select 1") }\n')
        failures = check(self.root, self.baseline)
        self.assertTrue(any("direct SQL/Tx calls" in item for item in failures))

    def test_new_app_ports_assertion_fails(self) -> None:
        self._write("server/internal/app/new.go",
                    "package app\nfunc convert(value any) { _, _ = value.(ports.Repository) }\n")
        failures = check(self.root, self.baseline)
        self.assertTrue(any("ports type assertions" in item for item in failures))

    def test_forbidden_domain_import_fails(self) -> None:
        self._write("server/internal/domain/bad.go", 'package domain\nimport "context"\n')
        self.assertTrue(any("forbidden import context" in item for item in check(self.root, self.baseline)))

    def test_forbidden_app_import_fails(self) -> None:
        self._write("server/internal/app/bad.go", 'package app\nimport "net/http"\n')
        self.assertTrue(any("forbidden import net/http" in item for item in check(self.root, self.baseline)))

    def test_new_httpapi_pgx_import_fails(self) -> None:
        self._write("server/internal/adapters/httpapi/new.go",
                    'package httpapi\nimport "github.com/jackc/pgx/v5"\n')
        self.assertTrue(any("forbidden import github.com/jackc/pgx" in item
                            for item in check(self.root, self.baseline)))

    def test_existing_httpapi_file_cannot_add_pgx_import(self) -> None:
        relative = "server/internal/adapters/httpapi/levels_panel.go"
        self._write(relative, "package httpapi\n")
        baseline = self._baseline()
        self._write(relative, 'package httpapi\nimport "github.com/jackc/pgx/v5"\n')
        self.assertTrue(any("forbidden import github.com/jackc/pgx" in item
                            for item in check(self.root, baseline)))

    def test_baseline_tolerates_unchanged_forbidden_import_count(self) -> None:
        relative = "server/internal/app/auth_service.go"
        self._write(relative, 'package app\nimport "net/http"\n')
        baseline = self._baseline()
        self.assertEqual([], check(self.root, baseline))
        self._write(relative, 'package app\nimport "net/http"\nimport legacyhttp "net/http"\n')
        self.assertTrue(any("forbidden import net/http exceeds baseline count 1" in item
                            for item in check(self.root, baseline)))


if __name__ == "__main__":
    unittest.main()
