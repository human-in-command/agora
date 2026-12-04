"""Pure unit tests for repository mandates (Lot 6).

Proves without opening a database or starting a server:
- domain validation of mandate scope and written exceptions;
- migration 115 -> 116 structure, DDL syntax, indexes, and exact invertibility;
- strict `403 interface_seulement` enforcement for every non-interface caller
  (agent sessions, liaison sessions, regular machine tokens, and even operator
  machine tokens) on both route guards and service calls;
- full lifecycle (grant -> read by owner agent -> modify -> revoke -> history
  preserved) via pure in-memory store fakes;
- strict owner-universe isolation (other users and liaison sessions cannot read
  or mutate mandates) and strict sealing (mandates never leak in shared thread
  sheets via `list_thread_sheets`).
"""

from __future__ import annotations

import json
from pathlib import Path
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.auth import MachineAuth  # noqa: E402
from sentinel_agora.v2.compat import migrations  # noqa: E402
from sentinel_agora.v2.db import repositories as rdb  # noqa: E402
from sentinel_agora.v2.domain import repositories as dom  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import repositories as routes_repo  # noqa: E402
from sentinel_agora.v2.services import repositories as svc  # noqa: E402


def _make_repo(
    repo_id: int = 1,
    *,
    owner_user_id: int = 1,
    display_name: str = "personal/alpha",
    canonical_key: str = "forge.internal/owner/alpha",
    current_version: int = 1,
) -> dict:
    return {
        "id": repo_id,
        "owner_user_id": owner_user_id,
        "canonical_key": canonical_key,
        "display_name": display_name,
        "status": "active",
        "current_version": current_version,
        "verified_at": None,
        "verified_by": None,
        "mark": None,
        "mark_reason": None,
        "mark_at": None,
        "mark_by": None,
        "merged_into_id": None,
        "merged_at": None,
        "merged_by": None,
        "created_at": "2026-12-01T10:00:00Z",
        "updated_at": "2026-12-01T10:00:00Z",
    }


def _make_version(repo_id: int = 1) -> dict:
    return {
        "id": 10,
        "repository_id": repo_id,
        "version": 1,
        "title": "Alpha Service",
        "mission": "Handles internal messaging.",
        "purpose": "Coordinates agent conversations.",
        "what_to_ask": ["routing"],
        "responsibilities": "Message delivery.",
        "out_of_scope": ["billing"],
        "status": "active",
        "references": [],
        "project_key": "ALPHA",
        "author_kind": "human",
        "author_label": "owner",
        "author_agent_id": None,
        "author_session_id": None,
        "author_machine": None,
        "reason": "init",
        "preflight_ok": True,
        "preflight_issues": [],
        "restored_from": None,
        "created_at": "2026-12-01T10:00:00Z",
    }


class MandateDomainTest(unittest.TestCase):
    def test_validate_mandate_fields_trims_and_enforces_bounds(self):
        cleaned = dom.validate_mandate_fields(
            scope="  Maintenance and releases  ",
            exceptions="  Verify before irreversible actions.  ",
        )
        self.assertEqual(cleaned["scope"], "Maintenance and releases")
        self.assertEqual(cleaned["exceptions"], "Verify before irreversible actions.")

        with self.assertRaises(RefusDomaine) as ctx:
            dom.validate_mandate_fields(scope="   ")
        self.assertEqual(ctx.exception.status, 422)
        self.assertEqual(ctx.exception.body["error"], "champ_invalide")

        with self.assertRaises(RefusDomaine) as ctx2:
            dom.validate_mandate_fields(scope="x" * (dom.MANDATE_SCOPE_MAX + 1))
        self.assertEqual(ctx2.exception.status, 422)

        with self.assertRaises(RefusDomaine) as ctx3:
            dom.validate_mandate_fields(scope="ok", exceptions="y" * (dom.MANDATE_EXCEPTIONS_MAX + 1))
        self.assertEqual(ctx3.exception.status, 422)

    def test_format_mandate_view(self):
        self.assertIsNone(dom.format_mandate_view(None))
        active = dom.format_mandate_view({
            "id": 7,
            "scope": "Routine ops",
            "exceptions": "Ask before deleting data.",
            "granted_at": "2026-12-01T10:00:00Z",
            "granted_by": "owner",
            "revoked_at": None,
            "revoked_by": None,
        })
        self.assertEqual(active["active"], True)
        self.assertEqual(active["scope"], "Routine ops")
        self.assertEqual(active["exceptions"], "Ask before deleting data.")
        self.assertEqual(active["granted_by"], "owner")

        revoked = dom.format_mandate_view({
            "id": 6,
            "scope": "Old ops",
            "exceptions": "",
            "granted_at": "2026-11-01T10:00:00Z",
            "granted_by": "owner",
            "revoked_at": "2026-12-01T10:00:00Z",
            "revoked_by": "owner",
        })
        self.assertEqual(revoked["active"], False)
        self.assertEqual(revoked["revoked_by"], "owner")

    def test_migration_115_to_116_schema_and_inverse(self):
        m = migrations.REPOSITORY_MANDATES
        self.assertEqual((m.from_version, m.to_version), (115, 116))
        self.assertEqual(migrations.LATEST, 116)
        self.assertIn("CREATE TABLE repository_mandates", rdb.REPOSITORY_MANDATES_SQL)
        self.assertIn("revoked_at", rdb.REPOSITORY_MANDATES_SQL)
        self.assertIn("revoked_by", rdb.REPOSITORY_MANDATES_SQL)
        self.assertIn("STRICT", rdb.REPOSITORY_MANDATES_SQL)
        self.assertEqual(len(rdb.REPOSITORY_MANDATES_INDEXES), 2)
        for step in m.steps:
            self.assertEqual(step.inverse().inverse(), step)


