"""A successor reads in read-only mode the closed threads of the session it replaces
(`lineage`); it does not enter them, nothing is written or delivered there; a third party
still cannot read. A free closed thread reopens without taking part in it (the
ask-to-enter / join / reopen loop).

In-memory database, without a server.

    .venv/bin/python -m unittest discover -s tests/python -p test_releve_lit_fils_fermes_155.py
"""

import unittest

from sentinel_agora.v2.actor import Actor
from sentinel_agora.v2.domain.thread_row import Thread
from sentinel_agora.v2.domain.thread_rules import decide_reopening


class FilLibreFerme(unittest.TestCase):
    def test_rouvrir_sans_participer_si_libre(self):
        t = Thread(id=9, type="ferme", state="ferme", closed_reason="froid")
        a = Actor("agent", 3, 5, "nexus@sentinel", None)
        data = decide_reopening(a, {"agent", "fil_libre"}, t, "suite")
        self.assertEqual(data["motif"], "suite")
        with self.assertRaises(Exception):  # by invitation: participant only
            decide_reopening(a, {"agent"}, t, "suite")


if __name__ == "__main__":
    unittest.main()
