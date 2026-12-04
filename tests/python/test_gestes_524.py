"""What the « Sessions » view says additionally for session gestures.

- C4: the requested end (an `agora/session.terminate` action still `demandee` or `en_cours`)
  comes up from the server (`fin_demandee`), so that a thread's card and the Network view
  grey out « Terminer » like the Sessions screen, and so that the state survives a reload.
- C3: a session participating in an open thread through ITS AGENT's row (`session_id` NULL)
  is still woken up there: it is not "without an open thread", and closing another thread
  does not offer it as an orphan. `par_session` says whether it is also there in its own name
  (what "terminate" makes it leave).

Pure tests: `vue_session` and `fins_demandees` (neither database nor server).
"""

import unittest
from dataclasses import replace

from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain.action import Action
from sentinel_agora.v2.services.launch import listing

from test_terminer_session import _session


def _ctx():
    return {"etat": "a_l_ecoute", "lancement": None,
            "fin": dl.ModeEnd(dl.PROCESSUS, via="cle", installation_id=1)}


def _action(id_, session, etat="demandee", type_=dl.TYPE_TERMINATE, le="2026-10-09T18:00:00Z"):
    return Action(id=id_, type=type_, etat=etat, demandeur_kind="humain",
                  demandeur_handle="clara", profondeur=1, demande_le=le, fini_le=None,
                  cible_session=session)


class FinDemandee(unittest.TestCase):
    def test_une_action_ouverte_par_session_la_plus_ancienne(self):
        fins = listing.requested_ends([
            _action(7, 50), _action(9, 50, etat="en_cours", le="2026-10-09T18:05:00Z"),
            _action(8, 51, etat="en_cours"),
            _action(10, None),                         # a spawn without a session: ignored
            _action(11, 52, type_=dl.TYPE_LAUNCH),     # not an end
        ])
        self.assertEqual(fins, {50: {"action": 7, "le": "2026-10-09T18:00:00Z", "etat": "demandee"},
                                51: {"action": 8, "le": "2026-10-09T18:00:00Z", "etat": "en_cours"}})

    def test_les_fins_fermees_ne_comptent_pas(self):
        self.assertEqual(listing.requested_ends([_action(7, 50, etat="faite"),
                                               _action(8, 50, etat="echouee")]), {})

    def test_la_vue_la_porte_pour_une_ouverte_seulement(self):
        s = _session(50)
        fd = {"action": 7, "le": "2026-10-09T18:00:00Z", "etat": "demandee"}
        v = listing.view_session(s, _ctx(), [], None, end_requested=fd)
        self.assertEqual(v["fin_demandee"], fd)
        self.assertIsNone(listing.view_session(s, _ctx(), [], None)["fin_demandee"])
        finie = replace(s, ended_at="2026-10-09T18:10:00Z", end_reason="detachee")
        self.assertIsNone(listing.view_session(finie, _ctx(), [], None, end_requested=fd)["fin_demandee"])


class ParticipationParAgent(unittest.TestCase):
    def _fils(self, *lignes):
        return [{"session_id": 50, "thread_id": t, "subject": f"fil {t}", "state": st,
                 "participe": p, "par_session": ps} for t, st, p, ps in lignes]

    def test_la_ligne_de_l_agent_garde_la_session_dans_un_fil_ouvert(self):
        v = listing.view_session(_session(50), _ctx(), self._fils((88, "ouvert", 1, 0)), None)
        self.assertFalse(v["sans_fil_ouvert"])
        self.assertEqual(v["fils"]["ouverts"],
                         [{"id": 88, "sujet": "fil 88", "participe": True, "par_session": False}])

    def test_a_son_nom(self):
        v = listing.view_session(_session(50), _ctx(), self._fils((88, "ouvert", 1, 1)), None)
        self.assertTrue(v["fils"]["ouverts"][0]["par_session"])

    def test_ecrit_seulement(self):
        v = listing.view_session(_session(50), _ctx(), self._fils((88, "ouvert", 0, 0)), None)
        self.assertTrue(v["sans_fil_ouvert"])

    def test_ligne_ancienne_sans_par_session(self):
        # Former shape (`par_session` absent): the participation counts in its name.
        fils = [{"session_id": 50, "thread_id": 88, "subject": "x", "state": "ouvert", "participe": 1}]
        v = listing.view_session(_session(50), _ctx(), fils, None)
        self.assertTrue(v["fils"]["ouverts"][0]["par_session"])


if __name__ == "__main__":
    unittest.main()
