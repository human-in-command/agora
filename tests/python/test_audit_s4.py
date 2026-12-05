"""Handle resolution, neutral errors, documents, removal (part S4 of the v41 audit). Pure
tests: the extracted decisions, without server or database.

- K7 / M2: a reference only resolves among what the scope admits
  (`domain/thread_scope.designable`); an error only details (sessions, codes, handles) the
  caller's objects (`detaille`); the unknown and someone else's agent receive the same 404
  `agent_inconnu` (`agent_inconnu`, the only constructor).
- K8: the looked-at document is searched in the thread; a single 404.
- K9: another owner's agent is never removed (rule 3, D2).
- m1: an out-of-reach request is unknown (404), without the thread number.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_audit_s4.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import thread_scope as P  # noqa: E402
from sentinel_agora.v2.domain import request_rules as DR  # noqa: E402
from sentinel_agora.v2.domain import thread_rules as FR  # noqa: E402
from sentinel_agora.v2.domain.identity import Target, Identity  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.services import participants  # noqa: E402
from sentinel_agora.v2.services import messages as smessages  # noqa: E402
from sentinel_agora.v2.services.requests._common import unknown_one  # noqa: E402

A, B = 1, 2          # two users
DATA, AUTRE = 7, 9   # two teams

PERSO_A = P.personal(A)
PERSO_B = P.personal(B)
EQUIPE_DATA = P.equipe(DATA)


def agent(proprietaire, liaisons=()):
    return P.Member(proprietaire, liaisons=frozenset(liaisons))


def humain(user_row, equipes=()):
    return P.Member(user_row, humain=True, equipes=frozenset(equipes))


class Designable(unittest.TestCase):
    """K7: what a reference can designate, according to scope."""

    def test_personnel_ses_propres_agents_et_sa_ligne(self):
        self.assertTrue(P.designable(PERSO_A, agent(A)))
        self.assertTrue(P.designable(PERSO_A, humain(A)))

    def test_personnel_jamais_ce_qui_est_a_autrui(self):
        self.assertFalse(P.designable(PERSO_B, agent(A)))
        self.assertFalse(P.designable(PERSO_B, humain(A, [DATA])))

    def test_sans_portee_ou_sans_proprietaire_rien(self):
        self.assertFalse(P.designable(None, agent(A)))
        self.assertFalse(P.designable(PERSO_A, agent(None)))
        self.assertFalse(P.designable(PERSO_A, None))

    def test_equipe_un_agent_par_sa_liaison_de_l_equipe(self):
        self.assertTrue(P.designable(EQUIPE_DATA, agent(A, [(DATA, 50)])))
        self.assertFalse(P.designable(EQUIPE_DATA, agent(A, [(AUTRE, 50)])))
        self.assertFalse(P.designable(EQUIPE_DATA, agent(A)))

    def test_equipe_un_humain_s_il_en_est_membre(self):
        self.assertTrue(P.designable(EQUIPE_DATA, humain(B, [DATA])))
        self.assertFalse(P.designable(EQUIPE_DATA, humain(B, [AUTRE])))


class Detaille(unittest.TestCase):
    """K7: an error only lists the caller's objects."""

    def test_personnel_le_proprietaire_du_fil(self):
        self.assertTrue(P.detailed(PERSO_A, agent(A)))
        self.assertFalse(P.detailed(PERSO_A, agent(B)))

    def test_equipe_seulement_l_appelant_proprietaire(self):
        liaison_de_a = agent(A, [(DATA, 50)])
        self.assertFalse(P.detailed(EQUIPE_DATA, liaison_de_a))
        self.assertFalse(P.detailed(EQUIPE_DATA, liaison_de_a, caller=B))
        self.assertTrue(P.detailed(EQUIPE_DATA, liaison_de_a, caller=A))

    def test_appelant_explicite_l_emporte(self):
        self.assertFalse(P.detailed(PERSO_A, agent(A), caller=B))
        self.assertFalse(P.detailed(PERSO_A, None, caller=A))


class AgentInconnu(unittest.TestCase):
    """M2: a single 404 `agent_inconnu`, with the same text."""

    REF = "agent-de-a@sentinel#x"

    def test_meme_corps_inconnu_et_hors_portee(self):
        self.assertEqual(P.out_of_scope(self.REF).body, P.unknown_agent([self.REF]).body)
        self.assertEqual(P.out_of_scope(self.REF).status, 404)

    def test_ni_sessions_ni_candidats(self):
        body = P.unknown_agent([self.REF]).body
        self.assertEqual(body["error"], "agent_inconnu")
        self.assertNotIn("sessions", body)
        self.assertNotIn("candidates", body)
        self.assertEqual(body["unknown"], [self.REF])

    def test_plusieurs_references(self):
        body = P.unknown_agent(["a@m", "b@m"]).body
        self.assertIn("a@m, b@m", body["why"])


