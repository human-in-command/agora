package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// Regression test for #444: a handoff whose breadcrumb lines carry multi-byte
// characters beyond 200 bytes must succeed instead of failing on a split
// UTF-8 sequence.
func TestRequestHandoffBreadcrumbUTF8Postgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessAID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)
	sessRepo := postgres.NewSessionRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	txMgr := postgres.NewTxManager(pool)
	clk := &p2aFakeClock{now: now}
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, clk)

	if _, err := orchRepo.UpsertInstallation(ctx, domain.Installation{
		MachineID: machineID,
		Tool:      "claude-code",
		Version:   "2.0.0",
	}); err != nil {
		t.Fatalf("upsert installation: %v", err)
	}

	// Open threads whose subjects are heavy in multi-byte runes: the memory
	// aid breadcrumb lines built from them exceed 200 bytes while staying
	// within the 200-rune breadcrumb bound.
	subject := strings.Repeat("é—’", 40)
	for i := 0; i < 8; i++ {
		var threadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, owner_user_id, scope, access, created_by, created_session, last_activity_at)
			VALUES ($1, $2, 'personal', 'free', $3, $4, $5)
			RETURNING id
		`, fmt.Sprintf("%s thread %d", subject, i), userID, agentAID, sessAID, now).Scan(&threadID); err != nil {
			t.Fatalf("insert thread %d: %v", i, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'creator', $4, 0)
		`, threadID, agentAID, sessAID, now); err != nil {
			t.Fatalf("insert participant %d: %v", i, err)
		}
	}

	actor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "owner", PlatformAdmin: true}
	h, err := orchSvc.RequestHandoff(ctx, actor, sessAID, RequestHandoffInput{DelayMinutes: 5})
	if err != nil {
		t.Fatalf("RequestHandoff with multi-byte thread subjects: %v", err)
	}
	if h.State != domain.HandoffStateNote {
		t.Fatalf("handoff state = %q, want handoff_note", h.State)
	}

	rows, err := pool.Query(ctx, `SELECT line FROM breadcrumbs WHERE to_session = $1 ORDER BY id ASC`, sessAID)
	if err != nil {
		t.Fatalf("query breadcrumbs: %v", err)
	}
	defer rows.Close()
	var bcs []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan breadcrumb: %v", err)
		}
		bcs = append(bcs, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate breadcrumbs: %v", err)
	}
	if len(bcs) < 2 {
		t.Fatalf("expected at least 2 breadcrumbs (request + memory aid), got %d: %q", len(bcs), bcs)
	}
	foundLong := false
	for _, line := range bcs {
		if !utf8.ValidString(line) {
			t.Fatalf("breadcrumb is not valid UTF-8: %q", line)
		}
		if n := utf8.RuneCountInString(line); n > domain.HandoffBreadcrumbMax {
			t.Fatalf("breadcrumb has %d runes, want at most %d: %q", n, domain.HandoffBreadcrumbMax, line)
		}
		if strings.Contains(line, "é") && utf8.RuneCountInString(line) > 120 {
			foundLong = true
		}
	}
	if !foundLong {
		t.Fatalf("expected a long multi-byte memory aid breadcrumb, got %q", bcs)
	}
}
