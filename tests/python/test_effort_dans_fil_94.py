"""A thread participant's card carries its effort: the reasoning level served (connector
measurement, column `sessions.raisonnement`), otherwise requested at spawn; nothing without
them (the tool's default).

- **Rule** (`domain/self_view.effort`, taken from the Network view): measured takes precedence
  over requested; without either, None.
- **Privacy** (`services/thread_views.carte_vue`, same rule as for other people's identity):
  effort is in PRIVE: nothing for someone else's agent, like its measurements, its model and
  its spawn.
- **Sheet** (`services/thread_views.thread_view`): the card of one's own participant carries the
  effort (measured then requested, grouped reads like the Network view); someone else's does
  not. Neither server nor database: the reads are replaced, as in `test_reseau_540_549`.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_effort_dans_fil_94.py
"""

import sys
import unittest
from contextlib import ExitStack
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import self_view  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.services import thread_views as V  # noqa: E402
from test_propriete import UN, NOW, aw, module, patcher, session  # noqa: E402

JS = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "static" / "js"

A_MOI = {"id": 5, "proprietaire": UN}
AUTRUI = {"id": 9, "proprietaire": 2}


class Regle(unittest.TestCase):
    """`soi.effort`: measured takes precedence over requested."""

    def test_le_mesure_prime(self):
        self.assertEqual(self_view.effort("max", {"raisonnement": "low"}),
                         {"niveau": "max", "source": "mesure"})

    def test_le_demande_sans_mesure(self):
        self.assertEqual(self_view.effort(None, {"raisonnement": "medium"}),
                         {"niveau": "medium", "source": "lancement"})

    def test_rien_sans_l_un_ni_l_autre(self):
        for p in (None, {}, {"raisonnement": "   "}):
            self.assertIsNone(self_view.effort(None, p), p)


class Carte(unittest.TestCase):
    """Effort lives in the card, hidden from others."""

    E = {"niveau": "max", "source": "mesure"}

    def test_effort_dans_prive(self):
        self.assertIn("effort", V.PRIVATE)

    def test_a_soi_garde_son_effort(self):
        self.assertEqual(V.card_view({"effort": self.E}, True)["effort"], self.E)

    def test_autrui_ne_le_lit_pas(self):
        self.assertIsNone(V.card_view({"effort": self.E}, False)["effort"])


class Fiche(unittest.TestCase):
    """The thread's sheet: the effort of one's own, never someone else's.

    Session 43 belongs to the user (agent 5), session 44 to someone else (agent 9).
    """

    def cartes(self, mesures, requests):
        P = module("domain.participant").Participant
        parts = [P(agent_id=5, role="membre", session_id=43, name="liaison",
                   machine="sentinel", agent_type="claude-code", repo="depot",
                   session_code="c43"),
                 P(agent_id=9, role="membre", session_id=44, name="essai-claude",
                   machine="portable", agent_type="claude-code", repo="secret",
                   session_code="c44")]
        with ExitStack() as st:
            patcher(st, V.identities, all_agents=[A_MOI, AUTRUI], session_mark=None)
            patcher(st, V.tdb, participants=parts, recent_decisions=([], 0), agent=None)
            patcher(st, V.capabilities_svc, levels=({}, {}, {}), des_participants=[None] * len(parts),
                    participant_metrics=[None] * len(parts))
            patcher(st, V.launch_svc, des_participants=[
                {"action_id": 7, "terminable": True}, None])
            patcher(st, module("services.handoffs"), of_sessions=({}, {}))
            patcher(st, V.schema_db, cases_depots=[], couleurs_depots={})
            patcher(st, V.rdb, links_successor=[])
            patcher(st, V.pdb, members_by_thread={1: ()}, team_names={},
                    visible_of=None, displayed_name=None)
            patcher(st, V.wakeups_svc, list_all=[], finished_ones=[])
            patcher(st, V.invitations_svc, for_thread=[])
            patcher(st, V.passdb, for_thread=[])  # guests by code
            # the session rows (their measured `raisonnement`) and the spawns (their requested
            # `raisonnement`).
            patcher(st, V.capabilities_db, sessions={
                43: session(43, UN, "sentinel", 5, raisonnement=mesures[43]),
                44: session(44, 2, "portable", 9, raisonnement=mesures[44])})
            patcher(st, V.adb, session_launches={
                43: mock.Mock(parametres={"raisonnement": requests[43]}),
                44: mock.Mock(parametres={"raisonnement": requests[44]})})
            fiche = aw(V.thread_view(None, Thread(id=1, type="ferme", subject="s",
                                               state="ouvert", last_activity_at=NOW),
                                     None, user_id=UN))
        return {p["session_id"]: p for p in fiche["participants"]}

    def test_le_mesure_prime_sur_le_demande(self):
        p = self.cartes({43: "max", 44: "high"}, {43: "low", 44: "high"})
        self.assertEqual(p[43]["effort"], {"niveau": "max", "source": "mesure"})

    def test_le_demande_sans_mesure(self):
        p = self.cartes({43: None, 44: None}, {43: "low", 44: "high"})
        self.assertEqual(p[43]["effort"], {"niveau": "low", "source": "lancement"})

    def test_rien_sans_l_un_ni_l_autre(self):
        p = self.cartes({43: None, 44: None}, {43: None, 44: None})
        self.assertIsNone(p[43]["effort"])

    def test_rien_pour_autrui(self):
        p = self.cartes({43: "max", 44: "high"}, {43: "low", 44: "high"})
        self.assertIsNone(p[44]["effort"])


class Front(unittest.TestCase):
    def test_la_pastille_lit_l_effort(self):
        js = (JS / "participants.js").read_text(encoding="utf-8")
        corps = js[js.index("function pplChip"):]
        self.assertIn("p.effort", corps)


if __name__ == "__main__":
    unittest.main()
