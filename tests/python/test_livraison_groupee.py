"""Delivery reads once per turn what it re-read per session: whether a session has something to
read, whether it can be served, its out-of-scope threads, its listening teams (no more
muting).

Performance only: each decision is the former one, extracted into a pure function. Pure unit
tests: neither server, nor database, nor network.
"""

import unittest

from sentinel_agora.v2.db.delivery import inbox as B
from sentinel_agora.v2.db.threads import thread_scope as P
from sentinel_agora.v2.domain import availability as dd
from sentinel_agora.v2.domain import thread_scope as dp
from sentinel_agora.v2.services import connector_delivery as L

NOW = "2026-10-08T12:00:00.000000Z"
LOUIS, BOB = 1, 2


class ALire(unittest.TestCase):
    """A turn only reads a session's inbox if a message or an Ariane entry has appeared beyond its
    cursor: the inbox only returns `id > cursor`.
    """

    def test_rien_au_dela_du_curseur(self):
        self.assertFalse(L.to_read((50, 7), (50, 7)))

    def test_curseur_en_avance_sur_la_base(self):
        self.assertFalse(L.to_read((60, 9), (50, 7)))

    def test_un_message_au_dela(self):
        self.assertTrue(L.to_read((49, 7), (50, 7)))

    def test_une_entree_d_ariane_au_dela(self):
        self.assertTrue(L.to_read((50, 6), (50, 7)))


class Servable(unittest.TestCase):
    OK = {"ended_at": None, "livreur": "connecteur", "push_paused_at": None}

    def test_ouverte_revendiquee_sans_pause(self):
        self.assertTrue(L.servable(self.OK))

    def test_inconnue(self):
        self.assertFalse(L.servable(None))

    def test_close(self):
        self.assertFalse(L.servable({**self.OK, "ended_at": NOW}))

    def test_pas_revendiquee(self):
        self.assertFalse(L.servable({**self.OK, "livreur": None}))

    def test_en_pause(self):
        self.assertFalse(L.servable({**self.OK, "push_paused_at": NOW}))


class AServir(unittest.TestCase):
    """What a turn reads: to read AND servable, in the order of the request."""

    def test_selection(self):
        from sentinel_agora.v2.domain.connector_delivery import Claim
        claims = [Claim(s, 7, NOW, d, True, "vivant_inactif")
                  for s, d in ((1, (50, 7)), (2, (40, 7)), (3, (40, 7)), (4, (40, 7)))]
        ok = Servable.OK
        lignes = {2: ok, 3: {**ok, "push_paused_at": NOW}, 1: ok}   # 4: unknown
        self.assertEqual([p.session_id for p in L.to_serve(claims, (50, 7), lignes)], [2])


class RefusesParmi(unittest.TestCase):
    SCOPES = {10: dp.personal(LOUIS), 11: dp.personal(BOB), 12: dp.equipe(5)}
    AGENT = dp.Member(LOUIS, liaisons=frozenset({(5, 100)}))

    def test_fil_inconnu_jamais_refuse(self):
        self.assertEqual(P.refused_among([99], self.SCOPES, None), set())

    def test_agent_inconnu_refuse_partout(self):
        self.assertEqual(P.refused_among([10, 11, 12], self.SCOPES, None), {10, 11, 12})

    def test_personnel_d_autrui_refuse(self):
        m = dp.Member(LOUIS, session=101, liaisons=self.AGENT.liaisons)
        self.assertEqual(P.refused_among([10, 11, 12], self.SCOPES, m), {11, 12})

    def test_equipe_seulement_a_la_session_de_liaison(self):
        m = dp.Member(LOUIS, session=100, liaisons=self.AGENT.liaisons)
        self.assertEqual(P.refused_among([10, 11, 12], self.SCOPES, m), {11})


def _dispo(session, direction="listen", team=5, agent=7):
    return dd.Availability(id=session, agent_id=agent, team_id=team, direction=direction,
                          liaison_session_id=session)


class Contextes(unittest.TestCase):
    """The assembly, per session, of what the turn read once."""

    # Two sessions of the same agent 7 (100: liaison of team 5; 101: work), one of Bob (200,
    # agent 8).
    CLES = [(7, 100, 3), (7, 101, 8), (8, 200, 0)]
    PARTICIPATIONS = [{"agent_id": 7, "thread_id": 10}, {"agent_id": 7, "thread_id": 12},
                      {"agent_id": 8, "thread_id": 10}, {"agent_id": 8, "thread_id": 11}]
    # Ariane: (agent, thread, greatest entry id).
    ARIANE = [{"agent_id": 7, "thread_id": 11, "dernier": 5}]
    MEMBRES = {7: dp.Member(LOUIS, liaisons=frozenset({(5, 100)})), 8: dp.Member(BOB)}
    SCOPES = RefusesParmi.SCOPES

    def assembler(self, dispositions=()):
        return B.assemble_contexts(self.CLES, self.PARTICIPATIONS, self.ARIANE,
                                     self.MEMBRES, self.SCOPES,
                                     list(dispositions), NOW)

    def test_hors_portee_vu_depuis_chaque_session(self):
        c = self.assembler()
        self.assertEqual(c[100].excluded_ones, {11})        # Ariane of a thread of Bob, beyond 3
        self.assertEqual(c[101].excluded_ones, {12})        # not the liaison: the team thread
        self.assertEqual(c[200].excluded_ones, {10})

    def test_ariane_deja_passee_ne_compte_pas(self):
        # Session 101: Ariane cursor 8, the last entry of thread 11 is 5.
        self.assertNotIn(11, self.assembler()[101].excluded_ones)

    def test_agent_inconnu(self):
        c = B.assemble_contexts([(9, 300, 0)], [{"agent_id": 9, "thread_id": 10}], [],
                                  {}, self.SCOPES, [], NOW)
        self.assertEqual(c[300].excluded_ones, {10})
        self.assertIsNone(c[300].proprietaire)

    def test_equipes_a_l_ecoute_de_la_liaison(self):
        c = self.assembler([_dispo(100), _dispo(101, direction="open", team=6)])
        self.assertEqual(c[100].ecoute, frozenset({5}))
        self.assertEqual(c[101].ecoute, frozenset())
        self.assertEqual(c[200].ecoute, frozenset())

    def test_proprietaire(self):
        c = self.assembler()
        self.assertEqual((c[100].proprietaire, c[200].proprietaire), (LOUIS, BOB))


if __name__ == "__main__":
    unittest.main()
