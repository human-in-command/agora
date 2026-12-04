"""Pure sealing, thread-sheet sharing, and published-services unit tests.

Proves without opening a database or starting a server that code guests, other
users, and liaison sessions:
- NEVER receive any directory sheet on `/api/v3/threads/{thread_id}/sheets`
  (`{"items": [], "count": 0}`);
- receive neutral 404 / empty lists on directory reads (`list_repositories`,
  `get_repository`, `get_repository_by_name`, `who_handles`) and cannot infer
  another owner's repos;
- see on `list_services` ONLY `published` services targeting their audience
  (never `draft`, never `withdrawn`, never other teams, never internal fields);
- cannot approve/hide a thread sheet or publish/withdraw a service as an agent
  or machine token (strict 403);
- enforce collector-only access (`403 collector_only`) on published-service
  auditing and exposure writes, flagging public unauthenticated exposure gaps;
- and that an owner's non-liaison session participating in an open thread with
  an external participant keeps full internal directory access while receiving
  a confidentiality reminder on welcome and on every directory lookup
  (`list_repositories`, `get_repository`, `get_repository_by_name`, `who_handles`).
"""

from __future__ import annotations

import json
from pathlib import Path
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.auth import MachineAuth, require_operator  # noqa: E402
from sentinel_agora.v2.domain import repositories as dom  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from sentinel_agora.v2.routes import repositories as routes_repo  # noqa: E402
from sentinel_agora.v2.services import repositories as svc  # noqa: E402

FORBIDDEN_INTERNAL_KEYS = frozenset({
    "display_name",
    "canonical_key",
    "key_aliases",
    "references",
    "project_key",
    "presences",
    "active_agents",
    "history",
    "versions",
    "mark",
    "mark_reason",
    "zdr_required",
    "author_label",
    "author_machine",
    "repository_id",
    "owner_user_id",
    "mandate",
    "mandate_history",
})

FORBIDDEN_EXTERNAL_SERVICE_KEYS = frozenset({
    "repository_id",
    "repository_display_name",
    "exposure",
    "exposure_measured_at",
    "exposure_measured_by",
    "exposure_audit",
    "created_by",
    "published_by",
    "withdrawn_by",
    "owner_user_id",
})


def _make_repo(
    repo_id: int,
    *,
    owner_user_id: int = 1,
    display_name: str = "internal/billing-core",
    canonical_key: str = "forge.internal/alice/billing-core",
    current_version: int = 1,
    mark: str | None = None,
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
        "mark": mark,
        "mark_reason": "preflight failed" if mark else None,
        "mark_at": None,
        "mark_by": None,
        "merged_into_id": None,
        "merged_at": None,
        "merged_by": None,
        "created_at": "2026-12-01T10:00:00Z",
        "updated_at": "2026-12-01T10:00:00Z",
    }


def _make_version(
    repo_id: int,
    *,
    title: str = "Billing Engine",
    mission: str = "Processes recurring invoices and receipts.",
    preflight_ok: bool = True,
) -> dict:
    return {
        "id": repo_id * 10,
        "repository_id": repo_id,
        "version": 1,
        "title": title,
        "mission": mission,
        "purpose": "Core invoicing workflow.",
        "what_to_ask": ["invoice generation"],
        "responsibilities": "Invoice calculation and exports.",
        "out_of_scope": ["identity management"],
        "status": "active",
        "references": [{"topic": "auth", "target_display_name": "internal/secret-vault"}],
        "project_key": "BILL",
        "author_kind": "human",
        "author_label": "alice",
        "author_agent_id": None,
        "author_session_id": None,
        "author_machine": "workstation-a",
        "reason": "initial",
        "preflight_ok": preflight_ok,
        "preflight_issues": [],
        "restored_from": None,
        "created_at": "2026-12-01T10:00:00Z",
    }


def _caller(
    *,
    user_id: int = 1,
    is_operator: bool = False,
    is_liaison: bool = False,
    session_id: int | None = 10,
    agent_id: int | None = 100,
    label: str = "billing-bot@workstation-a",
) -> svc.Caller:
    return svc.Caller(
        user_id=user_id,
        is_operator=is_operator,
        is_liaison=is_liaison,
        author_kind="human" if is_operator else "agent",
        author_label=label,
        session_id=None if is_operator else session_id,
        agent_id=None if is_operator else agent_id,
    )


