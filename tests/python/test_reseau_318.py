"""In the Network view, the human is only linked to the threads where they are still a member:
their writes in a thread they left stay in the thread, without a line to them; a gateway guest
remains linked to its thread.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_reseau_318.py
"""

import unittest

from sentinel_agora.v2.services.network_view import linked_human

HUMAIN, AUTRE = 11, 12
MEMBRE = {(HUMAIN, 500)}


class RelieHumain(unittest.TestCase):
    def test_membre(self):
        self.assertTrue(linked_human(HUMAIN, 500, set(), MEMBRE))

    def test_fil_quitte(self):
        self.assertFalse(linked_human(HUMAIN, 501, set(), MEMBRE))

    def test_humain_sans_adhesion_nulle_part(self):
        self.assertFalse(linked_human(AUTRE, 500, set(), MEMBRE))

    def test_invite_toujours_relie_a_son_fil(self):
        self.assertTrue(linked_human(AUTRE, 501, {AUTRE}, MEMBRE))


if __name__ == "__main__":
    unittest.main()
