"""A block's wake-up goes to the last living successor.

The session that wrote the block handed off: the chain is followed (completed handoff) up to
the last session still open. Living author without a successor: itself, if it takes part in the
thread or if the agent takes part as a whole. Otherwise the former choice. Neither database
nor server.

    env -u AGORA_OFF -u AGORA_SESSION_ID -u AGORA_SESSION_CODE \\
        python -m unittest discover -s tests/python -p test_reveil_582.py
"""

import inspect
import unittest

from sentinel_agora.v2.db import handoffs as rdb
from sentinel_agora.v2.domain import decks as T
from sentinel_agora.v2.services import decks as st


class DerniereReleveVivante(unittest.TestCase):
    """`derniere_releve_vivante`: `(session, alive)` from the author towards its successors."""

    def test_chaine_de_plusieurs_relais(self):
        # The author and the first successor are closed; the last one is open.
        self.assertEqual(T.last_live_successor([(50, False), (60, False), (70, True)]), 70)
        # All open: the most recent of the chain.
        self.assertEqual(T.last_live_successor([(50, True), (60, True), (70, True)]), 70)
        # The last one is closed, a previous one still lives: that one.
        self.assertEqual(T.last_live_successor([(50, False), (60, True), (70, False)]), 60)

    def test_auteure_vivante_sans_relais(self):
        self.assertEqual(T.last_live_successor([(50, True)]), 50)

    def test_chaine_morte(self):
        self.assertIsNone(T.last_live_successor([(50, False), (60, False), (70, False)]))
        self.assertIsNone(T.last_live_successor([]))


class QuiReveiller(unittest.TestCase):
    """The chain takes precedence over another session of the same agent present in the thread."""

    def test_la_releve_pas_une_autre_session(self):
        # 52 (smallest id) also takes part: without the chain, it is the one we would wake. The living
        # successor is 70.
        chaine = [(50, False), (60, False), (70, True)]
        self.assertEqual(T.whom_to_wake(5, 50, 9, [52, 70], chaine), (5, 70))

    def test_auteure_vivante_sans_relais(self):
        self.assertEqual(T.whom_to_wake(5, 50, 9, [52, 50], [(50, True)]), (5, 50))

    def test_chaine_morte_agent_entier(self):
        # The agent takes part as a whole: the dead chain wakes it.
        self.assertEqual(
            T.whom_to_wake(5, 50, 9, [52, None], [(50, False), (60, False)]), (5, None))
        # It takes part as a whole: the living successor is targeted even if its session row is not in
        # the thread.
        self.assertEqual(
            T.whom_to_wake(5, 50, 9, [None], [(50, False), (70, True)]), (5, 70))

    def test_vivante_absente_du_fil(self):
        # Living successor or author, but not in `lignes`, and the agent does not take part as a whole:
        # it is not woken. Former fallback.
        self.assertEqual(
            T.whom_to_wake(5, 50, 9, [53, 52], [(50, False), (70, True)]), (5, 52))
        self.assertEqual(T.whom_to_wake(5, 50, 9, [53, 52], [(50, True)]), (5, 52))

    def test_chaine_vide_ou_morte_repli_session(self):
        # No living one, and no participation of the whole agent: `min(lignes)`, not the whole agent.
        self.assertEqual(
            T.whom_to_wake(5, 50, 9, [53, 52], [(50, False), (60, False)]), (5, 52))
        self.assertEqual(T.whom_to_wake(5, 50, 9, [53, 52], []), (5, 52))

    def test_auteur_parti_ou_lui_meme_personne(self):
        self.assertIsNone(T.whom_to_wake(5, 50, 5, [70], [(50, False), (70, True)]))
        self.assertIsNone(T.whom_to_wake(5, 50, 9, [], [(50, False), (70, True)]))


class Branchement(unittest.TestCase):
    """The gesture reads the chain in `relais` and passes it to the rule."""

    def test_la_chaine_se_lit_sur_les_relais_faits(self):
        src = inspect.getsource(rdb.done_chain)
        self.assertIn("state = 'fait'", src)
        self.assertIn("successor_session", src)
        self.assertIn("ended_at", src)

    def test_le_reveil_suit_cette_chaine(self):
        src = inspect.getsource(st._warn)
        self.assertIn("chaine_faite", src)
        self.assertIn("whom_to_wake", src)
        self.assertIn("_warn(", inspect.getsource(st._warn_author))