def _cible(name="agent-de-a", machine="sentinel") -> Target:
    return Target(Identity(name, machine, "claude", "depot"), agent_id=3)


class ErreurSession(unittest.TestCase):
    """K7: 404 `session_inconnue`, detailed for the caller, neutral otherwise."""

    def refus(self):
        sess = [type("S", (), {"id": 11, "code": "dalor", "role": "Expert"})()]
        return participants.SessionRefused(
            _cible(), "x",
            "le code de session « x » est celui d'une session de autre@ailleurs, pas de "
            "agent-de-a@sentinel — sessions ouvertes : dalor (Expert).", sess)

    def test_detaillee(self):
        body = participants.session_error("agent-de-a@sentinel#x", self.refus(), True).body
        self.assertEqual(body["error"], "session_inconnue")
        self.assertEqual(body["sessions"], [{"session_id": 11, "code": "dalor",
                                             "role": "Expert"}])

    def test_neutre_sans_sessions_ni_autre_handle(self):
        e = participants.session_error("agent-de-a@sentinel#x", self.refus(), False)
        self.assertEqual((e.status, e.body["error"]), (404, "session_inconnue"))
        self.assertNotIn("sessions", e.body)
        for fuite in ("dalor", "Expert", "autre@ailleurs"):
            self.assertNotIn(fuite, e.body["why"] + e.body["what_to_do"])


class RetraitDAutrui(unittest.TestCase):
    """K9 (rule 3, D2): nobody removes another owner's agent."""

    def test_refuse(self):
        with self.assertRaises(RefusDomaine) as cm:
            FR.decide_owner_removal(B, A, "agent-de-a@sentinel", 12)
        self.assertEqual((cm.exception.status, cm.exception.body["error"]),
                         (403, "agent_d_autrui"))

    def test_proprietaire_inconnu_refuse(self):
        with self.assertRaises(RefusDomaine):
            FR.decide_owner_removal(B, None, "x@m", 12)
        with self.assertRaises(RefusDomaine):
            FR.decide_owner_removal(None, A, "x@m", 12)

    def test_son_propre_agent_passe(self):
        self.assertIsNone(FR.decide_owner_removal(A, A, "agent-de-a@sentinel", 12))

    def test_thread_creator_can_remove_other_users_agent(self):
        self.assertIsNone(
            FR.decide_owner_removal(B, A, "agent-de-a@sentinel", 12, thread_creator_owner=B)
        )

    def test_non_creator_third_party_is_refused(self):
        with self.assertRaises(RefusDomaine) as cm:
            FR.decide_owner_removal(B, A, "agent-de-a@sentinel", 12, thread_creator_owner=A)
        self.assertEqual((cm.exception.status, cm.exception.body["error"]),
                         (403, "agent_d_autrui"))


class DocumentRegarde(unittest.TestCase):
    """K8: a single 404, without title or thread of the document from elsewhere."""

    def test_404_neutre(self):
        e = smessages.unknown_document(5, 3)
        self.assertEqual((e.status, e.body["error"]), (404, "inconnu"))
        self.assertNotIn("title", e.body)
        self.assertEqual(e.body["thread_id"], 3)
        self.assertEqual(e.body["id"], 5)


class DemandeHorsPortee(unittest.TestCase):
    """m1: out of reach, a request is unknown (the body of `inconnue`)."""

    def test_lecture_hors_portee(self):
        with self.assertRaises(RefusDomaine) as cm:
            DR.decide_request_scope(42, in_scope=False)
        self.assertEqual(cm.exception.status, 404)
        self.assertEqual(cm.exception.body, unknown_one(42).body)
        self.assertNotIn("thread_id", cm.exception.body)

    def test_a_portee_passe(self):
        self.assertIsNone(DR.decide_request_scope(42, in_scope=True))

    def test_texte_d_appel(self):
        with self.assertRaises(RefusDomaine) as cm:
            DR.decide_request_scope(42, in_scope=False, what_to_do="Lister.")
        self.assertEqual(cm.exception.body, unknown_one(42, "Lister.").body)


if __name__ == "__main__":
    unittest.main()
