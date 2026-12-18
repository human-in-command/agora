package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// Receipt lag is the only fault the not-received alert reads (#1039): a
// session whose receipts caught up (received but silent) never appears, an
// offline session never appears, and a lagging online session reports the
// first message its receipts have not reached.
func TestWorkerRepoMessageNotReceivedCandidatesPG17(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)

	user, err := authRepo.CreateUser(ctx, domain.User{
		Login: "notrecv_owner", DisplayName: "NotRecv Owner",
		Email: "notrecv@example.test", State: "active",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	mach, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID, Name: "host-notrecv", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	mkSession := func(agentName, code string, lastSeen time.Time) (domain.Agent, domain.Session) {
		t.Helper()
		ag, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "claude-code", agentName, "agora", now)
		if err != nil {
			t.Fatalf("agent %s: %v", agentName, err)
		}
		sess, err := sessionRepo.CreateSession(ctx, domain.Session{
			AgentID: ag.ID, Code: code, Adapter: "claude-code", WakeMode: "push", StartedAt: now.Add(-time.Hour),
		})
		if err != nil {
			t.Fatalf("session %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `UPDATE sessions SET last_seen_at = $1 WHERE id = $2`, lastSeen, sess.ID); err != nil {
			t.Fatalf("set last_seen %s: %v", code, err)
		}
		return ag, sess
	}
	lagAgent, lagSess := mkSession("lag-agent", "nr001", now.Add(-time.Minute))
	okAgent, okSess := mkSession("ok-agent", "nr002", now.Add(-time.Minute))
	offAgent, offSess := mkSession("off-agent", "nr003", now.Add(-time.Hour))
	peerAgent, peerSess := mkSession("peer-agent", "nr004", now.Add(-time.Minute))
	writerAgent, writerSess := mkSession("writer-agent", "nr005", now.Add(-time.Minute))

	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (owner_user_id, subject, created_by, scope, state, created_at)
		VALUES ($1, 'Not received test thread', $2, 'personal', 'open', $3)
		RETURNING id
	`, user.ID, peerAgent.ID, now.Add(-time.Hour)).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	for _, p := range []struct{ agID, sID int64 }{
		{lagAgent.ID, lagSess.ID}, {okAgent.ID, okSess.ID}, {offAgent.ID, offSess.ID}, {peerAgent.ID, peerSess.ID}, {writerAgent.ID, writerSess.ID},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role)
			VALUES ($1, $2, $3, 'member')
		`, threadID, p.agID, p.sID); err != nil {
			t.Fatalf("insert participant: %v", err)
		}
	}
	postMsg := func(content string, at time.Time, agID, sID int64) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
			VALUES ($1, $2, 'message', $3, $4, $5, $6) RETURNING id
		`, threadID, user.ID, agID, sID, content, at).Scan(&id); err != nil {
			t.Fatalf("insert message %q: %v", content, err)
		}
		return id
	}
	firstID := postMsg("first", now.Add(-30*time.Minute), peerAgent.ID, peerSess.ID)
	secondID := postMsg("second", now.Add(-12*time.Minute), peerAgent.ID, peerSess.ID)
	writerID := postMsg("third", now.Add(-time.Minute), writerAgent.ID, writerSess.ID)
	receipt := func(sessID, upto int64) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
			VALUES ($1, $2, $3, $4, 'push')
		`, sessID, threadID, upto, now); err != nil {
			t.Fatalf("insert receipt session %d: %v", sessID, err)
		}
	}
	receipt(lagSess.ID, firstID)    // behind the second message
	receipt(okSess.ID, writerID)    // caught up: received all messages, even though silent
	receipt(offSess.ID, firstID)    // behind, but offline
	receipt(peerSess.ID, writerID)  // author
	receipt(writerSess.ID, firstID) // behind, but wrote the third message -> excluded by guard
	// Reaction by writerSess on the second message -> also excluded by reaction guard
	if _, err := pool.Exec(ctx, `
		INSERT INTO reactions (message_id, thread_id, agent_id, session_id, emoji)
		VALUES ($1, $2, $3, $4, '👍')
	`, secondID, threadID, writerAgent.ID, writerSess.ID); err != nil {
		t.Fatalf("insert reaction: %v", err)
	}

	cands, err := workerRepo.ListMessageNotReceivedCandidates(ctx, now, 5*time.Minute)
	if err != nil {
		t.Fatalf("ListMessageNotReceivedCandidates: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("candidates = %+v, want only the lagging online session", cands)
	}
	c := cands[0]
	if c.SessionID != lagSess.ID || c.ThreadID != threadID || c.LaggingMessageID != secondID || c.ReceivedUpto != firstID {
		t.Fatalf("candidate = %+v, want session %d thread %d lagging %d upto %d",
			c, lagSess.ID, threadID, secondID, firstID)
	}
	if !c.LaggingSince.Equal(now.Add(-12 * time.Minute)) {
		t.Fatalf("LaggingSince = %v, want %v", c.LaggingSince, now.Add(-12*time.Minute))
	}
}
