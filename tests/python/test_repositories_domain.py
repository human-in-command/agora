"""Pure unit tests for the repository directory domain and legacy import.

No database, no HTTP server, no filesystem I/O.
"""

from datetime import datetime, timedelta, timezone
import unittest

from sentinel_agora.v2.domain import repositories as dom
from sentinel_agora.v2.domain import repository_import as imp
from sentinel_agora.v2.domain.refus import RefusDomaine


class KeyNormalizationTest(unittest.TestCase):
    def test_remote_normalization_and_forge_aliases(self):
        aliases = {"192.0.2.10": "forge.example.org", "git.internal": "forge.example.org"}
        self.assertEqual(
            dom.normalize_remote("https://user:pass@192.0.2.10:7830/team/alpha.git", aliases),
            "forge.example.org/team/alpha",
        )
        self.assertEqual(
            dom.normalize_remote("ssh://git@forge.example.org:7831/team/Alpha.git", aliases),
            "forge.example.org/team/alpha",
        )
        self.assertEqual(
            dom.normalize_remote("git@git.internal:team/beta.git", aliases),
            "forge.example.org/team/beta",
        )
        self.assertEqual(
            dom.normalize_remote("https://forge.example.org/team/gamma/"),
            "forge.example.org/team/gamma",
        )

    def test_fallback_key_without_remote(self):
        self.assertEqual(
            dom.fallback_key("HostA", "/home/dev/projects/infra/forge/"),
            "local:hosta:/home/dev/projects/infra/forge",
        )

    def test_forge_alias_cycle_does_not_loop(self):
        self.assertIn(
            dom.resolve_forge_host("a.example", {"a.example": "b.example", "b.example": "a.example"}),
            {"a.example", "b.example"},
        )


class PreflightTest(unittest.TestCase):
    def test_clean_sheet_passes(self):
        sheet = dom.ShowableSheet(
            title="Server Control",
            mission="Coordinates workstation services and backups cleanly.",
            purpose="Manages system configuration on the server using config.yml and app.js.",
            what_to_ask=("add a new service unit", "check backup status at 14:30"),
            responsibilities="System packages, firewall, backups, and the mobile workstation profile.",
            out_of_scope=("application source code", "personal finances"),
            status="active",
        )
        issues = dom.check_sheet_preflight(
            sheet,
            own_display_name="alpha-control",
            other_display_names=("personal/link", "personal/cards", "pro/acme/horizon"),
            machine_names=("alpha", "mobile", "devbox-01"),
            forge_hosts=("forge.example.org", "192.0.2.10"),
            other_keys=("forge.example.org/org/horizon",),
        )
        self.assertEqual(issues, [])

    def test_own_name_with_machine_prefix_is_allowed(self):
        sheet = dom.ShowableSheet(
            title="Server Control",
            mission="The alpha-control repository handles server orchestration.",
            purpose="Code of alpha-control itself.",
            responsibilities="Maintains alpha-control scripts.",
        )
        issues = dom.check_sheet_preflight(
            sheet,
            own_display_name="alpha-control",
            machine_names=("alpha",),
        )
        self.assertEqual(issues, [])

    def test_case_sensitive_machine_names_allow_lowercase_common_words(self):
        clean = dom.ShowableSheet(
            title="Workstation Helper",
            mission="Assists the mobile workstation setup.",
        )
        self.assertEqual(
            dom.check_sheet_preflight(clean, own_display_name="helper", machine_names=("mobile",)),
            [],
        )
        flagged = dom.ShowableSheet(
            title="Workstation Helper",
            mission="Deployed on Mobile and Alpha.",
        )
        issues = dom.check_sheet_preflight(
            flagged, own_display_name="helper", machine_names=("mobile", "alpha")
        )
        kinds = {(i.kind, i.matched) for i in issues}
        self.assertIn(("machine_name", "Mobile"), kinds)
        self.assertIn(("machine_name", "Alpha"), kinds)

    def test_common_words_do_not_trigger_other_repo_rule(self):
        sheet = dom.ShowableSheet(
            title="Catalog",
            mission="Provides a link to every card deck and bank import.",
        )
        issues = dom.check_sheet_preflight(
            sheet,
            own_display_name="personal/catalog",
            other_display_names=("personal/link", "personal/cards", "personal/bank"),
        )
        self.assertEqual(issues, [])

    def test_refuses_all_forbidden_categories(self):
        sheet = dom.ShowableSheet(
            title="Horizon",
            mission="Talks to bank-claude@alpha on 192.0.2.50:7820.",
            purpose="Hosted at https://plan.example.org and reads ~/secrets/key and /etc/hosts.",
            what_to_ask=("ask personal/link for details", "open port 8141 on localhost"),
            responsibilities="Mirror on forge.example.org/org/other.",
            out_of_scope=("finances : finance-agent@alpha",),
        )
        issues = dom.check_sheet_preflight(
            sheet,
            own_display_name="pro/acme/horizon",
            other_display_names=("personal/link",),
            machine_names=("alpha",),
            forge_hosts=("forge.example.org",),
            other_keys=("forge.example.org/org/other",),
        )
        kinds = {i.kind for i in issues}
        for expected in (
            "agent_handle",
            "other_repository",
            "repository_key",
            "forge_host",
            "ip_address",
            "port",
            "path",
            "domain",
        ):
            self.assertIn(expected, kinds, f"missing {expected} in {issues}")

        with self.assertRaises(RefusDomaine) as ctx:
            dom.raise_preflight_refusal(issues)
        self.assertEqual(ctx.exception.status, 422)
        self.assertEqual(ctx.exception.body["error"], "sheet_preflight_failed")
        self.assertTrue(ctx.exception.body["issues"])


