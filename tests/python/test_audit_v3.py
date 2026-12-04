"""The connector stream no longer re-reads, at each turn, a session whose cursor is below the
greatest message without anything being due to it (verification V3, R1). It remembers, per
session and for the wait in progress, the maxima read before its last empty page; it only
re-reads it if those maxima have moved.

Performance only: the page of a re-read session is the same as before. Pure unit tests:
neither server, nor database, nor network.
"""

import unittest

from sentinel_agora.v2.domain.connector_delivery import Claim
from sentinel_agora.v2.services import connector_delivery as L

NOW = "2026-10-08T12:00:00.000000Z"


def _prise(sid, depart):
    return Claim(sid, 7, NOW, depart, True, "vivant_inactif")


class Relire(unittest.TestCase):
    """Re-read a session: an item beyond its cursor (`a_lire`) AND maxima that have moved since its
    last empty page.
    """

    def test_jamais_lue(self):
        self.assertTrue(L.relire((40, 7), (50, 7), None))

    def test_page_vide_aux_memes_maxima(self):
        self.assertFalse(L.relire((40, 7), (50, 7), (50, 7)))

    def test_un_message_de_plus(self):
        self.assertTrue(L.relire((40, 7), (51, 7), (50, 7)))

    def test_une_entree_d_ariane_de_plus(self):
        self.assertTrue(L.relire((40, 7), (50, 8), (50, 7)))

    def test_a_jour_jamais_relue(self):
        self.assertFalse(L.relire((50, 7), (50, 7), None))


class Candidates(unittest.TestCase):
    """The sessions a turn re-reads, in the order of the request."""

    PRISES = [_prise(1, (50, 7)), _prise(2, (40, 7)), _prise(3, (40, 7)), _prise(4, (45, 6))]

    def test_selection(self):
        vides = {2: (50, 7), 4: (49, 7)}
        self.assertEqual([p.session_id for p in L.candidates(self.PRISES, (50, 7), vides)],
                         [3, 4])

    def test_sans_memoire_comme_avant(self):
        self.assertEqual([p.session_id for p in L.candidates(self.PRISES, (50, 7), {})],
                         [2, 3, 4])


class Vides(unittest.TestCase):
    """The memory after a turn: a session read without returning anything remembers the maxima read
    BEFORE its read; a session that returned something forgets it; a session not read keeps what
    it had.
    """

    def test_lue_vide_retient_les_maxima(self):
        self.assertEqual(L.empties_after({}, [1, 2], {2}, (50, 7)), {1: (50, 7)})

    def test_non_lue_garde_sa_memoire(self):
        self.assertEqual(L.empties_after({3: (48, 7)}, [1], set(), (50, 7)),
                         {1: (50, 7), 3: (48, 7)})

    def test_pleine_oublie(self):
        self.assertEqual(L.empties_after({1: (48, 7)}, [1], {1}, (50, 7)), {})

    def test_ne_modifie_pas_l_entree(self):
        avant = {3: (48, 7)}
        L.empties_after(avant, [3], set(), (50, 7))
        self.assertEqual(avant, {3: (48, 7)})


class SessionDormante(unittest.TestCase):
    """Negative proof: a message addressed to a dormant session (cursor below, empty page) is read
    at the turn following its write.
    """

    def test_relue_au_tour_suivant(self):
        p = _prise(1, (40, 7))
        vides = {}
        lues = []
        # Turn 1: never read, read, empty.
        for maxima, page_pleine in (((50, 7), False), ((50, 7), False), ((50, 7), False),
                                    ((51, 7), True)):
            c = L.candidates([p], maxima, vides)
            lues.append(bool(c))
            vides = L.empties_after(vides, [x.session_id for x in c],
                                  {1} if (c and page_pleine) else set(), maxima)
        # Read at the first turn, skipped as long as nothing moves, re-read as soon as message 51
        # appears.
        self.assertEqual(lues, [True, False, False, True])


if __name__ == "__main__":
    unittest.main()
