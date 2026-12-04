"""`a_voir`, the number of living blocks of a working document still to review: status
`a_voir`, without a remark from a human, and not a section header (`est_entete`, twin of
`estEntete` in static/js/travail-pur.js: its cases from tests/front/travail.test.mjs are
repeated here). Returned in a thread's list, the document alone and the Documents view (hence
"For You"), in one query for a list. Neither database nor server.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_a_voir_619.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import deck_reading as dl  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.services import deck_reading as slt  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402


def entete(contenu, type_="texte"):
    return T.is_header(type_, contenu)


class EnteteCommeLeFront(unittest.TestCase):

    def test_un_titre_markdown(self):
        self.assertTrue(entete("## 1 · Fils — liste aérée\n\n- Fonctionnel : de l’air"))
        self.assertTrue(entete("# 2 · Réseau"))
        self.assertTrue(entete("   ### Titre"))
        self.assertFalse(entete("Introduction sans titre"))
        self.assertFalse(entete("#hashtag"))
        self.assertFalse(entete("Texte\n# titre plus bas"))
        self.assertFalse(entete(None, "piece"))
        self.assertFalse(entete("# Titre", "piece"))

    def test_lignes_vides_et_espaces_en_tete(self):
        self.assertTrue(entete("\n\n## Titre\ntexte"))
        self.assertTrue(entete("  \r\n  ## Titre"))
        self.assertFalse(entete("##Titre"))
        self.assertFalse(entete(""))
        self.assertFalse(entete(None))

    def test_titre_suivi_d_un_tableau_ou_d_un_long_corps_est_une_carte(self):
        self.assertFalse(entete("## Tableau d’arbitrage\n\n| Dépôt | Décision |\n|---|---|\n"
                                "| a | garder |"))
        p = "Ce dossier n’a pas de dépôt git ; il reste à décider de le garder ou non sur le poste. "
        corps = (p * 6)[:471]
        self.assertEqual(len(corps), 471)
        self.assertFalse(entete(f"## Dossiers sans dépôt git\n\n{corps[:200]}\n\n{corps[200:]}"))
        self.assertFalse(entete("## Contexte\nCourt.\n### Comment commenter\nIci."))
        self.assertFalse(entete("## Commande\n```\nls\n```"))

    def test_corps_court_liste_comprise_400_au_plus(self):
        liste = "## 2 · Réseau 3D · taille M\n" + "- **Fonctionnel** : une ligne de la section.\n" * 8
        self.assertTrue(entete(liste))
        self.assertFalse(entete("## Long\n" + "x" * 401))
        self.assertTrue(entete("## Juste\n" + "x" * 400))

    def test_la_longueur_se_compte_comme_en_javascript(self):
        # An emoji counts as two UTF-16 units for `String.length`.
        self.assertTrue(entete("## E\n" + "😀" * 200))
        self.assertFalse(entete("## E\n" + "😀" * 201))

    def test_le_document_reel_du_fil_140(self):
        blocs = []
        for s in range(13):
            blocs.append(f"## {s} · Section · taille S\n- **Fonctionnel** : quelque chose.\n"
                         "- **Technique** : autre chose.")
        self.assertEqual(sum(entete(b) for b in blocs), 13)

    def test_memes_motifs_que_le_front(self):
        front = (Path(__file__).resolve().parents[2] / "sentinel_agora/v2/static/js/decks-pure.js"
                 ).read_text(encoding="utf-8")
        self.assertIn(r"const HEADING = /^\s{0,3}#{1,6}\s+\S/;", front)
        self.assertIn(r"const TABLE_ROW = /^\s*\|/;", front)
        self.assertIn(r"const CODE = /^\s{0,3}(```|~~~)/;", front)
        self.assertIn(f"export const HEADER_MAX = {T.HEADER_MAX};", front)
        self.assertEqual(T._TITLE.pattern, r"\s{0,3}#{1,6}\s+\S")
        self.assertEqual(T._TABLE_ROW.pattern, r"\s*\|")
        self.assertEqual(T._CODE.pattern, r"\s{0,3}(```|~~~)")


def bloc(doc, contenu, type_="texte"):
    return {"document_id": doc, "type": type_, "contenu": contenu}


class Compte(unittest.TestCase):

    def test_par_document_sans_les_en_tetes(self):
        n = T.count_to_see([bloc(7, "## Section"), bloc(7, None, "piece"), bloc(7, "Un avis"),
                              bloc(8, "# Seul titre"), bloc(9, None, "piece")])
        self.assertEqual(n, {7: 2, 9: 1})

    def test_la_requete(self):
        vus = []

        class Db:
            async def fetchall(self, sql, params=()):
                vus.append((sql, params))
                return []

        self.assertEqual(asyncio.run(dbt.blocks_to_see(Db(), [])), [])
        self.assertEqual(vus, [])
        asyncio.run(dbt.blocks_to_see(Db(), [7, 8, 9]))
        sql, params = vus[0]
        for attendu in ("b.document_id IN (?, ?, ?)", "b.archived_at IS NULL",
                        "b.status = 'a_voir'", "NOT EXISTS", "r.block_id = b.id",
                        "a.agent_type = ?"):
            self.assertIn(attendu, sql)
        self.assertEqual(params, (7, 8, 9, "humain"))


DOCS = [{"id": 7, "nature": "trancher"}, {"id": 8, "nature": "lire"}, {"id": 9, "nature": "trancher"}]


class Vues(unittest.TestCase):

    def test_une_requete_pour_toute_la_liste_lire_compris(self):
        lus = mock.AsyncMock(return_value=[bloc(7, "Un avis"), bloc(8, None, "piece"),
                                           bloc(8, "## Titre")])
        with mock.patch.object(st.dbt, "blocks_to_see", lus):
            out = asyncio.run(st.with_to_see(None, DOCS))
        lus.assert_awaited_once_with(None, [7, 8, 9])
        self.assertEqual([d["a_voir"] for d in out], [1, 1, 0])

    def test_la_liste_d_un_fil(self):
        # The list also carries the remarks (SQL count, simulated here; the rule is covered by
        # test_remarques_rail_60).
        with mock.patch.object(st.dbt, "page_documents",
                               mock.AsyncMock(return_value=(DOCS, 3, False))), \
                mock.patch.object(st.dbt, "blocks_to_see",
                                  mock.AsyncMock(return_value=[bloc(9, "x")])), \
                mock.patch.object(st.dbt, "linked_views",
                                  mock.AsyncMock(return_value={})), \
                mock.patch.object(st.mdb, "count_viewings",
                                  mock.AsyncMock(return_value={})), \
                mock.patch.object(st.sdocs.tdb, "human_participant",
                                  mock.AsyncMock(return_value=None)):
            rows, total, more, nxt = asyncio.run(st.page_documents(None, 88, None, 50))
        self.assertEqual([r["a_voir"] for r in rows], [0, 0, 1])
        self.assertEqual([r["remarques"] for r in rows], [0, 0, 0])

    def test_le_document_seul(self):
        doc = {"id": 7, "thread_id": 88, "title": "Plan", "created_session": 4,
               "created_at": "2026-10-10T10:00:00Z", "blocs_vivants": 2, "bloc_modifie_le": None,
               "archive_le": None, "archive_par": None, "nature": "trancher"}
        with mock.patch.object(st.dbt, "document", mock.AsyncMock(return_value=doc)), \
                mock.patch.object(st.dbt, "blocks", mock.AsyncMock(return_value=[])), \
                mock.patch.object(st.dbt, "order_types", mock.AsyncMock(return_value=[])), \
                mock.patch.object(st.dbt, "remarks", mock.AsyncMock(return_value={})), \
                mock.patch.object(st.dbt, "remarks_globales", mock.AsyncMock(return_value=[])), \
                mock.patch.object(st.dbt, "blocks_to_see",
                                  mock.AsyncMock(return_value=[bloc(7, "x"), bloc(7, "y")])):
            out = asyncio.run(st.read_one(None, 88, 7, False))
        self.assertEqual(out["a_voir"], 2)

    def test_la_vue_documents_et_pour_toi(self):
        docs = [{"id": 7, "thread_id": 88, "thread_subject": "S", "title": "Plan",
                 "nature": "trancher", "created_at": "2026-10-10T10:00:00Z"}]
        with mock.patch.object(slt.dbl, "documents", mock.AsyncMock(return_value=docs)), \
                mock.patch.object(slt.dbl, "new_items", mock.AsyncMock(return_value=([], [], []))), \
                mock.patch.object(st.dbt, "blocks_to_see",
                                  mock.AsyncMock(return_value=[bloc(7, "x")])):
            items = asyncio.run(slt._items(None, 1, set(), [88]))
        self.assertEqual(items[0]["a_voir"], 1)
        self.assertIn("a_voir", dl.item_view(dict(docs[0], a_voir=0), {}))


if __name__ == "__main__":
    unittest.main()
