"""Part 2 of Documents: the human's list (new, opened, modified, filed (read, unopened, decided,
automatically)), the grouped signal to the author, the views and their counts, the state
agents read. The pure rules, then the gestures on an in-memory database (never the service's
one), then the v82 migration.

  cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_liste_humain_137.py
"""

import unittest
from datetime import datetime, timedelta, timezone


from sentinel_agora.v2 import clock
from sentinel_agora.v2.domain import deck_reading as L
from sentinel_agora.v2.presentation.breadcrumbs import ARIANE_LINE_MAX

T0 = "2026-10-30T10:00:00.000000Z"
NOW = datetime(2026, 10, 30, 10, 0, tzinfo=timezone.utc)
ZERO = {"ajoutes": 0, "modifies": 0, "remarques": 0, "reponses": 0}
NEUF = {**ZERO, "modifies": 1}


def doc(**k):
    return {"destinataire": "humain", "thread_state": "ouvert", "thread_closed_at": None, **k}


class Etats(unittest.TestCase):

    def test_nouveau_ouvert_modifie(self):
        self.assertEqual(L.etat(doc(), ZERO, NOW), ("nouveau", None))
        self.assertEqual(L.etat(doc(), NEUF, NOW), ("nouveau", None))
        self.assertEqual(L.etat(doc(ouvert_le=T0), ZERO, NOW), ("ouvert", None))
        self.assertEqual(L.etat(doc(ouvert_le=T0), NEUF, NOW), ("modifie", None))

    def test_range_puis_ressorti(self):
        for c in ("lu", "sans_ouvrir", "tranche"):
            self.assertEqual(L.etat(doc(range_le=T0, range_comment=c), ZERO, NOW), ("range", c))
        self.assertEqual(L.etat(doc(range_le=T0, range_comment="lu"), NEUF, NOW),
                         ("modifie", None))
        self.assertTrue(L.came_back(doc(range_le=T0), NEUF))
        self.assertFalse(L.came_back(doc(range_le=T0), ZERO))
        self.assertFalse(L.came_back(doc(), NEUF))
        self.assertFalse(L.came_back(None, NEUF))

    def test_range_d_office_fil_ferme_depuis_trois_jours(self):
        ferme = lambda j, **k: doc(thread_state="ferme",  # noqa: E731
                                   thread_closed_at=clock.format_dt(NOW - timedelta(days=j)), **k)
        self.assertEqual(L.etat(ferme(4), ZERO, NOW), ("range", "office"))
        self.assertEqual(L.etat(ferme(4, ouvert_le=T0), ZERO, NOW), ("range", "office"))
        # never opened, everything counts as new: filed automatically anyway (closed thread)
        self.assertEqual(L.etat(ferme(4), NEUF, NOW), ("range", "office"))
        self.assertEqual(L.etat(ferme(2), ZERO, NOW), ("nouveau", None))
        # a note is not filed automatically: it is not in their list
        self.assertEqual(L.etat(ferme(4, destinataire="agents"), ZERO, NOW), ("nouveau", None))
        # taken out of filed after the closing: it stays out
        self.assertEqual(L.etat(ferme(4, sorti_le=T0), ZERO, NOW), ("nouveau", None))
        # taken out before a new closing: filed automatically again
        self.assertEqual(L.etat(ferme(4, sorti_le="2026-10-01T00:00:00Z"), ZERO, NOW),
                         ("range", "office"))
        self.assertEqual(L.etat(doc(thread_state="ouvert"), ZERO, NOW), ("nouveau", None))

    def test_ce_que_lisent_les_agents(self):
        e = L.human_state(doc(ouvert_le="o", range_le="r", range_comment="lu"), ZERO, NOW, "Clara")
        self.assertEqual(e, {"humain": "Clara", "etat": "range", "comment": "lu",
                             "ouvert_le": "o", "range_le": "r"})
        f = L.human_state(doc(thread_state="ferme", thread_closed_at="2026-10-01T00:00:00Z"),
                          ZERO, NOW, "Clara")
        self.assertEqual((f["etat"], f["comment"], f["range_le"]), ("range", "office", None))


def item(i, etat, nature="lire", destinataire="humain", archive_le=None):
    return {"id": i, "etat": etat, "nature": nature, "destinataire": destinataire,
            "archive_le": archive_le}


