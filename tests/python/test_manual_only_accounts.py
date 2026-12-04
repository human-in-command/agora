"""Manual-only tool account exclusion: pure arbiter, failover, and service rules."""

from __future__ import annotations

import unittest
from contextlib import asynccontextmanager
from datetime import datetime, timezone

from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.services import model_selection as arb_svc
from sentinel_agora.v2.services.capabilities import accounts as accounts_svc

NOW = datetime(2026, 11, 29, 1, 0, 0, tzinfo=timezone.utc)
FUTURE = "2026-11-30T01:00:00Z"
FREE_MODEL = "openrouter/nvidia/nemotron-3.5-super-vl:free"


class _FakeOp:
    def __init__(self, user_id: int, label: str = "owner"):
        self.user_id = user_id
        self.machine = label
        self.is_operator = True


class _FakeCursor:
    def __init__(self, con):
        self._con = con

    async def execute(self, sql, params=()):
        if "INSERT INTO tool_account_choices" in sql:
            account_id, kind, state, decided_at, decided_by = params
            self._con.choices[(int(account_id), str(kind))] = {
                "state": state, "decided_at": decided_at, "decided_by": decided_by,
            }


class _FakeDb:
    """In-memory fake implementing only the queries touched by account choices
    and server-side arbitration (no SQLite connection)."""

    def __init__(self, comptes, quotas):
        self.comptes = comptes
        self.quotas = quotas
        self.choices: dict[tuple[int, str], dict] = {}

    @asynccontextmanager
    async def transaction(self):
        yield _FakeCursor(self)

    async def fetchall(self, sql, params=()):
        if "FROM tool_account_choices" in sql:
            return [
                {"tool_account_id": aid}
                for (aid, kind), row in self.choices.items()
                if kind == "manual_only" and row["state"] == "confirmed"
            ]
        if "FROM tool_accounts a JOIN tool_account_choices" in sql:
            owner = params[0]
            confirmed = {
                aid for (aid, kind), row in self.choices.items()
                if kind == "manual_only" and row["state"] == "confirmed"
            }
            return [
                {"provider": c["provider"]}
                for c in self.comptes
                if c.get("proprietaire") == owner and c["id"] in confirmed
            ]
        if "FROM tool_accounts" in sql:
            return self.comptes
        if "FROM quotas" in sql:
            return self.quotas
        return []


class ManualOnlyPureArbiterTest(unittest.TestCase):
    def test_arbiter_excludes_manual_only_at_every_rank_including_small_hands(self):
        models = [
            arb.AvailableModel("claude-haiku-4-5", 10, "anthropic", outil="claude-code"),
            arb.AvailableModel("gemini-3-flash", 10, "google", outil="gemini"),
            arb.AvailableModel("claude-sonnet-4-6", 20, "anthropic", outil="claude-code"),
            arb.AvailableModel("glm-5.4", 20, "zai", outil="zcode"),
        ]
        accounts = {
            "anthropic": arb.Account("anthropic", {"semaine": 5.0}),
            "google": arb.Account("google", {"semaine": 50.0}),
            "zai": arb.Account("zai", {"semaine": 60.0}),
        }
        a = arb.Arbiter(manuel_seulement=frozenset({"anthropic"}))
        self.assertEqual([m.compte for m in a.eligibles(models)], ["google", "zai"])
        self.assertEqual([m.compte for m in a.category(models, 10)], ["google"])
        chosen_10 = a.choose(models, accounts, 10)
        self.assertIsNotNone(chosen_10)
        self.assertEqual(chosen_10[0].compte, "google")
        chosen_20 = a.choose(models, accounts, 20)
        self.assertIsNotNone(chosen_20)
        self.assertEqual(chosen_20[0].compte, "zai")
        fb = a.fold(models, accounts, 30)
        self.assertIsNotNone(fb)
        self.assertEqual(fb[0].compte, "zai")

    def test_credit_failover_never_picks_manual_only_even_for_small_hands(self):
        preview = {
            "comptes": [
                {
                    "provider": "anthropic",
                    "libelle": "Claude",
                    "pression": 5.0,
                    "secours": False,
                    "manuel_seulement": True,
                    "fenetres": [{"fenetre": "semaine", "utilisation": 5.0, "remise_le": FUTURE}],
                },
                {
                    "provider": "zai",
                    "libelle": "GLM",
                    "pression": 65.0,
                    "secours": False,
                    "manuel_seulement": False,
                    "fenetres": [{"fenetre": "5h", "utilisation": 65.0, "remise_le": FUTURE}],
                },
                {
                    "provider": "openrouter",
                    "libelle": "OpenRouter (OpenCode)",
                    "pression": 2.0,
                    "secours": True,
                    "manuel_seulement": False,
                    "fenetres": [{"fenetre": "jour", "utilisation": 2.0, "remise_le": FUTURE}],
                },
            ]
        }
        offers = [
            {"outil": "claude-code", "modeles": [{"id": "claude-sonnet-4-6"}, {"id": "claude-haiku-4-5"}]},
            {"outil": "zcode", "modeles": [{"id": "glm-5.4"}]},
            {"outil": "opencode", "modeles": [{"id": FREE_MODEL}]},
        ]
        cand_20 = dbc.choose_best_candidate(
            rang=20, arbitration_preview=preview, offers_machine=offers, now=NOW, zdr_required=True,
        )
        self.assertIsNotNone(cand_20)
        self.assertEqual(cand_20["provider"], "zai")

        # Small-hands on non-ZDR repository still prefers OpenRouter Free, never manual-only.
        cand_10 = dbc.choose_best_candidate(
            rang=10, arbitration_preview=preview, offers_machine=offers, now=NOW, zdr_required=False,
        )
        self.assertIsNotNone(cand_10)
        self.assertEqual(cand_10["provider"], "openrouter")
        self.assertEqual(cand_10["outil"], "opencode")

        sw = dbc.target_switch(
            tool_actuel="zcode", model_actuel="glm-5.4", provider_exclu="zai",
            arbitration_preview=preview, offers_machine=offers, now=NOW, zdr_required=True,
        )
        self.assertIsNone(sw)

        summary = dbc.summary_state_accounts(preview, NOW)
        self.assertIn("GLM", summary)
        self.assertNotIn("Claude", summary)
        self.assertNotIn("OpenRouter", summary)

    def test_manual_only_openrouter_is_excluded_even_for_small_hands(self):
        preview = {
            "comptes": [
                {
                    "provider": "openrouter",
                    "libelle": "OpenRouter (OpenCode)",
                    "pression": 0.0,
                    "secours": True,
                    "manuel_seulement": True,
                    "fenetres": [{"fenetre": "jour", "utilisation": 0.0, "remise_le": FUTURE}],
                },
            ]
        }
        offers = [{"outil": "opencode", "modeles": [{"id": FREE_MODEL}]}]
        cand = dbc.choose_best_candidate(
            rang=10, arbitration_preview=preview, offers_machine=offers, now=NOW, zdr_required=False,
        )
        self.assertIsNone(cand)


