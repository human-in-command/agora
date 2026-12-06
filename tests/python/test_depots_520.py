"""Delete a thread's documents and attachments. Pure rules (`domain/deposit_rules.py`, `policy`,
`domain/events`), route contract (no body: nothing new between connector and server outside
the routes' Pydantic models). Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_depots_520.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import policy  # noqa: E402
from sentinel_agora.v2.domain import deposit_rules as D  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import attachments as P  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402


class QuiSupprime(unittest.TestCase):

    def test_l_humain_supprime_tout_depot(self):
        for auteur in (None, 1, 2, 99):
            self.assertTrue(D.can_delete("interface", author_agent_id=auteur))

    def test_un_agent_supprime_le_sien_seulement(self):
        self.assertTrue(D.can_delete("agent", author_agent_id=7, caller_agent=7))
        self.assertFalse(D.can_delete("agent", author_agent_id=8, caller_agent=7))
        self.assertFalse(D.can_delete("agent", author_agent_id=1, caller_agent=7))  # the human
        self.assertFalse(D.can_delete("agent", author_agent_id=None, caller_agent=None))

    def test_porte_inconnue_refusee(self):
        self.assertFalse(D.can_delete("operateur", author_agent_id=1, caller_agent=1))

    def test_il_faut_participer(self):
        self.assertTrue(policy.can("supprimer_depot", {"participant"}))
        self.assertFalse(policy.can("supprimer_depot", {"agent"}))
        self.assertFalse(policy.can("supprimer_depot", {"operateur"}))

    def test_le_refus_est_explicite(self):
        for genre in D.KINDS:
            r = D.not_depositor_refusal(genre, 12, 88)
            self.assertIsInstance(r, RefusDomaine)
            self.assertEqual(r.status, 403)
            self.assertEqual(r.body["error"], "pas_deposant")
            self.assertIn("deposited itself", r.body["why"])
            self.assertTrue(r.body["what_to_do"])


class LigneDuFil(unittest.TestCase):

    def test_document_supprime(self):
        self.assertEqual(
            ev.texte("document", {"par": "humain", "qui": "Clara", "titre": "Plan", "supprime": True}),
            'Document "Plan" deleted by Clara')
        self.assertEqual(
            ev.texte("document", {"par": "agent", "qui": "a@b", "titre": "T", "supprime": True}),
            'Document "T" deleted by a@b')

    def test_le_depot_ne_change_pas(self):
        self.assertEqual(ev.texte("document", {"par": "agent", "qui": "a@b", "titre": "T"}),
                         'Document "T" deposited by a@b')

    def test_message_de_la_piece(self):
        self.assertEqual(D.attachment_reason(), "attachment deleted")

    def test_piece_supprimee_ne_se_lit_plus(self):
        p = {"thread_id": 3, "message_deleted_at": "2026-10-09T10:00:00Z"}
        self.assertEqual(P.decide_reading(p, thread_id=3), "retiree")
        self.assertIn("deleted", P.refusal_reading("retiree", thread_id=3, piece_id=1).body["why"])


class ContratDesRoutes(unittest.TestCase):
    """The DELETEs carry no body nor parameter: the connector sends no new field (a new field would
    go into a Pydantic model).
    """

    def test_aucun_corps_ni_requete(self):
        from sentinel_agora.v2.routes import documents, attachments
        vus = set()
        for module in (documents, attachments):
            for r in module.router.routes:
                if "DELETE" not in getattr(r, "methods", ()):
                    continue
                vus.add(r.path)
                self.assertEqual(r.dependant.body_params, [], r.path)
                self.assertEqual(r.dependant.query_params, [], r.path)
        self.assertEqual(vus, {
            "/api/v3/ui/threads/{thread_id}/documents/{document_id}",
            "/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}"})


if __name__ == "__main__":
    unittest.main()