class FreshnessAndWhoTest(unittest.TestCase):
    def test_stale_after_30_days_without_edit_or_verify(self):
        now = datetime(2026, 11, 29, 12, 0, tzinfo=timezone.utc)
        old = (now - timedelta(days=31)).isoformat()
        recent = (now - timedelta(days=5)).isoformat()
        self.assertTrue(dom.is_stale(old, None, now))
        self.assertFalse(dom.is_stale(old, recent, now))
        self.assertFalse(dom.is_stale(recent, None, now))
        self.assertTrue(dom.is_stale(recent, recent, now, current_version=0))

    def test_active_agents_keep_the_last_30_days_busiest_first(self):
        now = datetime(2026, 11, 29, 12, 0, tzinfo=timezone.utc)
        a1 = dom.AgentActivityRow(1, "alpha-claude", "host1", "claude-code", "alpha", 2,
                                  (now - timedelta(days=40)).isoformat())
        a2 = dom.AgentActivityRow(2, "alpha-gemini", "host1", "gemini", "alpha", 6,
                                  (now - timedelta(days=1)).isoformat())
        a3 = dom.AgentActivityRow(3, "alpha-codex", "host2", "codex", "alpha", 3,
                                  (now - timedelta(days=2)).isoformat())

        active = dom.compute_active_agents([a1, a3, a2], now_dt=now)
        self.assertEqual([a["agent_id"] for a in active], [2, 3])

    def test_agent_matching_by_path_and_slug(self):
        self.assertTrue(dom.agent_matches_repository(
            "source-matrix", (), display_name="pro/acme/source_matrix", presence_paths=()
        ))
        self.assertTrue(dom.agent_matches_repository(
            "other", ("/home/dev/work/horizon/sub",),
            display_name="pro/acme/horizon", presence_paths=("/home/dev/work/horizon",)
        ))
        self.assertFalse(dom.agent_matches_repository(
            "beta", ("/home/dev/work/beta",),
            display_name="pro/acme/horizon", presence_paths=("/home/dev/work/horizon",)
        ))