class ManualOnlyServiceTest(unittest.IsolatedAsyncioTestCase):
    async def test_toggle_manual_only_updates_quotas_and_arbitration_view(self):
        comptes = [
            {"id": 10, "provider": "anthropic", "libelle": "Claude", "type": "abonnement",
             "capacites": None, "cree_le": "", "cle": "anthropic:1", "proprietaire": 1},
            {"id": 11, "provider": "zai", "libelle": "GLM", "type": "abonnement",
             "capacites": None, "cree_le": "", "cle": "zai:1", "proprietaire": 1},
        ]
        quotas = [
            {"compte_id": 10, "scope": "", "fenetre": "semaine", "utilisation": 10.0,
             "remise_le": FUTURE, "mesure_le": "", "source": "s", "fiabilite": "officiel", "machine": "m1"},
            {"compte_id": 11, "scope": "", "fenetre": "semaine", "utilisation": 45.0,
             "remise_le": FUTURE, "mesure_le": "", "source": "s", "fiabilite": "officiel", "machine": "m1"},
        ]
        db = _FakeDb(comptes, quotas)
        op = _FakeOp(1, "alice-ui")

        before = await arb_svc.vue(db, 1)
        self.assertEqual(before["niveaux"][20]["compte"], "anthropic")
        self.assertFalse({c["provider"]: c for c in before["comptes"]}["anthropic"]["manuel_seulement"])

        res = await accounts_svc.set_manual_only(db, op, 10, True)
        self.assertEqual(res, {"compte_id": 10, "manuel_seulement": True})

        qview = await accounts_svc.quotas_of(db, 1)
        by_id = {c["id"]: c for c in qview["comptes"]}
        self.assertTrue(by_id[10]["manuel_seulement"])
        self.assertFalse(by_id[11]["manuel_seulement"])

        after = await arb_svc.vue(db, 1)
        self.assertEqual(after["niveaux"][20]["compte"], "zai")
        self.assertTrue({c["provider"]: c for c in after["comptes"]}["anthropic"]["manuel_seulement"])

        other = _FakeOp(2, "bob-ui")
        with self.assertRaises(AgoraError) as ctx:
            await accounts_svc.set_manual_only(db, other, 10, True)
        self.assertEqual(ctx.exception.status, 404)

        res2 = await accounts_svc.set_manual_only(db, op, 10, False)
        self.assertEqual(res2, {"compte_id": 10, "manuel_seulement": False})
        restored = await arb_svc.vue(db, 1)
        self.assertEqual(restored["niveaux"][20]["compte"], "anthropic")


if __name__ == "__main__":
    unittest.main()
