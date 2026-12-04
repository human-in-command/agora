"""Pure unit tests for repository sheet disputes, 'For You' review alerts,
and reversible repository merges (domain rules + service orchestration).
"""

from __future__ import annotations

from datetime import datetime, timedelta, timezone
from pathlib import Path
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import repositories as dom  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services import repositories as svc  # noqa: E402


T0 = datetime(2026, 11, 1, 10, 0, 0, tzinfo=timezone.utc)


def _repo_row(
    repo_id: int,
    *,
    owner_user_id: int = 1,
    display_name: str = "personal/alpha",
    canonical_key: str = "forge.example.org/org/alpha",
    current_version: int = 1,
    mark: str | None = None,
    mark_reason: str | None = None,
    mark_at: str | None = None,
    mark_by: str | None = None,
    merged_into_id: int | None = None,
    updated_at: str | None = None,
) -> dict:
    ts = updated_at or T0.isoformat()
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
        "mark_reason": mark_reason,
        "mark_at": mark_at,
        "mark_by": mark_by,
        "merged_into_id": merged_into_id,
        "merged_at": None,
        "merged_by": None,
        "created_at": T0.isoformat(),
        "updated_at": ts,
    }


def _version_row(
    repo_id: int,
    version: int,
    *,
    title: str = "Alpha",
    mission: str = "Core messaging service.",
    author_kind: str = "agent",
    author_label: str = "alpha-a@box1",
    created_at: str | None = None,
) -> dict:
    return {
        "id": version,
        "repository_id": repo_id,
        "version": version,
        "title": title,
        "mission": mission,
        "purpose": "",
        "what_to_ask": [],
        "responsibilities": "",
        "out_of_scope": [],
        "status": "active",
        "references": [],
        "project_key": "ALPHA",
        "author_kind": author_kind,
        "author_label": author_label,
        "author_agent_id": None,
        "author_session_id": None,
        "author_machine": "box1",
        "reason": "",
        "preflight_ok": True,
        "preflight_issues": [],
        "restored_from": None,
        "created_at": created_at or T0.isoformat(),
    }


