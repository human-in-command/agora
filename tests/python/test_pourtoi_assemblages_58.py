"""A review deck to decide that no human has touched yet (no decided block, no remark), nor
archived, appears in "For You" (`assemblages`), with its author and the start of its first
block, and counts in `badge`. Retaining an option decides the review deck, even if its other
blocks stay "a voir" (the user's decision). Pure tests.

    .venv/bin/python -m unittest discover -s tests/python -p test_pourtoi_assemblages_58.py
"""

import asyncio
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import deck_reading as dl  # noqa: E402
from sentinel_agora.v2.services import deck_reading as slt  # noqa: E402

NOW = datetime(2026, 10, 20, 9, 0, tzinfo=timezone.utc)


def _item(id_, nature="trancher", a_voir=2):
    return {"id": id_, "thread_id": 7, "thread_subject": "fil", "title": f"doc {id_}", "nature": nature,
            "a_voir": a_voir, "blocs": 3, "activite_le": "2026-10-20T08:00:00Z", "vu_le": None,
            "nouveautes": {}}


class AssemblagesATrancher(unittest.TestCase):
    def _lire(self, docs, ctx):
        with mock.patch.object(slt, "_items", mock.AsyncMock(return_value=docs)) as it, \
             mock.patch.object(slt.dbl, "deck_context", mock.AsyncMock(return_value=ctx)):
            _, out = asyncio.run(slt.for_you_and_to_settle("db", 1, {9}, NOW, [7]))
        it.assert_awaited_once_with("db", 1, {9}, [7], NOW, archives=True)
        return out

    def test_seuls_les_intacts_avec_leur_contexte(self):
        out = self._lire([_item(1), _item(2)], [
            {"id": 1, "touche": 0, "auteur": "source-matrix-claude", "auteur_role": "Conducteur",
             "extrait": "## A — Deux pages\\nclarifiées"},
            {"id": 2, "touche": 1, "auteur": "x", "auteur_role": None, "extrait": "b"}])
        self.assertEqual([d["id"] for d in out], [1])
        self.assertEqual((out[0]["auteur"], out[0]["extrait"]), ("Conducteur", "A — Deux pages\\nclarifiées"))

    def test_le_filtre_de_la_vue_documents(self):
        garde = [i["id"] for i in (_item(1), _item(2, a_voir=0), _item(3, "lire", 4))
                 if dl.keep(i, NOW, a_trancher=True)]
        self.assertEqual(garde, [1])


class UneSeuleLecture(unittest.TestCase):
    """Audit: "For You" reads the documents once (`pour_toi_et_a_trancher`), with the same filters
    and sorts for the modified ones and the review decks to decide.
    """

    def test_filtres_et_tris_d_une_seule_lecture(self):
        def item(id_, nature, a_voir, nouveautes, activite, **k):
            return dict(_item(id_, nature, a_voir), nouveautes=nouveautes,
                        activite_le=activite, **k)
        neuf = {"ajoutes": 1}
        items = [item(1, "trancher", 2, neuf, "2026-10-20T08:00:00Z"),
                 item(2, "trancher", 0, neuf, "2026-10-20T08:05:00Z"),
                 item(3, "lire", 4, neuf, "2026-10-20T08:00:00Z"),
                 item(4, "lire", 4, {}, "2026-10-20T07:00:00Z"),
                 item(5, "trancher", 1, {}, "2026-10-20T08:10:00Z"),
                 item(6, "trancher", 3, neuf, "2026-10-20T08:20:00Z", archive_le="x"),
                 item(7, "lire", 1, neuf, "2026-10-20T08:30:00Z", etat=dl.FILED),
                 item(8, "trancher", 1, neuf, "2026-10-20T06:00:00Z")]
        ctx = [{"id": 1, "touche": 0, "auteur": "a", "auteur_role": None, "extrait": "x"},
               {"id": 5, "touche": 1, "auteur": "b", "auteur_role": None, "extrait": "y"},
               {"id": 8, "touche": 0, "auteur": "c", "auteur_role": "R", "extrait": "z"}]

        with mock.patch.object(slt, "_items", mock.AsyncMock(side_effect=lambda *a, **k:
                                                             [dict(i) for i in items])) as it, \
             mock.patch.object(slt.dbl, "deck_context", mock.AsyncMock(
                 side_effect=lambda db, ids: [c for c in ctx if c["id"] in ids])):
            apres = asyncio.run(slt.for_you_and_to_settle("db", 1, {9}, NOW, [7]))
        self.assertEqual([d["id"] for d in apres[0]], [2, 3, 1, 8])
        self.assertEqual([d["id"] for d in apres[1]], [1, 8])
        self.assertEqual(it.await_count, 1)

    def test_sans_utilisateur_rien(self):
        self.assertEqual(asyncio.run(slt.for_you_and_to_settle("db", None, set(), NOW)),
                         ([], []))


class Contexte(unittest.TestCase):
    def test_auteur(self):
        self.assertEqual(dl.deck_author({"auteur": "a", "auteur_role": " "}), "a")
        self.assertIsNone(dl.deck_author(None))

    def test_extrait(self):
        self.assertEqual(dl.deck_excerpt({"extrait": "# Titre\n\nsuite   du  texte"}), "Titre suite du texte")
        long = dl.deck_excerpt({"extrait": "x" * 300})
        self.assertEqual((len(long), long[-1]), (dl.EXCERPT_MAX, "…"))
        self.assertIsNone(dl.deck_excerpt({"extrait": None}))


if __name__ == "__main__":
    unittest.main()
