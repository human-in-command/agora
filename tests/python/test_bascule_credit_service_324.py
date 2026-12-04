"""Pure unit tests (without database or server): lock per owner, TOCTOU anti-duplicate on
`_signaler_fils`, TTL purge / ceiling of `_alertes_envoyees`, and `< 90 %` short-circuit when
quotas are received.
"""

import asyncio
import contextlib
import unittest
from datetime import datetime, timezone
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from sentinel_agora.v2.services import credit_failover as bc
from sentinel_agora.v2.services.capabilities.accounts import _pushed_critical_quotas

NOW = datetime(2026, 11, 24, 18, 0, 0, tzinfo=timezone.utc)


class _FakeDb:
    @contextlib.asynccontextmanager
    async def transaction(self):
        yield self


class TestBasculeCreditConcurrence(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        bc._alerts_envoyees.clear()
        bc._live_429_sessions.clear()
        bc._owner_locks.clear()

    def tearDown(self):
        bc._alerts_envoyees.clear()
        bc._live_429_sessions.clear()
        bc._owner_locks.clear()

    async def test_examiner_proprietaire_serialise_par_proprietaire(self):
        en_cours = 0
        pic_concurrence = 0
        ordre = []
        barriere = asyncio.Event()

        async def faux_corps(db, config, proprietaire, *, max_bascules=1):
            nonlocal en_cours, pic_concurrence
            en_cours += 1
            pic_concurrence = max(pic_concurrence, en_cours)
            ordre.append(("entree", proprietaire))
            if len(ordre) == 1:
                await asyncio.sleep(0)
                barriere.set()
            await barriere.wait()
            ordre.append(("sortie", proprietaire))
            en_cours -= 1
            return {"alertes": 0, "bascules": [proprietaire]}

        with patch.object(bc, "_examine_locked_owner", side_effect=faux_corps):
            r1, r2 = await asyncio.gather(
                bc.examiner_owner(None, None, 42),
                bc.examiner_owner(None, None, 42),
            )

        self.assertEqual(pic_concurrence, 1)
        self.assertEqual(ordre, [
            ("entree", 42), ("sortie", 42),
            ("entree", 42), ("sortie", 42),
        ])
        self.assertEqual(r1["bascules"], [42])
        self.assertEqual(r2["bascules"], [42])

    async def test_signaler_fils_anti_doublon_toctou_et_rollback_sur_erreur(self):
        db = _FakeDb()
        row = SimpleNamespace(id=101, agent_id=7, name="agora-zcode", machine="sentinel",
                              code="abcd", role="Dev")
        fen = {"fenetre": "5h", "utilisation": 100.0, "remise_le": "2026-11-24T23:00:00Z"}
        fil_ouvert = SimpleNamespace(id=500, state="ouvert", is_archived=False)

        entrees_threads = 0

        async def faux_threads(_db, _sid):
            nonlocal entrees_threads
            entrees_threads += 1
            await asyncio.sleep(0)
            return [500]

        with (
            patch.object(bc.tdb, "session_level_threads", side_effect=faux_threads),
            patch.object(bc.tdb, "get", AsyncMock(return_value=fil_ouvert)),
            patch.object(bc.messages, "insert_system", AsyncMock(return_value=9001)) as ins,
        ):
            n1, n2 = await asyncio.gather(
                bc._report_threads(db, row, provider="zai", provider_libelle="GLM",
                                  fenetre=fen, tool_target="gemini", now_dt=NOW),
                bc._report_threads(db, row, provider="zai", provider_libelle="GLM",
                                  fenetre=fen, tool_target="gemini", now_dt=NOW),
            )
            self.assertEqual(sorted([n1, n2]), [0, 1])
            self.assertEqual(entrees_threads, 1)
            self.assertEqual(ins.await_count, 1)

        # Rollback of the reservation if an exception occurs before any sending:
        bc._alerts_envoyees.clear()
        with patch.object(bc.tdb, "session_level_threads", AsyncMock(side_effect=RuntimeError("boom"))):
            with self.assertRaises(RuntimeError):
                await bc._report_threads(db, row, provider="zai", provider_libelle="GLM",
                                        fenetre=fen, tool_target=None, now_dt=NOW)
        self.assertEqual(len(bc._alerts_envoyees), 0)

    def test_purger_alertes_ttl_semaine_et_plafond_fifo(self):
        t0 = 1_000_000.0
        bc._alerts_envoyees[(1, "anthropic", "vieux")] = t0 - bc.ALERT_TTL_S - 1.0
        bc._alerts_envoyees[(2, "anthropic", "semaine-6j")] = t0 - 6 * 86400.0
        bc._purge_alerts(t0)
        self.assertNotIn((1, "anthropic", "vieux"), bc._alerts_envoyees)
        self.assertIn((2, "anthropic", "semaine-6j"), bc._alerts_envoyees)

        bc._alerts_envoyees.clear()
        with patch.object(bc, "ALERT_CAP", 3):
            for i in range(5):
                bc._alerts_envoyees[(i, "zai", "ep")] = t0 + i
            bc._purge_alerts(t0 + 10)
            self.assertEqual(list(bc._alerts_envoyees.keys()), [
                (2, "zai", "ep"), (3, "zai", "ep"), (4, "zai", "ep"),
            ])

    def test_quotas_critiques_pousses_court_circuite_sous_90(self):
        self.assertFalse(_pushed_critical_quotas([]))
        self.assertFalse(_pushed_critical_quotas([
            {"provider": "google", "quotas": [{"fenetre": "5h", "utilisation": 42.0}]},
            {"provider": "anthropic", "quotas": [{"fenetre": "semaine", "utilisation": 89.9}]},
        ]))
        self.assertTrue(_pushed_critical_quotas([
            {"provider": "zai", "quotas": [{"fenetre": "5h", "utilisation": 90.0}]},
        ]))
        self.assertTrue(_pushed_critical_quotas([
            {"provider": "zai", "quotas": [{"fenetre": "5h", "utilisation": 100.0}]},
        ]))


class TestWarmCreditFailoverService(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        bc._alerts_envoyees.clear()
        bc._live_429_sessions.clear()
        bc._owner_locks.clear()

    def tearDown(self):
        bc._alerts_envoyees.clear()
        bc._live_429_sessions.clear()
        bc._owner_locks.clear()

    def _make_session(self, sid: int, *, en_tour: bool = False,
                      started_at: str = "2026-11-24T15:00:00Z"):
        return SimpleNamespace(
            id=sid, agent_id=7, name="agora-zcode", machine="sentinel",
            machine_id=1, code=f"c{sid}", role=f"Dev {sid}",
            capacites=None, agent_type="zcode", modele="GLM-5.3",
            en_tour=en_tour, started_at=started_at, cwd="/repo", repo="agora",
            relaunch_of=None,
        )

    def _vue(self, zai_5h: float):
        return {
            "comptes": [
                {"provider": "zai", "libelle": "GLM Coding Plan", "pression": zai_5h * 1.5,
                 "sature": zai_5h >= 100.0, "secours": False, "manuel_seulement": False,
                 "sessions_actives": 0, "sessions_repos": 0,
                 "fenetres": [{"fenetre": "5h", "utilisation": zai_5h,
                               "remise_le": "2026-11-24T23:00:00Z"}]},
                {"provider": "google", "libelle": "Google", "pression": 10.0,
                 "sature": False, "secours": False, "manuel_seulement": False,
                 "sessions_actives": 0, "sessions_repos": 0,
                 "fenetres": [{"fenetre": "5h", "utilisation": 10.0,
                               "remise_le": "2026-11-24T23:00:00Z"}]},
            ],
        }

    def _offers(self):
        return [
            SimpleNamespace(machine="sentinel", outil="zcode", depots_detail=[],
                            modeles=[{"id": "GLM-5.3"}]),
            SimpleNamespace(machine="sentinel", outil="gemini", depots_detail=[],
                            modeles=[{"id": "gemini-4-neon-medium"}]),
        ]

    async def _run_examine(self, *, zai_5h: float, session, activity: dict):
        cfg = SimpleNamespace(relais=SimpleNamespace(delai_passation_min=15))
        qui = SimpleNamespace(handle="owner@agora")
        end_ctx = {session.id: {"fin": SimpleNamespace(mode="lancement"), "lancement": None}}
        with contextlib.ExitStack() as stack:
            for cm in (
                patch.object(bc.clock, "now_dt", return_value=NOW),
                patch.object(bc.arbitration_svc, "vue", AsyncMock(return_value=self._vue(zai_5h))),
                patch.object(bc, "_open_sessions", AsyncMock(return_value=[session])),
                patch.object(bc.radb, "setting", AsyncMock(return_value={"actif": True, "seuil": 300_000, "on_quota": True})),
                patch.object(bc.launch_svc, "offers", AsyncMock(return_value=self._offers())),
                patch.object(bc.rdb, "active_of", AsyncMock(return_value=None)),
                patch.object(bc.radb, "sessions_with_human", AsyncMock(return_value=set())),
                patch.object(bc.radb, "sessions_activity_for_failover",
                             AsyncMock(return_value={session.id: activity})),
                patch.object(bc.launch_svc, "contexts_end", AsyncMock(return_value=end_ctx)),
                patch.object(bc, "_human", AsyncMock(return_value=qui)),
                patch.object(bc.dr, "decision_end", return_value="terminer"),
                patch.object(bc.radb, "state_session", AsyncMock(return_value={"exclue": False, "refus_le": None})),
                patch.object(bc.radb, "last_auto_at", AsyncMock(return_value=None)),
                patch.object(bc.radb, "already_relayed", AsyncMock(return_value=False)),
                patch.object(bc.radb, "feedback_of", AsyncMock(return_value=None)),
                patch.object(bc.radb, "last_abandonment_at", AsyncMock(return_value=None)),
                patch.object(bc.adb, "launched_by_session", AsyncMock(return_value=[])),
                patch("sentinel_agora.v2.services.launch._common.choice_by_kind", AsyncMock(return_value={})),
                patch("sentinel_agora.v2.domain.zdr.session_requires_zdr", return_value=True),
            ):
                stack.enter_context(cm)
            report_mock = stack.enter_context(patch.object(bc, "_report_threads", AsyncMock(return_value=1)))
            ask_mock = stack.enter_context(patch.object(bc.handoff_svc, "ask", AsyncMock(return_value={})))
            res = await bc._examine_locked_owner(None, cfg, 1, max_bascules=1)
        return res, report_mock, ask_mock

    async def test_dormant_session_is_never_switched_or_alerted(self):
        s = self._make_session(101)
        dormant = {
            "activity_state": "inactif",
            "last_own_message_at": "2026-11-24T17:00:00Z",
            "last_incoming_at": "2026-11-24T16:50:00Z",
        }
        res_prev, rep_prev, ask_prev = await self._run_examine(
            zai_5h=92.0, session=s, activity=dormant)
        self.assertEqual(res_prev, {"alertes": 0, "bascules": []})
        self.assertEqual(rep_prev.await_count, 0)
        self.assertEqual(ask_prev.await_count, 0)

        res_wall, rep_wall, ask_wall = await self._run_examine(
            zai_5h=100.0, session=s, activity=dormant)
        self.assertEqual(res_wall, {"alertes": 0, "bascules": []})
        self.assertEqual(rep_wall.await_count, 0)
        self.assertEqual(ask_wall.await_count, 0)

    async def test_warm_session_switches_in_preventive_and_in_turn_waits(self):
        warm = {
            "activity_state": "inactif",
            "last_own_message_at": "2026-11-24T17:58:00Z",
            "last_incoming_at": "2026-11-24T17:57:00Z",
        }
        s_idle = self._make_session(102, en_tour=False)
        res, _, ask = await self._run_examine(zai_5h=92.0, session=s_idle, activity=warm)
        self.assertEqual(res["bascules"], [102])
        self.assertEqual(ask.await_count, 1)

        s_busy = self._make_session(103, en_tour=True)
        res_busy, _, ask_busy = await self._run_examine(zai_5h=92.0, session=s_busy, activity=warm)
        self.assertEqual(res_busy["bascules"], [])
        self.assertEqual(ask_busy.await_count, 0)

    async def test_wall_rescues_dormant_session_with_pending_incoming_or_live_429(self):
        s_msg = self._make_session(104)
        pending = {
            "activity_state": "inactif",
            "last_own_message_at": "2026-11-24T17:00:00Z",
            "last_incoming_at": "2026-11-24T17:52:00Z",
        }
        res, rep, ask = await self._run_examine(zai_5h=100.0, session=s_msg, activity=pending)
        self.assertEqual(res["alertes"], 1)
        self.assertEqual(res["bascules"], [104])
        self.assertEqual(rep.await_count, 1)
        self.assertEqual(ask.await_count, 1)

        s_429 = self._make_session(105)
        dormant = {
            "activity_state": "inactif",
            "last_own_message_at": "2026-11-24T17:00:00Z",
            "last_incoming_at": None,
        }
        bc.record_live_429(105, "zai")
        res2, rep2, ask2 = await self._run_examine(zai_5h=100.0, session=s_429, activity=dormant)
        self.assertEqual(res2["alertes"], 1)
        self.assertEqual(res2["bascules"], [105])
        self.assertEqual(rep2.await_count, 1)
        self.assertEqual(ask2.await_count, 1)


if __name__ == "__main__":
    unittest.main()
