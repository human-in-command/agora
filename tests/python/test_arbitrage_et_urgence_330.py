"""Reference tests of the arbitration engine and credit switch, calibrated on the real
incidents of 24/11/2026 (19:04 and 00:40 Paris):

1. `5h` vs `week` weighting: a `week` at 45-50 % no longer hides a fresh `5h` window (real
   case 23:14: Google 5h=4 %, week=45 % beats GLM 5h=23.9 %, week=24.9 %), while braking
   beyond 70 % of the week.
2. "In flight" load and provider caution: 50/50 split of a burst of 6 sub-agents between two
   close accounts before the next reading; caution ×1.3 on Anthropic (30 min reading) versus
   ×1 on Z.ai / Google (15 min / 5 min) and a ceiling of 30 pts.
3. Pre-flight guard `409 choix_outil_a_confirmer` on an agent's `--outil` / `--modele`, with
   display of the real quota gap, bypassed with `--confirmer`.
4. Dynamic preventive `5h` threshold and progressive self-stabilizing offloading: 90 % solo
   -> 70 % at 6 active sessions -> back up to 78 % as soon as 2 sessions switch; priority to
   coordinators at the wall (100 %) and to sub-agents in preventive offloading.
5. Dedicated emergency handoff protocol (`secours_credit`): alert of a brutal stop without
   handoff, report of an old original brief/handoff, spawned sub-agents listed, excerpt
   widened to 15 messages and instruction to ask a question at the slightest doubt.
"""

from __future__ import annotations

import unittest
from datetime import datetime, timezone
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain import handoffs as dr
from sentinel_agora.v2.domain.refus import RefusDomaine
from sentinel_agora.v2.services import credit_failover as bc_svc


NOW = datetime(2026, 11, 24, 22, 14, 0, tzinfo=timezone.utc)  # 23:14 Paris


class TestMoteurArbitrage330(unittest.TestCase):
    def test_cas_reel_23h14_semaine_moyenne_ne_masque_plus_5h_vide(self):
        """Incident of 24/11 23:14 Paris:
        - Google: 5h = 4 %, week = 45 %, weekly reset on 30/11 20:10Z (~5.9 days left)
        - GLM: 5h = 23.9 %, week = 24.9 %, weekly reset on 01/12 15:30Z (~6.7 days left)
          Google must clearly beat GLM so that its fresh 5h gets consumed.
        """
        google = arb.Account(
            "google",
            {"5h": 4.0, "semaine": 45.0},
            remises={"5h": "2026-11-25T02:10:00Z", "semaine": "2026-11-30T20:10:00Z"},
            now=NOW,
        )
        zai = arb.Account(
            "zai",
            {"5h": 23.9, "semaine": 24.9},
            remises={"5h": "2026-11-25T01:55:00Z", "semaine": "2026-12-01T15:30:00Z"},
            now=NOW,
        )
        self.assertLess(google.pressure(), zai.pressure())
        modeles = [
            arb.AvailableModel("gemini-4-neon", 20, "google"),
            arb.AvailableModel("glm-5.4", 20, "zai"),
        ]
        m, _ = arb.Arbiter().choose(modeles, {"google": google, "zai": zai}, 20)
        self.assertEqual((m.id, m.compte), ("gemini-4-neon", "google"))

    def test_salve_6_sous_agents_se_repartit_en_temps_reel(self):
        """Between two quota readings, a burst of 6 sub-agents on two close accounts (GLM 20 % vs
        Google 22 %) splits 3 / 3 thanks to the in-flight load penalty (+6 pts per active session).
        """
        act_zai, act_ggl = 0, 0
        choix = []
        modeles = [
            arb.AvailableModel("gemini-4-neon", 20, "google"),
            arb.AvailableModel("glm-5.4", 20, "zai"),
        ]
        for _ in range(6):
            comptes = {
                "zai": arb.Account("zai", {"5h": 20.0, "semaine": 25.0},
                                  sessions_actives=act_zai, now=NOW),
                "google": arb.Account("google", {"5h": 22.0, "semaine": 25.0},
                                     sessions_actives=act_ggl, now=NOW),
            }
            m, _ = arb.Arbiter().choose(modeles, comptes, 20)
            choix.append(m.compte)
            if m.compte == "zai":
                act_zai += 1
            else:
                act_ggl += 1
        self.assertEqual((act_zai, act_ggl), (3, 3))

    def test_facteur_prudence_anthropic_et_plafond_charge_en_vol(self):
        """Anthropic (30 min reading) applies a caution factor of ×1.3 on the in-flight load, and the
        in-flight load is capped at 30 pts so that an active fleet does not smother a still fresh
        subscription.
        """
        c_zai = arb.Account("zai", {"5h": 10.0}, sessions_actives=2, sessions_repos=1)
        c_ant = arb.Account("anthropic", {"5h": 10.0}, sessions_actives=2, sessions_repos=1)
        self.assertAlmostEqual(c_zai.in_flight_load(), 2 * 6.0 + 1 * 2.0)         # 14.0
        self.assertAlmostEqual(c_ant.in_flight_load(), 1.3 * (2 * 6.0 + 1 * 2.0)) # 18.2
        c_ant_flotte = arb.Account("anthropic", {"semaine": 28.0}, sessions_actives=8)
        self.assertEqual(c_ant_flotte.in_flight_load(), 30.0)
        # Real case 27/11 06:38: Claude at 28 % of the week with 8 active sessions now beats GLM at
        # 78.3 % of the week (brake > 70 % + in-flight ceiling 30 pts).
        c_zai_haut = arb.Account("zai", {"5h": 36.1, "semaine": 78.3},
                                remises={"semaine": "2026-12-02T17:27:23Z"},
                                sessions_actives=1, now=NOW)
        self.assertLess(c_ant_flotte.pressure(), c_zai_haut.pressure())

    def test_veilles_dormantes_inactives_ne_faussent_pas_la_charge_en_vol(self):
        """A session kept open at rest (`activite_etat='inactif'`, no message for > 15 min) counts as
        `'dormante'` (0 pt), even if the machine has just reported its state this instant.
        """
        self.assertEqual(
            arb.classify_in_flight_session(
                en_tour=False, activity_state="inactif",
                started_at="2026-11-24T11:00:00Z",
                last_message_at="2026-11-24T17:00:00Z",
                now=NOW,
            ),
            "dormante",
        )
        self.assertEqual(
            arb.classify_in_flight_session(
                en_tour=False, activity_state="inactif",
                started_at="2026-11-24T11:00:00Z",
                last_message_at="2026-11-24T22:08:00Z",
                now=NOW,
            ),
            "repos",
        )
        self.assertEqual(
            arb.classify_in_flight_session(
                en_tour=False, activity_state="travaille",
                started_at="2026-11-24T11:00:00Z",
                last_message_at="2026-11-24T17:00:00Z",
                now=NOW,
            ),
            "active",
        )


