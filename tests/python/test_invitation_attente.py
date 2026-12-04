"""The pending invitation (V7) and the entry request (V8). PURE unit tests: neither database nor
server.
"""

import dataclasses
import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2 import policy
from sentinel_agora.v2.domain import events
from sentinel_agora.v2.domain.thread_row import Thread
from sentinel_agora.v2.domain.identity import Target, Identity
from sentinel_agora.v2.domain import invitations as di
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.presentation.breadcrumbs import ARIANE_LINE_MAX, thread_link
from sentinel_agora.v2.services import invitations as svc

FIL = Thread(id=5, type="ferme", state="ouvert")


def avec(**kw):
    return dataclasses.replace(FIL, **kw)
NOW = datetime(2026, 10, 1, 15, 0, tzinfo=timezone.utc)


def code(f, *a):
    try:
        f(*a)
    except AgoraError as e:
        return e.status, e.body["error"]
    return None


class Attente(unittest.TestCase):

    def test_agent_sans_session_attend(self):
        self.assertTrue(di.pending_rows(Target(Identity("x", "sentinel", "claude-code"))))

    def test_session_visee_entre_tout_de_suite(self):
        self.assertFalse(di.pending_rows(Target(Identity("x", "sentinel", "claude-code"), 12)))

    def test_humain_entre_tout_de_suite(self):
        self.assertFalse(di.pending_rows(Target(Identity("x", "sentinel", "humain"))))

    def test_application_entre_tout_de_suite(self):
        self.assertFalse(di.pending_rows(Target(Identity("la-regie", "sentinel", "application"))))

    def test_echeance_et_expiration(self):
        exp = di.due_date(NOW, 168)
        self.assertEqual(exp - NOW, timedelta(days=7))
        self.assertFalse(di.expired_invitation(exp, exp - timedelta(seconds=1)))
        self.assertTrue(di.expired_invitation(exp, exp))  # to the instant
        self.assertTrue(di.expired_invitation(exp, exp + timedelta(hours=1)))

    def test_heure_de_paris(self):
        self.assertEqual(di.hour(NOW), "01/10 17:00")  # UTC+2 in October


class Textes(unittest.TestCase):
    """The thread's three lines; the line without `attente` stays the former one."""

    BASE = {"par": "agent", "qui": "a@sentinel", "invite": "b@sentinel", "historique": True}

    def test_posee(self):
        t = events.texte("invitation", {**self.BASE, "attente": "posee",
                                        "expire_le": "08/10 17:00"})
        self.assertEqual(t, "b@sentinel invited by a@sentinel — pending: no open session, "
                            "its next session will join (expires 08/10 17:00)")

    def test_acceptee_sans_historique_par_l_interface(self):
        t = events.texte("invitation", {**self.BASE, "par": "humain", "qui": "clara@sentinel",
                                        "invite": "b@sentinel « scribe »", "historique": False,
                                        "attente": "acceptee", "depuis": "01/10 17:00"})
        self.assertEqual(t, "b@sentinel « scribe » joined: invitation from clara@sentinel "
                            "(via UI) pending since 01/10 17:00 "
                            "(without history)")

    def test_expiree(self):
        t = events.texte("invitation", {"par": "agent", "qui": "a@sentinel",
                                        "invite": "b@sentinel", "attente": "expiree",
                                        "depuis": "01/10 17:00", "expire_le": "08/10 17:00"})
        self.assertIn("expired on 08/10 17:00", t)

    def test_sans_attente_inchangee(self):
        self.assertEqual(events.texte("invitation", self.BASE), "b@sentinel invited by a@sentinel")


class DemandeEntree(unittest.TestCase):

    def test_police(self):
        self.assertTrue(policy.can("demander_entree", {"agent"}))
        self.assertFalse(policy.can("demander_entree", {"operateur"}))
        self.assertFalse(policy.can("demander_entree", {"humain"}))

    def test_non_participant_demande(self):
        self.assertIsNone(di.decide_join_request({"agent"}, FIL, None, NOW, 60))

    def test_refus(self):
        d = di.decide_join_request
        self.assertEqual(code(d, {"operateur"}, FIL, None, NOW, 60), (403, "pas_agent"))
        self.assertEqual(code(d, {"agent"}, avec(type="broadcast", state="archive"), None, NOW, 60),
                         (409, "fil_archive"))
        self.assertEqual(code(d, {"agent"}, avec(state="archive"), None, NOW, 60),
                         (409, "fil_archive"))
        self.assertEqual(code(d, {"agent", "participant"}, FIL, None, NOW, 60),
                         (409, "deja_participant"))

    def test_frequence(self):
        d = di.decide_join_request
        self.assertEqual(code(d, {"agent"}, FIL, NOW - timedelta(minutes=59), NOW, 60),
                         (429, "demande_recente"))
        self.assertIsNone(d({"agent"}, FIL, NOW - timedelta(minutes=60), NOW, 60))

    def test_fil_clos_accepte(self):
        """A closed (concluded) thread reopens: one can ask to enter it."""
        self.assertIsNone(di.decide_join_request({"agent"}, avec(state="ferme"), None,
                                                    NOW, 60))

    def test_motif(self):
        self.assertEqual(di.clean_reason("  revue\n du  schema "), "revue du schema")
        self.assertEqual(code(di.clean_reason, "  "), (422, "champ_invalide"))
        self.assertEqual(code(di.clean_reason, "x" * (di.REASON_MAX + 1)),
                         (422, "ligne_trop_longue"))

    def test_ligne_d_ariane_garde_le_lien(self):
        """Longest reason, long handle: the line fits in 200 characters and keeps the thread link (the
        reason shortens, then the subject).
        """
        qui = "sentinel-control-claude@sentinel#orchestrateur-du-jour"
        line = svc.request_line(qui, "m" * di.REASON_MAX, 1234, "un sujet assez long " * 5)
        self.assertLessEqual(len(line), ARIANE_LINE_MAX)
        self.assertTrue(line.endswith(thread_link(1234)), line)
        self.assertIn("…", line)
        # Short: nothing shortens.
        court = svc.request_line("b@sentinel#scribe", "revue du schema", 7, "Schema v21")
        self.assertEqual(court, "b@sentinel#scribe demande à entrer (revue du schema) dans le "
                                "fil #7 « Schema v21 » : " + thread_link(7))


if __name__ == "__main__":
    unittest.main()
