"""« Ignorer » a "For You" entry request.

- who may ignore: only the creator of the thread the request is addressed to (one of their
  human rows); neither another user, nor a participant;
- the shape of the view: the agent (the repository), role and session, the thread, the
  reason: enough to read the card without opening the thread.

PURE test: neither server nor database.

    .venv/bin/python -m unittest discover -s tests/python -p test_ignorer_demande_entree.py
"""

import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.domain.directory import ignorable_request
from sentinel_agora.v2.services.ui import join_request_view

NOW = datetime(2026, 10, 8, 15, 0, tzinfo=timezone.utc)
LIGNE = {"id": 7, "thread_id": 108, "thread_subject": "Sujet", "name": "forge-demo-claude",
         "machine": "sentinel", "proprietaire": 1, "session_code": "zuduc",
         "session_role": "devops", "motif": "m", "created_at": NOW, "createur": 10}


class QuiPeutIgnorer(unittest.TestCase):
    def test_le_createur_par_sa_ligne_humaine(self):
        self.assertTrue(ignorable_request(LIGNE, [10, 11]))

    def test_un_autre_utilisateur_non(self):
        self.assertFalse(ignorable_request(LIGNE, [20]))

    def test_aucune_ligne_humaine_non(self):
        self.assertFalse(ignorable_request(LIGNE, []))

    def test_createur_inconnu_non(self):
        self.assertFalse(ignorable_request({**LIGNE, "createur": None}, [10]))

    def test_agora_363_humain_coparticipant_peut_traiter_la_demande(self):
        from sentinel_agora.v2.domain import invitations as di
        from sentinel_agora.v2.services import invitations as svc
        # Thread created by an agent (createur=99), but the human (10) takes part in it:
        self.assertTrue(ignorable_request({**LIGNE, "createur": 99, "humain_participe": True}, [10]))
        self.assertFalse(ignorable_request({**LIGNE, "createur": 99, "humain_participe": True}, []))
        # Reason and Ariane refusal line:
        self.assertEqual(di.clean_refusal_reason("  Fil perso de Clara  "), "Fil perso de Clara")
        self.assertEqual(di.clean_refusal_reason(None), "")
        l = svc.refusal_line("tactique-claude@sentinel#pilote", "Fil perso de Clara", 2548, "Machine Learning.")
        self.assertIn("Join request refused by tactique-claude@sentinel#pilote (Fil perso de Clara)", l)
        self.assertIn("2548", l)
        self.assertLessEqual(len(l), 200)


class FormeDeLaVue(unittest.TestCase):
    def test_champs_de_la_carte(self):
        v = join_request_view(LIGNE, 1, NOW)
        for k in ("id", "thread_id", "thread_subject", "agent", "session_role",
                  "session_code", "motif", "ref", "qui"):
            self.assertIn(k, v)
        self.assertEqual(v["agent"], "forge-demo-claude")
        self.assertEqual(v["thread_subject"], "Sujet")

    def test_agent_sans_machine_chez_autrui(self):
        v = join_request_view(LIGNE, 2, NOW)
        self.assertEqual(v["agent"], "forge-demo-claude")
        self.assertNotIn("sentinel", v["qui"])

    def test_pas_de_fuite_du_createur(self):
        self.assertNotIn("createur", join_request_view(LIGNE, 1, NOW))


if __name__ == "__main__":
    unittest.main()