class TestSeuilPreventifDynamiqueEtOrdre330(unittest.TestCase):
    def test_seuil_preventif_5h_dynamique_et_delestage_progressif(self):
        """1 session -> 90 %; 6 active sessions -> 70 %; after 2 sessions switch (4 left) -> back up to
        78 % (self-stabilization).
        """
        self.assertEqual(dbc.preventive_threshold_5h("zai", sessions_actives=0), 90.0)
        self.assertEqual(dbc.preventive_threshold_5h("zai", sessions_actives=1), 90.0)
        self.assertEqual(dbc.preventive_threshold_5h("zai", sessions_actives=3), 82.0)
        self.assertEqual(dbc.preventive_threshold_5h("zai", sessions_actives=6), 70.0)
        self.assertEqual(dbc.preventive_threshold_5h("zai", sessions_actives=10), 68.0)
        # Anthropic (caution ×1.3) goes down earlier: 3 active sessions -> 90 - 1.3*8 = 79.6 %
        self.assertAlmostEqual(dbc.preventive_threshold_5h("anthropic", sessions_actives=3), 79.6)

        quotas_75 = [{"fenetre": "5h", "utilisation": 75.0, "remise_le": "2026-11-25T01:55:00Z"}]
        # At 6 active sessions (threshold 70 %), 75 % triggers the preventive switch:
        s6 = dbc.preventive_threshold_5h("zai", sessions_actives=6)
        self.assertEqual(dbc.state_account(quotas_75, NOW, preventive_threshold_5h_value=s6)[0], "preventif")
        # Once 2 sub-agents are offloaded (4 sessions left -> threshold 78 %), 75 % is "ok" again!
        s4 = dbc.preventive_threshold_5h("zai", sessions_actives=4)
        self.assertEqual(dbc.state_account(quotas_75, NOW, preventive_threshold_5h_value=s4)[0], "ok")


