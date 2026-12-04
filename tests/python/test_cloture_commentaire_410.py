"""Closing a question in one click, with an optional comment.

The reason kept on the withdrawal (what the author reads on the withdrawn card) comes from
`services.requests.operations.close_reason`, pure; the close route takes an optional body
whose only field is `comment` (200 characters at most, nothing else allowed).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_cloture_commentaire_410.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.routes.ui.operations import UiQuestionCloseBody  # noqa: E402
from sentinel_agora.v2.services.requests.operations import close_reason  # noqa: E402


class RaisonCloture(unittest.TestCase):

    def test_sans_commentaire_la_phrase_de_stock(self):
        self.assertEqual(close_reason(None), "question perimee, cloturee par l'humain")
        self.assertEqual(close_reason(""), "question perimee, cloturee par l'humain")
        self.assertEqual(close_reason("   "), "question perimee, cloturee par l'humain")

    def test_le_commentaire_devient_la_raison_replie_sur_une_ligne(self):
        self.assertEqual(close_reason("  plus utile, le serveur est migré  "),
                         "plus utile, le serveur est migré")
        self.assertEqual(close_reason("une ligne\nune autre"), "une ligne une autre")


class CorpsCloture(unittest.TestCase):

    def test_le_commentaire_est_facultatif(self):
        self.assertIsNone(UiQuestionCloseBody().comment)
        self.assertIsNone(UiQuestionCloseBody(comment=None).comment)
        self.assertEqual(UiQuestionCloseBody(comment=" vu ailleurs ").comment, " vu ailleurs ")

    def test_deux_cents_signes_au_plus(self):
        with self.assertRaises(ValidationError):
            UiQuestionCloseBody(comment="x" * 201)

    def test_aucun_autre_champ(self):
        with self.assertRaises(ValidationError):
            UiQuestionCloseBody(comment="ok", what_to_do="au propre")


if __name__ == "__main__":
    unittest.main()