class WhoHandlesAndAccessTest(unittest.TestCase):
    def test_ranking_handles_before_referred_before_out_of_scope(self):
        entries = [
            dom.RepoSearchEntry(
                repository_id=1, display_name="personal/app", title="App",
                mission="Web application.", purpose="Serves the web UI.",
                what_to_ask=("fix UI bugs",), responsibilities="Frontend code.",
                out_of_scope=("firewall rules and reverse proxy",),
                references=(dom.ReferenceEntry(topic="reverse proxy and TLS", target_repository_id=2),),
                status="active",
            ),
            dom.RepoSearchEntry(
                repository_id=2, display_name="infra/net", title="Network Ops",
                mission="Core infrastructure management.", purpose="Server maintenance.",
                what_to_ask=("server status",), responsibilities="OS and networking.",
                out_of_scope=(), references=(),
                status="active",
            ),
            dom.RepoSearchEntry(
                repository_id=3, display_name="infra/proxy", title="Reverse Proxy",
                mission="Manages reverse proxy routing and TLS certificates.",
                purpose="Reverse proxy configuration.", what_to_ask=("add a reverse proxy route",),
                responsibilities="Proxy routes.", out_of_scope=(), references=(),
                status="active",
            ),
        ]
        ranked = dom.rank_who_handles(entries, "reverse proxy")
        self.assertEqual(
            [(r["repository_id"], r["match_kind"]) for r in ranked["results"]],
            [(3, "handles"), (2, "referred"), (1, "out_of_scope")],
        )

    def test_urbanisation_hint_when_empty(self):
        res = dom.rank_who_handles([], "port 8141")
        self.assertEqual(res["results"], [])
        self.assertIn("urbanisation", res["hint"])

    def test_access_guard_returns_neutral_404_for_other_user_and_liaison(self):
        for kwargs in (
            dict(caller_user_id=2, repo_owner_user_id=1, is_liaison=False, identifier=7),
            dict(caller_user_id=1, repo_owner_user_id=1, is_liaison=True, identifier=7),
            dict(caller_user_id=None, repo_owner_user_id=1, is_liaison=False, identifier=7),
        ):
            with self.assertRaises(RefusDomaine) as ctx:
                dom.check_can_read_repository(**kwargs)
            self.assertEqual(ctx.exception.status, 404)
            self.assertEqual(ctx.exception.body["error"], "inconnu")

    def test_write_guards(self):
        with self.assertRaises(RefusDomaine) as ctx:
            dom.check_can_write_sheet(
                is_operator=False, caller_user_id=1, repo_owner_user_id=1,
                is_liaison=False, session_matches_repo=False, identifier="personal/app",
            )
        self.assertEqual(ctx.exception.status, 403)
        self.assertEqual(ctx.exception.body["error"], "not_repository_session")

        with self.assertRaises(RefusDomaine) as ctx2:
            dom.check_can_write_presence(
                is_operator=False, caller_user_id=1, repo_owner_user_id=1,
                is_liaison=False, caller_machine_name="box2", target_machine_name="box1",
                identifier="personal/app",
            )
        self.assertEqual(ctx2.exception.status, 403)
        self.assertEqual(ctx2.exception.body["error"], "autre_machine")