class MandateAccessControlTest(unittest.IsolatedAsyncioTestCase):
    def test_route_guard_rejects_every_non_interface_caller(self):
        non_interface_callers = [
            MachineAuth(machine_id=1, machine="box1", kind="machine", is_operator=False, token_id=1, user_id=1),
            MachineAuth(machine_id=1, machine="box1", kind="machine", is_operator=True, token_id=1, user_id=1),
            MachineAuth(machine_id=2, machine="app1", kind="application", is_operator=True, token_id=2, user_id=1),
            MachineAuth(machine_id=0, machine="owner", kind="interface", is_operator=False, token_id=0, user_id=1),
            MachineAuth(machine_id=0, machine="owner", kind="interface", is_operator=True, token_id=0, user_id=None),
        ]
        for m in non_interface_callers:
            with self.assertRaises(AgoraError) as ctx:
                routes_repo._require_interface_owner(m)
            self.assertEqual(ctx.exception.status, 403)
            self.assertEqual(ctx.exception.body["error"], "interface_seulement")

        valid_interface = MachineAuth(
            machine_id=0,
            machine="owner",
            kind="interface",
            is_operator=True,
            token_id=0,
            user_id=1,
            user_login="owner",
        )
        self.assertIs(routes_repo._require_interface_owner(valid_interface), valid_interface)

    async def test_service_layer_rejects_agents_liaisons_and_machine_tokens(self):
        forbidden_callers = [
            svc.Caller(user_id=1, is_operator=False, is_liaison=False, author_kind="agent", author_label="a@box1"),
            svc.Caller(user_id=1, is_operator=False, is_liaison=True, author_kind="agent", author_label="l@box1"),
            svc.Caller(
                user_id=1, is_operator=True, is_liaison=False, author_kind="human",
                author_label="box1", is_interface=False,
            ),
        ]
        for caller in forbidden_callers:
            with self.assertRaises(AgoraError) as ctx1:
                await svc.set_repository_mandate(None, caller, 1, scope="Deploy", exceptions="")
            self.assertEqual(ctx1.exception.status, 403)
            self.assertEqual(ctx1.exception.body["error"], "interface_seulement")

            with self.assertRaises(AgoraError) as ctx2:
                await svc.revoke_repository_mandate(None, caller, 1)
            self.assertEqual(ctx2.exception.status, 403)
            self.assertEqual(ctx2.exception.body["error"], "interface_seulement")


