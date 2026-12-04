"""The `openai` account served by Codex: a backup, non-ZDR subscription whose
models come from the machine's offer, held out of automatic arbitration by a
feature gate. Pure, no database."""

import unittest

from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.domain import tools as do
from sentinel_agora.v2.domain import zdr


class TestOpenAICodexAccount(unittest.TestCase):
    def test_mappings(self):
        self.assertEqual(do.welcome_sheet("codex")["fournisseur"], "openai")
        self.assertEqual(arb.DEFAULT_TOOL_OF_PROVIDER["openai"], "codex")
        self.assertEqual(arb._PROVIDER_OF_TOOL["codex"], "openai")
        self.assertIn("openai", arb.OFFER_CATALOGUE_PROVIDERS)

    def test_backup_and_non_zdr(self):
        self.assertIn("openai", arb.DEFAULT_FALLBACK)
        self.assertIn("openai", arb.NON_ZDR_PROVIDERS)
        self.assertFalse(arb.provider_guarantees_zdr("openai"))
        self.assertFalse(zdr.tool_guarantees_zdr("codex"))

    def test_feature_gate(self):
        self.assertFalse(arb.OPENAI_AUTO_LAUNCH)


if __name__ == "__main__":
    unittest.main()
