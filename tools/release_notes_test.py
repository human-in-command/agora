#!/usr/bin/env python3
"""Unit tests for tools/release_notes.py."""

from __future__ import annotations

import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import release_notes  # noqa: E402


class ReleaseNotesTests(unittest.TestCase):
    def test_pr_to_entry_standard(self) -> None:
        pr = {
            "number": 52,
            "title": "feat: add release notes generator (#49)",
            "body": "Fixes #49",
        }
        entry = release_notes.pr_to_entry(pr)
        self.assertEqual(
            entry,
            {
                "type": "feat",
                "breaking": False,
                "title": "add release notes generator",
                "pr": 52,
                "issue": 49,
            },
        )
        self.assertEqual(release_notes.labels_for_entry(entry), ["type:feat"])

    def test_pr_to_entry_breaking_with_notes(self) -> None:
        pr = {
            "number": 60,
            "title": "refactor!: drop old flag (#58)",
            "body": "## Breaking\n\nUse `--new` instead of `--old`.\n",
        }
        entry = release_notes.pr_to_entry(pr)
        self.assertEqual(
            entry,
            {
                "type": "refactor",
                "breaking": True,
                "title": "drop old flag",
                "pr": 60,
                "issue": 58,
                "breaking_notes": "Use `--new` instead of `--old`.",
            },
        )
        self.assertEqual(
            release_notes.labels_for_entry(entry), ["type:refactor", "breaking"]
        )

    def test_pr_to_entry_legacy_scoped_and_untyped(self) -> None:
        scoped = release_notes.pr_to_entry(
            {
                "number": 36,
                "title": "fix(ui,server): show cognitive level on pills (#36)",
                "body": "",
            }
        )
        self.assertEqual(scoped["type"], "fix")
        self.assertIsNone(scoped["issue"])  # same as PR number

        untyped = release_notes.pr_to_entry(
            {
                "number": 32,
                "title": "projects: exclude merged repos (#25)",
                "body": "",
            }
        )
        self.assertEqual(
            untyped,
            {
                "type": "other",
                "breaking": False,
                "title": "projects: exclude merged repos",
                "pr": 32,
                "issue": 25,
            },
        )
        self.assertEqual(release_notes.labels_for_entry(untyped), [])

    def test_build_changelog_structure(self) -> None:
        payload = release_notes.build_changelog(
            version="v0.3.0",
            date_str="2026-12-08",
            previous_version="v0.2.0",
            prs=[
                {"number": 51, "title": "ci: check PR titles (#49)", "body": ""},
                {"number": 50, "title": "docs: clarify quickstart", "body": ""},
            ],
        )
        self.assertEqual(payload["version"], "0.3.0")
        self.assertEqual(payload["date"], "2026-12-08")
        self.assertEqual(payload["previous_version"], "0.2.0")
        self.assertEqual(len(payload["entries"]), 2)
        self.assertEqual(payload["entries"][1]["issue"], None)


class FindPreviousTagTests(unittest.TestCase):
    """find_previous_tag on a throw-away repository: stable skips -rc tags."""

    def setUp(self) -> None:
        self._dir = tempfile.TemporaryDirectory()
        self._old = os.getcwd()
        os.chdir(self._dir.name)
        self._git("init", "-q")
        for name in ("v0.4.0", "v0.5.0-rc.1", "v0.5.0-rc.2", "v0.5.0", "v0.5.1-rc.1"):
            self._git("commit", "-q", "--allow-empty", "-m", name)
            self._git("tag", name)

    def tearDown(self) -> None:
        os.chdir(self._old)
        self._dir.cleanup()

    @staticmethod
    def _git(*args: str) -> None:
        subprocess.run(
            ["git", "-c", "user.email=t@example.invalid", "-c", "user.name=t", *args],
            check=True,
            capture_output=True,
        )

    def test_stable_skips_release_candidates(self) -> None:
        self.assertEqual(release_notes.find_previous_tag("v0.5.0"), "v0.4.0")

    def test_release_candidate_uses_nearest_tag(self) -> None:
        self.assertEqual(release_notes.find_previous_tag("v0.5.0-rc.2"), "v0.5.0-rc.1")
        self.assertEqual(release_notes.find_previous_tag("v0.5.1-rc.1"), "v0.5.0")

    def test_first_tag_has_no_previous(self) -> None:
        self.assertIsNone(release_notes.find_previous_tag("v0.4.0"))


if __name__ == "__main__":
    unittest.main()
