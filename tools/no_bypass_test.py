#!/usr/bin/env python3
"""Unit tests for tools/no_bypass.py: per case, one accepted example and one refused."""

from __future__ import annotations

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import no_bypass as nb  # noqa: E402
import no_bypass_constants as nbc  # noqa: E402

CEIL = "tests/front/architecture-ceilings.json"
BASELINE = "server/internal/architecture_baseline.json"


def js(data: object) -> str:
    return json.dumps(data)


TC = "// typecheck-ceiling: "


def ch(**kw: object) -> nb.Change:
    return nb.Change(**kw)  # type: ignore[arg-type]


class CeilingTests(unittest.TestCase):
    def test_lowered_ceiling_accepted(self) -> None:
        self.assertEqual(nb.check_json_ceiling(CEIL, js({"a": {"x.js": 3}}), js({"a": {"x.js": 2}})), [])

    def test_raised_existing_ceiling_refused(self) -> None:
        self.assertEqual(len(nb.check_json_ceiling(CEIL, js({"a": {"x.js": 3}}), js({"a": {"x.js": 4}}))), 1)

    def test_tool_name_ceiling_raised_refused_and_lowered_accepted(self) -> None:
        tnc = "tools/tool_name_ceilings.json"
        self.assertIn(tnc, nb.CEILING_JSONS)
        self.assertIn("tools/tool_name_guard.py", nb.PROTECTED)
        base = js({"server/internal/domain/conduct.go": 1})
        self.assertEqual(nb.check_json_ceiling(tnc, base, js({"server/internal/domain/conduct.go": 0})), [])
        self.assertEqual(len(nb.check_json_ceiling(tnc, base, js({"server/internal/domain/conduct.go": 2}))), 1)

    def test_screens_strict_ceiling_raised_refused_and_lowered_accepted(self) -> None:
        ssc = "tests/front/screens-strict-ceilings.json"
        self.assertIn(ssc, nb.CEILING_JSONS)
        base = js({"web/js/app.js": 2})
        self.assertEqual(nb.check_json_ceiling(ssc, base, js({"web/js/app.js": 1})), [])
        self.assertEqual(len(nb.check_json_ceiling(ssc, base, js({"web/js/app.js": 3}))), 1)

    def test_split_file_new_entries_within_category_total_accepted(self) -> None:
        base, head = js({"a": {"big.js": 10}}), js({"a": {"big.js": 6, "part.js": 4}})
        self.assertEqual(nb.check_json_ceiling(CEIL, base, head), [])

    def test_new_entry_raising_category_total_refused(self) -> None:
        base, head = js({"a": {"big.js": 10}}), js({"a": {"big.js": 6, "part.js": 5}})
        self.assertEqual(len(nb.check_json_ceiling(CEIL, base, head)), 1)

    def test_new_zero_entry_accepted_new_category_positive_refused(self) -> None:
        self.assertEqual(nb.check_json_ceiling(BASELINE, js({"a": {}}), js({"a": {"y.go": 0}})), [])
        self.assertEqual(len(nb.check_json_ceiling(BASELINE, js({"a": {}}), js({"b": {"y.go": 1}}))), 1)

    def test_exception_list_shrinks_or_swaps_accepted_grows_refused(self) -> None:
        self.assertEqual(nb.check_json_ceiling(BASELINE, js({"l": ["a", "b"]}), js({"l": ["a"]})), [])
        self.assertEqual(nb.check_json_ceiling(BASELINE, js({"l": ["a"]}), js({"l": ["b"]})), [])
        self.assertEqual(len(nb.check_json_ceiling(BASELINE, js({"l": ["a"]}), js({"l": ["a", "b"]}))), 1)

    def test_forbidden_import_copied_into_a_split_file_accepted_new_pair_refused(self) -> None:
        base = js({"forbidden_imports": {"server/h/a.go": {"pgx": 1}}})
        copied = js({"forbidden_imports": {"server/h/a.go": {"pgx": 1}, "server/h/b.go": {"pgx": 1}}})
        elsewhere = js({"forbidden_imports": {"server/h/a.go": {"pgx": 1}, "server/other/b.go": {"pgx": 1}}})
        other_import = js({"forbidden_imports": {"server/h/a.go": {"pgx": 1}, "server/h/b.go": {"net/http": 1}}})
        self.assertEqual(nb.check_json_ceiling(BASELINE, base, copied), [])
        self.assertEqual(len(nb.check_json_ceiling(BASELINE, base, elsewhere)), 1)
        self.assertEqual(len(nb.check_json_ceiling(BASELINE, base, other_import)), 1)

    def test_frozen_constants_of_the_architecture_test(self) -> None:
        base = "const JS_CAP = 600;\nconst FROZEN_JS_OVER_CAP = {\n  'a.js': 900,\n  'b.js': 700,\n};\n"
        lowered = base.replace("900", "800")
        self.assertEqual(nb.check_js_constants(nb.ARCH_TEST, base, lowered), [])
        self.assertEqual(nb.check_js_constants(nb.ARCH_TEST, base, base.replace("600", "700")), ["%s: ceiling or exception JS_CAP goes from 600 to 700" % nb.ARCH_TEST])
        self.assertEqual(len(nb.check_js_constants(nb.ARCH_TEST, base, base.replace("900", "901"))), 1)
        split = base.replace("  'a.js': 900,", "  'a.js': 500,\n  'c.js': 400,")
        self.assertEqual(nb.check_js_constants(nb.ARCH_TEST, base, split), [])
        self.assertEqual(len(nb.check_js_constants(nb.ARCH_TEST, base, split.replace("400", "401"))), 1)

    def test_typecheck_lowered_or_removed_or_split_accepted(self) -> None:
        lowered = ch(statuses={"web/js/a.js": "M"}, base={"web/js/a.js": TC + "3\nx"}, head={"web/js/a.js": TC + "2\nx"})
        removed = ch(statuses={"web/js/a.js": "M"}, base={"web/js/a.js": TC + "3\nx"}, head={"web/js/a.js": "x"})
        split = ch(statuses={"web/js/a.js": "M", "web/js/b.js": "A"}, base={"web/js/a.js": TC + "4\nx"},
                   head={"web/js/a.js": TC + "2\nx", "web/js/b.js": TC + "2\nx"})
        for change in (lowered, removed, split):
            self.assertEqual(nb.check_typecheck_ceiling(change), [])

    def test_typecheck_raised_or_new_over_total_refused(self) -> None:
        raised = ch(statuses={"web/js/a.js": "M"}, base={"web/js/a.js": TC + "2\nx"}, head={"web/js/a.js": TC + "3\nx"})
        added = ch(statuses={"web/js/b.js": "A"}, head={"web/js/b.js": TC + "1\nx"})
        self.assertEqual(len(nb.check_typecheck_ceiling(raised)), 2)
        self.assertEqual(len(nb.check_typecheck_ceiling(added)), 1)

    def test_allow_list_comment_accepted_entry_refused(self) -> None:
        self.assertEqual(nb.check_exception_list("tools/leak-gate-allow.txt", ["# why it is safe", ""]), [])
        self.assertEqual(len(nb.check_exception_list("tools/leak-gate-allow.txt", ["a/*.go\ttext"])), 1)

    def test_deleted_ceiling_file_refused_other_deletion_accepted(self) -> None:
        self.assertEqual(len(nb.check_deleted_ceilings({CEIL: "D"}, {})), 1)
        self.assertEqual(nb.check_deleted_ceilings({"docs/a.md": "D"}, {}), [])

    def test_malformed_json_refused_valid_accepted(self) -> None:
        self.assertEqual(len(nb.check_json_ceiling(CEIL, js({"a": 1}), "{not json")), 1)
        self.assertEqual(nb.check_json_ceiling(CEIL, js({"a": 1}), js({"a": 1})), [])


