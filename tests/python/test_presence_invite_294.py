"""A guest's presence (domain/presence_invite), pure."""
import unittest

from sentinel_agora.v2.domain.guest_presence import presence
from sentinel_agora.v2.services import guest_presence as pi

NOW = "2026-11-20T17:00:00.000000Z"


class Presence(unittest.TestCase):
    def test_etats(self):
        self.assertEqual(presence(None, None, False, None, NOW)["etat"], "jamais")
        self.assertEqual(presence("2026-11-20T16:59:30.000000Z", None, True, 5, NOW)["etat"], "ecoute")
        self.assertEqual(presence("2026-11-20T16:59:30.000000Z", None, False, 5, NOW)["etat"], "actif")
        self.assertEqual(presence("2026-11-20T16:50:00.000000Z", None, False, 5, NOW)["etat"], "vu")
        p = presence("2026-11-20T16:00:00.000000Z", "2026-11-20T15:59:10.000000Z", False, 7, NOW)
        self.assertEqual((p["etat"], p["rythme_s"], p["depuis_s"], p["lu_jusqu"]), ("muet", 50, 3600, 7))

    def test_attentes(self):
        with pi.wait(9):
            with pi.wait(9):
                self.assertTrue(pi.is_listening(9))
            self.assertTrue(pi.is_listening(9))
        self.assertFalse(pi.is_listening(9))