class MandateServiceLifecycleAndSealingTest(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.repo = _make_repo(1, owner_user_id=1)
        self.ver = _make_version(1)
        self.mandates: list[dict] = []
        self.owner_ui = svc.caller_from_operator(MachineAuth(
            machine_id=0, machine="owner", kind="interface", is_operator=True,
            token_id=0, user_id=1, user_login="owner",
        ))
        self.owner_agent = svc.Caller(
            user_id=1, is_operator=False, is_liaison=False,
            author_kind="agent", author_label="alpha-bot@box1",
        )
        self.liaison = svc.Caller(
            user_id=1, is_operator=False, is_liaison=True,
            author_kind="agent", author_label="liaison@box1",
        )
        self.other_ui = svc.caller_from_operator(MachineAuth(
            machine_id=0, machine="other", kind="interface", is_operator=True,
            token_id=0, user_id=2, user_login="other",
        ))

    def _active_mandate(self, repo_id: int):
        for m in reversed(self.mandates):
            if m["repository_id"] == repo_id and m["revoked_at"] is None:
                return dict(m)
        return None

    async def _fake_set_mandate(self, _db, *, owner_user_id, repository_id, scope, exceptions, granted_at, granted_by):
        for m in self.mandates:
            if m["repository_id"] == repository_id and m["revoked_at"] is None:
                m["revoked_at"] = granted_at
                m["revoked_by"] = granted_by
                m["active"] = False
        row = {
            "id": len(self.mandates) + 1,
            "owner_user_id": owner_user_id,
            "repository_id": repository_id,
            "scope": scope,
            "exceptions": exceptions,
            "granted_at": granted_at,
            "granted_by": granted_by,
            "revoked_at": None,
            "revoked_by": None,
            "active": True,
        }
        self.mandates.append(row)
        return dict(row)

    async def _fake_revoke_mandate(self, _db, *, repository_id, revoked_at, revoked_by):
        for m in reversed(self.mandates):
            if m["repository_id"] == repository_id and m["revoked_at"] is None:
                m["revoked_at"] = revoked_at
                m["revoked_by"] = revoked_by
                m["active"] = False
                return dict(m)
        return None

    def _patches(self):
        async def _get_repo(_db, rid):
            return self.repo if rid == 1 else None

        async def _list_repos(_db, uid, **_kw):
            return [self.repo] if uid == 1 else []

        async def _get_active(_db, rid):
            return self._active_mandate(rid)

        async def _list_active(_db, uid):
            if uid != 1:
                return {}
            act = self._active_mandate(1)
            return {1: act} if act else {}

        async def _list_hist(_db, rid):
            return [dict(m) for m in reversed(self.mandates) if m["repository_id"] == rid]

        return (
            mock.patch.object(rdb, "get_repository", side_effect=_get_repo),
            mock.patch.object(rdb, "resolve_active_repository", side_effect=lambda _db, r: r),
            mock.patch.object(rdb, "list_repositories", side_effect=_list_repos),
            mock.patch.object(rdb, "latest_versions_for_owner", new=mock.AsyncMock(return_value={1: self.ver})),
            mock.patch.object(rdb, "get_version", new=mock.AsyncMock(return_value=self.ver)),
            mock.patch.object(rdb, "list_versions", new=mock.AsyncMock(return_value=[self.ver])),
            mock.patch.object(rdb, "list_active_merges_for_target", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(rdb, "list_presences", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(rdb, "list_presences_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(rdb, "list_key_aliases", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(rdb, "list_all_key_aliases", new=mock.AsyncMock(return_value={})),
            mock.patch.object(rdb, "list_open_drifts", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(rdb, "list_open_drifts_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(rdb, "owner_agent_activity", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(rdb, "owner_agent_threads", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(rdb, "owner_machine_liveness", new=mock.AsyncMock(return_value={})),
            mock.patch.object(rdb, "owner_zdr_choices", new=mock.AsyncMock(return_value={})),
            mock.patch.object(rdb, "get_active_mandate", side_effect=_get_active),
            mock.patch.object(rdb, "list_active_mandates_for_owner", side_effect=_list_active),
            mock.patch.object(rdb, "list_mandate_history", side_effect=_list_hist),
            mock.patch.object(rdb, "set_repository_mandate", side_effect=self._fake_set_mandate),
            mock.patch.object(rdb, "revoke_repository_mandate", side_effect=self._fake_revoke_mandate),
        )

    async def test_grant_read_modify_revoke_and_isolation(self):
        patches = self._patches()
        for p in patches:
            p.start()
        try:
            # Initially no mandate
            initial = await svc.get_repository(None, self.owner_agent, 1)
            self.assertIsNone(initial["mandate"])

            # Revoking when none is active returns 404
            with self.assertRaises(AgoraError) as ctx:
                await svc.revoke_repository_mandate(None, self.owner_ui, 1)
            self.assertEqual(ctx.exception.status, 404)

            # Grant mandate from web interface
            granted = await svc.set_repository_mandate(
                None,
                self.owner_ui,
                1,
                scope="Routine maintenance and releases on this repository.",
                exceptions="Before any irreversible action or access change: verify, report, then act.",
            )
            self.assertTrue(granted["mandate"]["active"])
            self.assertEqual(granted["mandate"]["scope"], "Routine maintenance and releases on this repository.")
            self.assertEqual(
                granted["mandate"]["exceptions"],
                "Before any irreversible action or access change: verify, report, then act.",
            )
            self.assertEqual(granted["mandate"]["granted_by"], "owner")
            self.assertEqual(len(granted["mandate_history"]), 1)

            # Verifiable on the sheet by any agent in the owner's universe
            agent_view = await svc.get_repository(None, self.owner_agent, 1)
            self.assertEqual(agent_view["mandate"]["scope"], granted["mandate"]["scope"])
            self.assertTrue(agent_view["mandate"]["active"])

            # Also visible on owner list
            listed = await svc.list_repositories(None, self.owner_agent)
            self.assertEqual(listed["items"][0]["mandate"]["scope"], granted["mandate"]["scope"])

            # Modify mandate: previous archived in history, new one active
            updated = await svc.set_repository_mandate(
                None,
                self.owner_ui,
                1,
                scope="Full maintenance including staging deploys.",
                exceptions="Always confirm production schema drops.",
            )
            self.assertTrue(updated["mandate"]["active"])
            self.assertEqual(updated["mandate"]["scope"], "Full maintenance including staging deploys.")
            self.assertEqual(len(updated["mandate_history"]), 2)
            self.assertTrue(updated["mandate_history"][0]["active"])
            self.assertFalse(updated["mandate_history"][1]["active"])
            self.assertEqual(updated["mandate_history"][1]["revoked_by"], "owner")

            # Other user cannot read or mutate owner's repository mandate
            with self.assertRaises(AgoraError) as other_read:
                await svc.get_repository(None, self.other_ui, 1)
            self.assertEqual(other_read.exception.status, 404)

            with self.assertRaises(AgoraError) as other_write:
                await svc.set_repository_mandate(
                    None, self.other_ui, 1, scope="Hijack", exceptions=""
                )
            self.assertEqual(other_write.exception.status, 404)

            # Liaison sees nothing
            with self.assertRaises(AgoraError) as liaison_read:
                await svc.get_repository(None, self.liaison, 1)
            self.assertEqual(liaison_read.exception.status, 404)

            # Revoke active mandate
            revoked = await svc.revoke_repository_mandate(None, self.owner_ui, 1)
            self.assertIsNone(revoked["mandate"])
            self.assertEqual(len(revoked["mandate_history"]), 2)
            self.assertTrue(all(not m["active"] for m in revoked["mandate_history"]))

            # Agent immediately sees mandate is gone
            after_agent = await svc.get_repository(None, self.owner_agent, 1)
            self.assertIsNone(after_agent["mandate"])
        finally:
            for p in patches:
                p.stop()

    async def test_mandate_never_leaks_in_shared_thread_sheets(self):
        patches = self._patches()
        for p in patches:
            p.start()
        try:
            await svc.set_repository_mandate(
                None,
                self.owner_ui,
                1,
                scope="INTERNAL_MANDATE_SCOPE_SECRET",
                exceptions="INTERNAL_MANDATE_EXCEPTION_SECRET",
            )
            participants = [{
                "agent_id": 100,
                "agent_name": "alpha-bot",
                "agent_type": "claude",
                "agent_repo": "personal/alpha",
                "machine_id": 1,
                "owner_user_id": 1,
                "added_by": None,
                "added_by_type": "human",
                "thread_created_by_type": "human",
                "session_repository_id": 1,
                "session_repo_remote": "",
                "session_repo_root": "",
                "session_cwd": "",
            }]
            with (
                mock.patch.object(rdb, "thread_scope_info", new=mock.AsyncMock(return_value={"id": 42, "scope": "team", "state": "ouvert"})),
                mock.patch.object(rdb, "thread_participant_agents", new=mock.AsyncMock(return_value=participants)),
                mock.patch.object(rdb, "thread_active_gateways", new=mock.AsyncMock(return_value=[])),
                mock.patch.object(rdb, "list_thread_sheet_visibility", new=mock.AsyncMock(return_value={})),
            ):
                ext_res = await svc.list_thread_sheets(None, 42, viewer_user_id=None, is_operator_ui=False)
                other_res = await svc.list_thread_sheets(None, 42, viewer_user_id=2, is_operator_ui=False)
                ui_res = await svc.list_thread_sheets(None, 42, viewer_user_id=1, is_operator_ui=True)

            for payload in (ext_res, other_res, ui_res):
                raw = json.dumps(payload)
                self.assertNotIn("INTERNAL_MANDATE_SCOPE_SECRET", raw)
                self.assertNotIn("INTERNAL_MANDATE_EXCEPTION_SECRET", raw)
                self.assertNotIn('"mandate"', raw)
                self.assertNotIn('"mandate_history"', raw)
            self.assertEqual(ext_res, {"items": [], "count": 0})
            self.assertEqual(other_res["count"], 0)
            self.assertEqual(ui_res["count"], 1)
        finally:
            for p in patches:
                p.stop()


if __name__ == "__main__":
    unittest.main()
