"""The "external" mention.

A message written by a user, or by another owner's agent, arrives with the external mention
and the name of who wrote it (lexicon rule 7). Computed, never stored: the author's owner
differs from the recipient's. Messages between agents of the same owner never carry it (no
change in personal threads).

Pure tests: `domain/external_view.py` (the rule), `routes/inbox.item_view` (the shape served to the
connector). Neither server nor database.
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import external_view as X  # noqa: E402
from sentinel_agora.v2.routes import inbox as ib  # noqa: E402

LOUIS, ESSAI = 1, 2


class Regle(unittest.TestCase):

    def test_auteur_d_un_autre_proprietaire(self):
        self.assertEqual(X.external_view(ESSAI, LOUIS, "Essai", "Recette"),
                         {"name": "Essai", "team": "Recette"})

    def test_meme_proprietaire_jamais(self):
        # An agent of the user, or the user themselves, seen by the user or by their agents.
        self.assertIsNone(X.external_view(LOUIS, LOUIS, "clara", "Recette"))
        self.assertIsNone(X.external_view(LOUIS, LOUIS, "sentinel-control-claude", None))

    def test_sans_auteur_ni_lecteur_connus_rien(self):
        # A system message has no author; an unknown reader says nothing.
        self.assertIsNone(X.external_view(None, LOUIS, None, None))
        self.assertIsNone(X.external_view(ESSAI, None, "Essai", "Recette"))

    def test_hors_equipe_le_nom_seul(self):
        self.assertEqual(X.external_view(ESSAI, LOUIS, "Essai", None),
                         {"name": "Essai", "team": None})

    def test_annoter_une_page(self):
        vues = [{"id": 1}, {"id": 2}, {"id": 3}, {"id": 4}]
        auteurs = {1: (ESSAI, "Essai"), 2: (LOUIS, "clara"), 3: (None, None)}
        X.annotate(vues, auteurs, LOUIS, "Recette")
        self.assertEqual(vues[0]["external"], {"name": "Essai", "team": "Recette"})
        for v in vues[1:]:
            self.assertNotIn("external", v)  # additive: absent, never null


class Boite(unittest.TestCase):
    """The shape of an inbox item: `external` copied from the row, absent otherwise (an older
    connector ignores it).
    """

    @staticmethod
    def _item(**extra):
        row = {"id": 7, "thread_id": 3, "thread_subject": "s", "thread_type": "discussion",
               "author_name": "essai", "author_machine": "pc", "author_type": "humain",
               "author_repo": None, "author_session": None, "kind": "message",
               "content": "bonjour", "summary": None, "reply_to": None,
               "created_at": "2026-10-07T20:00:00Z", "request": None, "evidence_count": 0,
               **extra}
        return {"cursor": "7.0", "kind": "message", "row": row}

    def test_externe_recopie(self):
        ext = {"name": "Essai", "team": "Recette"}
        self.assertEqual(ib.item_view(self._item(external=ext))["message"]["external"], ext)

    def test_absent_sans_mention(self):
        self.assertNotIn("external", ib.item_view(self._item())["message"])
        self.assertNotIn("external", ib.item_view(self._item(external=None))["message"])

    def test_plus_de_coque_de_sourdine(self):
        # muting is removed; a former `muted` mark no longer makes a shell: the view is whole and does
        # not carry it.
        it = self._item(external={"name": "Essai", "team": "Recette"})
        it["muted"] = True
        vue = ib.item_view(it)
        self.assertNotIn("muted", vue)
        self.assertEqual(vue["message"]["content"], "bonjour")


if __name__ == "__main__":
    unittest.main()
