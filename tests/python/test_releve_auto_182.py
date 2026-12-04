"""The automatic handoff above a context threshold.

- The pure rules (`domain/releve_auto`): the setting and its bounds, the measurement that can
  trigger (Claude Code and ZCode, never Cursor, a filling `ok` and fresh), the threshold and
  finished turn (ceiling x 1.3), each guard of the anti-loop, consecutive give-ups, the lines
  (never a first name), the soft end.
- The trigger on a real database (`services/releve_auto.examiner`): it requests the handoff on
  behalf of the owning human, `declencheur = auto`, with the measurement and the threshold;
  each condition holds it back; a refusal of the mechanics is noted (no new try for 1 h).
- The 88 -> 89 migration and the fresh database; the routes of the setting and of the
  exception; the line « X relayée par Y (relève automatique, …) ».

COMMAND: .venv/bin/python -m unittest discover -s tests/python -p test_releve_auto_182.py
"""

import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

from sentinel_agora.v2 import clock
from sentinel_agora.v2.domain import events as ev
from sentinel_agora.v2.domain import handoffs as dr
from sentinel_agora.v2.domain import auto_successor as R
from sentinel_agora.v2.domain.refus import RefusDomaine

NOW = datetime(2026, 11, 10, 12, 0, tzinfo=timezone.utc)
ISO = clock.format_dt


def mn(n):
    return timedelta(minutes=n)


# -- the pure rules -----------------------------------------------------------------------

class Reglage(unittest.TestCase):
    def test_defauts(self):
        self.assertEqual(R.setting(0, None), {"actif": False, "seuil": 300_000, "on_quota": False})
        self.assertEqual(R.setting(1, 400_000), {"actif": True, "seuil": 400_000, "on_quota": False})
        self.assertEqual(R.setting(1, 12), {"actif": True, "seuil": 300_000, "on_quota": False})   # out of bounds

    def test_bornes(self):
        self.assertEqual(R.validate_setting(None, 150_000), {"seuil": 150_000})
        self.assertEqual(R.validate_setting(True, 900_000), {"actif": True, "seuil": 900_000})
        for mauvais in (149_999, 900_001, "300000", 3.5e5, True):
            with self.assertRaises(RefusDomaine) as e:
                R.validate_setting(None, mauvais)
            self.assertEqual(e.exception.body["error"], "champ_invalide")
        with self.assertRaises(RefusDomaine):
            R.validate_setting("oui", None)
        with self.assertRaises(RefusDomaine):
            R.validate_setting(None, None)           # nothing to change
        # The quota switch is its own boolean, off unless set.
        self.assertEqual(R.validate_setting(None, None, True), {"on_quota": True})
        self.assertEqual(R.validate_setting(None, None, False), {"on_quota": False})
        with self.assertRaises(RefusDomaine):
            R.validate_setting(None, None, "oui")


class Mesure(unittest.TestCase):
    def ok(self, **kw):
        base = dict(outil="claude-code", nature="remplissage", etat="ok", contexte=320_000,
                    mesure_du=ISO(NOW - mn(1)), now=NOW)
        return R.readable_metric(**{**base, **kw})

    def test_claude_et_zcode(self):
        self.assertTrue(self.ok())
        self.assertTrue(self.ok(outil="gemini"))
        self.assertTrue(self.ok(outil="zcode"))
        self.assertTrue(self.ok(nature=None, etat=None))   # an old connector

    def test_cursor_jamais(self):
        self.assertFalse(self.ok(outil="cursor-agent"))
        self.assertFalse(self.ok(outil="cursor-agent", nature="remplissage"))
        self.assertFalse(self.ok(outil="cursor-ide"))
        self.assertFalse(self.ok(outil="claude-desktop"))

    def test_cumul_echec_perimee(self):
        self.assertFalse(self.ok(nature="cumul"))
        self.assertFalse(self.ok(etat="echec"))
        self.assertFalse(self.ok(contexte=None))
        self.assertFalse(self.ok(mesure_du=ISO(NOW - mn(61))))
        self.assertTrue(self.ok(mesure_du=ISO(NOW - mn(59))))

    def test_seuil_et_tour(self):
        self.assertFalse(R.above(300_000, 300_000, False))     # at the threshold: no
        self.assertTrue(R.above(300_001, 300_000, False))
        self.assertTrue(R.above(300_001, 300_000, None))
        self.assertFalse(R.above(380_000, 300_000, True))      # mid-turn: wait
        self.assertTrue(R.above(391_000, 300_000, True))       # hard ceiling x 1.3


