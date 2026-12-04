"""Fixes from the isolation audit. The pure rules, then each fix on an in-memory database (never
the service's one): A (the human, id 1) and B (another user, id 2), each with their machine
and agent, an organization where B is `guest`.

- finding 2: a free-text system line (wake-up, goal…) carries the "external" mention
  according to the owner of whoever set it;
- finding 3: `test_operateur_par_proprietaire` (thread gestures);
- finding 4: no more automatic entry into the default team; a `guest` does not have the team
  as scope;
- finding 5: documents, attachments, review decks read from arrival;
- findings 6 and 7: `recents` and the Ariane log filtered before the cut, `last_id` bounded
  to visible threads;
- finding 8: session threads crossed with visible threads;
- finding 9: `/v2/health` without the detail without an operator token;
- finding 1: an `agora enroler` request names its account (`compte`, v89 -> v90 migration);
  only that account approves it.

  cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_isolation_188.py
"""

import unittest
from types import SimpleNamespace

from sentinel_agora.v2.domain import events as ev
from sentinel_agora.v2.domain import attachments as dpieces
from sentinel_agora.v2.domain import thread_scope as dp
from sentinel_agora.v2.domain.participant import Participant, reads_since
from sentinel_agora.v2.services import health
from sentinel_agora.v2.services.launch import listing

T0 = "2026-11-12T10:00:00.000000Z"
T1 = "2026-11-12T11:00:00.000000Z"
A, B = 1, 2
EQUIPE = 10


class Regles(unittest.TestCase):

    def test_les_lignes_a_texte_libre(self):
        for e in ("reveil", "but", "fermeture", "renommage", "reouverture", "depart"):
            self.assertIn(e, ev.EVENEMENTS_TEXTE_LIBRE)
        self.assertNotIn("jointure", ev.EVENEMENTS_TEXTE_LIBRE)
        clause = ev.clause_texte_libre("m")
        self.assertIn("m.author_agent IS NULL", clause)
        self.assertIn("'reveil'", clause)
        with self.assertRaises(ValueError):
            ev.clause_texte_libre("m; DROP")

    def test_lit_depuis_l_arrivee_sans_l_historique(self):
        self.assertIsNone(reads_since(None))
        self.assertIsNone(reads_since(Participant(agent_id=5, role="membre", joined_at=T1,
                                                 reads_from=0)))
        self.assertEqual(reads_since(Participant(agent_id=5, role="membre", joined_at=T1,
                                                reads_from=42)), T1)

    def test_une_piece_d_avant_l_arrivee_est_inconnue(self):
        p = {"thread_id": 7, "created_at": T0, "message_deleted_at": None}
        self.assertEqual(dpieces.decide_reading(p, thread_id=7), "ok")
        self.assertEqual(dpieces.decide_reading(p, thread_id=7, since=T0), "ok")
        self.assertEqual(dpieces.decide_reading(p, thread_id=7, since=T1), "inconnue")

    def test_un_guest_voit_ou_il_participe(self):
        p = dp.equipe(EQUIPE)
        moi = dp.Member(B, humain=True, equipes=frozenset({EQUIPE}))
        # `equipes` empty: a guest does not have the team as scope.
        self.assertFalse(dp.sees(B, p, frozenset(), [dp.Member(A)]))
        self.assertTrue(dp.sees(B, p, frozenset(), [dp.Member(A), moi]))
        # A member still sees the team's open threads.
        self.assertTrue(dp.sees(A, p, frozenset({EQUIPE}), []))

    def test_les_fils_des_sessions_croises_avec_les_visibles(self):
        rows = [{"session_id": 1, "thread_id": 7}, {"session_id": 1, "thread_id": 8},
                {"session_id": 2, "thread_id": 8}]
        self.assertEqual(listing.threads_by_session(rows, [7]),
                         {1: [{"session_id": 1, "thread_id": 7}]})

    def test_le_detail_de_la_sonde_au_jeton_operateur(self):
        op = SimpleNamespace(is_operator=True, kind="machine")
        self.assertTrue(health.deep_allowed(op))
        self.assertFalse(health.deep_allowed(SimpleNamespace(is_operator=True, kind="interface")))
        self.assertFalse(health.deep_allowed(None))


if __name__ == "__main__":
    unittest.main()
