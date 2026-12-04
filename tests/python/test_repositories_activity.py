"""Pure unit tests for project activity scoring, machine online status, ZDR flag, and weighted search."""

from __future__ import annotations

from datetime import datetime, timezone
from pathlib import Path
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import repositories as dom  # noqa: E402
from sentinel_agora.v2.services import repositories as svc  # noqa: E402


T_NOW = datetime(2026, 12, 1, 12, 0, 0, tzinfo=timezone.utc)


def _repo(repo_id: int, key: str, display_name: str, *, status: str = "active") -> dict:
    return {
        "id": repo_id,
        "owner_user_id": 1,
        "canonical_key": key,
        "display_name": display_name,
        "status": status,
        "current_version": 1,
        "verified_at": None,
        "verified_by": None,
        "mark": None,
        "mark_reason": None,
        "mark_at": None,
        "mark_by": None,
        "merged_into_id": None,
        "created_at": "2026-10-01T00:00:00Z",
        "updated_at": "2026-11-29T00:00:00Z",
    }


def _sheet(repo_id: int, title: str, mission: str, purpose: str = "") -> dict:
    return {
        "id": repo_id,
        "repository_id": repo_id,
        "version": 1,
        "title": title,
        "mission": mission,
        "purpose": purpose,
        "what_to_ask": [],
        "responsibilities": "",
        "out_of_scope": [],
        "status": "active",
        "references": [],
        "project_key": None,
        "author_kind": "human",
        "author_label": "owner",
        "author_agent_id": None,
        "author_session_id": None,
        "author_machine": None,
        "reason": "init",
        "preflight_ok": True,
        "preflight_issues": [],
        "restored_from": None,
        "created_at": "2026-11-29T00:00:00Z",
    }


def _presence(repo_id: int, machine_id: int, machine: str, path: str, role: str = "") -> dict:
    return {
        "id": repo_id * 10 + machine_id,
        "repository_id": repo_id,
        "machine_id": machine_id,
        "machine": machine,
        "path": path,
        "role": role,
        "archived_at": None,
        "updated_at": "2026-11-29T00:00:00Z",
        "updated_by": "owner",
        "measured": None,
    }


class ZdrDomainTest(unittest.TestCase):
    def test_compute_zdr_required_safe_by_default_and_respects_exclusions(self):
        # No active presence -> safe default True.
        self.assertTrue(dom.compute_zdr_required([], {}))
        # Explicit exclusion on the only presence -> False.
        p1 = _presence(1, 1, "server1", "/srv/public-app")
        choices = {1: {"repository_zdr": {"/srv/public-app": "exclu"}}}
        self.assertFalse(dom.compute_zdr_required([p1], choices))
        # If a second active presence is not excluded -> True.
        p2 = _presence(1, 2, "laptop", "/home/u/public-app")
        self.assertTrue(dom.compute_zdr_required([p1, p2], choices))
        # If both active presences are excluded -> False.
        choices2 = {
            1: {"repository_zdr": {"/srv/public-app": "exclu"}},
            2: {"repository_zdr": {"/home/u/public-app": "exclu"}},
        }
        self.assertFalse(dom.compute_zdr_required([p1, p2], choices2))


