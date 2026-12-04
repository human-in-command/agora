"""A thread's list and sheet carry neither the machine nor the repository of someone else's agent
(same rule as for Network).

- Pure rules (`domain/partage.py`, `services/thread_views.py`): a participant of another owner has
  neither handle, machine nor repository: their name, session and role remain; mark `externe`.
  Same rule for the creator, whoever closed, the mandate holder, whoever brought in, the author
  of a decision, the pending invitee (the same `name@machine` would leak there). One's own:
  intact. Without a user, nothing is one's own: everything is masked.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_vue_fil_autrui.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import sharing as S  # noqa: E402
from sentinel_agora.v2.services import thread_views as V

A_MOI = {"liaison@sentinel", "clara@sentinel"}
AUTRUI = {"handle": "essai-claude@portable-essai", "name": "essai-claude",
          "machine": "portable-essai", "agent_type": "claude", "repo": "secret-repo",
          "session_id": 77, "session_code": "k4f2", "session_role": "Liaison"}
MOI = {"handle": "liaison@sentinel", "name": "liaison", "machine": "sentinel",
       "agent_type": "claude", "repo": "sentinel-control", "session_id": 5,
       "session_code": "ab12", "session_role": None}


class Identite(unittest.TestCase):
    def test_autrui_perd_handle_machine_depot(self):
        m = S.identity_view(AUTRUI, A_MOI)
        for cle in ("handle", "machine", "repo"):
            self.assertIsNone(m[cle], cle)
        self.assertEqual((m["name"], m["session_id"], m["session_code"]),
                         ("essai-claude", 77, "k4f2"))
        self.assertTrue(m["externe"])
        self.assertNotIn("portable-essai", repr(m))
        self.assertNotIn("secret-repo", repr(m))

    def test_les_siens_intacts(self):
        self.assertEqual(S.identity_view(MOI, A_MOI), MOI)

    def test_aucun_agent(self):
        self.assertIsNone(S.identity_view(None, A_MOI))

    def test_sans_utilisateur_tout_est_masque(self):
        self.assertIsNone(S.identity_view(MOI, set())["handle"])


class Decision(unittest.TestCase):
    # the author is one's own through their agent (here 5), not through the handle.
    MES = {5}
    D = {"id": 1, "kind": "decision", "text": "t", "said_by_human": 0,
         "name": "essai-claude", "machine": "portable-essai", "author_agent": 9,
         "session_id": 77, "message_id": 3, "created_at": "x"}

    def test_auteur_d_autrui_par_son_nom(self):
        self.assertEqual(V.decision_view(self.D, self.MES)["author"], "essai-claude")

    def test_auteur_a_soi_intact(self):
        d = {**self.D, "name": "liaison", "machine": "sentinel", "author_agent": 5}
        self.assertEqual(V.decision_view(d, self.MES)["author"], "liaison@sentinel")

    def test_sans_auteur(self):
        d = {**self.D, "author_agent": None}
        self.assertIsNone(V.decision_view(d, self.MES)["author"])


if __name__ == "__main__":
    unittest.main()
