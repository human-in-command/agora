"""The permission a session is waiting for shows in its thread as long as the blocking lasts
(`GET /v2/ui/threads/{id}/permissions`).

- the alert stays in the thread after « Vu » (which only removes it from "For You"), command
  included, and leaves when the session resumes;
- the request shows there with what is needed to answer through the existing door, and leaves
  once answered;
- only the thread's sessions, and only the reader's;
- the interface alone; an out-of-scope thread gives the 404 of a nonexistent thread.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_permission_fil_196.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.services import thread_permissions as fsvc  # noqa: E402


class PourLeFil(unittest.TestCase):
    def test_la_demande_remplace_l_alerte_de_sa_session(self):
        demandes = [{"id": 1, "session_id": 10, "depuis": "b"}]
        alertes = [{"id": 2, "session_id": 10, "depuis": "a"},
                   {"id": 3, "session_id": 11, "depuis": "a"},
                   {"id": 4, "session_id": 12, "depuis": "c"}]
        self.assertEqual([c["id"] for c in fsvc.for_thread(demandes, alertes, {10, 11})], [3, 1])
        self.assertEqual(fsvc.for_thread(demandes, alertes, set()), [])
        # Activity alone only comes for a session without a request or alert.
        activites = [{"id": "activite-10", "session_id": 10, "depuis": "a"},
                     {"id": "activite-13", "session_id": 13, "depuis": "0"}]
        self.assertEqual([c["id"] for c in fsvc.for_thread(demandes, alertes, {10, 11}, activites)],
                         ["activite-13", 3, 1])


if __name__ == "__main__":
    unittest.main()
