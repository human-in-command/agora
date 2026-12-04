"""The `ref` address of a "For You" entry request is the one the resolver of
`POST /v2/ui/threads/{id}/participants` understands: `name@machine#code` for one's own agent,
`name#code` for someone else's (like `qui`); never a bare `#code` (« Aucune identite
declaree ne repond a : #zuduc »).

PURE test: neither server nor database.

    .venv/bin/python -m unittest discover -s tests/python -p test_demande_entree_ref.py
"""

import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.services.ui import join_request_view

NOW = datetime(2026, 10, 8, 15, 0, tzinfo=timezone.utc)
LIGNE = {"id": 7, "thread_id": 108, "thread_subject": "s", "name": "forge-demo-claude",
         "machine": "sentinel", "proprietaire": 1, "session_code": "zuduc",
         "session_role": "devops", "motif": "m", "created_at": NOW}


class RefDemandeEntree(unittest.TestCase):
    def test_agent_a_soi_adresse_complete(self):
        v = join_request_view(LIGNE, 1, NOW)
        self.assertEqual(v["ref"], "forge-demo-claude@sentinel#zuduc")

    def test_agent_d_autrui_sans_machine(self):
        v = join_request_view(LIGNE, 2, NOW)
        self.assertEqual(v["ref"], "forge-demo-claude#zuduc")
        self.assertNotIn("sentinel", v["ref"])

    def test_jamais_code_nu(self):
        for lecteur in (1, 2, None):
            self.assertFalse(join_request_view(LIGNE, lecteur, NOW)["ref"].startswith("#"))


if __name__ == "__main__":
    unittest.main()