class PureDomainSharingAndServicesTests(unittest.TestCase):
    def test_project_showable_sheet_strips_all_internal_fields(self):
        version = {
            **_make_version(42),
            "display_name": "pro/secret-billing",
            "canonical_key": "forge.internal/acme/secret-billing",
            "presences": [{"machine": "prod-1", "path": "/srv/billing"}],
            "active_agents": [{"handle": "claude@prod-1"}],
            "mark": None,
            "zdr_required": True,
        }
        projected = dom.project_showable_sheet(version)
        self.assertEqual(set(projected.keys()), set(dom.SHOWABLE_SHEET_FIELDS))
        self.assertTrue(FORBIDDEN_INTERNAL_KEYS.isdisjoint(projected.keys()))
        self.assertEqual(projected["title"], "Billing Engine")

    def test_compute_thread_sheet_state_matrix(self):
        self.assertEqual(
            dom.compute_thread_sheet_state(
                showable_outside=False, explicit_state="approved", needs_human_approval=False
            ),
            "not_showable",
        )
        self.assertEqual(
            dom.compute_thread_sheet_state(
                showable_outside=True, explicit_state="hidden", needs_human_approval=False
            ),
            "hidden",
        )
        self.assertEqual(
            dom.compute_thread_sheet_state(
                showable_outside=True, explicit_state=None, needs_human_approval=True
            ),
            "pending",
        )
        self.assertEqual(
            dom.compute_thread_sheet_state(
                showable_outside=True, explicit_state="approved", needs_human_approval=True
            ),
            "approved",
        )
        self.assertEqual(
            dom.compute_thread_sheet_state(
                showable_outside=True, explicit_state=None, needs_human_approval=False
            ),
            "approved",
        )

    def test_is_agent_opened_gateway_distinguishes_human_from_agent(self):
        self.assertFalse(dom.is_agent_opened_gateway("Alice"))
        self.assertFalse(dom.is_agent_opened_gateway("alice@agora"))
        self.assertTrue(dom.is_agent_opened_gateway("billing-bot@workstation-a"))

    def test_audit_service_exposure_flags_public_unauthenticated_gap(self):
        exp_bad = dom.normalize_exposure_payload({
            "public": True,
            "auth_required": False,
            "bind_scope": "public",
            "endpoints": ["https://billing.example.org"],
        })
        audit_bad = dom.audit_service_exposure(
            exp_bad, audience_kind="team", audience_target="alpha"
        )
        self.assertTrue(audit_bad["dangerous_gap"])
        self.assertEqual(audit_bad["severity"], "high")
        self.assertEqual(audit_bad["code"], "public_unauthenticated_exposure")

        exp_ok = dom.normalize_exposure_payload({
            "public": True,
            "auth_required": True,
            "bind_scope": "public",
        })
        audit_ok = dom.audit_service_exposure(
            exp_ok, audience_kind="team", audience_target="alpha"
        )
        self.assertFalse(audit_ok["dangerous_gap"])
        self.assertEqual(audit_ok["severity"], "ok")

    def test_welcome_sheet_shared_external_threads_reminder_zero_cost_when_empty(self):
        self.assertEqual(welcome_sheet._shared_external_threads([]), [])
        self.assertEqual(welcome_sheet._shared_external_threads(None), [])
        lines = welcome_sheet._shared_external_threads([12, 34])
        self.assertEqual(len(lines), 1)
        self.assertIn("#12, #34", lines[0])
        self.assertIn("Internal project directory", lines[0])
        self.assertIn("never disclose project names, sheets, or the existence of other projects", lines[0])


