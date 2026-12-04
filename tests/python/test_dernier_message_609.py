"""The thread list and "For You" say who wrote the last message, of what kind, whether it stays
silent, and which is the last one that speaks. Silence is `events.sans_livraison`, not a
copied rule. Pure tests: neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_dernier_message_609.py
"""

import inspect
import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db.delivery import inbox  # noqa: E402
from sentinel_agora.v2.db.messages import messages as mm  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain.last_message import last_view  # noqa: E402
from sentinel_agora.v2.services import last_message, ui, thread_views  # noqa: E402


def ligne(kind, mid=40, event=None, data=None, name=None, machine=None,
          agent_type=None, raw=False):
    return {"id": mid, "kind": kind, "event": event,
            "event_data": (json.dumps(data) if data is not None and raw else data),
            "author_name": name, "author_machine": machine,
            "author_type": agent_type}


class Vue(unittest.TestCase):

    def test_fil_sans_message(self):
        self.assertEqual(last_view(None), {
            "last_message_author": None, "last_message_kind": None,
            "last_message_muet": False, "last_visible_message_id": None})

    def test_humain(self):
        v = last_view(ligne("message", name="clara", machine="sentinel",
                              agent_type="humain"))
        self.assertEqual(v["last_message_author"], "clara@agora")
        self.assertEqual(v["last_message_kind"], "message")
        self.assertFalse(v["last_message_muet"])
        self.assertEqual(v["last_visible_message_id"], 40)

    def test_agent(self):
        v = last_view(ligne("message", name="lien-claude", machine="sentinel",
                              agent_type="claude-code"))
        self.assertEqual(v["last_message_author"], "lien-claude@sentinel")
        self.assertFalse(v["last_message_muet"])

    def test_demande(self):
        v = last_view(ligne("demande", name="cursor-agent", machine="sentinel",
                              agent_type="cursor-agent"))
        self.assertEqual(v["last_message_kind"], "demande")
        self.assertEqual(v["last_message_author"], "cursor-agent@sentinel")

    def test_ligne_systeme_qui_parle(self):
        v = last_view(ligne("systeme", event="ouverture",
                              data={"qui": "clara@agora"}), audible=7)
        self.assertIsNone(v["last_message_author"])
        self.assertEqual(v["last_message_kind"], "systeme")
        self.assertFalse(v["last_message_muet"])
        # The visible one is this message, not an older id.
        self.assertEqual(v["last_visible_message_id"], 40)

    def test_systeme_ignore_un_nom_pose_par_erreur(self):
        v = last_view(ligne("systeme", event="ouverture", data={"qui": "x"},
                              name="clara", machine="sentinel", agent_type="humain"))
        self.assertIsNone(v["last_message_author"])

    def test_depot_de_fichiers_muet(self):
        v = last_view(ligne("systeme", event="document",
                              data={"fichiers": 2, "titre": "M"}, raw=True),
                        audible=12)
        self.assertTrue(v["last_message_muet"])
        self.assertEqual(v["last_message_kind"], "systeme")
        self.assertIsNone(v["last_message_author"])
        self.assertEqual(v["last_visible_message_id"], 12)

    def test_archivage_muet_et_depot_qui_parle(self):
        silent = last_view(ligne("systeme", event="document",
                                 data={"archive_doc": "archiver", "titre": "R"}))
        parle = last_view(ligne("systeme", event="document",
                                  data={"titre": "R", "par": "agent", "qui": "x"}))
        self.assertTrue(silent["last_message_muet"])
        self.assertIsNone(silent["last_visible_message_id"])
        self.assertFalse(parle["last_message_muet"])
        self.assertEqual(parle["last_visible_message_id"], 40)

    def test_renommage_de_session_seulement(self):
        session = last_view(ligne("systeme", event="renommage",
                                    data={"session": "sugif", "qui": "x"}))
        sujet = last_view(ligne("systeme", event="renommage",
                                  data={"qui": "x", "ancien": "a", "nouveau": "b"}))
        self.assertTrue(session["last_message_muet"])
        self.assertFalse(sujet["last_message_muet"])

    def test_zero_fichier_compte(self):
        # The key present, even at 0: the rule looks at « is not None ».
        v = last_view(ligne("systeme", event="document", data={"fichiers": 0}))
        self.assertTrue(v["last_message_muet"])


class RegleUnique(unittest.TestCase):

    def test_la_vue_appelle_la_regle(self):
        self.assertIn("sans_livraison", inspect.getsource(last_view))
        self.assertNotIn("LIGNES_SANS_LIVRAISON", inspect.getsource(last_view))

    def test_la_clause_suit_la_regle(self):
        sql = ev.clause_sans_livraison("m")
        self.assertEqual(sql, inbox._NO_DELIVERY)
        for event, cle in ev.LIGNES_SANS_LIVRAISON:
            self.assertIn(f"m.event = '{event}'", sql)
            self.assertIn(f"json_extract(m.event_data, '$.{cle}') IS NOT NULL", sql)
        self.assertTrue(sql.startswith("m.kind = 'systeme' AND ("))

    def test_la_requete_du_visible_reprend_la_clause(self):
        src = inspect.getsource(mm.max_non_silent)
        self.assertIn("clause_sans_livraison", src)
        self.assertNotIn("archive_doc", src)
        self.assertNotIn("LIGNES_SANS_LIVRAISON", src)

    def test_alias_hors_schema_refuse(self):
        with self.assertRaises(ValueError):
            ev.clause_sans_livraison("m; drop")


class Branchement(unittest.TestCase):

    def test_liste_et_pour_toi(self):
        self.assertIn("last_message.of_threads", inspect.getsource(thread_views.listing))
        self.assertIn("last_message.of_threads", inspect.getsource(ui.pour_toi))
        self.assertIn("**derniers[t.id]", inspect.getsource(thread_views.listing))
        self.assertIn("**latest[t.id]", inspect.getsource(ui.pour_toi))

    def test_l_annuaire_n_en_porte_pas(self):
        self.assertNotIn("dernier_message", inspect.getsource(thread_views.annuaire))

    def test_le_visible_ne_se_lit_que_si_la_ligne_se_tait(self):
        src = inspect.getsource(last_message.of_threads)
        self.assertIn("if silent_ones:", src)
        self.assertIn("max_non_silent", src)
