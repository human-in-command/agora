#!/usr/bin/env python3
"""Unit tests for tools/no_bypass.py: per case, one accepted example and one refused."""

from __future__ import annotations

import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import no_bypass as nb  # noqa: E402

CEIL = "tests/front/architecture-ceilings.json"
BASELINE = "server/internal/architecture_baseline.json"


def js(data: object) -> str:
    return json.dumps(data)


class CeilingTests(unittest.TestCase):
    def test_lowered_ceiling_accepted(self) -> None:
        self.assertEqual(nb.check_json_ceiling(CEIL, js({"a": {"x.js": 3}}), js({"a": {"x.js": 2}})), [])

    def test_raised_ceiling_refused(self) -> None:
        self.assertEqual(len(nb.check_json_ceiling(CEIL, js({"a": {"x.js": 3}}), js({"a": {"x.js": 4}}))), 1)

    def test_new_zero_entry_accepted_new_positive_refused(self) -> None:
        self.assertEqual(nb.check_json_ceiling(BASELINE, js({"a": {}}), js({"a": {"y.go": 0}})), [])
        self.assertEqual(len(nb.check_json_ceiling(BASELINE, js({"a": {}}), js({"a": {"y.go": 1}}))), 1)

    def test_exception_list_shrinks_accepted_grows_refused(self) -> None:
        self.assertEqual(nb.check_json_ceiling(BASELINE, js({"l": ["a", "b"]}), js({"l": ["a"]})), [])
        self.assertEqual(len(nb.check_json_ceiling(BASELINE, js({"l": ["a"]}), js({"l": ["a", "b"]}))), 1)

    def test_typecheck_line_lowered_or_removed_accepted(self) -> None:
        self.assertEqual(nb.check_typecheck_ceiling("web/js/a.js", "// typecheck-ceiling: 3\nx", "// typecheck-ceiling: 2\nx"), [])
        self.assertEqual(nb.check_typecheck_ceiling("web/js/a.js", "// typecheck-ceiling: 3\nx", "x"), [])

    def test_typecheck_line_raised_or_added_refused(self) -> None:
        self.assertEqual(len(nb.check_typecheck_ceiling("web/js/a.js", "// typecheck-ceiling: 2\nx", "// typecheck-ceiling: 3\nx")), 1)
        self.assertEqual(len(nb.check_typecheck_ceiling("web/js/a.js", "x", "// typecheck-ceiling: 1\nx")), 1)

    def test_allow_list_comment_accepted_entry_refused(self) -> None:
        self.assertEqual(nb.check_exception_list("tools/leak-gate-allow.txt", ["# why it is safe", ""]), [])
        self.assertEqual(len(nb.check_exception_list("tools/leak-gate-allow.txt", ["a/*.go\ttext"])), 1)


class SilencerTests(unittest.TestCase):
    def test_plain_lines_accepted(self) -> None:
        self.assertEqual(nb.check_silencers("a_test.go", ["if err != nil { t.Fatal(err) }"]), [])
        self.assertEqual(nb.check_silencers("README.md", ["use nolint never"]), [])

    def test_each_silencer_refused(self) -> None:
        cases = {
            "a_test.go": "t.Skip(\"later\")",
            "b_test.go": "b.Skipf(\"%s\", x)",
            "a.test.mjs": "test.skip('x', () => {})",
            "b.test.mjs": "describe.skip('x', () => {})",
            "a.go": "x := f() //nolint:errcheck",
            "a.js": "// @ts-ignore",
            "b.js": "// @ts-nocheck",
        }
        for path, line in cases.items():
            with self.subTest(path=path):
                self.assertEqual(len(nb.check_silencers(path, [line])), 1)


class MigrationTests(unittest.TestCase):
    def test_new_migration_accepted(self) -> None:
        self.assertEqual(nb.check_migrations({"server/db/migrations/000065_x.sql": "A"}), [])

    def test_modified_or_deleted_migration_refused(self) -> None:
        for status in ("M", "D"):
            with self.subTest(status=status):
                self.assertEqual(len(nb.check_migrations({"server/db/migrations/000001_x.sql": status})), 1)