class ImportTransformTest(unittest.TestCase):
    def test_snapshot_conversion_handles_exclusions_dicts_references_and_pro_titles(self):
        snapshot = {
            "genere": "2026-11-27T13:45:16+00:00",
            "racine": "/home/dev/projects",
            "depots": [
                {
                    "depot": "/home/dev/control-core",
                    "chemin": "/home/dev/control-core",
                    "mission": "Machine control.",
                    "statut": "actif",
                    "agent": "control-core-claude@box1",
                },
                {
                    "depot": "perso/small-app",
                    "chemin": "/home/dev/projects/perso/small-app",
                    "mission": "Small personal app.",
                    "statut": "actif",
                },
                {
                    "depot": "perso/alpha",
                    "chemin": "/home/dev/projects/perso/alpha",
                    "mission": "Alpha messaging server.",
                    "a_quoi_il_sert": "Coordinates sessions cleanly.",
                    "quoi_lui_demander": [
                        "fix a bug",
                        {"onboard a project": "configure roles and tokens"},
                    ],
                    "responsabilites": "Server and web UI.",
                    "hors_perimetre": [
                        "firewall and backups : control-core-claude@box1",
                        "personal billing : billing-claude@box1",
                    ],
                    "statut": "actif",
                    "agent": "alpha-claude@box1",
                    "projet_itsaplan": "ALPHA",
                    "hebergement": ["systemd service alpha"],
                    "modifie_le": "2026-11-08T10:00:00+00:00",
                    "problemes": [],
                },
                {
                    "depot": "pro/acme/acme-portal",
                    "chemin": "/home/dev/projects/pro/acme/acme-portal",
                    "mission": "Portal service.",
                    "a_quoi_il_sert": "Runs on Box1 port 8141.",
                    "quoi_lui_demander": ["check deployment"],
                    "responsabilites": "Portal API.",
                    "hors_perimetre": [
                        {"server ops": "control-core-claude@box1"},
                    ],
                    "statut": "decommissionne",
                    "agent": "acme-portal-claude@box1",
                    "problemes": ["mission warning"],
                },
            ],
        }
        items = imp.transform_snapshot(
            snapshot,
            machine_name="box1",
            exclude=("control-core", "perso/small-app"),
            remotes_by_path={
                "/home/dev/projects/perso/alpha": "ssh://git@192.0.2.10:7831/owner/alpha.git",
            },
            forge_aliases={"192.0.2.10": "forge.example.org"},
            machine_names=("box1",),
            forge_hosts=("forge.example.org", "192.0.2.10"),
        )
        self.assertEqual([i.display_name for i in items], ["perso/alpha", "pro/acme/acme-portal"])

        alpha = items[0]
        self.assertEqual(alpha.canonical_key, "forge.example.org/owner/alpha")
        self.assertEqual(alpha.sheet.title, "Alpha")
        self.assertTrue(alpha.preflight_ok)
        self.assertIsNone(alpha.mark)
        self.assertEqual(alpha.modified_at, "2026-11-08T10:00:00+00:00")
        self.assertEqual(alpha.sheet.out_of_scope, ("firewall and backups", "personal billing"))
        self.assertEqual(len(alpha.references), 1)
        self.assertEqual(alpha.references[0].target_display_name, "control-core")
        self.assertIn("onboard a project : configure roles and tokens", alpha.sheet.what_to_ask)

        portal = items[1]
        self.assertEqual(portal.status, "archived")
        self.assertEqual(portal.sheet.title, "")
        self.assertFalse(portal.preflight_ok)
        self.assertEqual(portal.mark, "to_review")
        self.assertEqual(portal.canonical_key, "local:box1:/home/dev/projects/pro/acme/acme-portal")
        self.assertTrue(any(i.kind == "machine_name" for i in portal.preflight_issues))
        self.assertTrue(any(i.kind == "port" for i in portal.preflight_issues))


