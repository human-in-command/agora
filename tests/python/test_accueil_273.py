"""A newcomer can write as soon as they arrive. Pure rules only (the owner's rule: no test that
opens a database).

- G1: on arrival, « Général » for every role except `guest`, then the invitation's team;
- B1: the interface's machine (`agora`) is never listed, and its name remains reserved
  against enrollments.

cd ~/projects/perso/agora && PYTHONPATH=tests/python .venv/bin/python -m unittest test_accueil_273
"""

import unittest

from sentinel_agora.v2.db import machines
from sentinel_agora.v2.domain.people import teams_on_arrival

GENERAL, EQUIPE = 1, 7


class EquipesALArrivee(unittest.TestCase):

    def test_un_membre_entre_dans_general_et_dans_l_equipe_de_l_invitation(self):
        for role in ("owner", "admin", "member"):
            self.assertEqual(teams_on_arrival(role, GENERAL, EQUIPE), [GENERAL, EQUIPE])
            self.assertEqual(teams_on_arrival(role, GENERAL, None), [GENERAL])

    def test_un_guest_n_entre_que_dans_l_equipe_de_l_invitation(self):
        self.assertEqual(teams_on_arrival("guest", GENERAL, EQUIPE), [EQUIPE])
        self.assertEqual(teams_on_arrival("guest", GENERAL, None), [])

    def test_l_invitation_qui_nomme_general_ne_le_double_pas(self):
        self.assertEqual(teams_on_arrival("member", GENERAL, GENERAL), [GENERAL])


class MachineDeLInterface(unittest.TestCase):

    def test_jamais_listee(self):
        self.assertIn("m.interface = 0", machines.list_filter(False))
        self.assertIn("m.interface = 0", machines.list_filter(True))

    def test_son_nom_reste_reserve(self):
        self.assertIsNone(machines.RE_MACHINE.match(machines.INTERFACE_MACHINE))


if __name__ == "__main__":
    unittest.main()