class RemovedTestTests(unittest.TestCase):
    def test_go_test_removed_with_its_source_accepted(self) -> None:
        change = nb.Change(
            statuses={"server/internal/domain/foo_test.go": "D", "server/internal/domain/foo.go": "D"},
            base={"server/internal/domain/foo_test.go": "func TestFoo(t *testing.T) {}"},
            removed={"server/internal/domain/foo_test.go": ["func TestFoo(t *testing.T) {"]},
        )
        self.assertEqual(nb.check_removed_tests(change), [])

    def test_go_test_removed_alone_refused(self) -> None:
        change = nb.Change(
            statuses={"server/internal/domain/foo_test.go": "D"},
            base={"server/internal/domain/foo_test.go": "func TestFoo(t *testing.T) {}"},
            removed={"server/internal/domain/foo_test.go": ["func TestFoo(t *testing.T) {"]},
        )
        self.assertEqual(len(nb.check_removed_tests(change)), 1)

    def test_moved_test_function_accepted(self) -> None:
        change = nb.Change(
            statuses={"a_test.go": "M", "b_test.go": "M"},
            removed={"a_test.go": ["func TestMoved(t *testing.T) {"]},
            added={"b_test.go": ["func TestMoved(t *testing.T) {"]},
        )
        self.assertEqual(nb.check_removed_tests(change), [])

    def test_js_test_removed_with_imported_module_accepted(self) -> None:
        change = nb.Change(
            statuses={"tests/front/old.test.mjs": "D", "web/js/old-pure.js": "D"},
            base={"tests/front/old.test.mjs": "import { f } from '../../web/js/old-pure.js';\ntest('f', () => {});"},
            removed={"tests/front/old.test.mjs": ["test('f', () => {});"]},
        )
        self.assertEqual(nb.check_removed_tests(change), [])

    def test_js_test_removed_while_module_stays_refused(self) -> None:
        change = nb.Change(
            statuses={"tests/front/old.test.mjs": "D"},
            base={"tests/front/old.test.mjs": "import { f } from '../../web/js/old-pure.js';"},
            removed={"tests/front/old.test.mjs": ["test('f', () => {});"]},
        )
        self.assertEqual(len(nb.check_removed_tests(change)), 1)

    def test_added_test_accepted(self) -> None:
        change = nb.Change(statuses={"new_test.go": "A"}, added={"new_test.go": ["func TestNew(t *testing.T) {"]})
        self.assertEqual(nb.check_removed_tests(change), [])


GO_MOD_BASE = "module x\n\nrequire (\n\tgithub.com/a/b v1.0.0\n)\n"
GO_MOD_HEAD = GO_MOD_BASE.replace(")\n", "\tgithub.com/c/d v0.2.0 // indirect\n)\n")


class DependencyTests(unittest.TestCase):
    def test_no_new_dependency_accepted(self) -> None:
        change = nb.Change(statuses={"server/go.mod": "M"}, base={"server/go.mod": GO_MOD_BASE},
                           head={"server/go.mod": GO_MOD_BASE.replace("v1.0.0", "v1.1.0")})
        self.assertEqual(nb.check_dependencies(change, ""), [])

    def test_new_module_with_section_accepted(self) -> None:
        change = nb.Change(statuses={"server/go.mod": "M"}, base={"server/go.mod": GO_MOD_BASE},
                           head={"server/go.mod": GO_MOD_HEAD})
        self.assertEqual(nb.check_dependencies(change, "## Dependency\n\ngithub.com/c/d: needed for X, MIT.\n"), [])

    def test_new_module_without_section_refused(self) -> None:
        change = nb.Change(statuses={"server/go.mod": "M"}, base={"server/go.mod": GO_MOD_BASE},
                           head={"server/go.mod": GO_MOD_HEAD})
        self.assertEqual(len(nb.check_dependencies(change, "## Breaking\n\n<!-- none -->\n")), 1)
        self.assertEqual(len(nb.check_dependencies(change, "## Dependency\n\n<!-- why -->\n")), 1)

    def test_new_action_refused_without_section_accepted_with(self) -> None:
        wf = ".github/workflows/ci.yml"
        change = nb.Change(statuses={wf: "M"}, base={wf: "- uses: actions/checkout@abc # v4\n"},
                           head={wf: "- uses: actions/checkout@abc # v4\n- uses: acme/tool@def # v1\n"})
        self.assertEqual(len(nb.check_dependencies(change, "")), 1)
        self.assertEqual(nb.check_dependencies(change, "## Dependency\nacme/tool pinned by SHA\n"), [])


class RunAndLabelTests(unittest.TestCase):
    def test_clean_change_passes_and_label_not_needed(self) -> None:
        change = nb.Change(statuses={"a.go": "M"}, added={"a.go": ["x := 1"]})
        errors = nb.run_checks(change, "")
        self.assertEqual(errors, [])
        self.assertEqual(nb.decide(errors, []), 0)

    def test_weakening_refused_without_label(self) -> None:
        change = nb.Change(statuses={"a_test.go": "M"}, added={"a_test.go": ["t.Skip(\"x\")"]})
        self.assertEqual(nb.decide(nb.run_checks(change, ""), ["bug"]), 1)

    def test_weakening_accepted_with_maintainer_label(self) -> None:
        change = nb.Change(statuses={"a_test.go": "M"}, added={"a_test.go": ["t.Skip(\"x\")"]})
        self.assertEqual(nb.decide(nb.run_checks(change, ""), [nb.EXCEPTION_LABEL]), 0)


class ParseDiffTests(unittest.TestCase):
    def test_added_and_removed_lines_per_file(self) -> None:
        diff = (
            "diff --git a/a.go b/a.go\nindex 1..2 100644\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n"
            "diff --git a/b.txt b/b.txt\ndeleted file mode 100644\n--- a/b.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-++ gone\n"
        )
        added, removed = nb.parse_diff(diff)
        self.assertEqual(added, {"a.go": ["new"]})
        self.assertEqual(removed, {"a.go": ["old"], "b.txt": ["++ gone"]})


if __name__ == "__main__":
    unittest.main()
