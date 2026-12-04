"""Threads where a session remains alone. The user's decision: a light reminder to the session
left alone after a session ends, and the handoff no longer writes its return into a thread
where the old one was alone. Pure rules (`domain/sole_thread.py`, `domain/relais.consigne`) and
the session-end service with mocks. Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_fils_seuls_83.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import sole_thread as S  # noqa: E402
from sentinel_agora.v2.domain import handoffs as R  # noqa: E402
from sentinel_agora.v2.domain.participant import Participant  # noqa: E402
from sentinel_agora.v2.presentation.breadcrumbs import ARIANE_LINE_MAX  # noqa: E402
from sentinel_agora.v2.services.thread_actions import composition  # noqa: E402


def _p(agent_id, session_id=None, agent_type="ia", fin=None):
    return Participant(agent_id=agent_id, role="membre", session_id=session_id,
                       agent_type=agent_type, session_ended_at=fin)


class Seule(unittest.TestCase):
    def test_seule_dans_le_fil(self):
        self.assertTrue(S.alone([_p(3, 698)], 3, 698))

    def test_negatif_un_autre_present(self):
        for autres in ([_p(15, agent_type="humain")], [_p(4, 12)], [_p(3, 699)], [_p(3)]):
            with self.subTest(autres=autres[0]):
                self.assertFalse(S.alone([_p(3, 698), *autres], 3, 698))

    def test_negatif_fil_vide(self):
        self.assertFalse(S.alone([], 3, 698))


class RestanteSeule(unittest.TestCase):
    def test_une_session_ouverte(self):
        p = _p(3, 698)
        self.assertIs(S.remaining_alone([p]), p)

    def test_negatif(self):
        for cas in ([], [_p(3, 698), _p(4, 12)], [_p(15, agent_type="humain")], [_p(3)],
                    [_p(3, 698, fin="2026-10-22T12:00:00Z")]):
            with self.subTest(cas=cas):
                self.assertIsNone(S.remaining_alone(cas))


class Ligne(unittest.TestCase):
    def test_rappel_borne_et_sans_obligation(self):
        for sujet in ("TK-1079 SearXNG", "x" * 400):
            with self.subTest(sujet=sujet[:10]):
                l = S.sole_line(523, sujet)
                self.assertLessEqual(len(l), ARIANE_LINE_MAX)
                self.assertIn("#523", l)
                self.assertIn("agora fermer 523", l)
                self.assertIn("sinon garde-le", l)


class Consigne(unittest.TestCase):
    def _c(self, thread_rows):
        return R.consigne(requester="clara", old_session="sentinel#devops", handoff_note="P",
                          thread_rows=thread_rows)

    def test_retour_seulement_dans_les_fils_partages(self):
        c = self._c([{"id": 98, "sujet": "Cycle"}, {"id": 523, "sujet": "TK-1079", "seul": True},
                     {"id": 545, "sujet": "TK-940", "seul": True}])
        self.assertIn("écris dans chacun de ces fils (#98)", c)
        self.assertIn("agora ecrire 98", c)
        self.assertIn("seule (#523, #545)", c)
        self.assertIn("n'écris pas cette ligne", c)
        self.assertIn("garde ceux dont tu as encore besoin", c)

    def test_sans_fil_seul_inchange(self):
        c = self._c([{"id": 98, "sujet": "Cycle"}, {"id": 99, "sujet": "Autre"}])
        self.assertIn("écris dans chacun de ces fils, une fois", c)
        self.assertNotIn("n'écris pas", c)

    def test_tous_seuls_le_retour_va_partout(self):
        """Agora needs a message to know that the successor has come back."""
        c = self._c([{"id": 523, "sujet": "TK-1079", "seul": True}])
        self.assertIn("écris dans chacun de ces fils, une fois", c)
        self.assertIn("agora ecrire 523", c)
        self.assertNotIn("n'écris pas", c)


class FinDeSession(unittest.TestCase):
    """`fin_de_sessions`: after the removal, the session left alone in an open thread receives the
    reminder; nobody else, and nothing in a closed thread.
    """

    def _run(self, etat, restants):
        t = SimpleNamespace(id=523, state=etat, subject="TK-1079 SearXNG")
        emit = AsyncMock()
        with patch.object(composition.tdb, "session_level_threads", AsyncMock(return_value=[523])), \
                patch.object(composition.tdb, "get", AsyncMock(return_value=t)), \
                patch.object(composition, "_leave_ended_session",
                             AsyncMock(return_value={"thread_id": 523})), \
                patch.object(composition.tdb, "participants", AsyncMock(return_value=restants)), \
                patch.object(composition.delivery, "emit", emit):
            asyncio.run(composition.end_of_sessions(None, [716]))
        return emit

    def test_rappel_a_la_session_restee_seule(self):
        emit = self._run("ouvert", [_p(3, 736)])
        emit.assert_awaited_once()
        dest, tid, kind, ligne = emit.await_args.args[1:5]
        self.assertEqual((dest, tid, kind), ([(3, 736)], 523, "signal"))
        self.assertIn("agora fermer 523", ligne)

    def test_negatif_pas_seule_ou_fil_ferme(self):
        self.assertFalse(self._run("ouvert", [_p(3, 736), _p(15, agent_type="humain")]).await_count)
        self.assertFalse(self._run("ferme", [_p(3, 736)]).await_count)


if __name__ == "__main__":
    unittest.main()
