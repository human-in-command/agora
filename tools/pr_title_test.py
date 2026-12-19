#!/usr/bin/env python3
"""Unit tests for tools/pr_title.py."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import pr_title  # noqa: E402


class ParseTitleTests(unittest.TestCase):
    def test_valid_standard_titles(self) -> None:
        parsed = pr_title.parse_title("feat: add release notes generator (#49)")
        self.assertEqual(
            parsed,
            pr_title.ParsedTitle(
                type="feat",
                breaking=False,
                summary="add release notes generator",
                issue=49,
            ),
        )

    def test_valid_breaking_title(self) -> None:
        parsed = pr_title.parse_title("feat!: remove legacy v2 endpoint (#102)")
        self.assertEqual(
            parsed,
            pr_title.ParsedTitle(
                type="feat",
                breaking=True,
                summary="remove legacy v2 endpoint",
                issue=102,
            ),
        )

    def test_valid_optional_issue_types(self) -> None:
        for pr_type in ("refactor", "docs", "ci", "chore", "test"):
            parsed = pr_title.parse_title(f"{pr_type}: tidy up workflow")
            self.assertIsNotNone(parsed)
            assert parsed is not None
            self.assertEqual(parsed.type, pr_type)
            self.assertIsNone(parsed.issue)
            self.assertEqual(parsed.summary, "tidy up workflow")

    def test_rejects_unknown_type(self) -> None:
        self.assertIsNone(pr_title.parse_title("build: bump go (#12)"))

    def test_rejects_scope_in_strict_mode(self) -> None:
        self.assertIsNone(pr_title.parse_title("fix(ui): align button (#12)"))

    def test_accepts_scope_in_lenient_mode(self) -> None:
        parsed = pr_title.parse_title(
            "fix(ui,server): align button (#12)", allow_scope=True
        )
        self.assertIsNotNone(parsed)
        assert parsed is not None
        self.assertEqual(parsed.type, "fix")
        self.assertEqual(parsed.summary, "align button")
        self.assertEqual(parsed.issue, 12)

    def test_rejects_missing_space_or_leading_space(self) -> None:
        self.assertIsNone(pr_title.parse_title("fix:no space (#1)"))
        self.assertIsNone(pr_title.parse_title(" fix: leading space (#1)"))
        self.assertIsNone(pr_title.parse_title("fix:  double space (#1)"))


class ValidatePrTests(unittest.TestCase):
    def test_requires_issue_for_user_facing_types(self) -> None:
        for pr_type in ("feat", "fix", "perf"):
            errs = pr_title.validate_pr(f"{pr_type}: do something", "")
            self.assertTrue(errs, f"expected error for {pr_type} without issue")

    def test_allows_no_issue_for_non_required_types(self) -> None:
        for pr_type in ("refactor", "docs", "ci", "chore", "test"):
            errs = pr_title.validate_pr(f"{pr_type}: update guide", "")
            self.assertEqual(errs, [])

    def test_breaking_requires_non_empty_section(self) -> None:
        title = "feat!: rename CLI flag (#49)"
        self.assertTrue(pr_title.validate_pr(title, ""))
        self.assertTrue(
            pr_title.validate_pr(
                title,
                "## Breaking\n\n<!-- explain migration -->\n\n## Checklist\n- [x] ok",
            )
        )
        self.assertEqual(
            pr_title.validate_pr(
                title,
                "## What changes\nStuff.\n\n## Breaking\n\nRename `--old` to `--new`.\n\n## Checklist\n",
            ),
            [],
        )

    def test_extract_breaking_section_stops_at_next_heading(self) -> None:
        body = (
            "## What changes\nIntro\n\n"
            "## Breaking\n<!-- comment -->\nDrop `/api/v2/*`.\n"
            "## Checklist\n- [x] leak gate\n"
        )
        self.assertEqual(pr_title.extract_breaking_section(body), "Drop `/api/v2/*`.")

    def test_fix_requires_unit_test_or_no_unit_test_section(self) -> None:
        title = "fix: guard empty thread list (#123)"
        errs = pr_title.validate_pr(title, "", changed_files=["server/internal/domain/threads.go"])
        self.assertTrue(errs)
        self.assertIn("## No unit test", errs[0])

    def test_fix_accepts_unit_test_change(self) -> None:
        title = "fix: guard empty thread list (#123)"
        for test_path in (
            "server/internal/domain/threads_test.go",
            "tests/front/threads.test.mjs",
            "tools/pr_title_test.py",
        ):
            errs = pr_title.validate_pr(
                title,
                "",
                changed_files=["server/internal/domain/threads.go", test_path],
            )
            self.assertEqual(errs, [], f"expected no error when {test_path} is changed")

    def test_fix_rejects_contract_test_only_without_no_unit_test_section(self) -> None:
        title = "fix: guard empty thread list (#123)"
        errs = pr_title.validate_pr(
            title,
            "",
            changed_files=["server/internal/adapters/postgres/threads.go", "tests/contract/b2_messaging_test.go"],
        )
        self.assertTrue(errs)

    def test_fix_accepts_non_empty_no_unit_test_section(self) -> None:
        title = "fix: repair SQL query order (#123)"
        body = "## No unit test\n\nFault is in the SQL ORDER BY clause; covered by postgres integration test.\n"
        errs = pr_title.validate_pr(
            title,
            body,
            changed_files=["server/internal/adapters/postgres/threads.go"],
        )
        self.assertEqual(errs, [])

    def test_non_fix_pr_does_not_require_unit_test(self) -> None:
        errs = pr_title.validate_pr(
            "docs: update architecture guide (#123)",
            "",
            changed_files=["docs/reference/architecture.md"],
        )
        self.assertEqual(errs, [])


if __name__ == "__main__":
    unittest.main()
