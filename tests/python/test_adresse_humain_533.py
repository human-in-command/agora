"""The address of a human speaking through the interface is written `<name>@agora` everywhere on
output; the former machine form (`clara@sentinel`) is still accepted on input as an alias.
An agent address does not change. Pure tests: neither server nor database.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_adresse_humain_533.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import identity as di  # noqa: E402
from sentinel_agora.v2.domain.identity import Target, Identity  # noqa: E402
from sentinel_agora.v2.domain.session import Session  # noqa: E402
from sentinel_agora.v2.db import identities  # noqa: E402
from sentinel_agora.v2.services import machines  # noqa: E402


class Sortie(unittest.TestCase):

    def test_humain_a_agora(self):
        self.assertEqual(di.address("clara", "sentinel", "humain"), "clara@agora")

    def test_agent_inchange(self):
        self.assertEqual(di.address("lien-claude", "sentinel", "claude-code"),
                         "lien-claude@sentinel")
        self.assertEqual(di.address("nexus", "nexus", "application"), "nexus@nexus")

    def test_type_inconnu_inchange(self):
        self.assertEqual(di.address("x", "alien"), "x@alien")

    def test_identite_et_vue(self):
        i = Identity("clara", "sentinel", "humain")
        self.assertEqual(i.handle, "clara@agora")
        v = i.vue()
        self.assertEqual(v["handle"], "clara@agora")
        # no change of ownership: the row's machine stays its own
        self.assertEqual(v["machine"], "sentinel")

    def test_cible_reference(self):
        c = Target(Identity("clara", "sentinel", "humain"))
        self.assertEqual(c.reference, "clara@agora")
        self.assertEqual(c.vue()["handle"], "clara@agora")

    def test_garde_db(self):
        self.assertEqual(identities.handle("clara", "sentinel", identities.HUMAN_TYPE),
                         "clara@agora")
        self.assertEqual(identities.handle("lien-claude", "sentinel"), "lien-claude@sentinel")

    def test_session_d_agent_inchangee(self):
        s = Session.depuis_row({"id": 1, "agent_id": 2, "code": "abc", "role": None,
                                "name": "lien-claude", "machine": "sentinel",
                                "agent_type": "claude-code", "repo": "lien"})
        self.assertEqual(s.handle, "lien-claude@sentinel")


class Entree(unittest.TestCase):

    def test_nouvelle_forme(self):
        self.assertEqual(di.read_address("clara@agora"), ("clara", None, True))

    def test_alias_machine(self):
        self.assertEqual(di.read_address("clara@sentinel"), ("clara", "sentinel", False))

    def test_agent(self):
        self.assertEqual(di.read_address("lien-claude@sentinel"),
                         ("lien-claude", "sentinel", False))

    def test_nom_seul(self):
        self.assertEqual(di.read_address("clara"), ("clara", None, False))

    def test_espaces(self):
        self.assertEqual(di.read_address("  clara@agora "), ("clara", None, True))


class MachineReservee(unittest.TestCase):
    """`x@agora` must remain unambiguous: no machine is named `agora`."""

    def test_agora_refuse(self):
        self.assertFalse(machines.valid_name("agora"))

    def test_autres_acceptes(self):
        self.assertTrue(machines.valid_name("alien"))
        self.assertTrue(machines.valid_name("agora-2"))


if __name__ == "__main__":
    unittest.main()
