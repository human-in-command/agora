"""Pure unit tests for machine collector features of the repository directory:
- measured presence normalization and access guards;
- collector-pushed machine drifts (normalization, deduplication, resolution
  by id/name/key/path, welcome-block surfacing, and clearing on edit/verify);
- compact projects summary for the machine collector (owner isolation, active
  filtering, machine filtering, no responder field).
"""

from __future__ import annotations

from datetime import datetime, timezone
from pathlib import Path
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.auth import MachineAuth  # noqa: E402
from sentinel_agora.v2.domain import repositories as dom  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.domain.session import Session  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services import repositories as svc  # noqa: E402


T0 = datetime(2026, 11, 23, 8, 0, 0, tzinfo=timezone.utc)


def _repo_row(
    repo_id: int,
    *,
    owner_user_id: int = 1,
    display_name: str = "personal/alpha",
    canonical_key: str = "forge.example.org/alice/alpha",
    status: str = "active",
    current_version: int = 1,
) -> dict:
    ts = T0.isoformat()
    return {
        "id": repo_id,
        "owner_user_id": owner_user_id,
        "canonical_key": canonical_key,
        "display_name": display_name,
        "status": status,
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
        "created_at": ts,
        "updated_at": ts,
    }


def _version_row(repo_id: int, version: int = 1) -> dict:
    return {
        "id": version,
        "repository_id": repo_id,
        "version": version,
        "title": "Alpha",
        "mission": "Handles internal messaging.",
        "purpose": "Full internal details not included in compact summary.",
        "what_to_ask": ["routing"],
        "responsibilities": "Everything messaging.",
        "out_of_scope": [],
        "status": "active",
        "references": [],
        "project_key": "ALPHA",
        "author_kind": "human",
        "author_label": "alice",
        "author_agent_id": None,
        "author_session_id": None,
        "author_machine": None,
        "reason": "",
        "preflight_ok": True,
        "preflight_issues": [],
        "restored_from": None,
        "created_at": T0.isoformat(),
    }


class PureMachineDomainTests(unittest.TestCase):
    def test_normalize_measured_presence_deduplicates_and_sorts(self):
        out = dom.normalize_measured_presence({
            "systemd_units": ["beta.service", "alpha.service", "ALPHA.service", " "],
            "timers": ["sync.timer"],
            "k3s_namespaces": ["apps", "apps"],
            "ports": [8141, "8090", "8141"],
            "domains": ["App.Example.Org", "app.example.org"],
        })
        self.assertEqual(out["systemd_units"], ["alpha.service", "beta.service"])
        self.assertEqual(out["timers"], ["sync.timer"])
        self.assertEqual(out["k3s_namespaces"], ["apps"])
        self.assertEqual(out["ports"], ["8090", "8141"])
        self.assertEqual(out["domains"], ["app.example.org"])

    def test_normalize_measured_presence_rejects_bad_types(self):
        with self.assertRaises(RefusDomaine) as ctx:
            dom.normalize_measured_presence({"ports": [True]})
        self.assertEqual(ctx.exception.status, 422)
        self.assertEqual(ctx.exception.body["error"], "champ_invalide")

    def test_format_and_normalize_drift(self):
        norm = dom.normalize_drift_item(
            {
                "kind": "systemd_unit",
                "subject": "cards-game.service",
                "details": {"port": 8141},
            },
            default_detected_at="2026-11-23T08:00:00Z",
        )
        self.assertEqual(norm["fingerprint"], "systemd_unit:cards-game.service")
        self.assertEqual(norm["summary"], "`cards-game.service`, port 8141")
        self.assertEqual(norm["detected_at"], "2026-11-23T08:00:00Z")

        with self.assertRaises(RefusDomaine) as ctx:
            dom.normalize_drift_item(
                {"kind": "unknown_kind", "subject": "x"},
                default_detected_at="2026-11-23T08:00:00Z",
            )
        self.assertEqual(ctx.exception.status, 422)

    def test_check_can_write_measured_presence_enforces_collector_and_machine(self):
        with self.assertRaises(RefusDomaine) as ctx:
            dom.check_can_write_measured_presence(
                is_operator=False,
                has_session=True,
                caller_user_id=1,
                repo_owner_user_id=1,
                caller_machine_name="box1",
                target_machine_name="box1",
                identifier=1,
            )
        self.assertEqual(ctx.exception.status, 403)
        self.assertEqual(ctx.exception.body["error"], "collector_only")

        with self.assertRaises(RefusDomaine) as ctx2:
            dom.check_can_write_measured_presence(
                is_operator=False,
                has_session=False,
                caller_user_id=1,
                repo_owner_user_id=1,
                caller_machine_name="box1",
                target_machine_name="box2",
                identifier=1,
            )
        self.assertEqual(ctx2.exception.status, 403)
        self.assertEqual(ctx2.exception.body["error"], "autre_machine")

        with self.assertRaises(RefusDomaine) as ctx3:
            dom.check_can_write_measured_presence(
                is_operator=False,
                has_session=False,
                caller_user_id=2,
                repo_owner_user_id=1,
                caller_machine_name="box1",
                target_machine_name="box1",
                identifier=1,
            )
        self.assertEqual(ctx3.exception.status, 404)
        self.assertEqual(ctx3.exception.body["error"], "inconnu")


class MachineCollectorServiceTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.auth_m1 = MachineAuth(
            machine_id=10, machine="box1", kind="machine",
            is_operator=False, token_id=1, user_id=1,
            user_login="alice", user_name="Alice",
        )
        self.auth_other = MachineAuth(
            machine_id=20, machine="bobbox", kind="machine",
            is_operator=False, token_id=2, user_id=2,
            user_login="bob", user_name="Bob",
        )
        self.owner_caller = svc.Caller(
            user_id=1, is_operator=True, is_liaison=False,
            author_kind="human", author_label="alice",
        )

    async def test_write_measured_presence_service_flow(self):
        repo = _repo_row(1)
        existing_presence = {
            "id": 5, "repository_id": 1, "machine_id": 10, "machine": "box1",
            "path": "/srv/alpha", "role": "production server", "archived_at": None,
            "updated_at": T0.isoformat(), "updated_by": "alice", "measured": None,
        }
        updated_presence = {
            **existing_presence,
            "measured": {
                "systemd_units": ["alpha.service"],
                "timers": ["alpha-sync.timer"],
                "k3s_namespaces": ["alpha-ns"],
                "ports": ["8141"],
                "domains": ["alpha.example.org"],
                "measured_at": "2026-11-23T09:00:00Z",
                "measured_by": "box1",
            },
        }
        with (
            mock.patch.object(svc.rdb, "get_repository", new=mock.AsyncMock(return_value=repo)),
            mock.patch.object(svc.rdb, "resolve_active_repository", new=mock.AsyncMock(return_value=repo)),
            mock.patch.object(svc.rdb, "owner_machine_by_name", new=mock.AsyncMock(return_value={"id": 10, "name": "box1", "kind": "machine"})),
            mock.patch.object(svc.rdb, "get_presence", new=mock.AsyncMock(return_value=existing_presence)),
            mock.patch.object(svc.rdb, "upsert_measured_presence", new=mock.AsyncMock(return_value=updated_presence)) as upsert_mock,
        ):
            # Session header is rejected.
            with self.assertRaises(RefusDomaine) as ctx:
                await svc.write_measured_presence(
                    None, self.auth_m1, has_session=True, repo_id=1,
                    machine_name="box1", payload={"systemd_units": ["alpha.service"]},
                )
            self.assertEqual(ctx.exception.body["error"], "collector_only")

            res = await svc.write_measured_presence(
                None, self.auth_m1, has_session=False, repo_id=1,
                machine_name="box1",
                payload={
                    "systemd_units": ["alpha.service"],
                    "timers": ["alpha-sync.timer"],
                    "k3s_namespaces": ["alpha-ns"],
                    "ports": [8141],
                    "domains": ["Alpha.Example.Org"],
                    "measured_at": "2026-11-23T09:00:00Z",
                },
            )
            self.assertEqual(res["presence"]["role"], "production server")
            self.assertEqual(res["presence"]["measured"]["systemd_units"], ["alpha.service"])
            upsert_mock.assert_awaited_once()

        # No existing presence and empty path -> 422.
        with (
            mock.patch.object(svc.rdb, "get_repository", new=mock.AsyncMock(return_value=repo)),
            mock.patch.object(svc.rdb, "resolve_active_repository", new=mock.AsyncMock(return_value=repo)),
            mock.patch.object(svc.rdb, "owner_machine_by_name", new=mock.AsyncMock(return_value={"id": 10, "name": "box1", "kind": "machine"})),
            mock.patch.object(svc.rdb, "get_presence", new=mock.AsyncMock(return_value=None)),
        ):
            with self.assertRaises(AgoraError) as ctx2:
                await svc.write_measured_presence(
                    None, self.auth_m1, has_session=False, repo_id=1,
                    machine_name="box1", payload={"systemd_units": ["alpha.service"]},
                )
            self.assertEqual(ctx2.exception.status, 422)

    async def test_push_drifts_deduplicates_and_welcome_surfaces_drift(self):
        repo = _repo_row(1)
        seen_fps: set[str] = set()

        async def _fake_insert(db, **kw):
            fp = kw["fingerprint"]
            is_new = fp not in seen_fps
            seen_fps.add(fp)
            return is_new, {
                "id": 42,
                "repository_id": kw["repository_id"],
                "machine_id": kw["machine_id"],
                "machine": "box1",
                "fingerprint": fp,
                "kind": kw["kind"],
                "subject": kw["subject"],
                "summary": kw["summary"],
                "details": kw["details"],
                "detected_at": kw["detected_at"],
                "created_at": kw["now"],
                "resolved_at": None,
                "resolved_by": None,
                "resolution": None,
            }

        with (
            mock.patch.object(svc.rdb, "list_forge_aliases", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "get_repository_by_presence_path", new=mock.AsyncMock(return_value=repo)),
            mock.patch.object(svc.rdb, "get_repository_by_name", new=mock.AsyncMock(return_value=None)),
            mock.patch.object(svc.rdb, "resolve_active_repository", new=mock.AsyncMock(return_value=repo)),
            mock.patch.object(svc.rdb, "insert_drift_if_new", new=mock.AsyncMock(side_effect=_fake_insert)),
            mock.patch.object(svc.clock, "now", return_value=T0.isoformat()),
        ):
            first = await svc.push_drifts(
                None, self.auth_m1, has_session=False,
                drifts=[
                    {
                        "path": "/srv/alpha",
                        "kind": "systemd_unit",
                        "subject": "cards-game.service",
                        "details": {"port": 8141},
                        "detected_at": "2026-11-23T08:00:00Z",
                    },
                    {
                        "display_name": "does/not/exist",
                        "kind": "port",
                        "subject": "9999",
                    },
                ],
            )
            self.assertEqual(first["created"], 1)
            self.assertEqual(first["deduplicated"], 0)
            self.assertEqual(first["ignored"], 1)

            second = await svc.push_drifts(
                None, self.auth_m1, has_session=False,
                drifts=[
                    {
                        "path": "/srv/alpha",
                        "kind": "systemd_unit",
                        "subject": "cards-game.service",
                    },
                ],
            )
            self.assertEqual(second["created"], 0)
            self.assertEqual(second["deduplicated"], 1)

        # Welcome block surfaces the open drift question.
        sess = Session(
            id=100, agent_id=7, name="alpha-worker", machine="box1", machine_id=10,
            agent_type="gemini", repo="alpha", cwd="/srv/alpha", repository_id=1,
        )
        open_drift = {
            "id": 42, "repository_id": 1, "machine_id": 10, "machine": "box1",
            "fingerprint": "systemd_unit:cards-game.service",
            "kind": "systemd_unit", "subject": "cards-game.service",
            "summary": "`cards-game.service`, port 8141",
            "detected_at": "2026-11-23T08:00:00Z",
        }
        with (
            mock.patch.object(svc.adb, "is_liaison", new=mock.AsyncMock(return_value=False)),
            mock.patch.object(svc, "_resolve_repo_for_existing_session", new=mock.AsyncMock(return_value=repo)),
            mock.patch.object(svc, "_hydrate_single", new=mock.AsyncMock(return_value={
                **repo, "sheet": _version_row(1), "drifts": [open_drift],
            })),
            mock.patch.object(svc.clock, "now_dt", return_value=T0),
        ):
            block = await svc.welcome_repository_for_session(None, sess, command_access=True)
            self.assertEqual(block["question"]["kind"], "machine_drift")
            self.assertIn("`cards-game.service`, port 8141", block["question"]["text"])
            self.assertIn("2026-11-23", block["question"]["text"])

        # verify_sheet resolves open drifts with resolution='verified'.
        with (
            mock.patch.object(svc.rdb, "get_repository", new=mock.AsyncMock(return_value=repo)),
            mock.patch.object(svc.rdb, "list_presences", new=mock.AsyncMock(return_value=[])),
            mock.patch.object(svc.rdb, "stamp_verified", new=mock.AsyncMock()),
            mock.patch.object(svc.rdb, "resolve_open_drifts_for_repo", new=mock.AsyncMock()) as resolve_mock,
            mock.patch.object(svc, "_hydrate_single", new=mock.AsyncMock(return_value={**repo, "drifts": []})),
            mock.patch.object(svc.clock, "now", return_value=T0.isoformat()),
        ):
            await svc.verify_sheet(None, self.owner_caller, 1)
            resolve_mock.assert_awaited_once()
            self.assertEqual(resolve_mock.await_args.kwargs["resolution"], "verified")

    async def test_projects_summary_is_compact_and_isolated(self):
        repo_active = _repo_row(1, status="active")
        repo_archived = _repo_row(2, display_name="personal/old", canonical_key="forge.example.org/alice/old", status="archived")
        pres = {
            "id": 5, "repository_id": 1, "machine_id": 10, "machine": "box1",
            "path": "/srv/alpha", "role": "prod", "archived_at": None,
            "updated_at": T0.isoformat(), "updated_by": "alice",
            "measured": {
                "systemd_units": ["alpha.service"],
                "timers": [], "k3s_namespaces": [], "ports": ["8090"], "domains": [],
                "measured_at": T0.isoformat(), "measured_by": "box1",
            },
        }
        activity = [{
            "agent_id": 7, "name": "alpha-worker", "machine": "box1",
            "agent_type": "gemini", "repo": "alpha",
            "session_count": 3, "last_seen_at": T0.isoformat(), "cwds": "/srv/alpha",
        }]
        with (
            mock.patch.object(svc.rdb, "list_repositories", new=mock.AsyncMock(return_value=[repo_active, repo_archived])),
            mock.patch.object(svc.rdb, "latest_versions_for_owner", new=mock.AsyncMock(return_value={1: _version_row(1)})),
            mock.patch.object(svc.rdb, "list_presences_for_owner", new=mock.AsyncMock(return_value={1: [pres]})),
            mock.patch.object(svc.rdb, "list_all_key_aliases", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "list_open_drifts_for_owner", new=mock.AsyncMock(return_value={1: [{"id": 42}]})),
            mock.patch.object(svc.rdb, "list_active_mandates_for_owner", new=mock.AsyncMock(return_value={})),
            mock.patch.object(svc.rdb, "owner_agent_activity", new=mock.AsyncMock(return_value=activity)),
            mock.patch.object(svc.clock, "now_dt", return_value=T0),
        ):
            summary = await svc.projects_summary(None, self.auth_m1)
            self.assertEqual(summary["count"], 1)
            item = summary["items"][0]
            self.assertEqual(item["id"], 1)
            self.assertEqual(item["display_name"], "personal/alpha")
            self.assertEqual(item["mission"], "Handles internal messaging.")
            self.assertEqual(item["open_drifts_count"], 1)
            self.assertNotIn("responder", item)
            self.assertNotIn("purpose", item)
            self.assertEqual(item["presences"][0]["measured"]["systemd_units"], ["alpha.service"])
            self.assertEqual(item["active_agents"][0]["handle"], "alpha-worker@box1")

            summary_all = await svc.projects_summary(None, self.auth_m1, status="all")
            self.assertEqual(summary_all["count"], 2)

            summary_m2 = await svc.projects_summary(None, self.auth_m1, machine="box2")
            self.assertEqual(summary_m2["count"], 0)

        # Liaison session receives empty list without querying DB.
        liaison_summary = await svc.projects_summary(None, self.auth_m1, is_liaison=True)
        self.assertEqual(liaison_summary, {"items": [], "count": 0})


if __name__ == "__main__":
    unittest.main()