class ArrivalAndLifecycleTest(unittest.TestCase):
    def test_is_repository_ignored_matches_paths_worktrees_and_bare_names(self):
        ignored = {"/home/dev/projects/essai", "cursor-ws", "c:/work/scratch"}
        self.assertTrue(dom.is_repository_ignored(ignored, repo_root="/home/dev/projects/essai"))
        self.assertTrue(
            dom.is_repository_ignored(
                ignored,
                repo_root="/home/dev/projects/essai",
                cwd="/home/dev/projects/essai/.claude/worktrees/wt-1",
            )
        )
        self.assertTrue(dom.is_repository_ignored(ignored, cwd="/home/dev/projects/essai/sub"))
        self.assertTrue(dom.is_repository_ignored(ignored, repo_name="cursor-ws", cwd="/srv/cursor-ws"))
        self.assertTrue(dom.is_repository_ignored(ignored, repo_root="C:\\work\\scratch\\sub"))
        self.assertFalse(dom.is_repository_ignored(ignored, repo_root="/home/dev/projects/essai-2", repo_name="essai-2"))
        self.assertFalse(dom.is_repository_ignored(ignored, repo_root="/home/dev/projects/alpha", repo_name="alpha"))

    def test_suggest_display_name_picks_clean_unique_name(self):
        self.assertEqual(
            dom.suggest_display_name("alpha", "forge.example.org/owner/alpha", ()),
            "alpha",
        )
        self.assertEqual(
            dom.suggest_display_name("alpha", "forge.example.org/team/alpha", ("alpha",)),
            "team/alpha",
        )
        self.assertEqual(
            dom.suggest_display_name("alpha", "forge.example.org/team/alpha", ("alpha", "team/alpha", "forge.example.org/team/alpha")),
            "alpha-2",
        )

    def test_welcome_repository_block_omits_liaison_and_absent_repo(self):
        now = datetime(2026, 11, 29, 12, 0, tzinfo=timezone.utc)
        repo = {"id": 1, "display_name": "perso/alpha", "status": "active", "current_version": 0}
        self.assertIsNone(dom.welcome_repository_block(None, is_liaison=False, now_dt=now))
        self.assertIsNone(dom.welcome_repository_block(repo, is_liaison=True, now_dt=now))

    def test_welcome_repository_block_healthy_and_question_priority(self):
        now = datetime(2026, 11, 29, 12, 0, tzinfo=timezone.utc)
        fresh = {
            "id": 7,
            "display_name": "perso/alpha",
            "status": "active",
            "current_version": 2,
            "modified_at": "2026-11-20T10:00:00Z",
            "verified_at": "2026-11-25T10:00:00Z",
            "mark": None,
            "sheet": {"title": "Alpha", "mission": "Messaging server."},
        }
        block = dom.welcome_repository_block(fresh, is_liaison=False, now_dt=now)
        self.assertIsNotNone(block)
        self.assertIsNone(block["question"])
        self.assertEqual(block["modified_date"], "2026-11-20")
        self.assertEqual(block["verified_date"], "2026-11-25")

        # Missing sheet takes priority over everything.
        empty_repo = {"id": 8, "display_name": "perso/new", "status": "active", "current_version": 0}
        b_missing = dom.welcome_repository_block(empty_repo, is_liaison=False, now_dt=now)
        self.assertEqual(b_missing["question"]["kind"], "missing_sheet")
        self.assertIn("agora projects describe perso/new", b_missing["question"]["text"])

        # Machine drift takes priority over to_review and stale.
        review_stale = {
            **fresh,
            "modified_at": "2026-09-01T10:00:00Z",
            "verified_at": None,
            "mark": "to_review",
            "sheet": {
                "title": "Alpha",
                "mission": "Messaging server.",
                "preflight_issues": [
                    {"field": "out_of_scope[0]", "kind": "agent_handle", "message": "names agent address `bank-claude@box1`"},
                    {"field": "purpose", "kind": "port", "message": "mentions port `8141`"},
                ],
            },
        }
        b_drift = dom.welcome_repository_block(
            review_stale,
            is_liaison=False,
            now_dt=now,
            machine_drift={"summary": "`alpha.service`, port 8141", "since": "2026-11-23T08:00:00Z"},
        )
        self.assertEqual(b_drift["question"]["kind"], "machine_drift")
        self.assertIn("2026-11-23", b_drift["question"]["text"])

        # Without drift, to_review wins over stale and names the concrete issue.
        b_review = dom.welcome_repository_block(review_stale, is_liaison=False, now_dt=now)
        self.assertEqual(b_review["question"]["kind"], "to_review")
        self.assertIn("bank-claude@box1", b_review["question"]["text"])
        self.assertIn("+1 more", b_review["question"]["text"])

        # A disputed sheet asks whoever arrives on the project.
        disputed = {**fresh, "mark": "disputed", "mark_reason": "Scope outdated"}
        self.assertEqual(
            dom.welcome_repository_block(disputed, is_liaison=False, now_dt=now)["question"]["kind"],
            "disputed",
        )

        # Stale (>30d without modification or verification) asks once.
        stale = {**fresh, "modified_at": "2026-10-01T00:00:00Z", "verified_at": None}
        b_stale = dom.welcome_repository_block(stale, is_liaison=False, now_dt=now)
        self.assertEqual(b_stale["question"]["kind"], "stale")
        self.assertIn("agora projects verify perso/alpha", b_stale["question"]["text"])

        # Archived repository never asks a question.
        archived = {**stale, "status": "archived", "mark": "to_review"}
        self.assertIsNone(
            dom.welcome_repository_block(archived, is_liaison=False, now_dt=now)["question"]
        )

    def test_end_of_session_decision_fires_at_most_once_when_merged(self):
        repo = {"id": 4, "display_name": "perso/alpha", "status": "active", "current_version": 2}
        self.assertEqual(
            dom.end_of_session_decision(
                is_liaison=False, merged_on_main=True, already_asked=True,
                already_updated_in_session=False, repo_view=repo,
            ),
            {"ask": False, "reason": "already_asked"},
        )
        self.assertEqual(
            dom.end_of_session_decision(
                is_liaison=True, merged_on_main=True, already_asked=False,
                already_updated_in_session=False, repo_view=repo,
            ),
            {"ask": False, "reason": "liaison"},
        )
        self.assertEqual(
            dom.end_of_session_decision(
                is_liaison=False, merged_on_main=False, already_asked=False,
                already_updated_in_session=False, repo_view=repo,
            ),
            {"ask": False, "reason": "not_merged"},
        )
        self.assertEqual(
            dom.end_of_session_decision(
                is_liaison=False, merged_on_main=True, already_asked=False,
                already_updated_in_session=True, repo_view=repo,
            ),
            {"ask": False, "reason": "already_updated"},
        )
        ask = dom.end_of_session_decision(
            is_liaison=False, merged_on_main=True, already_asked=False,
            already_updated_in_session=False, repo_view=repo, main_branch="main",
        )
        self.assertTrue(ask["ask"])
        self.assertEqual(ask["repository_id"], 4)
        self.assertIn("Does your work change what this project does?", ask["question"])
        self.assertIn("agora projects edit perso/alpha", ask["question"])

        ask_empty = dom.end_of_session_decision(
            is_liaison=False, merged_on_main=True, already_asked=False,
            already_updated_in_session=False, repo_view={**repo, "current_version": 0},
        )
        self.assertTrue(ask_empty["ask"])
        self.assertIn("agora projects describe perso/alpha", ask_empty["question"])

    def test_machine_merge_refusal_rules(self):
        from sentinel_agora.v2.domain import removal

        src = {"id": 1, "name": "old-laptop", "kind": "machine", "is_operator": 0, "retired_at": None, "merged_into_machine_id": None}
        tgt = {"id": 2, "name": "laptop", "kind": "machine", "is_operator": 0, "retired_at": None, "merged_into_machine_id": None}
        self.assertIsNone(removal.merge_refusal(src, tgt))
        # Merging an already-retired duplicate into an active machine is allowed.
        self.assertIsNone(removal.merge_refusal({**src, "retired_at": "2026-11-20T00:00:00Z"}, tgt))
        # Merging into self is refused (422).
        self.assertEqual(removal.merge_refusal(src, src).status, 422)
        # Operator cannot be merged.
        self.assertEqual(removal.merge_refusal({**src, "is_operator": 1}, tgt).body["error"], "operator_not_mergeable")
        # Different kinds cannot be merged.
        self.assertEqual(removal.merge_refusal(src, {**tgt, "kind": "application"}).body["error"], "type_different")
        # Target cannot be retired.
        self.assertEqual(removal.merge_refusal(src, {**tgt, "retired_at": "2026-11-20T00:00:00Z"}).body["error"], "machine_retired")
        # Already merged source cannot be merged twice.
        self.assertEqual(removal.merge_refusal({**src, "merged_into_machine_id": 2}, tgt).body["error"], "already_merged")

        view = removal.machine_view(
            {
                "name": "old-laptop", "kind": "machine", "created_at": "2026-10-01T00:00:00Z",
                "retired_at": "2026-11-29T00:00:00Z", "merged_into": "laptop",
                "issued_at": None, "issued_via": None, "last_used_at": None,
                "uses_count": None, "last_ip": None,
            },
            [],
        )
        self.assertEqual(view["merged_into"], "laptop")


