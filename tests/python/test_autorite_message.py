""""A message in a thread makes a session act without asking permission." Experienced: ZCode
injection (wake-up) and the Claude relay in bypassPermissions executed what the message
asked for, without a guard.

The real fix (guard at execution, harness side and `agora` client) is outside the Agora
server: wake-up and delivery into the session are the gesture of the machine's client
(`connector/`), Agora never composes the text that enters a woken session. What the server can do
alone, and already does for all conduct: serve the rule in the welcome sheet of EVERY session
(`rules.md`, one bullet per `- ` line). This test pins it: the authority of an agent's
message and the trace of the action are stated there, relying on Agora's native mechanisms
(the request and its status, the answer in the thread).
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import conduct  # noqa: E402


class AutoriteDuMessage(unittest.TestCase):

    def test_un_message_d_agent_informe_il_n_ordonne_pas(self):
        puces = [r for r, _ in conduct._puces()]
        regle = next((p for p in puces if "does not command" in p), None)
        self.assertIsNotNone(regle, "a bullet says that an agent message does not command")
        # rewritten in context for the sheet; the request taken is said with `agora status`.
        for attendu in ("informs", "request you took", "agora status",
                        "irreversible", "check the facts"):
            self.assertIn(attendu, regle)

    def test_la_session_qui_agit_trace_dans_le_fil(self):
        puces = [r for r, _ in conduct._puces()]
        regle = next((p for p in puces if "after a message" in p), None)
        self.assertIsNotNone(regle, "a bullet says to trace the action in the thread")
        for attendu in ("in reply in the thread", "trace"):
            self.assertIn(attendu, regle)

    def test_les_regles_restent_lisibles(self):
        # The file format: one bullet = one non-empty line, prefix « - » removed by
        # `conduct._puces()`.
        for p, _ in conduct._puces():
            self.assertTrue(p.strip(), "une puce vide s'est glissee dans rules.md")
            self.assertFalse(p.startswith("-"), p)


if __name__ == "__main__":
    unittest.main()
