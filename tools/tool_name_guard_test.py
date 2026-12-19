#!/usr/bin/env python3
"""Unit tests for tools/tool_name_guard.py."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import tool_name_guard  # noqa: E402


class ToolNameGuardTests(unittest.TestCase):
    def test_accepts_capability_check_without_name_comparison(self) -> None:
        code = (
            "package domain\n"
            "func supportsWake(caps Capabilities) bool {\n"
            "    return caps.WakeMode == WakeModePush\n"
            "}\n"
        )
        findings = tool_name_guard.scan_text("server/internal/domain/wake.go", code)
        self.assertEqual(findings, [])
        self.assertEqual(tool_name_guard.check_findings(findings, {}), [])

    def test_refuses_tool_provider_or_model_comparison_outside_adapters(self) -> None:
        code = (
            "package domain\n"
            "func isSpecial(tool string) bool {\n"
            '    return tool == "claude-code"\n'
            "}\n"
        )
        findings = tool_name_guard.scan_text("server/internal/domain/special.go", code)
        self.assertEqual(len(findings), 1)
        errors = tool_name_guard.check_findings(findings, {})
        self.assertEqual(len(errors), 1)
        self.assertIn("server/internal/domain/special.go:3", errors[0])
        self.assertIn("What to do:", errors[0])
        self.assertIn("AGENT_GUIDES/axioms.md", errors[0])

    def test_ignores_adapter_and_test_paths(self) -> None:
        self.assertFalse(tool_name_guard.is_scanned_path("connector/internal/tools/claude/run.go"))
        self.assertFalse(tool_name_guard.is_scanned_path("connector/internal/providers/openai.go"))
        self.assertFalse(tool_name_guard.is_scanned_path("server/internal/domain/foo_test.go"))
        self.assertTrue(tool_name_guard.is_scanned_path("server/internal/domain/foo.go"))

    def test_ignores_comments(self) -> None:
        code = '// previously: if tool == "zcode" {}\n/* case "anthropic": */\n'
        findings = tool_name_guard.scan_text("server/internal/domain/clean.go", code)
        self.assertEqual(findings, [])

    def test_requires_lowering_ceiling_when_occurrences_drop(self) -> None:
        errors = tool_name_guard.check_findings([], {"server/internal/domain/old.go": 1})
        self.assertEqual(len(errors), 1)
        self.assertIn("tools/tool_name_guard.py write", errors[0])


if __name__ == "__main__":
    unittest.main()
