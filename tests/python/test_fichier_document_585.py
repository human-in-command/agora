"""Deposit a file directly into a working document, without a carrier message in the thread, and
the grouped line that announces it.

Pure rules: the line text (« X a ajoute N fichiers a « T » »), the decision to group (same
author, same document, a few minutes), the line's values (document number, block numbers),
the line that wakes nobody (inbox clause), the attachment without a message (read admitted,
deletion refused: it lives in its block), the caption validated before reading the body. Then
the shape: null `message_id` admitted by the table, routes registered, grouping setting.
Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_fichier_document_585.py
"""

import json
import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import attachments as P  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from instance_locale import avec_agora_yaml  # noqa: E402

ICI = Path(__file__).resolve().parents[2]


def refus(fn, *a, **k) -> RefusDomaine:
    try:
        fn(*a, **k)
    except RefusDomaine as e:
        return e
    raise AssertionError("aucun refus")


def data(n=1, blocs=None, document=7, last="2026-10-10T10:00:00Z"):
    return {"par": "agent", "qui": "ux@sentinel", "titre": "Maquettes navigation",
            "document": document, "fichiers": n, "blocs": blocs or [41][:n],
            "dernier": last}


def ligne(agent=5, d=None, event="document"):
    return {"caused_by_agent": agent, "event": event,
            "event_data": json.dumps(d if d is not None else data())}


class TexteDeLaLigne(unittest.TestCase):

    def test_un_fichier(self):
        self.assertEqual(ev.texte("document", data(1)),
                         'ux@sentinel added 1 file to "Maquettes navigation"')

    def test_plusieurs_fichiers(self):
        self.assertEqual(ev.texte("document", data(6, list(range(41, 47)))),
                         'ux@sentinel added 6 files to "Maquettes navigation"')

    def test_les_autres_lignes_de_document_inchangees(self):
        self.assertEqual(ev.texte("document", {"par": "agent", "qui": "x", "titre": "R"}),
                         'Document "R" deposited by x')
        self.assertEqual(
            ev.texte("document", {"par": "agent", "qui": "x", "titre": "P", "travail": True,
                                  "document": 3}),
            'Deck "P" opened by x')


class Regroupement(unittest.TestCase):

    NOW = "2026-10-10T10:04:00Z"

    def regroupe(self, l, agent=5, document=7, now=None, fenetre=300):
        return T.can_group(l, agent_id=agent, document_id=document,
                                now=now or self.NOW, window_s=fenetre)

    def test_meme_auteur_meme_document_dans_la_fenetre(self):
        self.assertTrue(self.regroupe(ligne()))

    def test_hors_fenetre(self):
        self.assertTrue(self.regroupe(ligne(), now="2026-10-10T10:05:00Z"))
        self.assertFalse(self.regroupe(ligne(), now="2026-10-10T10:05:01Z"))

    def test_la_fenetre_part_du_dernier_ajout(self):
        l = ligne(d=data(2, [41, 42], last="2026-10-10T10:03:00Z"))
        self.assertTrue(self.regroupe(l, now="2026-10-10T10:07:59Z"))

    def test_autre_auteur_ou_autre_document(self):
        self.assertFalse(self.regroupe(ligne(agent=6)))
        self.assertFalse(self.regroupe(ligne(), document=8))

    def test_pas_une_ligne_d_ajout(self):
        self.assertFalse(self.regroupe(None))
        ouverture = {"par": "agent", "qui": "ux@sentinel", "titre": "M", "travail": True,
                     "document": 7}
        self.assertFalse(self.regroupe(ligne(d=ouverture)))
        self.assertFalse(self.regroupe(ligne(event="renommage")))
        self.assertFalse(self.regroupe({"caused_by_agent": 5, "event": "document",
                                        "event_data": None}))

    def test_fenetre_nulle_ne_regroupe_jamais(self):
        self.assertFalse(self.regroupe(ligne(), now="2026-10-10T10:00:00Z", fenetre=0))


