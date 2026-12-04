""""Operator" gestures and presets per owner (part S1 of the v41 audit). Pure decision functions:
neither database nor server.

- `services/presets.appartient`: a preset belongs only to its owner; another user (or nobody)
  has no access to it (the route answers the 404 of a nonexistent preset);
- `policy.peut_operer_fil` (D1, M1): close, rename, set the goal and reopen: the owner of a
  personal thread; for a team thread, a team member who takes part in it or whose agent created
  it (finding 3); never rule 12 alone (seeing a thread because one of one's agents takes part);
- `policy.peut_effacer_message` (D1): the author, or the owner of the author agent.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_operateur_par_proprietaire.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import policy  # noqa: E402
from sentinel_agora.v2.domain import thread_scope as dp  # noqa: E402
from sentinel_agora.v2.services import presets  # noqa: E402

A, B = 1, 2


def agent(proprietaire):
    return dp.Member(proprietaire)


def humain(proprietaire, equipes=()):
    return dp.Member(proprietaire, humain=True, equipes=frozenset(equipes))


class PresetAppartient(unittest.TestCase):
    def test_le_proprietaire_y_a_acces(self):
        self.assertTrue(presets.belongs(A, A))

    def test_un_autre_utilisateur_non(self):
        self.assertFalse(presets.belongs(A, B))

    def test_sans_utilisateur_non(self):
        self.assertFalse(presets.belongs(A, None))

    def test_sans_proprietaire_non(self):
        self.assertFalse(presets.belongs(None, None))
        self.assertFalse(presets.belongs(None, A))


class OperationFilPersonnel(unittest.TestCase):
    P = dp.personal(A)

    def test_le_proprietaire_opere(self):
        self.assertTrue(policy.can_operate_thread(A, self.P, {1}, []))

    def test_un_autre_non_meme_par_la_regle_12(self):
        # B sees A's thread because an agent of B takes part in it: B does not operate it.
        self.assertFalse(policy.can_operate_thread(B, self.P, {1}, [agent(B)]))

    def test_sans_utilisateur_non(self):
        self.assertFalse(policy.can_operate_thread(None, self.P, set(), []))


class OperationFilEquipe(unittest.TestCase):
    P = dp.equipe(7)
    CACHE = dp.Scope(dp.TEAM, team_id=7, team_visibility=dp.VISIBLE_PARTICIPANTS)

    def test_le_createur_ou_un_participant_opere(self):
        # (finding 3) no longer every team member.
        self.assertTrue(policy.can_operate_thread(A, self.P, {7}, [agent(A)], A))
        self.assertTrue(policy.can_operate_thread(B, self.P, {7, 9}, [agent(A), humain(B, {7})], A))

    def test_un_simple_membre_de_l_equipe_non(self):
        # (finding 3) B, a team member, neither creator nor participant, does not close A's team thread.
        self.assertFalse(policy.can_operate_thread(B, self.P, {7}, [agent(A), humain(A, {7})], A))
        # An agent of B in the thread is not enough (rule 12).
        self.assertFalse(policy.can_operate_thread(B, self.P, {7}, [agent(A), agent(B)], A))

    def test_createur_sorti_de_l_equipe_non(self):
        self.assertFalse(policy.can_operate_thread(A, self.P, {9}, [], A))

    def test_hors_equipe_non_meme_avec_un_agent_dedans(self):
        self.assertFalse(policy.can_operate_thread(B, self.P, {9}, [agent(B)]))

    def test_fil_cache_membre_non_participant_non(self):
        self.assertFalse(policy.can_operate_thread(B, self.CACHE, {7}, [humain(A, {7})]))

    def test_fil_cache_membre_non_participant_dont_l_agent_participe_non(self):
        # Rule 12 alone: B's agent is in the 1-1, not B.
        self.assertFalse(policy.can_operate_thread(B, self.CACHE, {7}, [agent(B)]))

    def test_fil_cache_membre_participant_oui(self):
        self.assertTrue(policy.can_operate_thread(B, self.CACHE, {7}, [humain(B, {7})]))


class EffacerMessage(unittest.TestCase):
    def test_le_proprietaire_de_l_auteur_efface(self):
        self.assertTrue(policy.can_erase_message(A, A))

    def test_un_autre_non(self):
        self.assertFalse(policy.can_erase_message(B, A))

    def test_sans_utilisateur_ou_auteur_inconnu_non(self):
        self.assertFalse(policy.can_erase_message(None, A))
        self.assertFalse(policy.can_erase_message(A, None))
        self.assertFalse(policy.can_erase_message(None, None))


if __name__ == "__main__":
    unittest.main()