class RepositoryActivityServiceTest(unittest.IsolatedAsyncioTestCase):
    def setUp(self) -> None:
        self.caller = svc.Caller(
            user_id=1,
            is_operator=True,
            is_liaison=False,
            author_kind="human",
            author_label="owner",
            machine_id=1,
            machine_name="server1",
        )
        self.repos = [
            _repo(1, "forge.example.org/u/billing", "personal/billing"),
            _repo(2, "forge.example.org/u/ops-live", "personal/ops-live"),
            _repo(3, "forge.example.org/u/ops-idle", "personal/ops-idle"),
        ]
        self.versions = {
            1: _sheet(1, "Billing", "Invoice ledger and exports.", "Tracks receipts."),
            2: _sheet(2, "Live Ops", "Handles deployment pipelines.", "Also links to billing reports."),
            3: _sheet(3, "Idle Ops", "Handles deployment pipelines.", "Legacy scripts."),
        }
        self.presences = {
            1: [_presence(1, 2, "laptop", "/home/u/billing", "dev")],
            2: [
                _presence(2, 1, "server1", "/srv/ops-live", "prod"),
                _presence(2, 2, "laptop", "/home/u/ops-live", "dev"),
            ],
            3: [_presence(3, 2, "laptop", "/home/u/ops-idle", "dev")],
        }
        self.activity = [
            {
                "agent_id": 1,
                "name": "ops-claude",
                "machine": "server1",
                "agent_type": "claude",
                "repo": "ops-live",
                "session_count": 3,
                "open_session_count": 1,
                "last_seen_at": "2026-12-01T11:55:00Z",
                "cwds": "/srv/ops-live",
            },
        ]
        self.threads = [
            {"agent_id": 1, "thread_id": 10, "state": "ouvert", "last_activity_at": "2026-12-01T11:50:00Z"},
        ]
        self.liveness = {
            1: {"connector_seen_at": "2026-12-01T11:59:30Z", "session_seen_at": "2026-12-01T11:55:00Z"},
            2: {"connector_seen_at": "2026-11-20T08:00:00Z", "session_seen_at": None},
        }
        self.zdr_choices = {
            2: {"repository_zdr": {"/home/u/ops-idle": "exclu"}},
        }
        self.machines = [
            {"id": 1, "name": "server1", "kind": "machine"},
            {"id": 2, "name": "laptop", "kind": "machine"},
        ]

    def _patch_store(self):
        return mock.patch.multiple(
            svc.rdb,
            list_repositories=mock.AsyncMock(return_value=self.repos),
            latest_versions_for_owner=mock.AsyncMock(return_value=self.versions),
            list_presences_for_owner=mock.AsyncMock(return_value=self.presences),
            list_all_key_aliases=mock.AsyncMock(return_value={}),
            list_open_drifts_for_owner=mock.AsyncMock(return_value={}),
            list_active_mandates_for_owner=mock.AsyncMock(return_value={}),
            owner_agent_activity=mock.AsyncMock(return_value=self.activity),
            owner_agent_threads=mock.AsyncMock(return_value=self.threads),
            owner_machine_liveness=mock.AsyncMock(return_value=self.liveness),
            owner_zdr_choices=mock.AsyncMock(return_value=self.zdr_choices),
            list_forge_aliases=mock.AsyncMock(return_value=[]),
            owner_machines=mock.AsyncMock(return_value=self.machines),
        )

    async def test_overview_orders_by_activity_and_exposes_machine_online_and_zdr(self):
        with self._patch_store(), mock.patch("sentinel_agora.v2.clock.now_dt", return_value=T_NOW):
            data = await svc.ui_overview(object(), self.caller)

        self.assertEqual([i["display_name"] for i in data["items"]], [
            "personal/ops-live",
            "personal/billing",
            "personal/ops-idle",
        ])
        by_name = {i["display_name"]: i for i in data["items"]}

        live = by_name["personal/ops-live"]
        self.assertGreater(live["activity_score"], 0)
        self.assertEqual(live["activity"]["live_sessions"], 1)
        self.assertEqual(live["activity"]["open_threads"], 1)
        self.assertTrue(live["zdr_required"])
        self.assertEqual(
            {p["machine"]: p["machine_online"] for p in live["presences"]},
            {"server1": True, "laptop": False},
        )
        self.assertTrue(by_name["personal/billing"]["zdr_required"])
        self.assertFalse(by_name["personal/ops-idle"]["zdr_required"])

        self.assertEqual(
            {m["name"]: m["online"] for m in data["machines"]},
            {"server1": True, "laptop": False},
        )

    async def test_search_and_who_handles_weight_activity_without_overriding_exact_match(self):
        with self._patch_store(), mock.patch("sentinel_agora.v2.clock.now_dt", return_value=T_NOW):
            deploy_list = await svc.list_repositories(object(), self.caller, query="deployment")
            billing_list = await svc.list_repositories(object(), self.caller, query="billing")
            deploy_wh = await svc.who_handles(object(), self.caller, "deployment")
            billing_wh = await svc.who_handles(object(), self.caller, "billing")

        self.assertEqual([i["display_name"] for i in deploy_list["items"]], [
            "personal/ops-live",
            "personal/ops-idle",
        ])
        self.assertEqual([r["display_name"] for r in deploy_wh["results"]], [
            "personal/ops-live",
            "personal/ops-idle",
        ])
        self.assertEqual(deploy_wh["results"][0]["machines"], [
            {"machine": "server1", "online": True},
            {"machine": "laptop", "online": False},
        ])
        self.assertEqual(deploy_wh["results"][1]["machines"], [
            {"machine": "laptop", "online": False},
        ])

        self.assertEqual(billing_list["items"][0]["display_name"], "personal/billing")
        self.assertEqual(billing_wh["results"][0]["display_name"], "personal/billing")


if __name__ == "__main__":
    unittest.main()
