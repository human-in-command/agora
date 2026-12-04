"""Pure unit tests of "Pour:" per session: neither server, nor database, nor network: decision
and rendering functions called with simulated rows, as the database returns them.

- `services.messages.cible_pour`: the target of the "pour" of a human message: agent alone
  (former shape), session (`handle#code|role`) covered by its row or by that of the whole
  agent; refusals: non-participant, non-participating session, human, closed session;
- `vues.pour_view` / `vues.pour_moi`: the rendering (`session_name` = role otherwise code) and
  "is it for the reading session";
- `ligne_pour` ("for you", "for X, not for you") belongs to the Go client
  (`connector/internal/livraison`, witnesses from the Python).

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_pour_session.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import views  # noqa: E402
from sentinel_agora.v2.domain.identity import Target, Identity  # noqa: E402
from sentinel_agora.v2.domain.participant import Participant  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services.messages import target_for  # noqa: E402

TID = 35


def cible(agent_id=7, session_id=None, code=None, role=None, ended=None,
          agent_type="claude-code", name="lien-claude"):
    """A resolved target (`domain.identity.Cible`, like `participants.resolve`)."""
    return Target(Identity(name, "sentinel", agent_type, "lien"), session_id, code,
                role if session_id is not None else None,
                agent_id, ended if session_id is not None else None)


def ligne(session_id=None, agent_id=7):
    """A row of `thread_participants` (`Participant`)."""
    return Participant(agent_id=agent_id, role="membre", thread_id=TID, session_id=session_id)


class CiblePour(unittest.TestCase):

    def refus(self, target, lignes) -> AgoraError:
        with self.assertRaises(AgoraError) as e:
            target_for(TID, target, lignes)
        return e.exception

    # -- accepted --

    def test_agent_seul_niveau_agent(self):
        self.assertEqual(target_for(TID, cible(), [ligne()]), (7, None))

    def test_agent_seul_participant_par_une_session(self):
        # former shape: the agent takes part through one of its sessions
        self.assertEqual(target_for(TID, cible(), [ligne(12)]), (7, None))

    def test_session_par_sa_ligne(self):
        t = cible(session_id=12, code="dalor", role="scribe")
        self.assertEqual(target_for(TID, t, [ligne(11), ligne(12)]), (7, 12))

    def test_session_couverte_par_la_ligne_agent_entier(self):
        t = cible(session_id=12, code="dalor")
        self.assertEqual(target_for(TID, t, [ligne(None)]), (7, 12))

    # -- refusals (proof by the negative) --

    def test_agent_hors_du_fil(self):
        e = self.refus(cible(), [])
        self.assertEqual((e.status, e.body["error"]), (409, "pas_participant"))

    def test_session_soeur_non_participante(self):
        # the agent is in the thread through its session 11, not 12
        e = self.refus(cible(session_id=12, code="dalor", role="scribe"), [ligne(11)])
        self.assertEqual((e.status, e.body["error"]), (409, "pas_participant"))
        self.assertIn("« scribe »", e.body["why"])
        self.assertEqual(e.body["code"], "dalor")

    def test_humain(self):
        e = self.refus(cible(agent_id=1, agent_type="humain", name="clara"),
                       [ligne(None, agent_id=1)])
        self.assertEqual((e.status, e.body["error"]), (409, "humain_destinataire"))

    def test_session_close(self):
        e = self.refus(cible(session_id=12, code="dalor", ended="2026-10-01T10:00:00Z"),
                       [ligne(12)])
        self.assertEqual((e.status, e.body["error"]), (409, "session_close"))

    def test_participation_verifiee_avant_le_type(self):
        # a human outside the thread: the refusal first says they are not in it (former order)
        e = self.refus(cible(agent_id=1, agent_type="humain", name="clara"), [])
        self.assertEqual(e.body["error"], "pas_participant")


def ligne_message(pour_agent=7, for_session=None, code=None, role=None):
    return {"pour_agent": pour_agent, "pour_name": "lien-claude",
            "pour_machine": "sentinel", "pour_type": "claude-code", "pour_repo": "lien",
            "pour_session": for_session, "pour_session_code": code,
            "pour_session_role": role}


class Rendu(unittest.TestCase):

    def test_sans_pour_rien(self):
        self.assertIsNone(views.for_view({"pour_agent": None}))

    def test_session_nommee_par_son_role(self):
        v = views.for_view(ligne_message(for_session=12, code="dalor", role="scribe"))
        self.assertEqual((v["handle"], v["session_id"], v["session_code"], v["session_name"]),
                         ("lien-claude@sentinel", 12, "dalor", "scribe"))

    def test_session_sans_role_nommee_par_son_code(self):
        v = views.for_view(ligne_message(for_session=12, code="dalor"))
        self.assertEqual(v["session_name"], "dalor")

    def test_agent_entier_sans_session(self):
        v = views.for_view(ligne_message())
        self.assertEqual((v["session_id"], v["session_name"]), (None, None))

    def test_pour_moi(self):
        self.assertTrue(views.for_me(7, 12, 7, 12))
        self.assertTrue(views.for_me(7, None, 7, 13), "agent entier : toutes ses sessions")
        self.assertFalse(views.for_me(7, 12, 7, 13), "session soeur : pas pour elle")
        self.assertFalse(views.for_me(7, None, 8, 20), "autre agent")
        self.assertFalse(views.for_me(None, None, 7, 12), "message pour tous")


if __name__ == "__main__":
    unittest.main()