class PureSealingServiceAndGuardTests(unittest.IsolatedAsyncioTestCase):
    async def test_directory_sealing_for_other_user_and_liaison(self):
        alice_repo = _make_repo(1, owner_user_id=1)
        bob_caller = _caller(user_id=2, is_operator=False, is_liaison=False, session_id=20, label="bob-bot@box2")
        liaison_caller = _caller(user_id=1, is_operator=False, is_liaison=True, session_id=30, label="liaison@box1")

        with (
            mock.patch.object(svc.rdb, "list_repositories", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "latest_versions_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "list_presences_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "list_all_key_aliases", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "list_open_drifts_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "list_active_mandates_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "owner_agent_activity", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "owner_agent_threads", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "owner_machine_liveness", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "owner_zdr_choices", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "get_repository", new=mock.AsyncMock(return_value=alice_repo)),
            mock.patch.object(svc.rdb, "resolve_active_repository", new=mock.AsyncMock(return_value=alice_repo)),
            mock.patch.object(svc.rdb, "session_shared_external_threads", new=mock.AsyncMock(return_value=[])),
        ):
            for c in (bob_caller, liaison_caller):
                listed = await svc.list_repositories(None, c)
                self.assertEqual(listed["items"], [])
                wh = await svc.who_handles(None, c, "invoices")
                self.assertEqual(wh["results"], [])
                with self.assertRaises(AgoraError) as ctx:
                    await svc.get_repository(None, c, 1)
                self.assertEqual(ctx.exception.status, 404)

    async def test_thread_sheets_sealing_approval_hide_and_immediate_removal(self):
        clean_repo = _make_repo(1, owner_user_id=1, display_name="internal/billing-core", mark=None)
        vault_repo = _make_repo(2, owner_user_id=1, display_name="internal/secret-vault", mark="to_review")
        clean_ver = _make_version(1, title="Billing Engine", preflight_ok=True)
        vault_ver = _make_version(2, title="Secret Vault", preflight_ok=False)

        participants = [
            {
                "agent_id": 101,
                "session_id": 10,
                "added_by": 99,
                "added_by_type": "humain",
                "thread_created_by_type": "humain",
                "agent_name": "billing-bot",
                "agent_type": "claude",
                "agent_repo": "billing-core",
                "machine_id": 1,
                "machine_name": "workstation-a",
                "owner_user_id": 1,
                "session_repository_id": 1,
                "session_cwd": "/home/alice/billing-core",
                "session_repo_root": "/home/alice/billing-core",
                "session_repo_remote": "",
            },
            {
                "agent_id": 102,
                "session_id": 11,
                "added_by": 99,
                "added_by_type": "humain",
                "thread_created_by_type": "humain",
                "agent_name": "vault-bot",
                "agent_type": "claude",
                "agent_repo": "secret-vault",
                "machine_id": 1,
                "machine_name": "workstation-a",
                "owner_user_id": 1,
                "session_repository_id": 2,
                "session_cwd": "/home/alice/secret-vault",
                "session_repo_root": "/home/alice/secret-vault",
                "session_repo_remote": "",
            },
        ]
        # Gateway opened by an agent -> sheets stay pending until human approves
        gateways = [{"id": 5, "thread_id": 77, "created_by": "billing-bot@workstation-a"}]
        visibility: dict[int, dict] = {}

        async def _get_repo(_db, rid):
            return {1: clean_repo, 2: vault_repo}.get(rid)

        async def _get_ver(_db, rid, _v):
            return {1: clean_ver, 2: vault_ver}.get(rid)

        async def _upsert_vis(_db, *, thread_id, repository_id, owner_user_id, state, now, by):
            visibility[repository_id] = {
                "thread_id": thread_id,
                "repository_id": repository_id,
                "owner_user_id": owner_user_id,
                "state": state,
                "decided_at": now,
                "decided_by": by,
            }
            return visibility[repository_id]

        with (
            mock.patch.object(svc.rdb, "thread_scope_info", new=mock.AsyncMock(return_value={"id": 77, "scope": "personal", "owner_user_id": 1})),
            mock.patch.object(svc.rdb, "thread_participant_agents", new=mock.AsyncMock(side_effect=lambda _db, _tid: list(participants))),
            mock.patch.object(svc.rdb, "thread_active_gateways", new=mock.AsyncMock(return_value=gateways)),
            mock.patch.object(svc.rdb, "list_thread_sheet_visibility", new=mock.AsyncMock(side_effect=lambda _db, _tid: dict(visibility))),
            mock.patch.object(svc.rdb, "upsert_thread_sheet_visibility", new=mock.AsyncMock(side_effect=_upsert_vis)),
            mock.patch.object(svc.rdb, "get_repository", new=mock.AsyncMock(side_effect=_get_repo)),
            mock.patch.object(svc.rdb, "resolve_active_repository", new=mock.AsyncMock(side_effect=lambda _db, r: r)),
            mock.patch.object(svc.rdb, "get_version", new=mock.AsyncMock(side_effect=_get_ver)),
        ):
            # 1. Guest, other user, and liaison ALWAYS receive empty list before approval
            for ext_kwargs in (
                {"viewer_user_id": None, "is_operator_ui": False, "is_liaison": False},
                {"viewer_user_id": 2, "is_operator_ui": False, "is_liaison": False},
                {"viewer_user_id": 1, "is_operator_ui": False, "is_liaison": True},
            ):
                ext_view = await svc.list_thread_sheets(None, 77, **ext_kwargs)
                self.assertEqual(ext_view, {"items": [], "count": 0})

            # 2. Owner UI sees clean_repo as pending and vault_repo as not_showable
            ui_view = await svc.list_thread_sheets(None, 77, viewer_user_id=1, is_operator_ui=True)
            by_id = {x["repository_id"]: x for x in ui_view["sheets"]}
            self.assertEqual(by_id[1]["state"], "pending")
            self.assertEqual(by_id[2]["state"], "not_showable")

            # 3. Agent CANNOT approve a sheet (403 strict)
            agent_caller = _caller(user_id=1, is_operator=False)
            with self.assertRaises(AgoraError) as ctx:
                await svc.set_thread_sheet_visibility(None, agent_caller, 77, 1, action="approve")
            self.assertEqual(ctx.exception.status, 403)
            self.assertEqual(ctx.exception.body["error"], "pas_operateur")

            # 4. Human operator approves clean_repo
            op_caller = _caller(user_id=1, is_operator=True, label="alice")
            res = await svc.set_thread_sheet_visibility(None, op_caller, 77, 1, action="approve")
            self.assertEqual(res["state"], "approved")

            # 5. Even after approval, code guest, other user, and liaison NEVER see any sheet
            for ext_kwargs in (
                {"viewer_user_id": None, "is_operator_ui": False, "is_liaison": False},
                {"viewer_user_id": 2, "is_operator_ui": False, "is_liaison": False},
                {"viewer_user_id": 1, "is_operator_ui": False, "is_liaison": True},
            ):
                ext_view = await svc.list_thread_sheets(None, 77, **ext_kwargs)
                self.assertEqual(ext_view, {"items": [], "count": 0})

            # 6. Owner's own non-liaison agent sees the approved sheet with strictly showable fields
            owner_agent_view = await svc.list_thread_sheets(
                None, 77, viewer_user_id=1, is_operator_ui=False, is_liaison=False
            )
            self.assertEqual(owner_agent_view["count"], 1)
            sheet = owner_agent_view["items"][0]
            self.assertEqual(set(sheet.keys()), set(dom.SHOWABLE_SHEET_FIELDS))
            self.assertTrue(FORBIDDEN_INTERNAL_KEYS.isdisjoint(sheet.keys()))
            self.assertEqual(sheet["title"], "Billing Engine")
            dumped = json.dumps(owner_agent_view)
            self.assertNotIn("internal/billing-core", dumped)
            self.assertNotIn("forge.internal", dumped)
            self.assertNotIn("secret-vault", dumped)

            # 7. Human hides clean_repo -> disappears immediately
            await svc.set_thread_sheet_visibility(None, op_caller, 77, 1, action="hide")
            owner_agent_view = await svc.list_thread_sheets(
                None, 77, viewer_user_id=1, is_operator_ui=False, is_liaison=False
            )
            self.assertEqual(owner_agent_view["items"], [])

            # 8. Re-approve, then remove agent from thread -> disappears immediately
            await svc.set_thread_sheet_visibility(None, op_caller, 77, 1, action="approve")
            participants.pop(0)
            owner_agent_view = await svc.list_thread_sheets(
                None, 77, viewer_user_id=1, is_operator_ui=False, is_liaison=False
            )
            self.assertEqual(owner_agent_view["items"], [])

    async def test_owner_session_keeps_full_directory_and_gets_confidentiality_notice_when_exposed(self):
        repo_a = _make_repo(1, owner_user_id=1, display_name="internal/billing-core")
        repo_b = _make_repo(2, owner_user_id=1, display_name="internal/secret-vault", canonical_key="forge.internal/alice/secret-vault")
        ver_a = _make_version(1, title="Billing Engine", mission="Processes recurring invoices.")
        ver_b = _make_version(2, title="Secret Vault", mission="Stores internal credentials.")
        owner_agent = _caller(user_id=1, is_operator=False, is_liaison=False, session_id=10, agent_id=101)
        owner_op = _caller(user_id=1, is_operator=True, label="alice")

        async def _get_repo(_db, rid):
            return {1: repo_a, 2: repo_b}.get(rid)

        async def _get_repo_by_name(_db, _uid, name):
            for r in (repo_a, repo_b):
                if r["display_name"].lower() == name.lower():
                    return r
            return None

        async def _get_ver(_db, rid, _v):
            return {1: ver_a, 2: ver_b}.get(rid)

        shared_threads_mock = mock.AsyncMock(return_value=[77])
        with (
            mock.patch.object(svc.rdb, "list_repositories", new=mock.AsyncMock(return_value=[repo_a, repo_b])),
            mock.patch.object(svc.rdb, "latest_versions_for_owner", new=mock.AsyncMock(return_value={1: ver_a, 2: ver_b})),
            mock.patch.object(svc.rdb, "list_presences_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "list_all_key_aliases", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "list_open_drifts_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "list_active_mandates_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "owner_agent_activity", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "owner_agent_threads", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "owner_machine_liveness", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "owner_zdr_choices", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "get_repository", new=mock.AsyncMock(side_effect=_get_repo)),
            mock.patch.object(svc.rdb, "get_repository_by_name", new=mock.AsyncMock(side_effect=_get_repo_by_name)),
            mock.patch.object(svc.rdb, "resolve_active_repository", new=mock.AsyncMock(side_effect=lambda _db, r: r)),
            mock.patch.object(svc.rdb, "get_version", new=mock.AsyncMock(side_effect=_get_ver)),
            mock.patch.object(svc.rdb, "list_presences", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "list_key_aliases", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "list_open_drifts", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "get_active_mandate", new=mock.AsyncMock(return_value=None)),
            mock.patch.object(svc.rdb, "session_shared_external_threads", new=shared_threads_mock),
        ):
            # Exposed owner agent: full directory compass preserved + confidentiality_notice on every read
            listed = await svc.list_repositories(None, owner_agent)
            self.assertEqual({x["id"] for x in listed["items"]}, {1, 2})
            self.assertEqual(listed.get("confidentiality_notice"), svc.DIRECTORY_CONFIDENTIALITY_NOTICE)

            shown = await svc.get_repository(None, owner_agent, 2)
            self.assertEqual(shown["display_name"], "internal/secret-vault")
            self.assertEqual(shown.get("confidentiality_notice"), svc.DIRECTORY_CONFIDENTIALITY_NOTICE)

            by_name = await svc.get_repository_by_name(None, owner_agent, "internal/secret-vault")
            self.assertEqual(by_name["id"], 2)
            self.assertEqual(by_name.get("confidentiality_notice"), svc.DIRECTORY_CONFIDENTIALITY_NOTICE)

            wh = await svc.who_handles(None, owner_agent, "invoices")
            self.assertTrue(any(r["display_name"] == "internal/billing-core" for r in wh["results"]))
            self.assertEqual(wh.get("confidentiality_notice"), svc.DIRECTORY_CONFIDENTIALITY_NOTICE)

            # Human operator never receives the agent confidentiality_notice
            op_listed = await svc.list_repositories(None, owner_op)
            self.assertNotIn("confidentiality_notice", op_listed)

            # Internal-only owner agent (no external threads): full directory, no confidentiality_notice
            shared_threads_mock.return_value = []
            listed_int = await svc.list_repositories(None, owner_agent)
            self.assertEqual({x["id"] for x in listed_int["items"]}, {1, 2})
            self.assertNotIn("confidentiality_notice", listed_int)

            shown_int = await svc.get_repository(None, owner_agent, 2)
            self.assertNotIn("confidentiality_notice", shown_int)

            by_name_int = await svc.get_repository_by_name(None, owner_agent, "internal/secret-vault")
            self.assertNotIn("confidentiality_notice", by_name_int)

            wh_int = await svc.who_handles(None, owner_agent, "invoices")
            self.assertNotIn("confidentiality_notice", wh_int)

    async def test_session_shared_external_threads_detects_all_external_cases(self):
        """Verifies SQL detection of open, non-archived external threads."""
        class _FakeDB:
            def __init__(self, threads, gateways_by_tid, others_by_tid):
                self._threads = threads
                self._gateways = gateways_by_tid
                self._others = others_by_tid
                self.queries: list[str] = []

            async def fetchall(self, sql, params=()):
                self.queries.append(sql)
                return list(self._threads)

            async def fetchone(self, sql, params=()):
                self.queries.append(sql)
                tid = params[0]
                if "FROM gateways" in sql:
                    return {"1": 1} if self._gateways.get(tid) else None
                if "FROM thread_participants" in sql:
                    return {"1": 1} if self._others.get(tid) else None
                return None

        threads = [
            {"id": 10, "scope": "personal", "team_id": None, "owner_user_id": 1},  # internal only
            {"id": 11, "scope": "team", "team_id": 5, "owner_user_id": 1},         # team thread
            {"id": 12, "scope": "personal", "team_id": None, "owner_user_id": 2},  # other owner thread
            {"id": 13, "scope": "personal", "team_id": None, "owner_user_id": 1},  # active gateway
            {"id": 14, "scope": "personal", "team_id": None, "owner_user_id": 1},  # guest/other participant
        ]
        fake_db = _FakeDB(
            threads,
            gateways_by_tid={13: True},
            others_by_tid={14: True},
        )
        found = await svc.rdb.session_shared_external_threads(
            fake_db, 101, 10, 1, "2026-12-01T12:00:00Z"
        )
        self.assertEqual(found, [11, 12, 13, 14])
        self.assertIn("t.state = 'ouvert' AND t.archived_at IS NULL", fake_db.queries[0])
        self.assertTrue(any("a.agent_type IN ('invite', 'guest')" in q for q in fake_db.queries))

    async def test_published_services_sealing_human_only_publish_and_collector_audit(self):
        clean_repo = _make_repo(1, owner_user_id=1)
        store: dict[int, dict] = {}
        seq = {"n": 0}

        async def _create_svc(_db, **kw):
            seq["n"] += 1
            sid = seq["n"]
            row = {
                "id": sid,
                "owner_user_id": kw["owner_user_id"],
                "repository_id": kw["repository_id"],
                "repository_display_name": clean_repo["display_name"],
                "public_name": kw["public_name"],
                "description": kw["description"],
                "audience_kind": kw["audience_kind"],
                "audience_target": kw["audience_target"],
                "state": "draft",
                "exposure": None,
                "exposure_measured_at": None,
                "exposure_measured_by": None,
                "exposure_audit": None,
                "created_at": kw["now"],
                "created_by": kw["created_by"],
                "updated_at": kw["now"],
                "published_at": None,
                "published_by": None,
                "withdrawn_at": None,
                "withdrawn_by": None,
            }
            store[sid] = row
            return dict(row)

        async def _get_svc(_db, sid):
            return dict(store[sid]) if sid in store else None

        async def _list_owner(_db, owner_user_id, *, repository_id=None, state=None):
            return [
                dict(r)
                for r in store.values()
                if r["owner_user_id"] == owner_user_id
                and (repository_id is None or r["repository_id"] == repository_id)
                and (state is None or r["state"] == state)
            ]

        async def _list_aud(_db, *, team_targets, link_targets, exclude_owner_user_id=None):
            t_low = {t.lower() for t in team_targets}
            l_low = {t.lower() for t in link_targets}
            out = []
            for r in store.values():
                if r["state"] != "published":
                    continue
                if exclude_owner_user_id is not None and r["owner_user_id"] == exclude_owner_user_id:
                    continue
                if r["audience_kind"] == "team" and r["audience_target"].lower() in t_low:
                    out.append(dict(r))
                elif r["audience_kind"] == "link" and r["audience_target"].lower() in l_low:
                    out.append(dict(r))
            return out

        async def _update_state(_db, sid, **kw):
            r = store[sid]
            r.update({
                "state": kw["state"],
                "audience_kind": kw["audience_kind"],
                "audience_target": kw["audience_target"],
                "public_name": kw["public_name"],
                "description": kw["description"],
                "published_at": kw["published_at"],
                "published_by": kw["published_by"],
                "withdrawn_at": kw["withdrawn_at"],
                "withdrawn_by": kw["withdrawn_by"],
                "exposure_audit": kw["exposure_audit"],
                "updated_at": kw["now"],
            })
            return dict(r)

        async def _update_exp(_db, sid, **kw):
            r = store[sid]
            r.update({
                "exposure": kw["exposure"],
                "exposure_measured_at": kw["measured_at"],
                "exposure_measured_by": kw["measured_by"],
                "exposure_audit": kw["exposure_audit"],
                "updated_at": kw["now"],
            })
            return dict(r)

        alice_agent = _caller(user_id=1, is_operator=False)
        alice_op = _caller(user_id=1, is_operator=True, label="alice")
        bob_agent = _caller(user_id=2, is_operator=False, session_id=20, label="bob-bot@box2")
        liaison = _caller(user_id=1, is_operator=False, is_liaison=True, session_id=30, label="liaison@box1")
        collector = MachineAuth(machine_id=1, machine="workstation-a", kind="machine", is_operator=False, token_id=1, user_id=1)

        with (
            mock.patch.object(svc.rdb, "get_repository", new=mock.AsyncMock(return_value=clean_repo)),
            mock.patch.object(svc.rdb, "resolve_active_repository", new=mock.AsyncMock(return_value=clean_repo)),
            mock.patch.object(svc.rdb, "create_published_service", new=mock.AsyncMock(side_effect=_create_svc)),
            mock.patch.object(svc.rdb, "get_published_service", new=mock.AsyncMock(side_effect=_get_svc)),
            mock.patch.object(svc.rdb, "list_owner_services", new=mock.AsyncMock(side_effect=_list_owner)),
            mock.patch.object(svc.rdb, "list_published_services_for_audiences", new=mock.AsyncMock(side_effect=_list_aud)),
            mock.patch.object(svc.rdb, "update_published_service_state", new=mock.AsyncMock(side_effect=_update_state)),
            mock.patch.object(svc.rdb, "update_published_service_exposure", new=mock.AsyncMock(side_effect=_update_exp)),
            mock.patch.object(svc.rdb, "user_teams_info", new=mock.AsyncMock(return_value=[{"id": 10, "name": "alpha"}])),
            mock.patch.object(svc.rdb, "liaison_audiences", new=mock.AsyncMock(return_value=(["10", "alpha"], ["10", "alpha"]))),
        ):
            # Agent creates draft (never published)
            s_alpha = await svc.create_service_draft(
                None, alice_agent, repository_id=1, public_name="Invoice API",
                description="Read-only lookup", audience_kind="team", audience_target="alpha",
            )
            self.assertEqual(s_alpha["state"], "draft")
            self.assertIsNone(s_alpha["exposure"])

            s_beta = await svc.create_service_draft(
                None, alice_op, repository_id=1, public_name="Beta Feed",
                description="Beta only", audience_kind="team", audience_target="beta",
            )
            s_withdrawn = await svc.create_service_draft(
                None, alice_op, repository_id=1, public_name="Old Feed",
                description="Deprecated", audience_kind="team", audience_target="alpha",
            )

            # Agent and machine token CANNOT publish (403 strict)
            with self.assertRaises(AgoraError) as ctx:
                await svc.publish_service(None, alice_agent, s_alpha["id"], action="publish")
            self.assertEqual(ctx.exception.status, 403)
            with self.assertRaises(AgoraError) as ctx:
                await require_operator(collector)
            self.assertEqual(ctx.exception.status, 403)

            # Before publish: Bob and Liaison see nothing
            self.assertEqual((await svc.list_services(None, bob_agent))["items"], [])
            self.assertEqual((await svc.list_services(None, liaison))["items"], [])

            # Human publishes all three, then withdraws s_withdrawn
            for sid in (s_alpha["id"], s_beta["id"], s_withdrawn["id"]):
                pub = await svc.publish_service(None, alice_op, sid, action="publish")
                self.assertEqual(pub["state"], "published")
            wd = await svc.publish_service(None, alice_op, s_withdrawn["id"], action="withdraw")
            self.assertEqual(wd["state"], "withdrawn")

            # Collector writes public unauthenticated exposure -> dangerous gap audited
            with self.assertRaises(RefusDomaine) as ctx:
                await svc.write_service_exposure(
                    None, collector, has_session=True, service_id=s_alpha["id"],
                    payload={"public": True, "auth_required": False, "bind_scope": "public"},
                )
            self.assertEqual(ctx.exception.status, 403)
            self.assertEqual(ctx.exception.body["error"], "collector_only")

            with self.assertRaises(RefusDomaine) as ctx:
                await svc.list_published_services_for_collector(None, collector, has_session=True)
            self.assertEqual(ctx.exception.status, 403)
            self.assertEqual(ctx.exception.body["error"], "collector_only")

            col_pub = await svc.list_published_services_for_collector(None, collector, has_session=False)
            self.assertEqual({x["id"] for x in col_pub["items"]}, {s_alpha["id"], s_beta["id"]})

            exp = await svc.write_service_exposure(
                None, collector, has_session=False, service_id=s_alpha["id"],
                payload={
                    "public": True,
                    "auth_required": False,
                    "bind_scope": "public",
                    "endpoints": ["https://invoices.example.org"],
                },
            )
            self.assertIsNotNone(exp["exposure_measured_at"])
            self.assertTrue(exp["exposure_audit"]["dangerous_gap"])
            self.assertEqual(exp["exposure_audit"]["code"], "public_unauthenticated_exposure")

            # Bob (Team Alpha) and Liaison (Team Alpha) see ONLY s_alpha, with zero internal/exposure fields
            for caller in (bob_agent, liaison):
                seen = await svc.list_services(None, caller)
                self.assertEqual([x["id"] for x in seen["items"]], [s_alpha["id"]])
                self.assertTrue(FORBIDDEN_EXTERNAL_SERVICE_KEYS.isdisjoint(seen["items"][0].keys()))
                self.assertNotIn("invoices.example.org", json.dumps(seen))

    def test_sensitive_ui_routes_are_declared_on_router(self):
        paths = {(r.path, frozenset(r.methods)) for r in routes_repo.router.routes}
        self.assertIn(("/api/v3/threads/{thread_id}/sheets", frozenset({"GET"})), paths)
        self.assertIn(("/api/v3/ui/threads/{thread_id}/sheets", frozenset({"GET"})), paths)
        self.assertIn(("/api/v3/ui/threads/{thread_id}/sheets/{repo_id}", frozenset({"POST"})), paths)
        self.assertIn(("/api/v3/services", frozenset({"GET"})), paths)
        self.assertIn(("/api/v3/services", frozenset({"POST"})), paths)
        self.assertIn(("/api/v3/services/published", frozenset({"GET"})), paths)
        self.assertIn(("/api/v3/services/{service_id}/exposure", frozenset({"PUT"})), paths)
        self.assertIn(("/api/v3/ui/services", frozenset({"GET"})), paths)
        self.assertIn(("/api/v3/ui/services", frozenset({"POST"})), paths)
        self.assertIn(("/api/v3/ui/services/{service_id}/publish", frozenset({"POST"})), paths)


if __name__ == "__main__":
    unittest.main()
