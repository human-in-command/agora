"""Do not show someone else's machine (audit S5).

Pure rules, without server or database:

- **A participant's card** (`services/thread_views.carte_vue`, M3): that of another owner loses,
  besides its handle, its machine and repository, its measurements, capabilities, model and
  spawn; the wake-up warning remains, without the reason given by its machine (`resume_vu`).
  One's own: intact.
- **Connector inbox** (`db/delivery/views.py`, M3, m14): the author of a message or Ariane
  entry of another owner loses their machine and repository (`auteur_vu`): `item_view`
  returns it without handle, by its name; a request recipient belonging to someone else is
  read by name (`destinataire_vu`); someone else's Ariane entry carries the external mention
  (`ariane_externe`).

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_machine_d_autrui.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db.delivery import views as BV  # noqa: E402
from sentinel_agora.v2.domain import capabilities as DC  # noqa: E402
from sentinel_agora.v2.routes.inbox import item_view  # noqa: E402
from sentinel_agora.v2.services import thread_views as V  # noqa: E402

A_MOI = {"liaison@sentinel"}
LOUIS, AUTRE = 1, 2

CARTE_AUTRUI = {
    "handle": "essai-claude@portable-essai", "name": "essai-claude",
    "machine": "portable-essai", "agent_type": "claude", "repo": "secret-repo",
    "session_id": 77, "session_code": "k4f2", "session_role": "Liaison",
    "role": "membre", "capacites": {"oui": ["x"], "non": {}},
    "mesures": {"contexte": 0.42, "modele": "opus"}, "modele": "opus",
    "lancement": {"action_id": 12, "terminable": True},
    "avertissement": None, "push_paused_at": None,
}
CARTE_MOI = {**CARTE_AUTRUI, "handle": "liaison@sentinel", "name": "liaison",
             "machine": "sentinel", "repo": "sentinel-control"}


class Carte(unittest.TestCase):
    def test_autrui_sans_machine_depot_mesures_capacites_lancement(self):
        c = V.card_view(CARTE_AUTRUI, False)  # one's own by agent
        for cle in ("handle", "machine", "repo", "capacites", "mesures", "modele",
                    "lancement"):
            self.assertIsNone(c[cle], cle)
        self.assertEqual((c["name"], c["session_id"], c["role"]),
                         ("essai-claude", 77, "membre"))
        self.assertTrue(c["externe"])
        for fuite in ("portable-essai", "secret-repo", "opus", "0.42"):
            self.assertNotIn(fuite, repr(c), fuite)

    def test_les_siens_intacts(self):
        self.assertEqual(V.card_view(CARTE_MOI, True), CARTE_MOI)

    def test_sans_utilisateur_tout_est_masque(self):
        self.assertIsNone(V.card_view(CARTE_MOI, 5 in set())["mesures"])


class Avertissement(unittest.TestCase):
    CAP = {"oui": ["a"], "non": {DC.WAKEUP: "quota Claude Max epuise"}}

    def test_autrui_garde_l_avertissement_sans_la_raison(self):
        a = DC.wakeup_warning("essai", "claude", V.summary_seen(self.CAP, False))
        self.assertIn("ne sera pas réveillée", a)
        self.assertNotIn("quota", a)

    def test_les_siens_gardent_la_raison(self):
        a = DC.wakeup_warning("liaison", "claude", V.summary_seen(self.CAP, True))
        self.assertIn("quota Claude Max epuise", a)

    def test_humain_ou_inconnu(self):
        self.assertIsNone(V.summary_seen(None, False))


class Autrui(unittest.TestCase):
    def test_meme_proprietaire(self):
        self.assertFalse(BV.of_others(LOUIS, LOUIS))

    def test_autre_proprietaire(self):
        self.assertTrue(BV.of_others(AUTRE, LOUIS))

    def test_inconnu_est_masque(self):
        self.assertTrue(BV.of_others(None, LOUIS))
        self.assertTrue(BV.of_others(LOUIS, None))


ROW = {"id": 9, "thread_id": 4, "thread_subject": "Recette", "thread_type": "discussion",
       "author_session": 77, "author_name": "essai-claude", "author_type": "claude",
       "author_repo": "secret-repo", "author_machine": "portable-essai",
       "author_session_code": "k4f2", "author_session_role": None,
       "author_owner": AUTRE, "kind": "message", "content": "bonjour", "summary": None,
       "reply_to": None, "created_at": "x", "request": None, "evidence_count": 0}


class AuteurBoite(unittest.TestCase):
    def test_autrui_perd_machine_et_depot(self):
        r = BV.author_seen(ROW, "author", LOUIS)
        self.assertIsNone(r["author_machine"])
        self.assertIsNone(r["author_repo"])
        self.assertEqual(r["author_name"], "essai-claude")

    def test_item_view_par_son_nom(self):
        r = BV.author_seen(ROW, "author", LOUIS)
        a = item_view({"cursor": "9.0", "kind": "message", "row": r})["message"]["author"]
        self.assertIsNone(a["handle"])
        self.assertEqual(a["name"], "essai-claude")
        self.assertTrue(a["externe"])
        self.assertNotIn("portable-essai", repr(a))
        self.assertNotIn("secret-repo", repr(a))

    def test_les_siens_intacts(self):
        r = {**ROW, "author_owner": LOUIS}
        self.assertEqual(BV.author_seen(r, "author", LOUIS), r)
        a = item_view({"cursor": "9.0", "kind": "message", "row": r})["message"]["author"]
        self.assertEqual(a["handle"], "essai-claude@portable-essai")
        self.assertNotIn("externe", a)

    def test_sans_auteur_rien(self):
        r = {**ROW, "author_name": None, "author_owner": None}
        self.assertEqual(BV.author_seen(r, "author", LOUIS), r)

    def test_ariane_de_autrui(self):
        b = {"id": 3, "thread_id": 4, "thread_subject": "Recette", "kind": "signe",
             "line": "regarde", "created_at": "x", "from_name": "essai-claude",
             "from_type": "claude", "from_repo": "secret-repo",
             "from_machine": "portable-essai", "from_owner": AUTRE}
        v = item_view({"cursor": "0.3", "kind": "ariane",
                       "row": BV.author_seen(b, "from", LOUIS)})["ariane"]["from"]
        self.assertIsNone(v["handle"])
        self.assertEqual(v["name"], "essai-claude")


class Destinataire(unittest.TestCase):
    def test_autrui_par_son_nom(self):
        self.assertEqual(BV.recipient_seen("essai", "portable", "k4f2", AUTRE, LOUIS),
                         "essai#k4f2")

    def test_les_siens_intacts(self):
        self.assertEqual(BV.recipient_seen("liaison", "sentinel", None, LOUIS, LOUIS),
                         "liaison@sentinel")
        self.assertEqual(BV.recipient_seen("liaison", "sentinel", "ab12", LOUIS, LOUIS),
                         "liaison@sentinel#ab12")


class ArianeExterne(unittest.TestCase):
    B = {"from_owner": AUTRE, "from_label": "Camille", "thread_team": "Data"}

    def test_autrui(self):
        self.assertEqual(BV.breadcrumbs_external(self.B, LOUIS), {"name": "Camille", "team": "Data"})

    def test_les_siens_ou_agora(self):
        self.assertIsNone(BV.breadcrumbs_external({**self.B, "from_owner": LOUIS}, LOUIS))
        self.assertIsNone(BV.breadcrumbs_external({**self.B, "from_owner": None}, LOUIS))

    def test_item_view_porte_la_mention(self):
        b = {"id": 3, "thread_id": 4, "thread_subject": "s", "kind": "signe", "line": "l",
             "created_at": "x", "from_name": None, "external": {"name": "C", "team": None}}
        v = item_view({"cursor": "0.3", "kind": "ariane", "row": b})["ariane"]
        self.assertEqual(v["external"], {"name": "C", "team": None})

    def test_item_view_sans_mention_inchange(self):
        b = {"id": 3, "thread_id": 4, "thread_subject": "s", "kind": "signe", "line": "l",
             "created_at": "x", "from_name": None}
        self.assertNotIn("external",
                         item_view({"cursor": "0.3", "kind": "ariane", "row": b})["ariane"])


if __name__ == "__main__":
    unittest.main()
