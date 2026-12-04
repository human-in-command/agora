"""Follow-up for the front: the departure shows in "For You" and in the thread list. PURE unit
tests: neither database nor server.

- a "For You" excerpt carries `event`, `event_data` and `auteur_repo`
  (`services.ui.extrait_vue`); a departure enters it, named by the leaver; the repository of
  someone else's author is withheld;
- a thread's `dernier_depart: {qui, raison, le}` (`domain.leave.dernier_depart`), None
  without a departure;
- the grouped queries: departures enter the excerpts, the last departure is read for the
  whole page in one query (SQL text, without database).
"""

import inspect
import json
import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.db.messages import messages as mm
from sentinel_agora.v2.domain import leave as dq
from sentinel_agora.v2.services import ui

NOW = datetime(2026, 10, 9, 21, 0, tzinfo=timezone.utc)
QUI = {"handle": "forge-locale-claude@sentinel", "nom": "forge-locale-claude@sentinel#Forge",
       "role": "Forge", "code": "qigof", "repo": "forge-locale", "color_slot": 3}
DATA = {"par": "agent", "qui": QUI, "raison": "ma part est faite", "auto": False}


def _ligne(**extra):
    base = {"id": 9192, "created_at": "2026-10-09T20:30:00Z", "summary": None,
            "content": "un message", "author_name": "forge-locale-claude",
            "author_type": "claude-code", "author_machine": "sentinel", "author_agent": 7,
            "author_repo": "forge-locale", "event": None, "event_data": None}
    base.update(extra)
    return base


class Extrait(unittest.TestCase):

    def test_message_ordinaire(self):
        e = ui.excerpt_view(_ligne(), 1, 1, {"auteur_session_code": "qigof"})
        self.assertEqual(e["auteur"], "forge-locale-claude@sentinel")
        self.assertEqual(e["auteur_repo"], "forge-locale")
        self.assertIsNone(e["event"])
        self.assertIsNone(e["event_data"])
        self.assertEqual(e["extrait"], "un message")
        # the absolute timestamp, the age is read on the client side.
        self.assertEqual(e["created_at"], "2026-10-09T20:30:00Z")
        self.assertNotIn("age_min", e)
        self.assertEqual(e["auteur_session_code"], "qigof")

    def test_depart(self):
        ligne = _ligne(content="forge-locale-claude@sentinel#Forge a quitté le fil — raison : "
                               "ma part est faite", event="depart",
                       event_data=json.dumps(DATA))
        e = ui.excerpt_view(ligne, 1, 1, {})
        self.assertEqual(e["event"], "depart")
        self.assertEqual(e["event_data"], DATA)
        self.assertTrue(e["extrait"].endswith("raison : ma part est faite"))
        # The leaver names the line (a system line has no author session).
        self.assertEqual((e["auteur_session_code"], e["auteur_session_role"]), ("qigof", "Forge"))

    def test_auteur_d_autrui_sans_depot(self):
        e = ui.excerpt_view(_ligne(), 2, 1, {})
        self.assertEqual(e["auteur"], "forge-locale-claude")
        self.assertIsNone(e["auteur_repo"])

    def test_requete_des_extraits(self):
        src = inspect.getsource(mm.threads_extracts)
        self.assertIn("event = 'depart'", src)
        self.assertIn("caused_by_agent", src)
        self.assertIn("event_data", src)
        self.assertIn("a.repo", src)


class DernierDepart(unittest.TestCase):

    def test_forme(self):
        d = dq.last_departure(json.dumps(DATA), "2026-10-09T20:30:00Z")
        self.assertEqual(d, {"qui": QUI, "raison": "ma part est faite",
                             "le": "2026-10-09T20:30:00Z"})

    def test_sans_depart(self):
        self.assertIsNone(dq.last_departure(None, None))

    def test_une_requete_pour_la_page(self):
        src = inspect.getsource(mm.last_departures)
        self.assertIn("event = 'depart'", src)
        self.assertIn("PARTITION BY", src)
        self.assertIn("IN (", src)


if __name__ == "__main__":
    unittest.main()
