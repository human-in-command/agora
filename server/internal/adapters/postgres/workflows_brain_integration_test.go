package postgres_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

func TestWorkflowsAndBrainPG17(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)

	now := time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)

	ownerA, err := authRepo.CreateUser(ctx, domain.User{
		Login: "owner_a", DisplayName: "Owner A", Email: "owner_a@example.test", PlatformAdmin: false, State: "active",
	})
	if err != nil {
		t.Fatalf("create ownerA: %v", err)
	}
	ownerB, err := authRepo.CreateUser(ctx, domain.User{
		Login: "owner_b", DisplayName: "Owner B", Email: "owner_b@example.test", PlatformAdmin: false, State: "active",
	})
	if err != nil {
		t.Fatalf("create ownerB: %v", err)
	}

	machA, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: ownerA.ID, Name: "host-a", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machA: %v", err)
	}
	machB, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: ownerB.ID, Name: "host-b", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machB: %v", err)
	}

	agentA, err := sessionRepo.GetOrCreateAgent(ctx, machA.ID, "gemini", "worker-a", "repo-a", now)
	if err != nil {
		t.Fatalf("create agentA: %v", err)
	}
	agentB, err := sessionRepo.GetOrCreateAgent(ctx, machB.ID, "claude-code", "worker-b", "repo-b", now)
	if err != nil {
		t.Fatalf("create agentB: %v", err)
	}

	sessA, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agentA.ID, Code: "sa001", Adapter: "gemini", WakeMode: "push", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create sessA: %v", err)
	}
	sessB, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agentB.ID, Code: "sb001", Adapter: "claude-code", WakeMode: "push", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create sessB: %v", err)
	}

	var instAID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, capabilities, measured_at)
		VALUES ($1, 'gemini', '1.0.0', '{"present":{"agora/host.session.spawn":{"via":"cli"}}}'::jsonb, $2)
		RETURNING id
	`, machA.ID, now).Scan(&instAID); err != nil {
		t.Fatalf("insert installation: %v", err)
	}

	t.Run("ClaimPendingActionsForMachineAllowlistExcludesCompact", func(t *testing.T) {
		var compactID, permWaitID, spawnID, termID, effortID, browseID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
			VALUES ('agora/session.compact', $1, 'operator', 'owner_a', 1, 'requested', '{"lane":"human"}'::jsonb, $2)
			RETURNING id
		`, sessA.ID, now).Scan(&compactID); err != nil {
			t.Fatalf("insert compact action: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
			VALUES ('permission_wait', $1, 'operator', 'owner_a', 1, 'requested', '{}'::jsonb, $2)
			RETURNING id
		`, sessA.ID, now).Scan(&permWaitID); err != nil {
			t.Fatalf("insert permission_wait action: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_installation_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
			VALUES ('agora/host.session.spawn', $1, 'operator', 'owner_a', 1, 'requested', '{}'::jsonb, $2)
			RETURNING id
		`, instAID, now).Scan(&spawnID); err != nil {
			t.Fatalf("insert spawn action: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
			VALUES ('agora/session.terminate', $1, 'operator', 'owner_a', 1, 'requested', '{}'::jsonb, $2)
			RETURNING id
		`, sessA.ID, now).Scan(&termID); err != nil {
			t.Fatalf("insert terminate action: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
			VALUES ('agora/session.effort.set', $1, 'operator', 'owner_a', 1, 'requested', '{}'::jsonb, $2)
			RETURNING id
		`, sessA.ID, now).Scan(&effortID); err != nil {
			t.Fatalf("insert effort action: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_installation_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
			VALUES ('agora/host.fs.browse', $1, 'operator', 'owner_a', 1, 'requested', '{}'::jsonb, $2)
			RETURNING id
		`, instAID, now).Scan(&browseID); err != nil {
			t.Fatalf("insert browse action: %v", err)
		}

		claimed, err := orchRepo.ClaimPendingActionsForMachine(ctx, machA.ID, 20)
		if err != nil {
			t.Fatalf("ClaimPendingActionsForMachine: %v", err)
		}
		got := make(map[int64]bool, len(claimed))
		for _, a := range claimed {
			got[a.ID] = true
		}
		for _, wantID := range []int64{spawnID, termID, effortID, browseID} {
			if !got[wantID] {
				t.Errorf("expected connector action %d to be claimed; got=%v", wantID, got)
			}
		}
		if got[compactID] {
			t.Errorf("agora/session.compact (%d) MUST NEVER be claimed by machine connector poll", compactID)
		}
		if got[permWaitID] {
			t.Errorf("permission_wait (%d) MUST NEVER be claimed by machine connector poll", permWaitID)
		}

		var compactState string
		if err := pool.QueryRow(ctx, `SELECT state FROM actions WHERE id = $1`, compactID).Scan(&compactState); err != nil {
			t.Fatalf("read compact action state: %v", err)
		}
		if compactState != "requested" {
			t.Fatalf("compact action state = %q, want 'requested'", compactState)
		}
	})

	t.Run("ForYouIncludesSilentCompletedHandoffs", func(t *testing.T) {
		succSilent, err := sessionRepo.CreateSession(ctx, domain.Session{
			AgentID: agentA.ID, Code: "ss001", Adapter: "gemini", WakeMode: "push", StartedAt: now.Add(-20 * time.Minute),
		})
		if err != nil {
			t.Fatalf("create succSilent: %v", err)
		}
		succReturned, err := sessionRepo.CreateSession(ctx, domain.Session{
			AgentID: agentA.ID, Code: "sr001", Adapter: "gemini", WakeMode: "push", StartedAt: now.Add(-20 * time.Minute),
		})
		if err != nil {
			t.Fatalf("create succReturned: %v", err)
		}

		var silentHID, returnedHID, recentHID, abandonedHID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id,
			                      successor_session_id, handoff_note, trigger_kind, requested_at, done_at)
			VALUES ($1, $2, 'done', 'operator', 'owner_a', $3, $4, 'handoff note', 'manual', $5, $6)
			RETURNING id
		`, sessA.ID, agentA.ID, ownerA.ID, succSilent.ID, now.Add(-25*time.Minute), now.Add(-15*time.Minute)).Scan(&silentHID); err != nil {
			t.Fatalf("insert silent handoff: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id,
			                      successor_session_id, handoff_note, trigger_kind, requested_at, done_at)
			VALUES ($1, $2, 'done', 'operator', 'owner_a', $3, $4, 'handoff note', 'manual', $5, $6)
			RETURNING id
		`, sessA.ID, agentA.ID, ownerA.ID, succReturned.ID, now.Add(-25*time.Minute), now.Add(-15*time.Minute)).Scan(&returnedHID); err != nil {
			t.Fatalf("insert returned handoff: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id,
			                      successor_session_id, handoff_note, trigger_kind, requested_at, done_at)
			VALUES ($1, $2, 'done', 'operator', 'owner_a', $3, $4, 'handoff note', 'manual', $5, $6)
			RETURNING id
		`, sessA.ID, agentA.ID, ownerA.ID, succSilent.ID, now.Add(-5*time.Minute), now.Add(-3*time.Minute)).Scan(&recentHID); err != nil {
			t.Fatalf("insert recent handoff: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id,
			                      trigger_kind, reason, requested_at, abandoned_at)
			VALUES ($1, $2, 'abandoned', 'operator', 'owner_a', $3, 'manual', 'timeout', $4, $5)
			RETURNING id
		`, sessA.ID, agentA.ID, ownerA.ID, now.Add(-30*time.Minute), now.Add(-20*time.Minute)).Scan(&abandonedHID); err != nil {
			t.Fatalf("insert abandoned handoff: %v", err)
		}

		// succReturned posts a message after done_at, so returnedHID is NOT silent.
		var tid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, state, scope, owner_user_id, last_activity_at)
			VALUES ('Handoff return thread', $1, 'open', 'personal', $2, $3)
			RETURNING id
		`, agentA.ID, ownerA.ID, now).Scan(&tid); err != nil {
			t.Fatalf("insert thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, author_agent, author_session, kind, content, created_at)
			VALUES ($1, $2, $3, $4, 'message', 'I am back.', $5)
		`, tid, ownerA.ID, agentA.ID, succReturned.ID, now.Add(-10*time.Minute)); err != nil {
			t.Fatalf("insert return msg: %v", err)
		}

		fy, err := uiRepo.GetForYou(ctx, ownerA.ID, false, now)
		if err != nil {
			t.Fatalf("GetForYou: %v", err)
		}
		got := make(map[int64]string, len(fy.UnseenHandoffs))
		for _, h := range fy.UnseenHandoffs {
			got[h.ID] = h.State
		}
		if got[abandonedHID] != "abandoned" {
			t.Errorf("expected abandoned handoff %d in ForYou, got=%v", abandonedHID, got)
		}
		if got[silentHID] != "done" {
			t.Errorf("expected silent done handoff %d in ForYou, got=%v", silentHID, got)
		}
		if _, exists := got[returnedHID]; exists {
			t.Errorf("returned handoff %d must not appear as silent in ForYou", returnedHID)
		}
		if _, exists := got[recentHID]; exists {
			t.Errorf("recent done handoff %d within return grace must not appear as silent in ForYou", recentHID)
		}
	})

	t.Run("AntiNoiseSQLMatchesHandoffAndCreditPayloads", func(t *testing.T) {
		var tid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, state, scope, owner_user_id, last_activity_at)
			VALUES ('Anti-noise PG17 test', $1, 'open', 'personal', $2, $3)
			RETURNING id
		`, agentA.ID, ownerA.ID, now).Scan(&tid); err != nil {
			t.Fatalf("insert thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, reads_from)
			VALUES ($1, $2, $3, 'member', 0)
		`, tid, agentA.ID, sessA.ID); err != nil {
			t.Fatalf("insert participant: %v", err)
		}

		relayData, _ := json.Marshal(map[string]any{
			"by":                     "handoff",
			"handoff_id":             77,
			"predecessor_session_id": 10,
			"successor_session_id":   20,
			"predecessor":            "worker-a@host-a#old",
			"invited":                "worker-a@host-a#new",
		})
		creditData, _ := json.Marshal(map[string]any{
			"by":          "credit_exhausted",
			"session":     "worker-a@host-a#old",
			"provider":    "anthropic",
			"window":      "five_hour",
			"utilization": 100.0,
		})
		normalInviteData, _ := json.Marshal(map[string]any{
			"invite": "peer@host-a",
			"by":     "owner_a@agora",
		})

		var relayMsgID, creditMsgID, normalMsgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, caused_by_agent, caused_by_session, kind, event, event_data, content, created_at)
			VALUES ($1, $2, $3, $4, 'system', 'invited', $5, 'handoff relay', $6)
			RETURNING id
		`, tid, ownerA.ID, agentB.ID, sessB.ID, relayData, now).Scan(&relayMsgID); err != nil {
			t.Fatalf("insert relay sys msg: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, caused_by_agent, caused_by_session, kind, event, event_data, content, created_at)
			VALUES ($1, $2, $3, $4, 'system', 'invited', $5, 'credit exhausted', $6)
			RETURNING id
		`, tid, ownerA.ID, agentB.ID, sessB.ID, creditData, now).Scan(&creditMsgID); err != nil {
			t.Fatalf("insert credit sys msg: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, caused_by_agent, caused_by_session, kind, event, event_data, content, created_at)
			VALUES ($1, $2, $3, $4, 'system', 'invited', $5, 'peer joined', $6)
			RETURNING id
		`, tid, ownerA.ID, agentB.ID, sessB.ID, normalInviteData, now).Scan(&normalMsgID); err != nil {
			t.Fatalf("insert normal invite sys msg: %v", err)
		}

		items, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
			SessionID: sessA.ID,
			AgentID:   agentA.ID,
		}, 0, 0, 50)
		if err != nil {
			t.Fatalf("FetchUndeliveredItems: %v", err)
		}
		gotIDs := make(map[int64]bool, len(items))
		for _, it := range items {
			gotIDs[it.MessageID] = true
		}
		if gotIDs[relayMsgID] {
			t.Errorf("handoff relay system message (%d) must be silent and not delivered", relayMsgID)
		}
		if gotIDs[creditMsgID] {
			t.Errorf("credit exhausted system message (%d) must be silent and not delivered", creditMsgID)
		}
		if !gotIDs[normalMsgID] {
			t.Errorf("normal invite system message (%d) must still be delivered; got=%v", normalMsgID, gotIDs)
		}

		// Also verify CountInboxPending excludes the silent events and counts only normalMsgID.
		pending, err := sessionRepo.CountInboxPending(ctx, agentA.ID, sessA.ID, now.Add(-time.Hour))
		if err != nil {
			t.Fatalf("CountInboxPending: %v", err)
		}
		if pending != 1 {
			t.Errorf("CountInboxPending = %d, want 1 (excluding silent relay & credit events)", pending)
		}
	})

	t.Run("WelcomeRepoScopeArchivedMaskingAndIgnoredRepos", func(t *testing.T) {
		var ownTID, archivedTID, foreignTID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, state, scope, owner_user_id, last_activity_at)
			VALUES ('Own open thread', $1, 'open', 'personal', $2, $3)
			RETURNING id
		`, agentA.ID, ownerA.ID, now).Scan(&ownTID); err != nil {
			t.Fatalf("insert ownTID: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, state, scope, owner_user_id, last_activity_at, archived_at)
			VALUES ('Archived open thread', $1, 'open', 'personal', $2, $3, $3)
			RETURNING id
		`, agentA.ID, ownerA.ID, now).Scan(&archivedTID); err != nil {
			t.Fatalf("insert archivedTID: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, state, scope, owner_user_id, last_activity_at)
			VALUES ('Foreign personal thread', $1, 'open', 'personal', $2, $3)
			RETURNING id
		`, agentB.ID, ownerB.ID, now).Scan(&foreignTID); err != nil {
			t.Fatalf("insert foreignTID: %v", err)
		}

		for _, tid := range []int64{ownTID, archivedTID, foreignTID} {
			if _, err := pool.Exec(ctx, `
				INSERT INTO thread_participants (thread_id, agent_id, session_id, role, reads_from)
				VALUES ($1, $2, $3, 'member', 0)
			`, tid, agentA.ID, sessA.ID); err != nil {
				t.Fatalf("insert participant %d: %v", tid, err)
			}
		}

		openThreads, err := sessionRepo.ListWelcomeOpenThreads(ctx, agentA.ID, sessA.ID, 50, nil)
		if err != nil {
			t.Fatalf("ListWelcomeOpenThreads: %v", err)
		}
		gotThreads := make(map[int64]bool, len(openThreads))
		for _, tr := range openThreads {
			gotThreads[tr.ID] = true
		}
		if !gotThreads[ownTID] {
			t.Errorf("expected own open thread %d in welcome open threads", ownTID)
		}
		if gotThreads[archivedTID] {
			t.Errorf("archived thread %d must be excluded from welcome open threads", archivedTID)
		}
		if gotThreads[foreignTID] {
			t.Errorf("foreign-owner personal thread %d must be excluded by thread_scope", foreignTID)
		}

		// Cross-owner request author masking + external flag in ListAndMarkWelcomeRequests.
		var reqForeignID, reqSameID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, author_agent, author_session, kind, content, created_at)
			VALUES ($1, $2, $3, $4, 'request', 'Foreign request', $5)
			RETURNING id
		`, ownTID, ownerA.ID, agentB.ID, sessB.ID, now).Scan(&reqForeignID); err != nil {
			t.Fatalf("insert foreign req: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, author_agent, author_session, kind, content, created_at)
			VALUES ($1, $2, $3, $4, 'request', 'Same owner request', $5)
			RETURNING id
		`, ownTID, ownerA.ID, agentA.ID, sessA.ID, now.Add(time.Second)).Scan(&reqSameID); err != nil {
			t.Fatalf("insert same req: %v", err)
		}
		for _, mid := range []int64{reqForeignID, reqSameID} {
			if _, err := pool.Exec(ctx, `
				INSERT INTO request_statuses (message_id, agent_id, session_id)
				VALUES ($1, $2, $3)
			`, mid, agentA.ID, sessA.ID); err != nil {
				t.Fatalf("insert request_status %d: %v", mid, err)
			}
		}

		reqs, total, err := sessionRepo.ListAndMarkWelcomeRequests(ctx, agentA.ID, sessA.ID, 10, "push", now)
		if err != nil {
			t.Fatalf("ListAndMarkWelcomeRequests: %v", err)
		}
		if total != 2 || len(reqs) != 2 {
			t.Fatalf("expected 2 requests, got total=%d len=%d", total, len(reqs))
		}
		for _, rq := range reqs {
			if rq.ID == reqForeignID {
				if rq.From != "agent of Owner B · Claude Code" {
					t.Errorf("foreign request author = %q, want masked public fallback 'agent of Owner B · Claude Code'", rq.From)
				}
				if !rq.External {
					t.Errorf("foreign request must set External=true")
				}
			}
			if rq.ID == reqSameID {
				if rq.From != "worker-a@host-a" {
					t.Errorf("same-owner request author = %q, want 'worker-a@host-a'", rq.From)
				}
				if rq.External {
					t.Errorf("same-owner request must set External=false")
				}
			}
		}

		// Ignored repository excluded in GetWelcomeRepositoryInput.
		var repoID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO repositories (owner_user_id, canonical_key, display_name, status, current_version, created_at, updated_at)
			VALUES ($1, 'local:host-a:/srv/ignored-proj', 'ignored-proj', 'active', 1, $2, $2)
			RETURNING id
		`, ownerA.ID, now).Scan(&repoID); err != nil {
			t.Fatalf("insert repo: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO repository_presences (repository_id, machine_id, path, updated_at, updated_by)
			VALUES ($1, $2, '/srv/ignored-proj', $3, 'owner_a')
		`, repoID, machA.ID, now); err != nil {
			t.Fatalf("insert presence: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO ignored_repositories (machine_id, key, ignored_by)
			VALUES ($1, '/srv/ignored-proj', 'owner_a')
		`, machA.ID); err != nil {
			t.Fatalf("insert ignored_repositories: %v", err)
		}

		gotRepo, err := sessionRepo.GetWelcomeRepositoryInput(ctx, ownerA.ID, machA.ID, &repoID, "ignored-proj", "/srv/ignored-proj")
		if err != nil {
			t.Fatalf("GetWelcomeRepositoryInput: %v", err)
		}
		if gotRepo != nil {
			t.Fatalf("expected nil for ignored repository, got %+v", gotRepo)
		}
	})

	t.Run("ListAliveSpawnedSessionsExcludesHistoricalEndedPreGoSpawns", func(t *testing.T) {
		endedAt := now.Add(-2 * time.Hour)
		endedChild, err := sessionRepo.CreateSession(ctx, domain.Session{
			AgentID: agentA.ID, Code: "ch001", Adapter: "gemini", WakeMode: "push",
			Role: "old ended child", StartedAt: now.Add(-3 * time.Hour),
		})
		if err != nil {
			t.Fatalf("create endedChild: %v", err)
		}
		if _, err := pool.Exec(ctx, `UPDATE sessions SET ended_at = $1, end_reason = 'detached' WHERE id = $2`, endedAt, endedChild.ID); err != nil {
			t.Fatalf("end endedChild: %v", err)
		}
		aliveChild, err := sessionRepo.CreateSession(ctx, domain.Session{
			AgentID: agentA.ID, Code: "ch002", Adapter: "gemini", WakeMode: "push",
			Role: "live legacy child", StartedAt: now.Add(-10 * time.Minute),
		})
		if err != nil {
			t.Fatalf("create aliveChild: %v", err)
		}

		var oldEndedLegacyActID, aliveLegacyActID, orphanDoneActID, inFlightActID int64
		// 1. Historical pre-Go done spawn: target_session_id IS NULL, result->>'session_id' points to endedChild.
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_installation_id, requester_kind, requester_session_id, requester_handle, depth, state, parameters, result, requested_at, finished_at)
			VALUES ('launch', $1, 'agent', $2, 'worker-a@host-a', 1, 'done', '{"role":"old ended child"}'::jsonb, $3::jsonb, $4, $4)
			RETURNING id
		`, instAID, sessA.ID, fmt.Sprintf(`{"session_id":%d}`, endedChild.ID), now.Add(-3*time.Hour)).Scan(&oldEndedLegacyActID); err != nil {
			t.Fatalf("insert oldEndedLegacyActID: %v", err)
		}
		// 2. Historical pre-Go done spawn: target_session_id IS NULL, result->>'session_id' points to aliveChild.
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_installation_id, requester_kind, requester_session_id, requester_handle, depth, state, parameters, result, requested_at, finished_at)
			VALUES ('agora/host.session.spawn', $1, 'agent', $2, 'worker-a@host-a', 1, 'done', '{"role":"live legacy child"}'::jsonb, $3::jsonb, $4, $4)
			RETURNING id
		`, instAID, sessA.ID, fmt.Sprintf(`{"session_id":%d}`, aliveChild.ID), now.Add(-10*time.Minute)).Scan(&aliveLegacyActID); err != nil {
			t.Fatalf("insert aliveLegacyActID: %v", err)
		}
		// 3. Historical done spawn with target_session_id IS NULL and no result.session_id -> must NOT be treated as alive.
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_installation_id, requester_kind, requester_session_id, requester_handle, depth, state, parameters, result, requested_at, finished_at)
			VALUES ('agora/host.session.spawn', $1, 'agent', $2, 'worker-a@host-a', 1, 'done', '{"role":"orphan done"}'::jsonb, '{}'::jsonb, $3, $3)
			RETURNING id
		`, instAID, sessA.ID, now.Add(-4*time.Hour)).Scan(&orphanDoneActID); err != nil {
			t.Fatalf("insert orphanDoneActID: %v", err)
		}
		// 4. In-flight requested spawn with target_session_id IS NULL -> MUST still be treated as alive.
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_installation_id, requester_kind, requester_session_id, requester_handle, depth, state, parameters, requested_at)
			VALUES ('agora/host.session.spawn', $1, 'agent', $2, 'worker-a@host-a', 1, 'requested', '{"role":"starting child"}'::jsonb, $3)
			RETURNING id
		`, instAID, sessA.ID, now).Scan(&inFlightActID); err != nil {
			t.Fatalf("insert inFlightActID: %v", err)
		}

		alive, err := orchRepo.ListAliveSpawnedSessions(ctx, sessA.ID)
		if err != nil {
			t.Fatalf("ListAliveSpawnedSessions: %v", err)
		}
		got := make(map[int64]string, len(alive))
		for _, item := range alive {
			got[item.ActionID] = item.Role
		}
		if _, exists := got[oldEndedLegacyActID]; exists {
			t.Errorf("historical ended pre-Go spawn %d must be excluded", oldEndedLegacyActID)
		}
		if _, exists := got[orphanDoneActID]; exists {
			t.Errorf("done spawn %d without resolved session must be excluded", orphanDoneActID)
		}
		if got[aliveLegacyActID] != "live legacy child" {
			t.Errorf("expected live legacy child %d, got=%v", aliveLegacyActID, got)
		}
		if got[inFlightActID] != "starting child" {
			t.Errorf("expected in-flight spawn %d, got=%v", inFlightActID, got)
		}
	})
}