class ValeursDeLaLigne(unittest.TestCase):

    def test_premiere_ligne(self):
        d = T.file_addition_data(None, by="agent", who="ux@sentinel", title_text="Maquettes",
                                    document_id=7, bloc_id=41, now="2026-10-10T10:00:00Z")
        self.assertEqual(d, {"par": "agent", "qui": "ux@sentinel", "titre": "Maquettes",
                             "document": 7, "fichiers": 1, "blocs": [41],
                             "dernier": "2026-10-10T10:00:00Z"})

    def test_ligne_regroupee(self):
        avant = data(2, [41, 42])
        d = T.file_addition_data(avant, by="agent", who="ux@sentinel",
                                    title_text="Maquettes navigation", document_id=7, bloc_id=43,
                                    now="2026-10-10T10:02:00Z")
        self.assertEqual((d["fichiers"], d["blocs"], d["dernier"], d["document"]),
                         (3, [41, 42, 43], "2026-10-10T10:02:00Z", 7))
        self.assertEqual(avant["blocs"], [41, 42])  # the row read is not modified
        self.assertEqual(ev.texte("document", d),
                         'ux@sentinel added 3 files to "Maquettes navigation"')


class NeReveillePersonne(unittest.TestCase):

    def test_regle_pure(self):
        self.assertTrue(ev.sans_livraison("document", data()))
        self.assertTrue(ev.sans_livraison("renommage", {"session": "a#1", "qui": "a"}))
        self.assertFalse(ev.sans_livraison("renommage", {"par": "agent", "qui": "a",
                                                         "nouveau": "S"}))
        self.assertFalse(ev.sans_livraison("document", {"par": "agent", "qui": "x",
                                                        "titre": "R"}))
        self.assertFalse(ev.sans_livraison("document", {"titre": "P", "travail": True,
                                                        "qui": "x", "document": 3}))

    def test_la_boite_suit_la_regle(self):
        from sentinel_agora.v2.db.delivery import inbox
        clause = inbox._NO_DELIVERY
        for event, cle in ev.LIGNES_SANS_LIVRAISON:
            with self.subTest(event=event):
                self.assertIn(f"m.event = '{event}'", clause)
                self.assertIn(f"json_extract(m.event_data, '$.{cle}') IS NOT NULL", clause)
        self.assertIn(("document", "fichiers"), ev.LIGNES_SANS_LIVRAISON)
        self.assertIn(("renommage", "session"), ev.LIGNES_SANS_LIVRAISON)


class PieceSansMessage(unittest.TestCase):

    PIECE = {"id": 90, "thread_id": 140, "message_id": None, "message_deleted_at": None}

    def test_la_table_admet_message_id_nul(self):
        from sentinel_agora.v2.db import attachments as dp
        courante = dp.SQL_V51[0]
        self.assertIn("message_id      INTEGER UNIQUE REFERENCES messages(id),", courante)
        self.assertNotIn("message_id      INTEGER NOT NULL", courante)

    def test_se_lit(self):
        self.assertEqual(P.decide_reading(self.PIECE, thread_id=140), "ok")
        self.assertEqual(P.decide_reading(self.PIECE, thread_id=141), "inconnue")

    def test_ne_se_supprime_pas_comme_une_piece_du_fil(self):
        e = refus(P.reject_document_deletion, self.PIECE, thread_id=140)
        self.assertEqual((e.status, e.body["error"]), (409, "piece_de_document"))
        self.assertIn("archiv", e.body["what_to_do"])
        P.reject_document_deletion(dict(self.PIECE, message_id=12), thread_id=140)


class Legende(unittest.TestCase):

    def test_validee_avant_le_corps(self):
        self.assertEqual(T.validate_caption("  L'écran   avant "), "L'écran avant")
        self.assertIsNone(T.validate_caption(None))
        self.assertIsNone(T.validate_caption("   "))
        e = refus(T.validate_caption, "x" * (T.CAPTION_MAX + 1))
        self.assertEqual(e.body["fields"][0]["name"], "legende")


class Forme(unittest.TestCase):

    def test_routes_enregistrees(self):
        from sentinel_agora.v2.routes import decks as rt
        vues = {(m, r.path) for r in rt.router.routes for m in r.methods}
        self.assertIn(("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/files"), vues)
        self.assertIn(("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/files"),
                      vues)

    @avec_agora_yaml

    def test_reglage_du_regroupement(self):
        from sentinel_agora.v2.config import AttachmentsConfig
        self.assertEqual(AttachmentsConfig().regroupement_s, 300)
        self.assertIn("regroupement_s:", (ICI / "agora.yaml").read_text(encoding="utf-8"))

    def test_grammaire_du_connecteur(self):
        g = json.loads((ICI / "connector" / "grammaire.json").read_text(encoding="utf-8"))
        bloc = next(c for c in g["commandes"] if c["nom"] == "bloc")
        opt = next(o for o in bloc["opts"] if o["nom"] == "fichier")
        self.assertEqual(opt["drapeaux"], ["--fichier"])
        self.assertIn("--file", bloc["exemple"])


if __name__ == "__main__":
    unittest.main()