def added(path: str, *lines: str, removed: tuple[str, ...] = ()) -> nb.Change:
    return ch(statuses={path: "M"}, added={path: list(lines)}, removed={path: list(removed)})


class SilencerTests(unittest.TestCase):
    def test_plain_lines_accepted(self) -> None:
        self.assertEqual(nb.check_silencers(added("a_test.go", "if err != nil { t.Fatal(err) }"), ""), [])
        self.assertEqual(nb.check_silencers(added("README.md", "use nolint never"), ""), [])

    def test_each_form_refused(self) -> None:
        cases = {
            "a_test.go": ["t.Skip(\"x\")", "b.Skipf(\"%s\", x)", "tt.Skip(\"x\")", "t.Skip (\"x\")",
                          "x := f() //nolint:errcheck", "//lint:ignore SA1019 reason"],
            "a.test.mjs": ["test.skip('x', f)", "describe.skip('x', f)", "xit('x', f)", "xdescribe('x', f)",
                           "xtest('x', f)", "it.todo('x')", "test.fixme('x')", "test('x', { skip: true }, f)",
                           "test.only('x', f)", "// @ts-ignore", "// @ts-nocheck", "// @ts-expect-error",
                           "/* eslint-disable no-undef */"],
            "a_test.py": ["@unittest.skip('x')", "@pytest.mark.skip", "self.skipTest('x')"],
        }
        for path, lines in cases.items():
            for line in lines:
                with self.subTest(path=path, line=line):
                    self.assertEqual(len(nb.check_silencers(added(path, line), "")), 1)

    def test_skip_false_and_plain_code_accepted(self) -> None:
        self.assertEqual(nb.check_silencers(added("a.test.mjs", "test('x', { skip: false }, f)", "const skipped = 1"), ""), [])

    def test_skip_replaced_by_skip_accepted_net_added_refused(self) -> None:
        self.assertEqual(nb.check_silencers(added("a_test.go", "t.Skip(\"b\")", removed=("t.Skip(\"a\")",)), ""), [])
        self.assertEqual(len(nb.check_silencers(added("a_test.go", "t.Skip(\"b\")", "t.Skip(\"c\")",
                                                      removed=("t.Skip(\"a\")",)), "")), 1)

    def test_written_section_accepts_a_windows_only_skip(self) -> None:
        change = added("a_test.go", 't.Skip("windows only")')
        self.assertEqual(nb.check_silencers(change, "## Test changes\n\nWindows-only skip: no symlinks there.\n"), [])
        self.assertEqual(len(nb.check_silencers(change, "## Test changes\n\n<!-- empty -->\n")), 1)

    def test_silencers_in_a_protected_file_left_to_the_protected_rule(self) -> None:
        self.assertEqual(nb.check_silencers(added("tools/no_bypass.py", "x = 'nolint'"), ""), [])