class TestOrdrePrioriteBascules330(unittest.IsolatedAsyncioTestCase):
    async def test_coordinateur_passe_en_premier_au_mur_et_sous_agent_en_preventif(self):
        """At the wall (100 %), the coordinator (thread with a human, id=3931) goes before the more
        recent sub-agent (id=3961). In preventive mode, it is the reverse: the sub-agent is offloaded
        first.
        """
        coord = SimpleNamespace(
            id=3931, agent_id=10, agent_type="zcode", name="tactique-zcode",
            machine="sentinel", code="qonuh", role="Tactique — Game Director",
            modele="GLM-5.4", capacites={"poste": {"outil": "zcode"}},
            en_tour=False, started_at="2026-11-24T20:53:45Z", relaunch_of=3891,
        )
        ouvrier = SimpleNamespace(
            id=3961, agent_id=10, agent_type="zcode", name="tactique-zcode",
            machine="sentinel", code="muzor", role="Ouvrier",
            modele="GLM-5.4", capacites={"poste": {"outil": "zcode"}},
            en_tour=False, started_at="2026-11-24T23:25:00Z", relaunch_of=None,
        )
        offres = [SimpleNamespace(machine="sentinel", outil="gemini",
                                  modeles=[{"id": "gemini-4-neon-medium"}])]
        ctx_fin = {
            3931: {"fin": SimpleNamespace(mode="processus", via="lancement"),
                   "lancement": SimpleNamespace(parametres={"brief": "Passation"})},
            3961: {"fin": SimpleNamespace(mode="processus", via="lancement"),
                   "lancement": SimpleNamespace(parametres={"brief": "Brief lot"})},
        }
        cfg = SimpleNamespace(relais=SimpleNamespace(delai_passation_min=15))

        for util, attendu_premier in ((100.0, "3931"), (75.0, "3961")):
            vue = {
                "comptes": [
                    {"provider": "zai", "libelle": "GLM", "pression": util, "sature": util >= 100,
                     "secours": False, "sessions_actives": 6, "sessions_repos": 0,
                     "fenetres": [{"fenetre": "5h", "utilisation": util, "remise_le": "2026-11-25T01:55:00Z"}]},
                    {"provider": "google", "libelle": "Google", "pression": 15.0, "sature": False,
                     "secours": False, "sessions_actives": 0, "sessions_repos": 0,
                     "fenetres": [{"fenetre": "5h", "utilisation": 15.0, "remise_le": "2026-11-25T02:10:00Z"}]},
                ],
            }
            bc_svc._alerts_envoyees.clear()
            with (
                patch.object(bc_svc.clock, "now_dt", return_value=NOW),
                patch.object(bc_svc.arbitration_svc, "vue", AsyncMock(return_value=vue)),
                patch.object(bc_svc, "_open_sessions", AsyncMock(return_value=[coord, ouvrier])),
                patch.object(bc_svc.radb, "setting", AsyncMock(return_value={"on_quota": True})),
                patch.object(bc_svc.launch_svc, "offers", AsyncMock(return_value=offres)),
                patch.object(bc_svc.rdb, "active_of", AsyncMock(return_value=None)),
                patch.object(bc_svc.radb, "sessions_with_human", AsyncMock(return_value={3931})),
                patch.object(
                    bc_svc.radb, "sessions_activity_for_failover",
                    AsyncMock(return_value={
                        3931: {"activity_state": "inactif", "last_own_message_at": NOW.isoformat().replace("+00:00", "Z"), "last_incoming_at": None},
                        3961: {"activity_state": "inactif", "last_own_message_at": NOW.isoformat().replace("+00:00", "Z"), "last_incoming_at": None},
                    }),
                ),
                patch.object(bc_svc.launch_svc, "contexts_end", AsyncMock(return_value=ctx_fin)),
                patch.object(bc_svc, "_human", AsyncMock(return_value=SimpleNamespace(handle="clara@agora"))),
                patch.object(bc_svc, "_report_threads", AsyncMock(return_value=1)),
                patch.object(bc_svc.radb, "state_session", AsyncMock(return_value={"exclue": False, "refus_le": None})),
                patch.object(bc_svc.radb, "last_auto_at", AsyncMock(return_value=None)),
                patch.object(bc_svc.radb, "already_relayed", AsyncMock(return_value=False)),
                patch.object(bc_svc.radb, "feedback_of", AsyncMock(return_value=None)),
                patch.object(bc_svc.radb, "last_abandonment_at", AsyncMock(return_value=None)),
                patch.object(bc_svc.adb, "launched_by_session", AsyncMock(return_value=[])),
                patch.object(bc_svc.handoff_svc, "ask", AsyncMock(return_value={})) as dem_mock,
            ):
                # The context auto hand-off being on does not switch on quota.
                with patch.object(bc_svc.radb, "setting",
                                  AsyncMock(return_value={"actif": True, "on_quota": False})):
                    off = await bc_svc.examiner_owner(None, cfg, 1, max_bascules=1)
                self.assertEqual(off["bascules"], [])
                dem_mock.assert_not_awaited()
                bc_svc._alerts_envoyees.clear()
                res = await bc_svc.examiner_owner(None, cfg, 1, max_bascules=1)
                self.assertEqual(res["bascules"], [int(attendu_premier)])
                self.assertEqual(dem_mock.await_args.args[3], attendu_premier)