class Vues(unittest.TestCase):
    ITEMS = [item(1, "nouveau"), item(2, "ouvert"), item(3, "range"),
             item(4, "nouveau", nature="trancher"), item(5, "ouvert", destinataire="agents"),
             item(6, "range", destinataire="agents"), item(7, "nouveau", archive_le=T0),
             item(8, "modifie")]

    def vue(self, v):
        return [i["id"] for i in self.ITEMS if L.keep_view(i, v)]

    def test_les_vues_exclusives(self):
        self.assertEqual(self.vue("pour_moi"), [1, 2, 8])
        self.assertEqual(self.vue("a_trancher"), [4])
        self.assertEqual(self.vue("notes"), [5])
        self.assertEqual(self.vue("ranges"), [3, 6])
        self.assertEqual(self.vue("archives"), [7])
        self.assertEqual(self.vue("tous"), [1, 2, 3, 4, 5, 6, 8])
        # without a view: everything living except the filed ones (the Documents view from before
        # part 4)
        self.assertEqual(self.vue(None), [1, 2, 4, 5, 8])

    def test_les_comptes_et_le_badge(self):
        self.assertEqual(L.count_views(self.ITEMS),
                         {"pour_moi": 3, "a_trancher": 1, "notes": 1, "ranges": 2,
                          "archives": 1, "nouveaux": 2})


def rangement(doc_id, titre, comment="lu", le=T0, auteur=3, thread=98, nature="lire",
              destinataire="humain", user=1):
    return {"user_id": user, "document_id": doc_id, "range_le": le, "range_comment": comment,
            "thread_id": thread, "thread_subject": "Source Matrix cycle", "title": titre,
            "nature": nature, "destinataire": destinataire, "owner_agent": auteur,
            "created_session": None}


class Signe(unittest.TestCase):

    def test_groupe_par_auteur_et_par_fil_apres_deux_minutes(self):
        rows = [rangement(1, "A"), rangement(2, "B", "sans_ouvrir"),
                rangement(3, "C", auteur=4), rangement(4, "D", thread=99),
                rangement(5, "Note", destinataire="agents"),
                rangement(6, "Tranché", comment="tranche", nature="trancher")]
        self.assertEqual(L.to_sign(rows, NOW + timedelta(seconds=119)), [])
        g = L.to_sign(rows, NOW + timedelta(seconds=120))
        self.assertEqual(len(g), 3)
        g98 = next(x for x in g if (x["auteur"], x["thread_id"]) == (3, 98))
        self.assertEqual([r["document_id"] for r in g98["rows"]], [1, 2, 5, 6])
        # a note and « J'ai tranché » (already signaled) are marked without saying anything
        self.assertEqual([r["document_id"] for r in g98["signer"]], [1, 2])

    def test_le_plus_ancien_ouvre_la_fenetre(self):
        rows = [rangement(1, "A", le=T0),
                rangement(2, "B", le=clock.format_dt(NOW + timedelta(seconds=100)))]
        g = L.to_sign(rows, NOW + timedelta(seconds=121))
        self.assertEqual([r["document_id"] for r in g[0]["signer"]], [1, 2])

    def test_la_ligne_groupee_separe_lus_et_sans_ouvrir(self):
        rows = [rangement(1, "Non-régression v4.68.0 : rapport"),
                rangement(2, "Plan de reprise du 29/10"),
                *[rangement(i, f"Carte numéro {i} de la non-régression", "sans_ouvrir")
                  for i in range(3, 7)]]
        ligne = L.line_rangement("Clara", 98, "Source Matrix cycle de développement", rows)
        self.assertLessEqual(len(ligne), ARIANE_LINE_MAX)
        self.assertTrue(ligne.startswith("Clara a rangé 6 de tes documents du fil #98 « "))
        self.assertIn("lus (2) : « Non-régression v4.68.0 : rapport »", ligne)
        self.assertIn("sans les ouvrir (4)", ligne)
        self.assertIn("— agora documents 98", ligne)

    def test_un_seul_document(self):
        self.assertTrue(L.line_rangement("Clara", 98, "S", [rangement(1, "Plan", "sans_ouvrir")])
                        .startswith("Clara a rangé « Plan » sans l'ouvrir, fil #98 « S »"))
        t = L.line_rangement("Clara", 98, "S", [rangement(1, "Choix", nature="trancher")])
        self.assertIn("« Choix » sans réponse, après l'avoir ouvert", t)

    def test_beaucoup_de_titres_longs_tiennent(self):
        rows = [rangement(i, "Un titre vraiment très long " * 4, "lu" if i % 2 else "sans_ouvrir")
                for i in range(30)]
        ligne = L.line_rangement("Clara", 98, "Un sujet assez long lui aussi " * 3, rows)
        self.assertLessEqual(len(ligne), ARIANE_LINE_MAX)
        self.assertIn("lus (15)", ligne)
        self.assertIn("sans les ouvrir (15)", ligne)


if __name__ == "__main__":
    unittest.main()
