"""The reserved level: Fable only, asked by name, never replaced, never a fallback."""

import unittest
from datetime import datetime, timezone
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import model_descriptions as cat
from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.services.launch import launching

NOW = datetime(2026, 11, 30, 12, 0, tzinfo=timezone.utc)
OFFERS = [{"outil": "claude-code", "modeles": []}, {"outil": "gemini", "modeles": []}]


def view(anthropic=10.0, google=10.0):
    def account(provider, used):
        return {"provider": provider, "pression": used, "fenetres": [
            {"fenetre": "semaine", "utilisation": used, "remise_le": "2026-12-02T10:00:00Z"}]}
    return {"comptes": [account("anthropic", anthropic), account("google", google)]}


def pick(rang, **used):
    return dbc.choose_best_candidate(rang=rang, arbitration_preview=view(**used),
                                     offers_machine=OFFERS, now=NOW)


class ReservedLevelTest(unittest.TestCase):
    def test_fable_alone_serves_the_level(self):
        self.assertEqual(
            [k for k in cat.all_keys() if cat.describe_model(k).get("rang") == arb.RESERVED_RANK],
            ["claude-fable-5-2"])
        for word in ("no-one-else", "no one else", "50"):
            self.assertEqual(dbc.rank_of_level(word), arb.RESERVED_RANK)
        self.assertEqual(pick(50)["modele_catalogue"], "claude-fable-5-2")
        # Near the limit it is still Fable.
        self.assertEqual(pick(50, anthropic=95.0)["modele_catalogue"], "claude-fable-5-2")

    def test_nothing_stands_in_for_it(self):
        self.assertIsNone(pick(50, anthropic=100.0))
        self.assertEqual(dbc.reserved_return(view(anthropic=100.0), NOW), "02/12 11:00")
        self.assertIsNone(dbc.reserved_return(view(), NOW))

    def test_it_is_never_a_fallback(self):
        for rang in (10, 20, 30, 40):
            cand = pick(rang, google=100.0)
            if cand is not None:
                self.assertNotEqual(cand["modele_catalogue"], "claude-fable-5-2", rang)

    def test_older_fable_versions_stay_out_of_the_levels(self):
        for model in ("claude-fable-5-1", "claude-fable-5"):
            self.assertGreater(cat.describe_model(model)["rang"], arb.MAX_ARBITRABLE_RANK)
            self.assertTrue(dbc.inherits_at_relay(model))
        self.assertEqual(dbc.rank_of_session("claude-fable-5-2"), arb.RESERVED_RANK)


class ReservedLevelHumanOnlyTest(unittest.IsolatedAsyncioTestCase):
    async def test_agent_cannot_request_reserved_level(self):
        agent_actor = SimpleNamespace(
            is_agent=True, agent_id=10, session_id=100, handle="bot@host",
        )
        with patch("sentinel_agora.v2.services.availability.launch_guard", new=AsyncMock()), \
             patch.object(launching, "owner_of", new=AsyncMock(return_value=1)), \
             patch.object(launching, "check_machine", new=AsyncMock()), \
             patch.object(launching.cdb, "installations", new=AsyncMock(return_value=[])), \
             patch.object(launching, "offers", new=AsyncMock(return_value=[])):
            with self.assertRaises(AgoraError) as ctx:
                await launching._preparer(
                    db=None, config=None, caller_actor=agent_actor, thread_id=None,
                    data={"machine": "sentinel", "niveau": "no-one-else", "role": "Test"},
                )
        self.assertEqual(ctx.exception.status, 403)
        self.assertEqual(ctx.exception.body["error"], "reserved_level_human_only")


if __name__ == "__main__":
    unittest.main()