class MigrationTests(unittest.TestCase):
    def test_new_migration_accepted(self) -> None:
        self.assertEqual(nb.check_migrations({"server/db/migrations/000065_x.sql": "A"}), [])

    def test_modified_or_deleted_migration_refused(self) -> None:
        for status in ("M", "D"):
            with self.subTest(status=status):
                self.assertEqual(len(nb.check_migrations({"server/db/migrations/000001_x.sql": status})), 1)

    def test_moved_migration_refused(self) -> None:
        self.assertEqual(len(nb.check_migrations({"server/x.sql": "R"}, {"server/x.sql": "server/db/migrations/000001_a.sql"})), 1)


class ProtectedTests(unittest.TestCase):
    def test_touching_the_check_refused_other_tool_accepted(self) -> None:
        for path in ("tools/no_bypass.py", "tools/no_bypass_test.py", "tools/pr_title.py",
                     ".github/workflows/no-bypass.yml", ".github/workflows/ci.yml", ".golangci.yml"):
            with self.subTest(path=path):
                self.assertEqual(len(nb.check_protected(ch(statuses={path: "M"}))), 1)
        self.assertEqual(nb.check_protected(ch(statuses={"tools/release_notes.py": "M"})), [])

    def test_protected_file_renamed_away_refused(self) -> None:
        self.assertEqual(len(nb.check_protected(ch(statuses={"tools/x.py": "R"}, renamed={"tools/x.py": "tools/no_bypass.py"}))), 1)


