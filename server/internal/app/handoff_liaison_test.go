package app

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

func TestCrossToolHandoffMovesTeamLiaisonPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, _, _, agentAID, sessAID, agentBID, _ := seedO4UserAndAgents(t, ctx, pool, suffix)
	orchRepo := postgres.NewOrchestrationRepo(pool)

	var orgID, teamID int64
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (name) VALUES ($1) RETURNING id`, "org-"+suffix).Scan(&orgID); err != nil {
		t.Fatalf("insert organization: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO teams (organization_id, name) VALUES ($1, 'core') RETURNING id`, orgID).Scan(&teamID); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5)
	`, agentAID, teamID, userID, now, sessAID); err != nil {
		t.Fatalf("insert liaison: %v", err)
	}

	succ, err := postgres.NewSessionRepo(pool).CreateSession(ctx, domain.Session{
		AgentID: agentBID, Code: "s" + suffix[:4], SessionKey: "sk-succ-" + suffix,
		Adapter: "gemini", WakeMode: "push", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create successor: %v", err)
	}
	due := now.Add(10 * time.Minute)
	h, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
		SessionID: sessAID, AgentID: agentAID, State: domain.HandoffStateLaunch,
		RequesterKind: "human", RequesterHandle: "owner", OwnerUserID: &userID,
		HandoffNote: "carry on",
		RequestedAt: now, DueAt: &due, TriggerKind: "manual",
	})
	if err != nil {
		t.Fatalf("create handoff: %v", err)
	}
	done, _, err := orchRepo.CompleteHandoffAttachment(ctx, h.ID, sessAID, agentBID, succ.ID, "relay", nil, now.Add(time.Second))
	if err != nil || !done {
		t.Fatalf("complete handoff: done=%v err=%v", done, err)
	}

	var active, revoked int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE agent_id = $1 AND liaison_session_id = $2 AND revoked_at IS NULL AND direction = 'both'),
		       count(*) FILTER (WHERE agent_id = $3 AND revoked_at IS NOT NULL)
		FROM availabilities WHERE team_id = $4
	`, agentBID, succ.ID, agentAID, teamID).Scan(&active, &revoked); err != nil {
		t.Fatalf("read liaisons: %v", err)
	}
	if active != 1 || revoked != 1 {
		t.Fatalf("liaison after handoff: successor active=%d predecessor revoked=%d, want 1 and 1", active, revoked)
	}
}
