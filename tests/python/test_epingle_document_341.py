"""Pin and unpin a document or a review deck of a thread, v97 -> v98 migration, silent events
and dedicated block passed on at each handoff. Pure unit tests (neither database nor server).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_epingle_document_341.py
"""

import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.db import decks as dt  # noqa: E402
from sentinel_agora.v2.domain import document_pin as E  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import refus as Rf  # noqa: E402
from sentinel_agora.v2.domain import handoffs as R  # noqa: E402


class ReglesPuresEpingle(unittest.TestCase):

    def test_issue_idempotente(self):
        self.assertEqual(E.issue("epingler", None), "ecrire")
        self.assertEqual(E.issue("epingler", "2026-11-26T18:50:00Z"), "rien")
        self.assertEqual(E.issue("desepingler", "2026-11-26T18:50:00Z"), "ecrire")
        self.assertEqual(E.issue("desepingler", None), "rien")
        with self.assertRaises(ValueError):
            E.issue("autre", None)

    def test_refuser_si_archive(self):
        E.reject_si_archive(2479, 953, None, decks=False)
        with self.assertRaises(Rf.RefusDomaine) as ctx:
            E.reject_si_archive(2479, 953, "2026-11-26T10:00:00Z", decks=False)
        self.assertEqual(ctx.exception.status, 409)
        self.assertEqual(ctx.exception.body["error"], "document_archive")
        self.assertIn("agora restore-document 2479 document 953", ctx.exception.body["what_to_do"])

    def test_evenement_texte_et_sans_livraison(self):
        d_ep = E.payload(by="agent", who="assistant-claude@sentinel", title_text="Cadre",
                         document_id=954, operation="epingler", deck_id=1204)
        self.assertEqual(d_ep["epingle_doc"], "epingler")
        self.assertEqual(d_ep["travail_id"], 1204)
        self.assertEqual(ev.texte("document", d_ep),
                         'assistant-claude@sentinel pinned "Cadre"')
        self.assertTrue(ev.sans_livraison("document", d_ep))

        d_tr = E.payload(by="humain", who="Clara", title_text="Plan",
                         document_id=7, operation="desepingler", decks=True)
        self.assertEqual(ev.texte("document", d_tr),
                         'Clara unpinned "Plan"')
        self.assertTrue(ev.sans_livraison("document", d_tr))
        self.assertIn(("document", "epingle_doc"), ev.LIGNES_SANS_LIVRAISON)


class SchemaMigration98(unittest.TestCase):

    def test_version_98_dans_la_chaine(self):
        self.assertEqual(schema.VERSION, 100)  # v100 (the place of shortcuts)
        self.assertNotIn("epingle_le", schema.full_sql_v97())
        for sql in dt.SQL_V98:
            self.assertIn(sql + ";\n", schema.full_sql())
        src = inspect.getsource(schema._migrate_97_98)
        self.assertIn("user_version = 98", src)
        self.assertIn("SQL_V98", src)
        self.assertIn("_migrate_97_98(con)", inspect.getsource(schema.ensure))


class PassationDocumentsEpingles(unittest.TestCase):

    def _fils_exemple(self):
        return [
            {
                "id": 2479,
                "sujet": "Assistant personnel · Charles Duchalais",
                "activite": "2026-11-26T18:45:00Z",
                "activite_paris": "26/11 19:45",
                "but": "Accompagner Charles au quotidien",
                "seul": False,
                "participants": ["clara@agora", "assistant-claude#woduf"],
                "demandes_pour_moi": [],
                "demandes_de_moi": [],
                "reveils": [],
                "documents_epingles": [
                    {"id": 954, "genre": "document", "titre": "Cadre d'accompagnement", "version": 2},
                    {"id": 953, "genre": "document", "titre": "Journal de suivi", "version": 5},
                    {"id": 1208, "genre": "assemblage", "titre": "Plan d'action", "version": None},
                ],
                "documents": [
                    {"id": 960, "genre": "note", "titre": "Brouillon ponctuel"},
                ],
            }
        ]

    def test_consigne_normale_met_en_avant_les_documents_epingles_a_lire(self):
        thread_rows = self._fils_exemple()
        c = R.consigne(requester="Clara", old_session="assistant-claude#woduf",
                       handoff_note="## En cours\nRAS.", thread_rows=thread_rows)
        self.assertIn("## 📌 Documents épinglés à lire avant d'agir", c)
        self.assertIn("`agora document 2479 954` (« Cadre d'accompagnement », v2)", c)
        self.assertIn("`agora document 2479 953` (« Journal de suivi », v5)", c)
        self.assertIn("`agora assemblage lire 2479 1208` (« Plan d'action »)", c)
        self.assertLess(c.index("## 📌 Documents épinglés à lire avant d'agir"),
                        c.index("Sa passation :"))
        self.assertIn("📌 Documents épinglés (à lire) :", c)

    def test_consigne_secours_credit_inclut_aussi_les_documents_epingles(self):
        thread_rows = self._fils_exemple()
        c = R.consigne(requester="Agora", old_session="assistant-zcode#woduf",
                       handoff_note="", thread_rows=thread_rows, fallback_credit=True)
        self.assertIn("## 📌 Documents épinglés à lire avant d'agir", c)
        self.assertIn("`agora document 2479 954` (« Cadre d'accompagnement », v2)", c)

    def test_aide_memoire_sortant_mentionne_les_epingles(self):
        lignes = R.memory_aid_lines(self._fils_exemple())
        joint = "\n".join(lignes)
        self.assertIn("3 épinglés", joint)

    def test_reveils_configures_exposes_a_titre_consultatif_aux_passations(self):
        thread_rows = self._fils_exemple()
        thread_rows[0]["reveils"] = [
            {"numero": 4, "prochain": "27/11 09:00", "cadence": "chaque jour à 09:00",
             "texte": "Point quotidien suivi Charles"},
        ]
        for secours in (False, True):
            c = R.consigne(requester="Clara", old_session="assistant-claude#woduf",
                           handoff_note="## En cours\nRAS.", thread_rows=thread_rows, fallback_credit=secours)
            self.assertIn("## ⏰ Réveils configurés sur tes fils (information consultative)", c)
            self.assertIn("information consultative", c)
            self.assertIn("oubliés d'être supprimés ou mis à jour", c)
            self.assertIn("agora reveil-retirer <fil> <n>", c)
            self.assertIn("`#4` prochain 27/11 09:00 (chaque jour à 09:00) « Point quotidien suivi Charles »", c)


if __name__ == "__main__":
    unittest.main()
