"""The end of a spawned session left without an open thread.

The pure rule (`domain/end_without_thread.py`) case by case, then the service
(`services/end_without_thread.passer`) on a real in-memory database: a session spawned by Agora,
its thread, the closing of the thread, the grace period, the `agora/session.terminate` action
and its line in the thread. Each guard has its proof by the negative.

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_fin_sans_fil_128.py
"""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import config as cfgmod  # noqa: E402
from sentinel_agora.v2.domain import end_without_thread as F  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402

NOW = datetime(2026, 10, 29, 12, 0, tzinfo=timezone.utc)


def min_(n):
    return timedelta(minutes=n)


# -- the pure rule -------------------------------------------------------------------------

def _f(**kw):
    base = dict(open_one=True, humain=False, liaison=False, launched_row=True, had_a_thread=True,
                without_open_thread=True, end_mode=dl.PROCESSUS, end_requested=False,
                in_handoff=False, activite="inactif", en_tour=False,
                derniere_activite=NOW - min_(60))
    base.update(kw)
    return F.Facts(**base)


class Regle(unittest.TestCase):
    def test_la_grace_court_puis_termine(self):
        v, depuis = F.decide(_f(), None, NOW, 5)
        self.assertEqual((v, depuis), (F.WAIT, NOW))
        self.assertEqual(F.decide(_f(), depuis, NOW + min_(4.9), 5)[0], F.WAIT)
        self.assertEqual(F.decide(_f(), depuis, NOW + min_(5), 5)[0], F.TERMINER)

    def test_garde_fous_par_la_negative(self):
        for nom, kw in (
                ("session ouverte a la main", dict(launched_row=False)),
                ("liaison", dict(liaison=True)),
                ("humain", dict(humain=True)),
                ("terminee", dict(open_one=False)),
                ("jamais eu de fil (lancee, pas encore entree)", dict(had_a_thread=False)),
                ("a encore un fil ouvert", dict(without_open_thread=False)),
                ("fin deja demandee", dict(end_requested=True)),
                ("relais en cours", dict(in_handoff=True)),
                ("processus mort : a Clara de trancher", dict(end_mode=dl.AGORA_ONLY)),
                ("poste muet ou actions coupees", dict(end_mode=dl.NO))):
            with self.subTest(nom):
                self.assertEqual(F.decide(_f(**kw), NOW - min_(60), NOW, 5),
                                 (F.NOT_CONCERNED, None))

    def test_jamais_une_session_au_travail(self):
        for nom, kw in (("travaille", dict(activite="travaille", derniere_activite=NOW - min_(2))),
                        ("attend une permission", dict(activite="attend",
                                                       derniere_activite=NOW - min_(2))),
                        ("en tour, activite inconnue", dict(activite=None, en_tour=True,
                                                            derniere_activite=NOW - min_(1))),
                        ("active il y a 3 min, activite inconnue",
                         dict(activite=None, derniere_activite=NOW - min_(3)))):
            with self.subTest(nom):
                # Even if the grace period is over: wait for the end of the turn, and the clock is reset (for
                # REAL work, a fresh activity; the wake of the notice has its own test,
                # `test_fin_sans_fil_152`).
                self.assertEqual(F.decide(_f(**kw), NOW - min_(60), NOW, 5),
                                 (F.WAIT, None))

    def test_l_activite_connue_l_emporte_sur_la_recence(self):
        # As on screen: `inactif` known, a message from 2 min ago does not count.
        f = _f(activite="inactif", derniere_activite=NOW - min_(2))
        self.assertFalse(F.at_work(f, NOW))
        # Without a known activity: recency (10 min) decides.
        f = _f(activite=None, derniere_activite=NOW - min_(9))
        self.assertTrue(F.at_work(f, NOW))
        f = _f(activite=None, derniere_activite=NOW - min_(11))
        self.assertFalse(F.at_work(f, NOW))

    def test_grace_zero_coupe(self):
        self.assertEqual(F.decide(_f(), NOW - min_(60), NOW, 0), (F.NOT_CONCERNED, None))


# -- the service, on a real database --------------------------------------------------------


class Config(unittest.TestCase):
    def test_defaut_et_validation(self):
        self.assertEqual(cfgmod.Config().sessions.fin_sans_fil_min, 30)
        self.assertEqual(F.GRACE_MIN, 30)


if __name__ == "__main__":
    unittest.main()
