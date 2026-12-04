"""The automatic handoff, three changes.

- (A) The ceiling of "3 automatic handoffs per lineage per 24 h" is removed (the human's
  verdict): `refus` no longer knows it. The handoff of a handoff within 24 h:
  `test_releve_auto_182`.
- (B) A spawn expired by the sweeper after its take (`echouee`, `resultat.expiree`,
  `etat_avant = en_cours`) whose session declared and attached itself (`resultat.session_id`)
  counts as that session's spawn (real case: session 2097, spawn 3920); without a returned job,
  its end goes through the session key. The orphan attachment (`lancements_sans_session`) is
  not touched.
- (C) A session above the threshold that is not handed off leaves a log line with the reason,
  once per reason and per hour.

COMMAND: .venv/bin/python -m unittest discover -s tests/python -p test_releve_auto_206.py
"""

import asyncio
import inspect
import unittest
from datetime import datetime, timedelta, timezone
from unittest import mock

from sentinel_agora.v2 import clock
from sentinel_agora.v2.actor import Actor
from sentinel_agora.v2.db import actions as adb
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain import auto_successor as R
from sentinel_agora.v2.domain.session import Session
from sentinel_agora.v2.services import auto_successor as svc
from sentinel_agora.v2.services.launch import session_cycle as cs

NOW = datetime(2026, 11, 12, 14, 12, 28, tzinfo=timezone.utc)
ISO = clock.format_dt

# Spawn 3920 as in the database: session 2097 declared 4 s after the request and attached to it;
# the machine never returned a result, the sweeper expired it after 20 min.
RESULTAT_3920 = {"session_id": 2097, "statut": "expire",
                 "detail": "le service de poste de sentinel l'a prise mais n'a rendu "
                           "aucun résultat en 20 min",
                 "expiree": True, "etat_avant": "en_cours"}
CLE_2097 = "25ea2056-72f7-445d-a663-b03aef25b5d9"
INSTALLATION_CLAUDE = {"id": 1, "outil": "claude-code", "capacites": {"presentes": {
    "agora/session.terminate": {"fiabilite": "observe", "modes": ["cle", "pid"]}}}}


class PlafondRetire(unittest.TestCase):
    def test_plus_de_plafond_par_lignee(self):
        self.assertFalse(hasattr(R, "PAR_LIGNEE_24H"))
        self.assertFalse(hasattr(R, "FENETRE_LIGNEE"))
        self.assertNotIn("auto_lignee_24h", inspect.signature(R.refus).parameters)
        self.assertIsNone(R.refus(actif=True, exclue=False, launched_by_agora=True,
                                  session_terminated=False, handoff_active=False, now=NOW))

    def test_le_reste_de_l_anti_boucle_tient(self):
        self.assertEqual(R.DEFAULT_THRESHOLD, 300_000)
        self.assertEqual(R.CAP, 1.3)
        self.assertEqual(R.AFTER_RETURN, timedelta(minutes=30))
        self.assertEqual(R.AFTER_ABANDONMENT, timedelta(hours=1))
        self.assertEqual(R.AFTER_REFUSAL, timedelta(hours=1))
        self.assertEqual(R.INTERVAL, timedelta(minutes=1))
        self.assertEqual(R.CONSECUTIVE_ABANDONMENTS, 2)