class PureDomainDisputeAndMergeTests(unittest.TestCase):
    def test_compute_sheet_diff_detects_changed_fields(self):
        before = {
            "title": "Alpha",
            "mission": "Old mission.",
            "purpose": "Same",
            "what_to_ask": ["a"],
            "responsibilities": "R1",
            "out_of_scope": [],
            "status": "active",
            "project_key": "ALPHA",
            "references": [],
        }
        after = {
            **before,
            "mission": "New mission.",
            "what_to_ask": ["a", "b"],
        }
        diff = dom.compute_sheet_diff(before, after)
        self.assertEqual([d["field"] for d in diff], ["mission", "what_to_ask"])
        self.assertEqual(diff[0]["before"], "Old mission.")
        self.assertEqual(diff[0]["after"], "New mission.")
        self.assertEqual(dom.compute_sheet_diff(before, before), [])

    def test_detect_edit_alert_cases(self):
        human_v1 = _version_row(1, 1, mission="Human mission.", author_kind="human", author_label="owner")
        agent_v2 = _version_row(
            1, 2,
            mission="Agent mission.",
            author_kind="agent",
            author_label="alpha-a@box1",
            created_at=(T0 + timedelta(hours=2)).isoformat(),
        )
        res = dom.detect_edit_alert(human_v1, agent_v2, now_dt=T0 + timedelta(hours=2))
        self.assertIsNotNone(res)
        self.assertEqual(res["kind"], "human_version_modified")
        self.assertEqual(res["base_version"], 1)
        self.assertEqual(res["new_version"], 2)

        agent_v3_same = _version_row(
            1, 3,
            mission="Refined mission.",
            author_kind="agent",
            author_label="alpha-a@box1",
            created_at=(T0 + timedelta(hours=3)).isoformat(),
        )
        self.assertIsNone(dom.detect_edit_alert(agent_v2, agent_v3_same, now_dt=T0 + timedelta(hours=3)))

        agent_v3_other = _version_row(
            1, 3,
            mission="Conflicting mission.",
            author_kind="agent",
            author_label="alpha-b@box2",
            created_at=(T0 + timedelta(hours=10)).isoformat(),
        )
        res2 = dom.detect_edit_alert(agent_v2, agent_v3_other, now_dt=T0 + timedelta(hours=10))
        self.assertIsNotNone(res2)
        self.assertEqual(res2["kind"], "conflicting_edits")

        self.assertIsNone(
            dom.detect_edit_alert(agent_v2, agent_v3_other, now_dt=T0 + timedelta(hours=60))
        )

        human_v3 = _version_row(1, 3, mission="Owner fix.", author_kind="human", author_label="owner")
        self.assertIsNone(dom.detect_edit_alert(agent_v2, human_v3, now_dt=T0 + timedelta(hours=3)))

    def test_is_dispute_overdue_threshold(self):
        mark_at = T0.isoformat()
        self.assertFalse(dom.is_dispute_overdue("disputed", mark_at, T0 + timedelta(days=6, hours=23)))
        self.assertTrue(dom.is_dispute_overdue("disputed", mark_at, T0 + timedelta(days=7)))
        self.assertFalse(dom.is_dispute_overdue("to_review", mark_at, T0 + timedelta(days=10)))
        self.assertFalse(dom.is_dispute_overdue(None, mark_at, T0 + timedelta(days=10)))

    def test_choose_merge_target_prefers_most_recent_sheet(self):
        a = _repo_row(1, current_version=1, updated_at=T0.isoformat())
        b = _repo_row(2, current_version=0, updated_at=(T0 + timedelta(days=5)).isoformat())
        va = _version_row(1, 1, created_at=T0.isoformat())
        target, source = dom.choose_merge_target(a, va, b, None)
        self.assertEqual(target["id"], 1)
        self.assertEqual(source["id"], 2)

        b_newer = _repo_row(2, current_version=1, updated_at=(T0 + timedelta(days=2)).isoformat())
        vb = _version_row(2, 1, created_at=(T0 + timedelta(days=2)).isoformat())
        target2, source2 = dom.choose_merge_target(a, va, b_newer, vb)
        self.assertEqual(target2["id"], 2)
        self.assertEqual(source2["id"], 1)

    def test_welcome_block_includes_dispute_author_date_and_reason(self):
        view = {
            "id": 7,
            "display_name": "personal/alpha",
            "status": "active",
            "current_version": 2,
            "modified_at": T0.isoformat(),
            "verified_at": None,
            "mark": "disputed",
            "mark_reason": "Does not handle TLS termination",
            "mark_at": (T0 + timedelta(days=1)).isoformat(),
            "mark_by": "net-agent@box1",
            "sheet": {"title": "Alpha", "mission": "Messaging.", "created_at": T0.isoformat()},
        }
        block = dom.welcome_repository_block(view, is_liaison=False, now_dt=T0 + timedelta(days=2))
        self.assertIsNotNone(block)
        self.assertEqual(block["question"]["kind"], "disputed")
        self.assertIn("net-agent@box1", block["question"]["text"])
        self.assertIn("2026-11-02", block["question"]["text"])
        self.assertIn("Does not handle TLS termination", block["question"]["text"])


