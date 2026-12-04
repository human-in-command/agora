"""Unit tests of the fast shutdown: when the service stops, long waits (connector stream,
machine actions) return control immediately instead of holding their 25 s, and uvicorn only
waits `arret.DELAI_GRACIEUX_S` for the rest. Neither server nor database: database accesses
are replaced by test doubles.

- the shutdown flag: once raised, the wait returns at once;
- the stream (`services/connector_delivery.attendre`): an already requested shutdown ends it at once
  (`timed_out`);
- the entry point: the signal raises the flag in addition to `should_exit`, and uvicorn's
  configuration bounds the graceful shutdown.

  /home/alice/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_arret_rapide.py
"""

import asyncio
import signal
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

# The package has an import cycle: import messages first, as the application assembler does
# (test_question_louis).
from sentinel_agora.v2.routes import messages as mroutes  # noqa: E402,F401 breaks the cycle
from sentinel_agora.v2 import shutdown  # noqa: E402
from sentinel_agora.v2 import __main__ as point_entree  # noqa: E402
from sentinel_agora.v2.services import connector_delivery  # noqa: E402


def _config(poll_interval=0.5):
    return SimpleNamespace(long_poll=SimpleNamespace(max_timeout=55, poll_interval=poll_interval),
                           pulse=SimpleNamespace(window_s=45))


async def _jamais_deconnecte():
    return False


def _d_un_seul_pas(test, coro):
    """Advances the coroutine by a single step and returns its value: it must finish without ever
    suspending, hence without sleeping or waiting for a timer (the order of events instead of a
    stopwatch).
    """
    try:
        coro.send(None)
    except StopIteration as fin:
        return fin.value
    coro.close()
    test.fail("elle s'est suspendue : elle aurait attendu au lieu de revenir aussitot")


class _Base(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        shutdown._reset()

    def tearDown(self):
        shutdown._reset()


class Drapeau(_Base):

    async def test_leve_l_attente_revient_aussitot(self):
        shutdown.ask()
        self.assertTrue(_d_un_seul_pas(self, shutdown.attendre(30)))

    def test_delai_gracieux_borne(self):
        self.assertGreater(shutdown.GRACEFUL_DELAY_S, 0)
        self.assertLessEqual(shutdown.GRACEFUL_DELAY_S, 5)


class FluxDuConnecteur(_Base):
    """The stream with neither session nor message: it would wait its whole duration."""

    def _doublures(self):
        async def vide(*a, **k):
            return None
        async def pages(*a, **k):
            return [], {}, set()
        async def sessions(*a, **k):
            return []
        return [mock.patch.object(connector_delivery.ldb, "sessions", sessions),
                mock.patch.object(connector_delivery.ldb, "claimed_since", mock.AsyncMock(return_value=[])),
                mock.patch.object(connector_delivery, "_read_pages", pages),
                mock.patch.object(connector_delivery.delivery, "set_waiting", vide)]

    def _attendre(self, attente):
        """The stream, advanced by a single step: it must return its response without having suspended."""
        for p in self._doublures():
            p.start()
            self.addCleanup(p.stop)
        return _d_un_seul_pas(self, connector_delivery.attendre(
            None, _config(), 5, "essai", {"attendre": attente, "sessions": []},
            _jamais_deconnecte, None))

    async def test_arret_deja_demande(self):
        shutdown.ask()
        r = self._attendre(25)
        self.assertTrue(r["timed_out"])


class PointEntree(_Base):
    async def test_uvicorn_seul_ne_leve_pas_le_drapeau(self):
        """The trap: during `serve()`, uvicorn sets ITS signal handler (`signal.signal`), over those of
        the loop. Its own does not know the flag.
        """
        serveur = point_entree.uvicorn.Server(point_entree._config_uvicorn(
            object(), SimpleNamespace(api=SimpleNamespace(host="127.0.0.1", port=1))))
        serveur.handle_exit(signal.SIGTERM, None)
        await asyncio.sleep(0)
        self.assertTrue(serveur.should_exit)
        self.assertFalse(shutdown.asked())

    async def test_le_gestionnaire_d_uvicorn_leve_le_drapeau(self):
        serveur = point_entree._Server(point_entree._config_uvicorn(
            object(), SimpleNamespace(api=SimpleNamespace(host="127.0.0.1", port=1))),
            asyncio.get_running_loop())
        serveur.handle_exit(signal.SIGTERM, None)
        await asyncio.sleep(0)
        self.assertTrue(serveur.should_exit)
        self.assertTrue(shutdown.asked())

    def test_le_signal_leve_le_drapeau(self):
        serveur = SimpleNamespace(should_exit=False)
        point_entree._stop(serveur)
        self.assertTrue(serveur.should_exit)
        self.assertTrue(shutdown.asked())

    def test_uvicorn_borne_l_arret_gracieux(self):
        cfg = point_entree._config_uvicorn(
            object(), SimpleNamespace(api=SimpleNamespace(host="127.0.0.1", port=1)))
        self.assertEqual(cfg.timeout_graceful_shutdown, shutdown.GRACEFUL_DELAY_S)


if __name__ == "__main__":
    unittest.main()