class RemovedTestTests(unittest.TestCase):
    def test_go_test_removed_with_its_source_accepted(self) -> None:
        change = ch(statuses={"d/foo_test.go": "D", "d/foo.go": "D"}, base={"d/foo_test.go": "func TestFoo(t *testing.T) {}"},
                    removed={"d/foo_test.go": ["func TestFoo(t *testing.T) {"]})
        self.assertEqual(nb.check_removed_tests(change, ""), [])

    def test_go_test_removed_alone_refused(self) -> None:
        change = ch(statuses={"d/foo_test.go": "D"}, base={"d/foo_test.go": "func TestFoo(t *testing.T) {}"},
                    removed={"d/foo_test.go": ["func TestFoo(t *testing.T) {"]})
        self.assertEqual(len(nb.check_removed_tests(change, "")), 1)

    def test_written_section_accepts_a_test_removed_with_its_function(self) -> None:
        change = ch(statuses={"a_test.go": "M"}, removed={"a_test.go": ["func TestFoo(t *testing.T) {"]})
        self.assertEqual(nb.check_removed_tests(change, "## Test changes\n\nTestFoo covered Foo, removed here.\n"), [])

    def test_renamed_or_moved_test_counts_as_neither_removed_nor_added(self) -> None:
        in_place = ch(statuses={"a_test.go": "M"}, removed={"a_test.go": ["func TestOld(t *testing.T) {"]},
                      added={"a_test.go": ["func TestNew(t *testing.T) {"]})
        moved = ch(statuses={"a_test.go": "M", "b_test.go": "M"}, removed={"a_test.go": ["func TestM(t *testing.T) {"]},
                   added={"b_test.go": ["func TestM(t *testing.T) {"]})
        retitled = ch(statuses={"a.test.mjs": "M"}, removed={"a.test.mjs": ["test('old title', () => {"]},
                      added={"a.test.mjs": ["test('new title', () => {"]})
        for change in (in_place, moved, retitled):
            self.assertEqual(nb.check_removed_tests(change, ""), [])

    def test_two_removed_one_added_refused(self) -> None:
        change = ch(statuses={"a_test.go": "M"},
                    removed={"a_test.go": ["func TestA(t *testing.T) {", "func TestB(t *testing.T) {"]},
                    added={"a_test.go": ["func TestC(t *testing.T) {"]})
        self.assertEqual(len(nb.check_removed_tests(change, "")), 1)

    def test_js_test_removed_with_imported_module_accepted_else_refused(self) -> None:
        base = {"tests/front/old.test.mjs": "import { f } from '../../web/js/old-pure.js';\ntest('f', () => {});"}
        removed = {"tests/front/old.test.mjs": ["test('f', () => {});"]}
        with_module = ch(statuses={"tests/front/old.test.mjs": "D", "web/js/old-pure.js": "D"}, base=base, removed=removed)
        alone = ch(statuses={"tests/front/old.test.mjs": "D"}, base=base, removed=removed)
        self.assertEqual(nb.check_removed_tests(with_module, ""), [])
        self.assertEqual(len(nb.check_removed_tests(alone, "")), 1)

    def test_generic_stem_is_not_covered_code(self) -> None:
        change = ch(statuses={"tests/front/a.test.mjs": "D", "web/js/index.js": "D"},
                    base={"tests/front/a.test.mjs": "import x from './index.js';"},
                    removed={"tests/front/a.test.mjs": ["test('x', () => {});"]})
        self.assertEqual(len(nb.check_removed_tests(change, "")), 1)

    def test_added_test_accepted(self) -> None:
        change = ch(statuses={"new_test.go": "A"}, added={"new_test.go": ["func TestNew(t *testing.T) {"]})
        self.assertEqual(nb.check_removed_tests(change, ""), [])


GO_MOD_BASE = "module x\n\nrequire (\n\tgithub.com/a/b v1.0.0\n)\n"
GO_MOD_HEAD = GO_MOD_BASE.replace(")\n", "\tgithub.com/c/d v0.2.0\n)\n")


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

    def test_indirect_requirement_known_to_go_sum_accepted_unknown_refused(self) -> None:
        indirect = GO_MOD_BASE.replace(")\n", "\tgithub.com/c/d v0.2.0 // indirect\n)\n")
        known = nb.Change(statuses={"server/go.mod": "M"}, base={"server/go.mod": GO_MOD_BASE,
                          "server/go.sum": "github.com/c/d v0.1.0 h1:abc=\n"}, head={"server/go.mod": indirect})
        unknown = nb.Change(statuses={"server/go.mod": "M"}, base={"server/go.mod": GO_MOD_BASE, "server/go.sum": ""},
                            head={"server/go.mod": indirect})
        self.assertEqual(nb.check_dependencies(known, ""), [])
        self.assertEqual(len(nb.check_dependencies(unknown, "")), 1)

    def test_replace_tool_and_workspace_use_need_section(self) -> None:
        for path, extra in (("tests/contract/go.mod", "replace github.com/a/b => ../b\n"),
                            ("server/go.mod", "tool (\n\tgolang.org/x/tools/cmd/stringer\n)\n"),
                            ("go.work", "use ./tests/contract\n")):
            with self.subTest(path=path):
                change = nb.Change(statuses={path: "M"}, base={path: "module x\n"}, head={path: "module x\n" + extra})
                self.assertEqual(len(nb.check_dependencies(change, "")), 1)
                self.assertEqual(nb.check_dependencies(change, "## Dependency\nwhy\n"), [])

    def test_quoted_and_composite_actions_detected(self) -> None:
        for path, line in ((".github/workflows/ci.yml", '      - uses: "acme/tool@abc"\n'),
                           (".github/actions/x/action.yml", "    - uses: acme/tool/sub@abc\n")):
            with self.subTest(path=path):
                change = nb.Change(statuses={path: "M"}, base={path: "name: x\n"}, head={path: "name: x\n" + line})
                self.assertEqual(len(nb.check_dependencies(change, "")), 1)
        reused = nb.Change(statuses={".github/workflows/n.yml": "A"}, known_actions={"acme/tool"},
                           head={".github/workflows/n.yml": "- uses: acme/tool@abc\n"})
        self.assertEqual(nb.check_dependencies(reused, ""), [])
        local = nb.Change(statuses={"w.yml": "M"}, head={".github/workflows/w.yml": "- uses: ./.github/actions/x\n"})
        self.assertEqual(nb.check_dependencies(local, ""), [])


