"""The secret guard is removed, Agora no longer refuses anything. Pure: neither database, nor
server, nor network.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_garde_retire_691.py
"""

import importlib.util
import logging
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import config as cfg  # noqa: E402
from sentinel_agora.v2.domain import guard  # noqa: E402

# Obvious secrets, assembled at run time.
JETON = "ghp_" + "A1b2C3d4" * 5
CLE = "-----BEGIN OPENSSH PRIVATE KEY-----\n" + "A1b2C3d4" * 10


class PlusRienRefuse(unittest.TestCase):
    def test_le_module_du_garde_n_existe_plus(self):
        self.assertIsNone(importlib.util.find_spec("sentinel_agora.secret_guard"))

    def test_un_texte_gardé_passe_sans_refus(self):
        champs = {"subject": JETON, "line": f"password = {JETON}", "cle": CLE}
        self.assertIsNone(guard.guard_text(champs, "a@sentinel", "1"))

    def test_message_document_piece_sans_echappatoire_sont_acceptes(self):
        for allow in (False, True):
            with self.subTest(allow=allow):
                self.assertEqual(
                    guard.secret_with_escape({"content": JETON, "cle": CLE},
                                                   "a@sentinel", "1", None, allow), [])


class ConfigTolereUneAncienneSection(unittest.TestCase):
    def test_une_section_secret_guard_ne_fait_pas_planter_le_demarrage(self):
        with tempfile.TemporaryDirectory() as d:
            yaml_ = Path(d) / "agora.yaml"
            yaml_.write_text("secret_guard:\n  disabled_motifs: [github_token]\n"
                             "  extra_patterns: {x: 'y+'}\n")
            with self.assertLogs(cfg.logger, level=logging.WARNING):
                config = cfg.load_config(str(yaml_))
        self.assertFalse(hasattr(config, "secret_guard"))


if __name__ == "__main__":
    unittest.main()
