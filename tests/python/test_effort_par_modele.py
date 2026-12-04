"""Default effort per model (`actions.efforts_par_modele`), falling back to the per-tool
default, then to the tool's own. Pure tests: no database, no application.

    PYTHONPATH=tests/python .venv/bin/python -m unittest test_effort_par_modele
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.config import validate_model_efforts  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.services.launch.views import with_efforts  # noqa: E402

GLM = "account:zai-individual-coding-plan/GLM-5.4"
PAR_OUTIL = {"claude-code": "medium", "zcode": "high"}


class Resolution(unittest.TestCase):
    def test_model_entry_wins(self):
        par_modele = {"claude-code": {"claude-opus-5-5": "xhigh"}}
        self.assertEqual(
            dl.default_effort("claude-code", "claude-opus-5-5", PAR_OUTIL, par_modele), "xhigh")

    def test_fallback_to_tool_then_none(self):
        par_modele = {"claude-code": {"claude-opus-5-5": "xhigh"}}
        self.assertEqual(
            dl.default_effort("claude-code", "claude-sonnet-5-5", PAR_OUTIL, par_modele), "medium")
        self.assertIsNone(dl.default_effort("gemini", "gemini-4-neon", PAR_OUTIL, par_modele))
        self.assertEqual(dl.default_effort("claude-code", None, PAR_OUTIL, par_modele), "medium")

    def test_values_unchanged_without_model_table(self):
        self.assertEqual(dl.default_effort("zcode", GLM, PAR_OUTIL, {}), "high")
        self.assertEqual(dl.default_effort("claude-code", "x", PAR_OUTIL, None), "medium")

    def test_account_prefix_and_case_ignored(self):
        par_modele = {"zcode": {"zai-individual-coding-plan/glm-5.4": "max"}}
        self.assertEqual(dl.default_effort("zcode", GLM, PAR_OUTIL, par_modele), "max")

    def test_stale_entry_falls_back(self):
        par_modele = {"zcode": {GLM: "medium"}}  # GLM-5.4 has no medium
        self.assertEqual(dl.default_effort("zcode", GLM, PAR_OUTIL, par_modele), "high")


class Validation(unittest.TestCase):
    def test_valid(self):
        self.assertIsNone(validate_model_efforts({}))
        self.assertIsNone(validate_model_efforts({"zcode": {GLM: "max"}}))
        self.assertIsNone(validate_model_efforts({"claude-code": {"claude-opus-5-5": "xhigh"}}))

    def test_level_the_model_lacks_is_refused(self):
        self.assertIn("not served", validate_model_efforts({"zcode": {GLM: "medium"}}))

    def test_level_the_tool_lacks_is_refused(self):
        self.assertIsNotNone(validate_model_efforts({"claude-code": {"claude-opus-5-5": "ultra"}}))
        self.assertIsNotNone(validate_model_efforts({"cursor-agent": {"m": "high"}}))

    def test_bad_shapes(self):
        for bad in ([], {"zcode": "high"}, {"zcode": {GLM: 3}}, {"zcode": {"a b": "high"}},
                    {"": {GLM: "high"}}, {"zcode": {GLM: ""}}):
            with self.subTest(bad=bad):
                self.assertIsNotNone(validate_model_efforts(bad))


class Offer(unittest.TestCase):
    def test_offer_carries_model_defaults(self):
        vue = {"outil": "zcode", "modeles": [{"id": GLM}, {"id": "other"}]}
        out = with_efforts(vue, PAR_OUTIL, {"zcode": {GLM: "max"}})
        self.assertEqual(out["effort_defaut"], "high")
        self.assertEqual(out["effort_defaut_modeles"], {GLM: "max"})


if __name__ == "__main__":
    unittest.main()