class RunAndLabelTests(unittest.TestCase):
    def test_new_ceiling_file_accepted_edited_one_refused(self) -> None:
        created = ch(statuses={CEIL: "A"}, head={CEIL: js({"a": {"x.js": 4}})})
        self.assertEqual(nb.run_checks(created, ""), [])
        edited = ch(statuses={CEIL: "M"}, base={CEIL: js({"a": {"x.js": 3}})}, head={CEIL: js({"a": {"x.js": 4}})})
        self.assertEqual(len(nb.run_checks(edited, "")), 1)

    def test_clean_change_passes_and_label_not_needed(self) -> None:
        change = ch(statuses={"a.go": "M"}, added={"a.go": ["x := 1"]})
        errors = nb.run_checks(change, "")
        self.assertEqual(errors, [])
        self.assertEqual(nb.decide(errors, []), 0)

    def test_weakening_refused_without_label(self) -> None:
        change = added("a_test.go", "t.Skip(\"x\")")
        self.assertEqual(nb.decide(nb.run_checks(change, ""), ["bug"]), 1)

    def test_weakening_accepted_with_maintainer_label(self) -> None:
        change = added("a_test.go", "t.Skip(\"x\")")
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


ARCH = "const JS_CAP = 600;\nconst FROZEN_JS_OVER_CAP = {\n  'a.js': 900,\n};\nconst FROZEN_EMPTY = {};\nconst FROZEN_FREE = {\n  'm.js': 2,\n};\n"


class ConstantsFailClosedTests(unittest.TestCase):
    def errors(self, head: str) -> list[str]:
        return nb.check_js_constants(nb.ARCH_TEST, ARCH, head)

    def test_unchanged_and_lowered_accepted(self) -> None:
        self.assertEqual(self.errors(ARCH), [])
        self.assertEqual(self.errors(ARCH.replace("900", "10")), [])

    def test_empty_table_does_not_absorb_the_next_one(self) -> None:
        entries, kinds, problems = nbc.parse(ARCH)
        self.assertEqual(problems, [])
        self.assertEqual(kinds["FROZEN_EMPTY"], "table")
        self.assertEqual(entries[("FROZEN_FREE", "m.js")], 2)
        self.assertNotIn(("FROZEN_EMPTY", "m.js"), entries)

    def test_every_unreadable_form_refused(self) -> None:
        variants = [
            ARCH.replace("const JS_CAP = 600;", "const JS_CAP = 900;"),
            ARCH.replace("600;", "600 + 900;"),
            ARCH.replace("const JS_CAP", "let JS_CAP"),
            ARCH.replace("600;", "0xFFFF;"),
            ARCH.replace("600;", "9_999;"),
            ARCH.replace("600;", "'9999';"),
            ARCH.replace("600;", "LIM.a;"),
            ARCH.replace("  'a.js': 900,", "  ...EXTRA,\n  'a.js': 900,"),
            ARCH.replace("  'a.js': 900,", "  'a.js': 900, 'b.js': 9999,"),
            ARCH.replace("  'a.js': 900,", "  'a.js': '9999',"),
            ARCH.replace("\n};\nconst FROZEN_EMPTY", "\n  };\nconst FROZEN_EMPTY"),
            ARCH.replace("const JS_CAP = 600;\n", ""),
            ARCH.replace("const FROZEN_JS_OVER_CAP = {", "const FROZEN_JS_OVER_CAP = make({"),
        ]
        for i, head in enumerate(variants):
            with self.subTest(i=i):
                self.assertNotEqual(self.errors(head), [], head)

    def test_trailing_comment_and_own_line_comment_accepted(self) -> None:
        head = ARCH.replace("  'a.js': 900,", "  // why\n  'a.js': 900, // frozen")
        self.assertEqual(self.errors(head), [])

    def test_real_architecture_test_is_read_completely(self) -> None:
        text = (Path(__file__).resolve().parent.parent / nb.ARCH_TEST).read_text()
        entries, kinds, problems = nbc.parse(text)
        self.assertEqual(problems, [])
        for name in ("JS_CAP", "CSS_CAP", "FROZEN_AGORA_CSS_LINES", "JS_FUNCTION_CAP"):
            self.assertEqual(kinds.get(name), "scalar", name)
            self.assertIn((name,), entries)
        for name in ("FROZEN_JS_OVER_CAP", "FROZEN_INNERHTML", "FROZEN_FREE_SUFFIX_PARSING", "FROZEN_CSS_OVER_CAP"):
            self.assertEqual(kinds.get(name), "table", name)
        self.assertEqual([k for k in entries if k[0] == "FROZEN_CSS_OVER_CAP"], [])
        self.assertTrue([k for k in entries if k[0] == "FROZEN_JS_OVER_CAP"])
        self.assertEqual(nb.check_js_constants(nb.ARCH_TEST, text, text), [])