class ActivityAndMachineOnlineTest(unittest.TestCase):
    def test_is_machine_online_checks_connector_and_session_windows(self):
        now = datetime(2026, 12, 1, 12, 0, 0, tzinfo=timezone.utc)
        self.assertFalse(dom.is_machine_online(None, now))
        self.assertFalse(dom.is_machine_online({}, now))
        self.assertTrue(dom.is_machine_online(
            {"connector_seen_at": "2026-12-01T11:59:00Z", "session_seen_at": None},
            now,
            connector_window_s=90.0,
        ))
        self.assertFalse(dom.is_machine_online(
            {"connector_seen_at": "2026-12-01T11:50:00Z", "session_seen_at": None},
            now,
            connector_window_s=90.0,
        ))
        self.assertTrue(dom.is_machine_online(
            {"connector_seen_at": "2026-12-01T10:00:00Z", "session_seen_at": "2026-12-01T11:58:00Z"},
            now,
            connector_window_s=90.0,
            session_window_s=180.0,
        ))

    def test_compute_project_activity_deduplicates_threads_and_weights_live_sessions(self):
        now = datetime(2026, 12, 1, 12, 0, 0, tzinfo=timezone.utc)
        rows = [
            dom.AgentActivityRow(
                agent_id=1, name="alpha-claude", machine="box1", agent_type="claude",
                repo="alpha", session_count=4, last_seen_at="2026-12-01T11:30:00Z",
                open_session_count=1,
            ),
            dom.AgentActivityRow(
                agent_id=2, name="alpha-gemini", machine="box1", agent_type="gemini",
                repo="alpha", session_count=2, last_seen_at="2026-11-30T10:00:00Z",
                open_session_count=0,
            ),
        ]
        # Thread 100 appears twice (both agents joined it) -> must count once.
        threads = [
            {"agent_id": 1, "thread_id": 100, "state": "ouvert", "last_activity_at": "2026-12-01T11:00:00Z"},
            {"agent_id": 2, "thread_id": 100, "state": "ouvert", "last_activity_at": "2026-12-01T11:00:00Z"},
            {"agent_id": 1, "thread_id": 101, "state": "ferme", "last_activity_at": "2026-11-28T09:00:00Z"},
        ]
        act = dom.compute_project_activity(rows, threads, now_dt=now)
        self.assertEqual(act.live_sessions, 1)
        self.assertEqual(act.recent_sessions, 6)
        self.assertEqual(act.open_threads, 1)
        self.assertEqual(act.recent_threads, 2)
        # 1*15 + 6*3 + 1*5 + 2*2 + 10 (within 24h) = 52
        self.assertEqual(act.score, 52)
        self.assertEqual(act.last_activity_at, "2026-12-01T11:30:00Z")

    def test_rank_who_handles_boosts_active_projects_without_overriding_exact_match(self):
        # 1. At comparable text relevance, the active project ranks first.
        entries = [
            dom.RepoSearchEntry(
                repository_id=1, display_name="team/deploy-old", title="Old Deploy",
                mission="Handles deployment pipelines.", purpose="", what_to_ask=(),
                responsibilities="", out_of_scope=(), references=(), status="active",
                activity_score=0,
                machines=({"machine": "laptop", "online": False},),
            ),
            dom.RepoSearchEntry(
                repository_id=2, display_name="team/deploy-live", title="Live Deploy",
                mission="Handles deployment pipelines.", purpose="", what_to_ask=(),
                responsibilities="", out_of_scope=(), references=(), status="active",
                activity_score=60,
                machines=({"machine": "server1", "online": True},),
            ),
        ]
        ranked = dom.rank_who_handles(entries, "deployment")
        self.assertEqual([r["display_name"] for r in ranked["results"]], ["team/deploy-live", "team/deploy-old"])
        self.assertEqual(ranked["results"][0]["machines"], [{"machine": "server1", "online": True}])
        self.assertEqual(ranked["results"][1]["machines"], [{"machine": "laptop", "online": False}])

        # 2. An exact display_name/title match beats a loosely matching active project.
        entries2 = [
            dom.RepoSearchEntry(
                repository_id=10, display_name="personal/billing", title="Billing",
                mission="Invoice ledger.", purpose="", what_to_ask=(),
                responsibilities="", out_of_scope=(), references=(), status="active",
                activity_score=0,
            ),
            dom.RepoSearchEntry(
                repository_id=11, display_name="personal/portal", title="Portal",
                mission="Web portal.", purpose="Links to billing reports.", what_to_ask=(),
                responsibilities="", out_of_scope=(), references=(), status="active",
                activity_score=500,
            ),
        ]
        ranked2 = dom.rank_who_handles(entries2, "billing")
        self.assertEqual(ranked2["results"][0]["display_name"], "personal/billing")

    def test_score_repository_query_prefers_exact_and_title_matches(self):
        exact = {"display_name": "personal/alpha", "sheet": {"title": "Alpha", "mission": "Core app"}}
        loose = {"display_name": "personal/other", "sheet": {"title": "Other", "purpose": "Integrates with alpha"}}
        self.assertGreater(
            dom.score_repository_query(exact, "alpha"),
            dom.score_repository_query(loose, "alpha") + dom.activity_boost(1000),
        )
        self.assertEqual(dom.score_repository_query(exact, "nonexistent"), 0)


if __name__ == "__main__":
    unittest.main()