class FinSansJob(unittest.TestCase):
    def test_par_cle_si_pas_de_job(self):
        self.assertTrue(dl.end_launch_by_key(render=RESULTAT_3920, session_key=CLE_2097,
                                                 installation=INSTALLATION_CLAUDE))

    def test_job_rendu_garde_l_arret_par_job(self):
        self.assertFalse(dl.end_launch_by_key(
            render={**RESULTAT_3920, "job": "25ea2056"}, session_key=CLE_2097,
            installation=INSTALLATION_CLAUDE))

    def test_sans_cle_ou_sans_mode_cle(self):
        self.assertFalse(dl.end_launch_by_key(render=RESULTAT_3920, session_key=None,
                                                  installation=INSTALLATION_CLAUDE))
        zcode = {"id": 2, "outil": "zcode", "capacites": {"presentes": {
            "agora/session.terminate": {"fiabilite": "observe"}}}}
        self.assertFalse(dl.end_launch_by_key(render=RESULTAT_3920, session_key="sess_x",
                                                  installation=zcode))
        self.assertFalse(dl.end_launch_by_key(render=RESULTAT_3920, session_key=CLE_2097,
                                                  installation=None))

    def _demander(self, resultat):
        from sentinel_agora.v2.domain.action import Action
        lanc = Action(id=3920, type=dl.TYPE_LAUNCH, etat="echouee", demandeur_kind="humain",
                      demandeur_handle="Clara", profondeur=1, cible_installation=1,
                      fil_origine=None, parametres={}, resultat=resultat,
                      demande_le=ISO(NOW), fini_le=ISO(NOW + timedelta(minutes=20)))
        row = Session(id=2097, agent_id=50, code="jeteb", session_key=CLE_2097, pid=709859,
                      cwd="/home/alice/projects/perso/Nexus")
        fin = dl.ModeEnd(mode=dl.PROCESSUS, via="lancement", installation_id=1)
        creer = mock.AsyncMock(return_value=4100)
        acteur = Actor(kind="humain", agent_id=90, session_id=None, handle="clara@agora")
        with mock.patch.object(cs.cdb, "installation",
                               mock.AsyncMock(return_value=INSTALLATION_CLAUDE)), \
                mock.patch.object(cs.adb, "create_action", creer), \
                mock.patch.object(cs.adb, "action", mock.AsyncMock(return_value=None)), \
                mock.patch.object(cs, "action_view", lambda a: {}), \
                mock.patch.object(cs, "line", mock.AsyncMock()), \
                mock.patch.object(cs, "nom_session", lambda r: "jeteb"):
            asyncio.run(cs.ask_end(None, acteur, row, lanc, fin, extra={"relais": 300}))
        return creer.call_args.kwargs

    def test_demander_fin_par_cle(self):
        kw = self._demander(RESULTAT_3920)
        p = kw["parametres"]
        self.assertEqual((p["mode"], p["par"], p["session_key"], p["session_id"],
                          p["lancement"], p["relais"]),
                         ("hors_lancement", "cle", CLE_2097, 2097, 3920, 300))
        self.assertEqual(kw["parent_action"], 3920)
        self.assertEqual(kw["cible_installation"], 1)

    def test_demander_fin_par_job(self):
        p = self._demander({**RESULTAT_3920, "job": "25ea2056"})["parametres"]
        self.assertEqual((p["mode"], p["job"]), ("lancement", "25ea2056"))


class Journal(unittest.TestCase):
    def setUp(self):
        svc._logged_ids.clear()
        self.addCleanup(svc._logged_ids.clear)

    def test_une_ligne_par_raison_et_par_heure(self):
        with self.assertLogs("sentinel_agora.releve_auto", level="INFO") as log:
            self.assertTrue(svc._log_withheld(2097, "hors_lancement", 642_000,
                                                     300_000, 1000.0))
            self.assertFalse(svc._log_withheld(2097, "hors_lancement", 643_000,
                                                      300_000, 1010.0))
            self.assertTrue(svc._log_withheld(2097, "en_tour", 643_000, 300_000,
                                                     1020.0))
            self.assertTrue(svc._log_withheld(2098, "hors_lancement", 400_000,
                                                     300_000, 1030.0))
            self.assertTrue(svc._log_withheld(2097, "hors_lancement", 650_000,
                                                     300_000, 1000.0 + 3600))
        self.assertEqual(len(log.output), 4)
        self.assertIn("session 2097 au-dessus du seuil (642000 > 300000), pas relevee : "
                      "hors_lancement", log.output[0])


if __name__ == "__main__":
    unittest.main()
