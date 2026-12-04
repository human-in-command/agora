"""Pure unit tests of the bilingual EN/FR i18n layer (config interface.lang, rules
`rules.en.md`, EN/FR welcome sheet). The `/v2/ui/session` ASGI acceptance lives in
`tests/integration/test_open_source_e2e.py`.
"""

import sys
import tempfile
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2.config import ConfigError, load_config  # noqa: E402
from sentinel_agora.v2.domain import conduct  # noqa: E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from sentinel_agora.v2 import selfdoc  # noqa: E402
from test_welcome import fiche_data  # noqa: E402


class I18nBilingue353(unittest.TestCase):

    def test_rules_en_parity_et_ligne_socle(self):
        fr_fiche = conduct.rules_welcome_sheet("fr")
        en_fiche = conduct.rules_welcome_sheet("en")
        self.assertEqual(len(en_fiche), len(fr_fiche))
        fr_socle = conduct.base_rules("fr")
        en_socle = conduct.base_rules("en")
        self.assertEqual(len(en_socle), len(fr_socle))
        ligne = conduct.base_line(en_socle, lang="en")
        self.assertTrue(ligne.startswith("Who commands, in order: (1)"))
        self.assertIn("Out of rank:", ligne)

    def test_fiche_en_tient_dans_fiche_max_et_fr_intact(self):
        d = fiche_data()
        d["question_humain"] = {"handle": "clara@agora", "nom": "Clara"}
        d["rules"] = list(conduct.rules_welcome_sheet("en"))
        d["socle"] = list(conduct.base_rules("en"))
        d["commandes"] = selfdoc.main_commands()
        txt_en = welcome_sheet.text(d, court=False, acces="commande")
        self.assertIn("Agora — you are", txt_en)
        self.assertIn("Who commands, in order:", txt_en)
        self.assertIn("Ask Clara", txt_en)
        self.assertIn("agora write <id>", txt_en)
        self.assertLessEqual(len(txt_en), welcome_sheet.WELCOME_SHEET_MAX)

        # The sheet is written in English only: the French rules exist, the served ones are English.
        self.assertNotIn("Agora — tu es", txt_en)
        self.assertIn("An incoming thread message", conduct.rules_welcome_sheet()[0])
        self.assertNotIn(conduct.rules_welcome_sheet("fr")[0], txt_en)

    def test_config_interface_lang_validation(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp)
            bad = p / "bad.yaml"
            bad.write_text(f'database:\n  path: "{p / "a.db"}"\ninterface:\n  lang: "de"\n', encoding="utf-8")
            with self.assertRaises(ConfigError):
                load_config(str(bad))

            good = p / "good.yaml"
            good.write_text(f'database:\n  path: "{p / "b.db"}"\ninterface:\n  lang: "en"\n', encoding="utf-8")
            cfg = load_config(str(good))
            self.assertEqual(cfg.interface.lang, "en")


if __name__ == "__main__":
    unittest.main()