class VanishingTestTests(unittest.TestCase):
    def test_test_file_renamed_to_a_non_test_name_refused(self) -> None:
        change = ch(statuses={"a_test.go.off": "R"}, renamed={"a_test.go.off": "a_test.go"},
                    base={"a_test.go.off": "func TestA(t *testing.T) {}\nfunc TestB(t *testing.T) {}\n"})
        self.assertEqual(len(nb.check_removed_tests(change, "")), 1)

    def test_test_file_renamed_to_another_test_name_accepted(self) -> None:
        change = ch(statuses={"b_test.go": "R"}, renamed={"b_test.go": "a_test.go"})
        self.assertEqual(nb.check_removed_tests(change, ""), [])

    def test_deleted_test_helper_without_tests_accepted(self) -> None:
        change = ch(statuses={"helper_test.go": "D"}, base={"helper_test.go": "package x\nfunc helper() {}\n"},
                    removed={"helper_test.go": ["package x", "func helper() {}"]})
        self.assertEqual(nb.check_removed_tests(change, ""), [])

    def test_deleted_non_code_file_does_not_cover_a_test(self) -> None:
        change = ch(statuses={"tests/front/a.test.mjs": "D", "docs/old-pure.md": "D"},
                    base={"tests/front/a.test.mjs": "// see old-pure\ntest('x', () => {});"},
                    removed={"tests/front/a.test.mjs": ["test('x', () => {});"]})
        self.assertEqual(len(nb.check_removed_tests(change, "")), 1)

    def test_moved_ceiling_architecture_test_or_allow_list_refused(self) -> None:
        for path in (nb.ARCH_TEST, "tools/leak-gate-allow.txt", CEIL):
            with self.subTest(path=path):
                self.assertEqual(len(nb.check_deleted_ceilings({path + ".off": "R"}, {path + ".off": path})), 1)


class TypecheckRenameTests(unittest.TestCase):
    def test_rename_out_of_web_js_accepted_into_web_js_with_ceiling_refused(self) -> None:
        out = ch(statuses={"web/js/a.js": "D"}, base={"web/js/a.js": TC + "3\nx"})
        into = ch(statuses={"web/js/a.js": "R"}, renamed={"web/js/a.js": "tools/a.js"},
                  base={"web/js/a.js": "x"}, head={"web/js/a.js": TC + "2\nx"})
        self.assertEqual(nb.check_typecheck_ceiling(out), [])
        self.assertEqual(len(nb.check_typecheck_ceiling(into)), 2)


class WorkflowTests(unittest.TestCase):
    def test_other_workflow_reusing_the_check_name_refused(self) -> None:
        wf = ".github/workflows/other.yml"
        self.assertEqual(len(nb.check_workflows(ch(added={wf: ["    name: Checks Not Bypassed"]}))), 1)
        self.assertEqual(nb.check_workflows(ch(added={wf: ["    name: Build"]})), [])
        self.assertEqual(nb.check_workflows(ch(added={".github/workflows/no-bypass.yml": ["    name: Checks Not Bypassed"]})), [])

    def test_continue_on_error_and_if_false_refused(self) -> None:
        wf = ".github/workflows/ci.yml"
        for line in ("    continue-on-error: true", "    if: false", "    if: ${{ false }}"):
            with self.subTest(line=line):
                self.assertEqual(len(nb.check_workflows(ch(added={wf: [line]}))), 1)
        self.assertEqual(nb.check_workflows(ch(added={wf: ["    if: github.event_name == 'pull_request'"]})), [])