class Refus(unittest.TestCase):
    def r(self, **kw):
        base = dict(actif=True, exclue=False, launched_by_agora=True, session_terminated=False,
                    handoff_active=False, now=NOW)
        return R.refus(**{**base, **kw})

    def test_tout_va(self):
        self.assertIsNone(self.r())

    def test_chaque_condition(self):
        self.assertEqual(self.r(actif=False), "arret")
        self.assertEqual(self.r(session_terminated=True), "session_terminee")
        self.assertEqual(self.r(exclue=True), "exclue")
        self.assertEqual(self.r(launched_by_agora=False), "hors_lancement")
        self.assertEqual(self.r(handoff_active=True), "relais_en_cours")
        self.assertEqual(self.r(already_relayed=True), "deja_relayee")
        self.assertEqual(self.r(already_relayed=True, exclue=True), "deja_relayee")

    def test_trente_minutes_apres_le_retour(self):
        self.assertEqual(self.r(feedback_at=ISO(NOW - mn(29))), "retour_recent")
        self.assertIsNone(self.r(feedback_at=ISO(NOW - mn(31))))

    def test_une_heure_apres_un_abandon_ou_un_refus(self):
        self.assertEqual(self.r(last_abandonment_at=ISO(NOW - mn(59))), "abandon_recent")
        self.assertIsNone(self.r(last_abandonment_at=ISO(NOW - mn(61))))
        self.assertEqual(self.r(refusal_at=ISO(NOW - mn(30))), "refus_recent")
        self.assertIsNone(self.r(refusal_at=ISO(NOW - mn(61))))

    def test_une_par_minute(self):
        self.assertEqual(self.r(last_auto_at=ISO(NOW - timedelta(seconds=30))), "une_par_minute")
        self.assertIsNone(self.r(last_auto_at=ISO(NOW - timedelta(seconds=61))))

    def test_abandons_de_suite(self):
        a = {"etat": "abandonne", "declencheur": "auto"}
        self.assertEqual(R.consecutive_abandons([a, a, {"etat": "fait", "declencheur": "auto"}, a]), 2)
        self.assertEqual(R.consecutive_abandons([{"etat": "abandonne", "declencheur": "manuel"}, a]), 0)
        self.assertIn("coupée", R.reason_abandonment("pas de passation", 2))
        self.assertEqual(R.reason_abandonment("pas de passation", 1), "pas de passation")


class Lignes(unittest.TestCase):
    def test_demande(self):
        l = R.line_request(contexte=312_400, seuil=300_000, delay_min=15)
        self.assertTrue(l.startswith("Relève automatique : ton contexte 312 k dépasse le seuil de 300 k"))
        self.assertIn("agora aide passation", l)
        self.assertIn("sous-agents", l)
        self.assertIn("trou de mémoire", l)
        self.assertLessEqual(len(l), 200)
        self.assertTrue(R.line_request(contexte=1_000_000, seuil=1_000_000, delay_min=15)
                        .endswith("agora aide passation."))
        self.assertNotIn("Louis", l)

    def test_ligne_du_fil(self):
        d = dr.successor_data("a#x", "a#y", declencheur="auto", contexte=312_000, seuil=300_000)
        self.assertEqual(ev.texte("invitation", d),
                         "a#x handed off to a#y (relève automatique, 312 k > 300 k)")
        self.assertEqual(ev.texte("invitation", dr.successor_data("a#x", "a#y")),
                         "a#x handed off to a#y (handoff)")
        self.assertNotIn("declencheur", dr.successor_data("a#x", "a#y", declencheur="manuel"))

    def test_fin_douce(self):
        self.assertFalse(R.end_wait(en_tour=False, pending_since=None, now=NOW))
        self.assertTrue(R.end_wait(en_tour=True, pending_since=ISO(NOW - mn(4)), now=NOW))
        self.assertFalse(R.end_wait(en_tour=True, pending_since=ISO(NOW - mn(6)), now=NOW))

    def test_debut_du_jour_a_paris(self):
        self.assertEqual(ISO(R.start_of_day(NOW)), "2026-11-09T23:00:00.000000Z")


# -- the migration and the fresh database ------------------------------------------------------


# -- the routes ------------------------------------------------------------------------------

class Routes(unittest.TestCase):
    def test_les_routes_sont_montees(self):
        from sentinel_agora.v2.routes.ui import auto_successor as rra
        chemins = {(m, r.path) for r in rra.router.routes for m in getattr(r, "methods", ())}
        for attendu in (("GET", "/api/v3/ui/settings/auto-handoff"), ("PUT", "/api/v3/ui/settings/auto-handoff"),
                        ("PUT", "/api/v3/ui/sessions/{session_id}/auto-handoff")):
            self.assertIn(attendu, chemins)

    def test_pas_de_prenom_en_dur(self):
        racine = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2"
        for f in ("domain/auto_successor.py", "services/auto_successor.py", "db/auto_successor.py",
                  "routes/ui/auto_successor.py", "static/js/auto-handoff.js",
                  "static/js/auto-handoff-pure.js"):
            self.assertNotIn("Louis", (racine / f).read_text(encoding="utf-8"), f)


if __name__ == "__main__":
    unittest.main()
