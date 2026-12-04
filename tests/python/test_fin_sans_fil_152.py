"""Ending impossible and notice looping.

A claude-code session served by resumptions (`claude --resume`: its `--bg` job is dead)
could no longer be terminated (`claude stop` fails without a job) and the notice woke it in a
loop: its Ariane signal went through the wake-up, the wake-up's turn made it "working",
`decider` reset the clock, the period was reborn at each return to calm (62 notices in 11
hours, a cadence of 11 min = ACTIVE_MIN + the sweep).

Here: the pure rule (the wake of the notice does not reset the clock, later work does), the
service (the sequence notice, turn, calm, grace period elapsed notifies only once; a failed
end does not restart the notice cycle, it is asked again), and the pulse (the requested or
failed end of an open session can be read).

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_fin_sans_fil_152.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import clock  # noqa: E402
from sentinel_agora.v2.domain import end_without_thread as F  # noqa: E402
from sentinel_agora.v2.services.sessions.pulse import end_view  # noqa: E402

from test_fin_sans_fil_128 import NOW, _f, min_  # noqa: E402


# -- the pure rule: the wake of the notice -------------------------------


class Sillage(unittest.TestCase):
    """The sequence measured on session 1095: notice, wake-up turn, calm, and the grace period that
    elapses anyway.
    """

    def test_le_tour_du_preavis_ne_remet_pas_l_horloge_a_zero(self):
        # T0: no thread, calm, unknown activity (a dead conversation served by resumptions has no
        # declared state): the period is born.
        v, depuis = F.decide(_f(activite=None), None, NOW, 30)
        self.assertEqual((v, depuis), (F.WAIT, NOW))
        # The notice wakes: the turn leaves a fresh activity within the active window that follows the
        # notice; the clock RUNS anyway.
        tour = _f(activite=None, en_tour=True, derniere_activite=NOW + min_(1))
        for m in (2, 5, 9):
            self.assertEqual(F.decide(tour, depuis, NOW + min_(m), 30),
                             (F.WAIT, NOW))
        # Calm returns (the activity ages beyond ACTIVE_MIN): the period is still the same, no
        # rebirth, no second notice, and the grace period elapses at 30 min as promised.
        calme = _f(activite=None, derniere_activite=NOW + min_(1))
        self.assertEqual(F.decide(calme, depuis, NOW + min_(29), 30), (F.WAIT, NOW))
        self.assertEqual(F.decide(calme, depuis, NOW + min_(30), 30), (F.TERMINER, NOW))

    def test_un_vrai_travail_au_dela_du_sillage_remet_l_horloge_a_zero(self):
        # An activity LATER than the active window following the notice (real work still advances):
        # the clock is reset.
        v, depuis = F.decide(_f(activite=None), None, NOW, 30)
        travail = _f(activite=None, en_tour=True, derniere_activite=NOW + min_(20))
        self.assertEqual(F.decide(travail, depuis, NOW + min_(21), 30), (F.WAIT, None))
        # At the following calm, the period is reborn, notice included.
        calme = _f(activite=None, derniere_activite=NOW + min_(20))
        self.assertEqual(F.decide(calme, None, NOW + min_(32), 30), (F.WAIT, NOW + min_(32)))

    def test_le_sillage_se_juge_a_l_horodatage_pas_au_passage(self):
        # The wake-up turn can arrive late (machine woken late): its activity is dated within the
        # window, it does not reset the clock even if the sweep sees it much later.
        v, depuis = F.decide(_f(activite=None), None, NOW, 30)
        tour = _f(activite=None, en_tour=True, derniere_activite=NOW + min_(9))
        self.assertEqual(F.decide(tour, depuis, NOW + min_(40), 30), (F.WAIT, NOW))

    def test_au_travail_sans_horodatage_l_horloge_court(self):
        # Without an activity timestamp, nothing resets without proof of later work, but never
        # TERMINATE while working.
        v, depuis = F.decide(_f(activite=None), None, NOW, 30)
        f = _f(activite="travaille", derniere_activite=None)
        self.assertEqual(F.decide(f, depuis, NOW + min_(40), 30), (F.WAIT, NOW))

    def test_l_activite_connue_inactif_garde_la_grace_droite(self):
        # Sessions with a living job (the case of the 9 "Dev SM"): their connector declares
        # `inactif`; never working, the grace period runs straight, even with a very fresh
        # measurement from the brief passage of the notice in the live channel.
        f = _f(activite="inactif", derniere_activite=NOW + min_(1), en_tour=False)
        v, depuis = F.decide(f, NOW, NOW + min_(29), 30)
        self.assertEqual((v, depuis), (F.WAIT, NOW))
        self.assertEqual(F.decide(f, NOW, NOW + min_(30), 30)[0], F.TERMINER)


# -- the notice no longer wakes itself in a loop (service) ------------------


# -- the pulse: the requested end of an open session can be read -------------


class FinVue(unittest.TestCase):
    """The pure view: what the pulse shows of an end."""

    class _A:
        def __init__(self, etat, fini_le=None, demande_le="2026-11-03T12:00:00Z", detail=None):
            self.id = 4242
            self.etat = etat
            self.fini_le = fini_le
            self.demande_le = demande_le
            self.resultat = {"detail": detail} if detail else None

    def test_aucune_fin(self):
        self.assertIsNone(end_view(None, NOW))

    def test_fin_ouverte(self):
        for etat in ("demandee", "en_cours"):
            with self.subTest(etat):
                self.assertEqual(end_view(self._A(etat), NOW),
                                 {"action": 4242, "etat": etat, "le": "2026-11-03T12:00:00Z"})

    def test_fin_echouee_recente(self):
        a = self._A("echouee", fini_le="2026-11-03T12:53:03Z",
                    detail="claude stop ac049fc2 : couldn't confirm…")
        self.assertEqual(end_view(a, clock.parse("2026-11-03T18:00:00Z")),
                         {"action": 4242, "etat": "echouee", "le": "2026-11-03T12:53:03Z",
                          "raison": "claude stop ac049fc2 : couldn't confirm…"})

    def test_fin_echouee_vieille_tait(self):
        a = self._A("echouee", fini_le="2026-11-01T12:53:03Z")
        self.assertIsNone(end_view(a, clock.parse("2026-11-03T18:00:00Z")))

    def test_fin_faite_tait(self):
        self.assertIsNone(end_view(self._A("faite", fini_le="2026-11-03T12:53:03Z"),
                                  clock.parse("2026-11-03T18:00:00Z")))


if __name__ == "__main__":
    unittest.main()
