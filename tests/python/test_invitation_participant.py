"""Any participant invites, the user's interface too; what the interface offers to invite; the
wake-up warning. PURE unit tests: neither database nor server.
"""

import dataclasses
import unittest

from sentinel_agora.v2 import policy
from sentinel_agora.v2.actor import Actor
from sentinel_agora.v2.domain import capabilities as dc
from sentinel_agora.v2.domain.thread_row import Thread
from sentinel_agora.v2.domain import events
from sentinel_agora.v2.domain.participant import Participant
from sentinel_agora.v2.domain.session import Session
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.services import thread_actions

FIL = Thread(id=5, type="ferme", state="ouvert", created_by=1, closed_reason=None)


def avec(**kw):
    return dataclasses.replace(FIL, **kw)
AGENT = Actor("agent", 7, 71, "agent-x@sentinel")
HUMAIN = Actor("humain", 9, None, "clara@sentinel")
OPERATEUR = Actor("operateur", None, None, "interface")
WAKEUP = dc.WAKEUP


def code(f, *a):
    try:
        f(*a)
    except AgoraError as e:
        return e.status, e.body["error"]
    return None


class Police(unittest.TestCase):

    def test_tout_participant_invite(self):
        self.assertTrue(policy.can("inviter", {"agent", "participant"}))
        self.assertTrue(policy.can("inviter", {"agent", "participant", "createur"}))
        self.assertTrue(policy.can("inviter", {"humain"}))
        self.assertTrue(policy.can("inviter", {"operateur"}))

    def test_non_participant_n_invite_pas(self):
        self.assertFalse(policy.can("inviter", {"agent"}))
        self.assertFalse(policy.can("inviter", set()))


class Decision(unittest.TestCase):

    def test_participant_non_createur(self):
        self.assertIsNone(thread_actions.decide_invitation(AGENT, {"agent", "participant"}, FIL))

    def test_non_participant_refuse(self):
        self.assertEqual(code(thread_actions.decide_invitation, AGENT, {"agent"}, FIL),
                         (403, "non_participant"))

    def test_interface(self):
        self.assertIsNone(thread_actions.decide_invitation(HUMAIN, {"humain"}, FIL))
        self.assertIsNone(thread_actions.decide_invitation(OPERATEUR, {"operateur"}, FIL))

    def test_archive_et_broadcast(self):
        self.assertEqual(code(thread_actions.decide_invitation, HUMAIN, {"humain"},
                              avec(state="archive")), (409, "fil_archive"))
        self.assertEqual(code(thread_actions.decide_invitation, AGENT, {"agent", "participant"},
                              avec(state="archive")), (409, "fil_archive"))
        # an old open broadcast no longer has a rule of its own.
        self.assertIsNone(thread_actions.decide_invitation(HUMAIN, {"humain"}, avec(type="broadcast")))

    def test_signature_de_la_ligne(self):
        self.assertEqual(thread_actions.who_invites(AGENT), {"par": "agent", "qui": "agent-x@sentinel"})
        self.assertEqual(thread_actions.who_invites(HUMAIN), {"par": "humain", "qui": "clara@sentinel"})
        self.assertEqual(thread_actions.who_invites(OPERATEUR), {"par": "operateur", "qui": "l'opérateur"})

    def test_texte_de_la_ligne(self):
        self.assertEqual(events.texte("invitation", {"par": "agent", "qui": "y@s",
                                                     "invite": "x@s", "historique": True}),
                         "x@s invited by y@s")
        self.assertEqual(events.texte("invitation", {"par": "humain", "qui": "clara@s",
                                                     "invite": "x@s", "historique": False}),
                         "x@s invited by clara@s (via UI) (without history)")


def sess(sid, aid, typ="claude-code", ended=None):
    return Session(id=sid, agent_id=aid, agent_type=typ, ended_at=ended)


def agent(aid, typ="claude-code"):
    return {"id": aid, "agent_type": typ}


class Candidats(unittest.TestCase):

    def test_selection(self):
        sessions = [sess(10, 1), sess(11, 1), sess(20, 2), sess(30, 3), sess(40, 4, ended="x"),
                    sess(50, 5, typ="humain")]
        agents = [agent(1), agent(2), agent(3), agent(4), agent(5, "humain"), agent(6),
                  agent(7)]
        parts = [Participant(agent_id=1, role="membre", session_id=10),
                 # 2 at agent level: covers 20
                 Participant(agent_id=2, role="membre", session_id=None),
                 # 7 without session, already there
                 Participant(agent_id=7, role="membre", session_id=None)]
        s, a = thread_actions.choose_candidates(sessions, agents, parts)
        self.assertEqual([x.id for x in s], [11, 30])
        # 4 only has closed sessions left: it comes back as agent fallback; 6 has no session; neither
        # the human, nor 7 (already covered), nor 1-3.
        self.assertEqual([x["id"] for x in a], [4, 6])

    def test_session_close_jamais_proposee(self):
        s, _ = thread_actions.choose_candidates([sess(40, 4, ended="2026-10-01T10:00:00Z")], [agent(4)], [])
        self.assertEqual(s, [])


class Avertissement(unittest.TestCase):

    def test_application(self):
        # no more special case for the application type: the reason is the one its connector declares
        # (or "not declared").
        r = {"oui": [], "non": {WAKEUP: "non déclarée : aucun connecteur"}}
        self.assertEqual(dc.wakeup_warning("nexus « savuw »", "application", r),
                         "nexus « savuw » ne sera pas réveillée par Agora : non déclarée : "
                         "aucun connecteur")

    def test_session_sans_relais(self):
        r = {"oui": [], "non": {WAKEUP: "version 2.1.100 sous 2.1.224"}}
        self.assertEqual(dc.wakeup_warning("x « abc »", "claude-code", r),
                         "x « abc » ne sera pas réveillée par Agora : version 2.1.100 sous "
                         "2.1.224")

    def test_sans_session_avant_tout(self):
        # No open session: nothing is known about the next one.
        self.assertIn("aucune session ouverte",
                      dc.wakeup_warning("x", "claude-code", {}, sessionless=True))

    def test_pause_et_sans_session(self):
        r = {"oui": [WAKEUP], "non": {}}
        self.assertIsNone(dc.wakeup_warning("x", "claude-code", r))
        self.assertIn("en pause", dc.wakeup_warning("x", "claude-code", r, on_pause=True))
        self.assertIn("aucune session ouverte",
                      dc.wakeup_warning("x", "claude-code", r, sessionless=True))

    def test_humain_jamais(self):
        self.assertIsNone(dc.wakeup_warning("clara", "humain", None, on_pause=True))

    def test_nom(self):
        self.assertEqual(dc.target_name("nexus", "savuw", None), "nexus « savuw »")
        self.assertEqual(dc.target_name("x", "abc", "architecte"), "x « architecte »")
        self.assertEqual(dc.target_name("x"), "x")


if __name__ == "__main__":
    unittest.main()