class QuotedPathTests(unittest.TestCase):
    def test_unquote_decodes_c_style_paths(self) -> None:
        self.assertEqual(nb._unquote('"b/a\\tb\\"c\\\\d"'), 'b/a\tb"c\\d')
        self.assertEqual(nb._unquote('"b/caf\\303\\251.go"'), "b/caf\u00e9.go")
        self.assertEqual(nb._unquote("b/plain.go"), "b/plain.go")

    def test_lines_of_a_quoted_path_are_attributed_to_it(self) -> None:
        diff = ('diff --git "a/x\\ty_test.go" "b/x\\ty_test.go"\n--- "a/x\\ty_test.go"\n+++ "b/x\\ty_test.go"\n'
                '@@ -0,0 +1 @@\n+t.Skip("x")\n')
        added, _ = nb.parse_diff(diff)
        self.assertEqual(added, {'x\ty_test.go': ['t.Skip("x")']})


class ReviewRoundFourTests(unittest.TestCase):
    def test_nosec_and_nolint_match_whole_words_only(self) -> None:
        self.assertEqual(nb.check_silencers(added("a.go", "d := 3 * time.Nanosecond", "x := nolinting"), ""), [])
        self.assertEqual(len(nb.check_silencers(added("a.go", "x := f() // #nosec G104"), "")), 1)
        self.assertEqual(len(nb.check_silencers(added("a.go", "x := f() //nolint:errcheck"), "")), 1)

    def test_unicode_line_separators_do_not_hide_the_rest_of_a_line(self) -> None:
        diff = ("diff --git a/a.js b/a.js\n--- a/a.js\n+++ b/a.js\n@@ -0,0 +1 @@\n"
                "+const x = 1; // a\u2028b\x0c// @ts-ignore\n")
        added_lines, _ = nb.parse_diff(diff)
        self.assertEqual(len(nb.check_silencers(nb.Change(statuses={"a.js": "M"}, added=added_lines), "")), 1)


class ReviewRoundThreeTests(unittest.TestCase):
    def test_float_or_string_leaf_refused_not_read_as_removed(self) -> None:
        self.assertEqual(len(nb.check_json_ceiling(CEIL, js({"a": {"x": 3}}), js({"a": {"x": 99.0}}))), 1)
        self.assertEqual(nb.check_json_ceiling(CEIL, js({"a": {"x": 3.0}}), js({"a": {"x": 2.5}})), [])
        for bad in ({"a": {"x": "99"}}, {"a": {"x": None}}, {"a": {"x": True}}):
            with self.subTest(bad=bad):
                self.assertEqual(len(nb.check_json_ceiling(CEIL, js({"a": {"x": 3}}), js(bad))), 1)

    def test_workflow_weakening_variants_refused(self) -> None:
        wf = ".github/workflows/ci.yml"
        for line in ("continue-on-error: True", 'continue-on-error: "true"', "continue-on-error: ${{ true }}",
                     "if: false # later", "if: 'false'", "if: False"):
            with self.subTest(line=line):
                self.assertEqual(len(nb.check_workflows(ch(added={wf: ["    " + line]}))), 1)

    def test_uses_with_space_and_docker_image_detected(self) -> None:
        wf = ".github/workflows/w.yml"
        for line in ("- uses : acme/tool@abc", "- uses: docker://alpine:3.20"):
            with self.subTest(line=line):
                change = nb.Change(statuses={wf: "M"}, base={wf: "name: x\n"}, head={wf: "name: x\n" + line + "\n"})
                self.assertEqual(len(nb.check_dependencies(change, "")), 1)

    def test_migration_type_change_refused(self) -> None:
        self.assertEqual(len(nb.check_migrations({"server/db/migrations/000001_x.sql": "T"})), 1)

    def test_unreadable_line_in_any_previously_readable_table_refused(self) -> None:
        base = "const OTHER = {\n  'a': 1,\n};\n"
        self.assertEqual(nb.check_js_constants(nb.ARCH_TEST, base, base), [])
        self.assertEqual(len(nb.check_js_constants(nb.ARCH_TEST, base, base.replace("  'a': 1,", "  'a': 1, 'b': 999,"))), 1)
        free_form = "const COLORS = {\n  a: '#fff',\n};\n"
        self.assertEqual(nb.check_js_constants(nb.ARCH_TEST, free_form, free_form), [])


