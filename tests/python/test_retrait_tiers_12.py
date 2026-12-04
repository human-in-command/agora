"""(point 2) Any participant removes another participant.

The user's decision: "I prefer everything to be allowed and to restrict afterwards", as long
as everything is traced. Removing a third party, reserved to the creator, opens to any
participant of the thread; the existing system line says who removed whom. Two guards: never a
human (`humain_non_retirable`, `services/participants.retrait_target`), never the creator by
someone else (`createur_non_retirable`): they leave themselves or close the thread.

PURE unit tests: neither database nor server (the repository's style: `test_evenements.py`
covers the same decision).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_retrait_tiers_12.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import policy  # noqa: E402
from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.domain import events  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.identity import Target, Identity  # noqa: E402
from sentinel_agora.v2.domain.participant import Participant  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services import thread_actions  # noqa: E402
from sentinel_agora.v2.services import participants  # noqa: E402

# The thread's creator (agent 7, session 70) and a full participant.
CREATEUR = Actor("agent", 7, 70, "agent-x@sentinel")
TIERS = Actor("agent", 9, 91, "agent-z@sentinel")
FIL = Thread(id=12, state="ouvert", type="ferme", created_by=7, created_session=70,
          closed_reason=None, closed_at=None)


class _AvecRefus(unittest.TestCase):

    def code(self, f, *a, **k):
        with self.assertRaises(AgoraError) as e:
            f(*a, **k)
        return e.exception.status, e.exception.body["error"]


class Droits(_AvecRefus):
    """policy.PEUT and `decider_retrait_droits`: who can remove."""

    def test_la_table_ouvre_aux_participants(self):
        self.assertIn("participant", policy.CAN["retirer"])
        # The participating creator removes by their participant kind; the creator of a thread "without
        # me" (never entered) does not remove.
        self.assertNotIn("createur", policy.CAN["retirer"])

    def test_un_participant_retire_un_tiers(self):
        self.assertIsNone(thread_actions.decide_rights_removal(TIERS, {"agent", "participant"}, FIL))

    def test_un_non_participant_refuse(self):
        # Before: 403 `pas_createur`; the refusal joins that of invitation, `non_participant`.
        self.assertEqual(self.code(thread_actions.decide_rights_removal, TIERS, {"agent"}, FIL),
                         (403, "non_participant"))

    def test_le_fil_clos_refuse_l_agent_d_abord(self):
        clos = Thread(id=12, state="ferme", type="ferme", created_by=7, created_session=70,
                   closed_reason="volontaire", closed_at="2026-11-03T10:00:00Z")
        self.assertEqual(
            self.code(thread_actions.decide_rights_removal, TIERS, {"agent", "participant"}, clos),
            (409, "fil_ferme"))


class GardeFous(_AvecRefus):
    """The two guards: the creator by someone else, the human."""

    def test_le_createur_n_est_pas_retirable_par_un_tiers(self):
        # `decider_retrait`: the target covers the creator's identity and the gesture is not theirs: the
        # usual refusal, `createur_non_retirable`.
        self.assertEqual(
            self.code(thread_actions.decide_removal, TIERS, FIL, "agent-x@sentinel", True, False),
            (409, "createur_non_retirable"))
        # The creator targets themselves: they leave (unchanged).
        sortie = thread_actions.decide_removal(CREATEUR, FIL, "agent-x@sentinel", True, False,
                                      oneself=True, successeur="agent-z@sentinel")
        self.assertTrue(sortie["sortie"])

    def test_un_humain_n_est_jamais_retirable(self):
        # `retrait_target` refuses it for any caller, interface included: nothing to add, the proof
        # holds.
        louis = Target(Identity("clara", "sentinel", "humain"), None, None, agent_id=3)
        ligne = Participant(agent_id=3, role="membre", session_id=None,
                            joined_at="2026-11-01T09:00:00Z", name="clara",
                            machine="sentinel", agent_type="humain")
        with patch("sentinel_agora.v2.db.threads.participant_rows",
                   AsyncMock(return_value=[ligne])):
            with self.assertRaises(AgoraError) as e:
                asyncio.run(participants.removal_target(None, FIL, louis))
        self.assertEqual((e.exception.status, e.exception.body["error"]),
                         (409, "humain_non_retirable"))


class LigneSysteme(unittest.TestCase):
    """The `retrait` line says who removed whom, without « le créateur » when the gesture comes from
    a third party.
    """

    def test_le_tiers_signe_sans_le_titre(self):
        d = thread_actions.decide_removal(TIERS, FIL, "agent-y@sentinel", False, False,
                                 by_creator=False)
        self.assertTrue(d.get("tiers"))
        self.assertEqual(events.texte("retrait", d),
                         "agent-y@sentinel removed from thread by agent-z@sentinel")

    def test_le_createur_garde_son_titre(self):
        d = thread_actions.decide_removal(CREATEUR, FIL, "agent-y@sentinel", False, False)
        self.assertNotIn("tiers", d)
        self.assertEqual(events.texte("retrait", d),
                         "agent-y@sentinel removed from thread by creator agent-x@sentinel")

    def test_les_lignes_d_avant_restent_lues_telles_quelles(self):
        # An older event_data (always the creator, without the `tiers` key).
        self.assertEqual(
            events.texte("retrait", {"par": "agent", "qui": "agent-x@sentinel",
                                     "retire": "agent-y@sentinel"}),
            "agent-y@sentinel removed from thread by creator agent-x@sentinel")
