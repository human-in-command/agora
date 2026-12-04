"""A tool disconnected on a machine.

The connector states the status at each heartbeat: an outage opens ONE "For You" card for the
machine's owner (even repeated, even after a round trip for the same outage), closes it on
return; `inconnu` changes nothing; during the outage, the tool's sessions on that machine are
`injoignable` in the pulse and in the response to a write, with the reason.

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_connexion_outil_207.py
"""

import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2 import clock
from sentinel_agora.v2.domain import tool_connection as dco
from sentinel_agora.v2.domain import pulse

NOW = datetime(2026, 11, 13, 1, 0, tzinfo=timezone.utc)
DEPUIS = "2026-11-12T23:21:38.932Z"   # 00:21 in Paris


class Pur(unittest.TestCase):
    def test_textes(self):
        self.assertEqual(dco.text_value("claude-code", "sentinel", DEPUIS, NOW),
                         "Claude Code déconnecté sur sentinel depuis 00h21")
        self.assertEqual(dco.card_sentence("claude-code", "sentinel", DEPUIS, 2, NOW),
                         "Claude Code est déconnecté sur sentinel depuis 00h21 ; 2 messages attendent")
        self.assertEqual(dco.hour_text(DEPUIS, NOW + timedelta(days=1)), "le 13/11 à 00h21")
        self.assertIn("injoignable : Claude Code déconnecté sur sentinel", pulse.recipient_line(
            pulse.UNREACHABLE, NOW, disconnection=dco.text_value("claude-code", "sentinel", DEPUIS, NOW)))

    def test_le_depuis_ne_fait_que_reculer(self):
        p = dco.parametres("claude-code", {"depuis": DEPUIS})
        self.assertEqual(dco.parametres("claude-code", {"depuis": "2026-11-13T00:00:00.000Z"}, p)
                         ["depuis"], DEPUIS)
        self.assertEqual(dco.parametres("claude-code", {"depuis": "2026-11-12T20:00:00.000Z"}, p)
                         ["depuis"], "2026-11-12T20:00:00.000Z")

    def test_etat_deconnecte_prime_sur_le_pouls(self):
        row = {"last_pulse_at": clock.format_dt(NOW), "deconnexion": "x"}
        self.assertEqual(pulse.session_state(NOW, row, 45), pulse.UNREACHABLE)
        self.assertEqual(pulse.session_state(NOW, {**row, "deconnexion": None}, 45),
                         pulse.AT_LISTENING)


if __name__ == "__main__":
    unittest.main()