class ParsingTests(unittest.TestCase):
    def test_name_status_with_rename_and_spaces(self) -> None:
        raw = "M\0web/js/a b.js\0R092\0old/x.go\0new/x.go\0D\0gone.go\0"
        statuses, renamed = nb.parse_name_status(raw)
        self.assertEqual(statuses, {"web/js/a b.js": "M", "new/x.go": "R", "gone.go": "D"})
        self.assertEqual(renamed, {"new/x.go": "old/x.go"})

    def test_diff_paths_with_spaces_attributed_to_the_right_file(self) -> None:
        diff = ("diff --git a/a b.go b/a b.go\n--- a/a b.go\t\n+++ b/a b.go\t\n@@ -0,0 +1 @@\n+one\n"
                "diff --git a/c.go b/c.go\n--- a/c.go\n+++ b/c.go\n@@ -0,0 +1 @@\n+two\n")
        added, _ = nb.parse_diff(diff)
        self.assertEqual(added, {"a b.go": ["one"], "c.go": ["two"]})

    def test_moved_file_adds_nothing_from_its_old_content(self) -> None:
        diff = "diff --git a/old.go b/new.go\nsimilarity index 100%\nrename from old.go\nrename to new.go\n"
        self.assertEqual(nb.parse_diff(diff), ({}, {}))


def git(cwd: str, *args: str) -> None:
    env = {**os.environ, "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.test",
           "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.test"}
    subprocess.run(["git", *args], cwd=cwd, env=env, check=True, capture_output=True)


class GitLayerTests(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = tmp.name
        git(self.dir, "init", "-q", "-b", "main")
        self.write("web/js/a.js", "// typecheck-ceiling: 2\nexport const a = 1;\n")
        self.write("server/db/migrations/000001_x.sql", "select 1;\n")
        self.write(CEIL, js({"large_files": {"a.js": 3}}))
        git(self.dir, "add", "-A")
        git(self.dir, "commit", "-q", "-m", "base")

    def write(self, rel: str, text: str) -> None:
        path = Path(self.dir, rel)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)

    def commit(self) -> None:
        git(self.dir, "add", "-A")
        git(self.dir, "commit", "-q", "-m", "change")

    def test_clean_move_is_accepted(self) -> None:
        git(self.dir, "mv", "web/js/a.js", "web/js/b.js")
        self.write(CEIL, js({"large_files": {"b.js": 3}}))
        self.commit()
        change = nb.collect("main~1", cwd=self.dir)
        self.assertEqual(change.renamed, {"web/js/b.js": "web/js/a.js"})
        self.assertEqual(nb.run_checks(change, ""), [])

    def test_weakening_is_refused(self) -> None:
        self.write("web/js/a.js", "// typecheck-ceiling: 3\nexport const a = 1;\n")
        self.write("server/db/migrations/000001_x.sql", "select 2;\n")
        self.write("x_test.go", "package x\nfunc TestX(t *testing.T) { t.Skip(\"no\") }\n")
        self.commit()
        errors = nb.run_checks(nb.collect("main~1", cwd=self.dir), "")
        self.assertEqual(len(errors), 4, errors)

    def test_a_nul_byte_does_not_hide_an_added_skip(self) -> None:
        self.write("x_test.go", "package x\n// \x00\nfunc TestX(t *testing.T) { t.Skip(\"no\") }\n")
        self.commit()
        errors = nb.run_checks(nb.collect("main~1", cwd=self.dir), "")
        self.assertEqual(len(errors), 1, errors)

    def test_a_binary_image_in_the_change_does_not_crash_the_check(self) -> None:
        png = bytes.fromhex("89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c489")
        Path(self.dir, "web").mkdir(exist_ok=True)
        Path(self.dir, "web/logo.png").write_bytes(png + bytes(range(128, 256)))
        self.commit()
        change = nb.collect("main~1", cwd=self.dir)
        self.assertEqual(nb.run_checks(change, ""), [])

    def test_main_reads_labels_and_body_from_env(self) -> None:
        self.write("x_test.go", "package x\nfunc TestX(t *testing.T) { t.Skip(\"no\") }\n")
        self.commit()
        old = os.getcwd()
        os.chdir(self.dir)
        self.addCleanup(os.chdir, old)
        with mock.patch.dict(os.environ, {"PR_LABELS": "[]", "PR_BODY": ""}):
            self.assertEqual(nb.main(["check", "--base", "main~1"]), 1)
        with mock.patch.dict(os.environ, {"PR_LABELS": js([nb.EXCEPTION_LABEL]), "PR_BODY": ""}):
            self.assertEqual(nb.main(["check", "--base", "main~1"]), 0)


if __name__ == "__main__":
    unittest.main()
