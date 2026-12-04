"""A spawn opens its closed thread.

PURE tests: the decision (`domain/lancement.fil_neuf`) and the opening text. Neither
database, nor server. The ordinary `participants_insuffisants` guard would refuse this thread
(a single participant at creation); it does not apply: the spawned session is the second
participant, at its declaration. No invited member, no automatic spawn.
"""

import unittest

from pydantic import ValidationError

from sentinel_agora.v2.domain import conduct, events, launch as dl
from sentinel_agora.v2.domain.refus import RefusDomaine
from sentinel_agora.v2.routes.machines import LaunchThreadNewIn, LaunchIn


class FilNeuf(unittest.TestCase):
    def test_sujet_et_but(self):
        f = dl.thread_new("  Lot 602  ", "  livrer le fil  ")
        self.assertEqual(f.sujet, "Lot 602")
        self.assertEqual(f.but, "livrer le fil")
        self.assertEqual(f.type_, "ferme")

    def test_sans_but(self):
        f = dl.thread_new("Lot 602", "   ")
        self.assertIsNone(f.but)
        self.assertIsNone(dl.thread_new("Lot 602").but)

    def test_sujet_trop_court(self):
        with self.assertRaises(RefusDomaine) as cm:
            dl.thread_new("ab")
        self.assertEqual(cm.exception.body["error"], "champ_invalide")

    def test_but_trop_long(self):
        with self.assertRaises(RefusDomaine) as cm:
            dl.thread_new("Lot 602", "x" * 301)
        self.assertEqual(cm.exception.body["error"], "champ_invalide")

    def test_pas_d_autre_session_ni_de_lancement_d_office(self):
        f = dl.thread_new("Lot 602")
        self.assertEqual(f.membres, ())
        self.assertFalse(f.lancer_d_office)

    def test_la_garde_ordinaire_refuserait(self):
        """A single participant at creation: `enough_participants` says no. `fil_neuf` does not raise
        `participants_insuffisants`.
        """
        f = dl.thread_new("Lot 602")
        createur = (7, 9)
        self.assertFalse(conduct.enough_participants(createur, f.membres))

    def test_ouverture(self):
        data = dl.launch_opening_data("a@s")
        self.assertEqual(events.texte("ouverture", data),
                         "Thread opened by a@s to spawn a session")
        self.assertNotIn("avec", data)


class Route(unittest.TestCase):
    def test_corps(self):
        b = LaunchThreadNewIn(machine="sentinel", tool="cursor-agent", repository="ws", role="r",
                            new_thread={"subject": "Lot 602", "goal": "livrer"})
        d = b.model_dump()
        self.assertEqual(d["new_thread"], {"subject": "Lot 602", "goal": "livrer"})
        self.assertIsNone(d["mode"])

    def test_l_ancienne_route_refuse_le_champ(self):
        with self.assertRaises(ValidationError):
            LaunchIn(machine="s", tool="o", repository="d", role="r",
                     new_thread={"subject": "Lot 602"})


if __name__ == "__main__":
    unittest.main()
