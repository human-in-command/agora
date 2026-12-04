""""For You" says who asks the question and who asks for enrollment.

- a question carries its author's repository (`author_repo`); from someone else's agent, the
  identity rule applies: neither machine nor repository. The entry request carries `depot`
  under the same rule.
- a pending enrollment request is returned with the announced machine, its type, the real IP
  of the request and its age; never the device_code nor its fingerprint.

PURE tests: neither server nor database.

    .venv/bin/python -m unittest discover -s tests/python -p test_pourtoi_origine.py
"""

import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.services import machines
from sentinel_agora.v2.services.requests import reading as lecture
from sentinel_agora.v2.services.ui import join_request_view, question_view

NOW = datetime(2026, 10, 8, 15, 0, tzinfo=timezone.utc)
MOI, AUTRUI = 1, 2


def _ligne_question(**kw):
    base = {"id": 5, "thread_id": 9, "thread_subject": "s", "content": "Quelle voie ?",
            "summary": None, "author_name": "forge-demo-claude", "author_machine": "sentinel",
            "author_repo": "forge-demo", "author_session_code": "zuduc",
            "author_session_role": "devops", "created_at": "2026-10-08T14:50:00Z",
            "options": None, "recommandee": None, "h_received_at": None,
            "h_started_at": None, "h_eta_minutes": None, "h_done_at": None}
    return {**base, **kw}


class QuestionAuteur(unittest.TestCase):
    def _item(self, **kw):
        return lecture.questions_items([_ligne_question(**kw)], NOW, 30)[0]

    def test_la_question_porte_le_depot_de_l_auteur(self):
        q = self._item()
        self.assertEqual(q["author_repo"], "forge-demo")
        self.assertEqual(q["author_handle"], "forge-demo-claude@sentinel")
        self.assertEqual((q["author_session_role"], q["author_session_code"]), ("devops", "zuduc"))

    def test_sans_depot_connu_null(self):
        self.assertIsNone(self._item(author_repo=None)["author_repo"])

    def test_agent_a_soi_adresse_et_depot(self):
        v = question_view(self._item(), MOI, MOI)
        self.assertEqual(v["author_handle"], "forge-demo-claude@sentinel")
        self.assertEqual(v["author_repo"], "forge-demo")

    def test_agent_d_autrui_ni_machine_ni_depot(self):
        v = question_view(self._item(), AUTRUI, MOI)
        self.assertEqual(v["author_handle"], "forge-demo-claude")
        self.assertNotIn("sentinel", repr(v["author_handle"]))
        self.assertIsNone(v["author_repo"])
        # the session's name (role, code) stays: it is what names it
        self.assertEqual(v["author_session_role"], "devops")


LIGNE_ENTREE = {"id": 7, "thread_id": 108, "thread_subject": "s", "name": "forge-demo-claude",
                "machine": "sentinel", "proprietaire": 1, "session_code": "zuduc",
                "session_role": "devops", "repo": "forge-demo", "motif": "m", "created_at": NOW}


class DemandeEntreeDepot(unittest.TestCase):
    def test_a_soi_depot(self):
        self.assertEqual(join_request_view(LIGNE_ENTREE, MOI, NOW)["depot"], "forge-demo")

    def test_d_autrui_pas_de_depot(self):
        v = join_request_view(LIGNE_ENTREE, AUTRUI, NOW)
        self.assertIsNone(v["depot"])
        self.assertNotIn("sentinel", v["ref"])

    def test_ligne_sans_depot_ne_casse_pas(self):
        ligne = {k: v for k, v in LIGNE_ENTREE.items() if k != "repo"}
        self.assertIsNone(join_request_view(ligne, MOI, NOW)["depot"])


ENROL = {"id": 3, "user_code": "ABCD2345", "machine_name": "laptop-de-x", "kind": "machine",
         "state": "en_attente", "requested_at": "2026-10-08T14:40:00Z",
         "expires_at": "2026-10-08T15:10:00Z", "requested_ip": "203.0.113.9",
         "device_code_hash": "h" * 64, "polls_count": 4}


class EnrolementPourToi(unittest.TestCase):
    def test_forme_de_la_carte(self):
        v = machines.enrollment_for_you(ENROL)
        self.assertEqual(v["machine"], "laptop-de-x")
        self.assertEqual(v["kind"], "machine")
        self.assertEqual(v["requested_ip"], "203.0.113.9")
        # neither age nor countdown in the body (they changed every second, the 304 of the poll was
        # dead): absolute timestamps are enough for the client.
        self.assertNotIn("age_min", v)
        self.assertNotIn("expires_in_s", v)
        self.assertEqual(v["requested_at"], "2026-10-08T14:40:00Z")
        self.assertEqual(v["expires_at"], "2026-10-08T15:10:00Z")
        self.assertEqual(v["user_code"], machines.rules.display_user_code("ABCD2345"))

    def test_jamais_le_secret_de_l_appareil(self):
        v = machines.enrollment_for_you(ENROL)
        self.assertNotIn("device_code_hash", v)
        self.assertNotIn("h" * 64, repr(v))

    def test_ip_inconnue_null(self):
        self.assertIsNone(machines.enrollment_for_you({**ENROL, "requested_ip": None})
                          ["requested_ip"])


if __name__ == "__main__":
    unittest.main()
