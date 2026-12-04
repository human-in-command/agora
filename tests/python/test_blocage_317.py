"""Delivery blocking, pure rules (neither database nor application)."""

import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.domain import connector_delivery as dl
from sentinel_agora.v2.domain import pulse

MAINTENANT = datetime(2026, 11, 27, 12, 0, tzinfo=timezone.utc)
LIGNE = {"machine_id": 1, "ended_at": None, "livreur": "connecteur", "agent_id": 3,
         "started_at": "x", "inbox_msg_cursor": 0, "inbox_bc_cursor": 0,
         "livraison_bloquee": None}


class Blocage317(unittest.TestCase):
    def test_dit_au_flux(self):
        blocked_one = {**LIGNE, "livraison_bloquee": "hors dépôt git"}
        self.assertIsNone(dl.blockage_reported({}, blocked_one))               # older connector
        self.assertIsNone(dl.blockage_reported({"bloque": ""}, LIGNE))     # nothing to write
        self.assertIsNone(dl.blockage_reported({"bloque": "hors dépôt git"}, blocked_one))
        self.assertEqual(dl.blockage_reported({"bloque": "hors dépôt git"}, LIGNE), "hors dépôt git")
        self.assertEqual(dl.blockage_reported({"bloque": ""}, blocked_one), "")

    def test_servie_mais_pas_recue(self):
        def blocked_one(demande, ligne):
            claims, _ = dl.sort_stream([{"session_id": 7, **demande}], {7: ligne}, 1, None)
            return claims[0].blocked_row
        ligne = {**LIGNE, "livraison_bloquee": "r"}
        self.assertTrue(blocked_one({"bloque": "r"}, LIGNE))
        self.assertTrue(blocked_one({}, ligne))
        self.assertFalse(blocked_one({"bloque": ""}, ligne))

    def test_pas_a_l_ecoute(self):
        ligne = {"last_pulse_at": MAINTENANT, "livraison_bloquee": "r"}
        self.assertEqual(pulse.session_state(MAINTENANT, ligne, 45), pulse.UNREACHABLE)
        self.assertEqual(pulse.session_state(MAINTENANT, {**ligne, "livraison_bloquee": None}, 45),
                         pulse.AT_LISTENING)
        self.assertIn("livraison bloquee (r)",
                      pulse.recipient_line(pulse.UNREACHABLE, MAINTENANT, blocked_one="r"))
        self.assertEqual(pulse.blockage_view(ligne), {"raison": "r", "depuis": None})
        self.assertIsNone(pulse.blockage_view({**ligne, "ended_at": "x"}))


if __name__ == "__main__":
    unittest.main()