class ServiceOrchestrationTests(unittest.IsolatedAsyncioTestCase):
    def _owner(self) -> svc.Caller:
        return svc.Caller(
            user_id=1,
            is_operator=True,
            is_liaison=False,
            author_kind="human",
            author_label="owner",
            machine_id=1,
            machine_name="box1",
        )

    def _agent(self, label: str = "other-agent@box1", *, user_id: int = 1, is_liaison: bool = False) -> svc.Caller:
        return svc.Caller(
            user_id=user_id,
            is_operator=False,
            is_liaison=is_liaison,
            author_kind="agent",
            author_label=label,
            machine_id=1,
            machine_name="box1",
            repository_id=99,
        )

    async def test_dispute_sheet_guards_and_mark_write(self):
        repo_no_sheet = _repo_row(7, current_version=0)
        repo_with_sheet = _repo_row(7, current_version=2)
        disputed_repo = _repo_row(
            7, current_version=2, mark="disputed", mark_reason="Wrong scope",
            mark_at=T0.isoformat(), mark_by="other-agent@box1",
        )

        # No sheet -> 409 aucune_version
        with (
            mock.patch.object(svc.rdb, "get_repository", return_value=repo_no_sheet),
            mock.patch.object(svc.rdb, "resolve_active_repository", return_value=repo_no_sheet),
        ):
            with self.assertRaises(AgoraError) as ctx:
                await svc.dispute_sheet(None, self._agent(), 7, reason="Wrong")
            self.assertEqual(ctx.exception.body["error"], "aucune_version")

        # Cross-owner / liaison -> neutral 404
        with mock.patch.object(svc.rdb, "get_repository", return_value=repo_with_sheet):
            for bad in (self._agent(user_id=2), self._agent(is_liaison=True)):
                with self.assertRaises(AgoraError) as ctx:
                    await svc.dispute_sheet(None, bad, 7, reason="Wrong")
                self.assertEqual(ctx.exception.status, 404)

        # Valid dispute sets mark, reason, timestamp, and author
        set_mark = mock.AsyncMock()
        with (
            mock.patch.object(svc.clock, "now", return_value=T0.isoformat()),
            mock.patch.object(svc.rdb, "get_repository", side_effect=[repo_with_sheet, disputed_repo]),
            mock.patch.object(svc.rdb, "resolve_active_repository", return_value=repo_with_sheet),
            mock.patch.object(svc.rdb, "set_mark", set_mark),
            mock.patch.object(svc, "_hydrate_single", return_value=disputed_repo),
        ):
            out = await svc.dispute_sheet(None, self._agent(), 7, reason="Wrong scope")
        self.assertEqual(out["mark"], "disputed")
        set_mark.assert_awaited_once_with(
            None, 7, mark="disputed", mark_reason="Wrong scope",
            mark_at=T0.isoformat(), mark_by="other-agent@box1", now=T0.isoformat(),
        )

    async def test_pour_toi_escalates_overdue_disputes_only_once(self):
        disputed = _repo_row(
            7, current_version=1, mark="disputed", mark_reason="Stale info",
            mark_at=T0.isoformat(), mark_by="other@box1",
        )
        created_alert = {
            "id": 11, "owner_user_id": 1, "repository_id": 7, "display_name": "personal/alpha",
            "kind": "dispute_unanswered", "base_version": 1, "new_version": None,
            "actor_label": "other@box1", "reason": "Stale info", "diff": [],
            "dispute_at": T0.isoformat(), "created_at": (T0 + timedelta(days=7)).isoformat(),
            "resolved_at": None, "resolved_by": None, "resolution": None,
        }
        create_mock = mock.AsyncMock(return_value=created_alert)
        with (
            mock.patch.object(svc.rdb, "list_disputed_repositories", return_value=[disputed]),
            mock.patch.object(svc.rdb, "has_dispute_alert_for", return_value=False),
            mock.patch.object(svc.rdb, "create_alert", create_mock),
            mock.patch.object(svc.rdb, "list_open_alerts", return_value=[created_alert]),
            mock.patch.object(svc.rdb, "get_version", return_value=_version_row(7, 1)),
        ):
            # Day 6 -> not escalated
            await svc.pour_toi(None, user_id=1, now_dt=T0 + timedelta(days=6))
            create_mock.assert_not_awaited()
            # Day 7 -> escalated
            items = await svc.pour_toi(None, user_id=1, now_dt=T0 + timedelta(days=7))
            create_mock.assert_awaited_once()
            self.assertEqual(len(items), 1)
            self.assertEqual(items[0]["kind"], "dispute_unanswered")

    async def test_resolve_alert_keep_and_restore(self):
        owner = self._owner()
        human_alert = {
            "id": 12, "owner_user_id": 1, "repository_id": 7, "display_name": "personal/alpha",
            "kind": "human_version_modified", "base_version": 1, "new_version": 2,
            "actor_label": "alpha@box1", "reason": "tweak", "diff": [],
            "dispute_at": None, "created_at": T0.isoformat(),
            "resolved_at": None, "resolved_by": None, "resolution": None,
        }
        restore_mock = mock.AsyncMock()
        resolve_mock = mock.AsyncMock()
        with (
            mock.patch.object(svc.clock, "now", return_value=T0.isoformat()),
            mock.patch.object(svc.rdb, "get_alert", side_effect=[human_alert, {**human_alert, "resolution": "restored"}]),
            mock.patch.object(svc, "restore_version", restore_mock),
            mock.patch.object(svc.rdb, "resolve_alert", resolve_mock),
            mock.patch.object(svc.rdb, "get_repository", return_value=_repo_row(7, current_version=3)),
            mock.patch.object(svc, "_hydrate_single", return_value=_repo_row(7, current_version=3)),
        ):
            res = await svc.resolve_alert(None, owner, 12, action="restore")
        restore_mock.assert_awaited_once()
        resolve_mock.assert_awaited_once_with(
            None, 12, resolved_at=T0.isoformat(), resolved_by="owner", resolution="restored"
        )
        self.assertEqual(res["alert"]["resolution"], "restored")

        dispute_alert = {**human_alert, "id": 13, "kind": "dispute_unanswered", "new_version": None}
        set_mark = mock.AsyncMock()
        with (
            mock.patch.object(svc.clock, "now", return_value=T0.isoformat()),
            mock.patch.object(svc.rdb, "get_alert", side_effect=[dispute_alert, {**dispute_alert, "resolution": "kept"}]),
            mock.patch.object(svc.rdb, "resolve_alert", mock.AsyncMock()),
            mock.patch.object(svc.rdb, "get_repository", return_value=_repo_row(7, mark="disputed")),
            mock.patch.object(svc.rdb, "set_mark", set_mark),
            mock.patch.object(svc, "_hydrate_single", return_value=_repo_row(7, mark=None)),
        ):
            await svc.resolve_alert(None, owner, 13, action="keep")
        set_mark.assert_awaited_once_with(
            None, 7, mark=None, mark_reason=None, mark_at=None, mark_by=None, now=T0.isoformat()
        )

    async def test_declare_same_and_unmerge_guards(self):
        owner = self._owner()
        r_old = _repo_row(1, display_name="personal/app-old", canonical_key="old.example.org/o/app", current_version=1)
        r_new = _repo_row(
            2, display_name="personal/app", canonical_key="forge.example.org/o/app",
            current_version=1, updated_at=(T0 + timedelta(days=2)).isoformat(),
        )
        r_other_user = _repo_row(3, owner_user_id=2)

        # Self-merge refused
        with mock.patch.object(svc.rdb, "get_repository", return_value=r_new):
            with self.assertRaises(AgoraError) as ctx:
                await svc.declare_same(None, owner, 2, 2)
            self.assertEqual(ctx.exception.body["error"], "same_repository")

        # Cross-owner merge refused with neutral 404
        with mock.patch.object(svc.rdb, "get_repository", side_effect=[r_new, r_other_user]):
            with self.assertRaises(AgoraError) as ctx:
                await svc.declare_same(None, owner, 2, 3)
            self.assertEqual(ctx.exception.status, 404)

        # Valid merge chooses r_new as target and r_old as source
        merge_mock = mock.AsyncMock(return_value={"merge_id": 5, "source_repository_id": 1, "target_repository_id": 2})
        with (
            mock.patch.object(svc.clock, "now", return_value=T0.isoformat()),
            mock.patch.object(svc.rdb, "get_repository", side_effect=[r_old, r_new, r_new]),
            mock.patch.object(
                svc.rdb, "get_version",
                side_effect=[
                    _version_row(1, 1, created_at=T0.isoformat()),
                    _version_row(2, 1, created_at=(T0 + timedelta(days=2)).isoformat()),
                ],
            ),
            mock.patch.object(svc.rdb, "merge_repositories", merge_mock),
            mock.patch.object(svc, "_hydrate_single", return_value=r_new),
        ):
            out = await svc.declare_same(None, owner, 1, 2)
        self.assertEqual(out["kept"]["id"], 2)
        self.assertEqual(out["absorbed_id"], 1)
        merge_mock.assert_awaited_once()

        # Unmerge on non-merged repo -> 409 not_merged
        with mock.patch.object(svc.rdb, "get_repository", return_value=r_old):
            with self.assertRaises(AgoraError) as ctx:
                await svc.unmerge_repository(None, owner, 1)
            self.assertEqual(ctx.exception.body["error"], "not_merged")


if __name__ == "__main__":
    unittest.main()