class TestGardePrevolOutilEtPassationUrgence330(unittest.TestCase):
    def test_prevol_409_agent_outil_affiche_ecart_quotas_et_passe_avec_confirmer(self):
        vue = {
            "comptes": [
                {"provider": "zai", "libelle": "GLM Coding Plan", "pression": 94.0, "secours": False,
                 "sessions_actives": 5,
                 "fenetres": [{"fenetre": "5h", "utilisation": 88.4, "remise_le": "2026-11-25T01:55:00Z"}]},
                {"provider": "google", "libelle": "Google Gemini", "pression": 23.0, "secours": False,
                 "sessions_actives": 0,
                 "fenetres": [{"fenetre": "5h", "utilisation": 23.0, "remise_le": "2026-11-25T02:10:00Z"}]},
            ],
        }
        resume = dbc.summary_state_accounts(vue, NOW)
        self.assertIn("88 %", resume)
        self.assertIn("23 %", resume)

        mem = dl.PreflightBrief(ttl_s=600)
        with self.assertRaises(RefusDomaine) as ctx:
            dl.check_agent_tool_preflight(
                tool_request="zcode", model_request=None, confirmer=False,
                memoire=mem, key_actor=(10, 3931), now=NOW, summary_credits=resume,
            )
        self.assertEqual(ctx.exception.status, 409)
        self.assertEqual(ctx.exception.body["error"], "choix_outil_a_confirmer")
        self.assertIn("88 %", ctx.exception.body["why"])
        self.assertIn("--level", ctx.exception.body["what_to_do"])
        self.assertIn("--confirm", ctx.exception.body["what_to_do"])

        # With confirmer=True: passes at the first try on a new actor.
        dl.check_agent_tool_preflight(
            tool_request="zcode", model_request=None, confirmer=True,
            memoire=dl.PreflightBrief(), key_actor=(11, 4000), now=NOW, summary_credits=resume,
        )

    def test_passation_et_consigne_urgence_signalent_trou_memoire_et_15_messages(self):
        p_sec = dbc.handoff_note_fallback(
            name_old="tactique-zcode@sentinel « Tactique — Game Director »",
            tool_old="zcode",
            provider_libelle="GLM Coding Plan",
            fenetre="5h",
            utilisation=100.0,
            paris_reset="02:55",
            tool_target="gemini",
            model_target="gemini-4-neon-medium",
            brief_initial="# Vieille passation de 21h53",
            start_old="2026-11-24T19:20:00Z",
            now=NOW,
            is_successor=True,
            actions_launched=[
                {"action_id": 7511, "role_demande": "Tactique — Socle Audio",
                 "fil_origine": 2806, "sujet": "Socle Audio", "etat": "faite", "ended_at": None},
            ],
        )
        self.assertIn("itself already a handoff", p_sec)
        self.assertIn("does not cover", p_sec)
        self.assertIn("action #7511", p_sec)
        self.assertIn("thread #2806", p_sec)
        self.assertIn("agora question", p_sec)

        thread_rows = [{"id": 2680, "sujet": "Tactique", "activite": "2026-11-24T22:10:00Z"}]
        msgs_15 = [
            {"id": 100 + i, "heure": f"23:{i:02d}", "auteur": "clara", "texte": f"Message {i}"}
            for i in range(15)
        ]
        enveloppe = dr.consigne(
            requester="Clara",
            old_session="tactique-zcode@sentinel « Tactique — Game Director »",
            handoff_note=p_sec,
            thread_rows=thread_rows,
            choix={"outil": "gemini", "modele": "gemini-4-neon-medium"},
            last_ones={2680: msgs_15},
            fallback_credit=True,
        )
        self.assertIn("EMERGENCY", enveloppe)
        self.assertIn("15 latest messages", enveloppe)
        self.assertIn("Message 14", enveloppe)
        self.assertNotIn("Ne relis pas tout un fil long", enveloppe)
        self.assertIn("agora question", enveloppe)


if __name__ == "__main__":
    unittest.main()
