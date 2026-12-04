"""Unit tests of the human persona: the `agent` subcommand of the administration tool (identity
without a session, forever) and the Ariane thread filter (no entry towards a human: never
received, never acknowledged). Neither server, nor network, nor database.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_agent_humain.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import admin


class PremierUtilisateur(unittest.TestCase):
    """`admin utilisateur` on a fresh database creates the first user (platform admin, their
    organization, the default team), and only that one; a bootstrapped machine belongs to them.
    """

    def setUp(self):
        self.loop = asyncio.new_event_loop()
        self.addCleanup(self.loop.close)
        self.conf = SimpleNamespace(
            database=SimpleNamespace(path="/inutilise/agora.db"),
            agent_types={}, testing=SimpleNamespace(fake_clock=False))

    def test_login_invalide(self):
        self.assertEqual(self.loop.run_until_complete(
            admin.create_user(self.conf, "Clara!", None)), 2)


if __name__ == "__main__":
    unittest.main()
