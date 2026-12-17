package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func TestMessagingRepoMultiOrgAndSkipLockedWakeups(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })

	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	svc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)

	// Create two distinct users in separate personal tenants.
	userA, err := authRepo.CreateUser(ctx, domain.User{
		Login: "alice_tenant", DisplayName: "Alice", Email: "alice@example.test", State: "active",
	})
	if err != nil {
		t.Fatalf("create userA: %v", err)
	}
	userB, err := authRepo.CreateUser(ctx, domain.User{
		Login: "bob_tenant", DisplayName: "Bob", Email: "bob@example.test", State: "active",
	})
	if err != nil {
		t.Fatalf("create userB: %v", err)
	}

	machA, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: userA.ID, Name: "host-a", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machA: %v", err)
	}
	machB, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: userB.ID, Name: "host-b", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machB: %v", err)
	}

	agentA1, err := sessionRepo.GetOrCreateAgent(ctx, machA.ID, "gemini", "agent-a1", "repo", now)
	if err != nil {
		t.Fatalf("agentA1: %v", err)
	}
	agentA2, err := sessionRepo.GetOrCreateAgent(ctx, machA.ID, "codex", "agent-a2", "repo", now)
	if err != nil {
		t.Fatalf("agentA2: %v", err)
	}
	agentB1, err := sessionRepo.GetOrCreateAgent(ctx, machB.ID, "claude", "agent-b1", "repo", now)
	if err != nil {
		t.Fatalf("agentB1: %v", err)
	}

	sessA1, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agentA1.ID, Code: "aaa11", Adapter: "gemini", WakeMode: "poll", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("sessA1: %v", err)
	}
	sessA2, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agentA2.ID, Code: "aaa22", Adapter: "codex", WakeMode: "poll", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("sessA2: %v", err)
	}
	sessB1, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agentB1.ID, Code: "bbb11", Adapter: "claude", WakeMode: "poll", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("sessB1: %v", err)
	}

	actorA1 := domain.Actor{
		Kind: domain.ActorSession, UserID: userA.ID, MachineID: machA.ID, MachineName: machA.Name,
		SessionID: sessA1.ID, SessionCode: sessA1.Code, AgentID: agentA1.ID, AgentName: agentA1.Name,
	}
	actorB1 := domain.Actor{
		Kind: domain.ActorSession, UserID: userB.ID, MachineID: machB.ID, MachineName: machB.Name,
		SessionID: sessB1.ID, SessionCode: sessB1.Code, AgentID: agentB1.ID, AgentName: agentB1.Name,
	}

	// Subscribe to user_A and machine_A EventBus channels before posting.
	sub, err := bus.Subscribe(ctx, fmt.Sprintf("user_%d", userA.ID), fmt.Sprintf("machine_%d", machA.ID))
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	t.Cleanup(func() { _ = sub.Close() })

	// Create thread in tenant A.
	th, err := svc.CreateThread(ctx, actorA1, app.CreateThreadInput{
		Subject:      "Tenant A private thread",
		Goal:         "Verify tenant isolation and wakeups",
		Participants: []string{"agent-a2@host-a#" + sessA2.Code},
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	// Tenant B must not see or access Tenant A's thread.
	pageB, err := svc.ListThreads(ctx, actorB1, app.ListThreadsInput{})
	if err != nil {
		t.Fatalf("ListThreads(B): %v", err)
	}
	if len(pageB.Items) != 0 {
		t.Fatalf("tenant B saw %d threads, want 0", len(pageB.Items))
	}
	if _, err := svc.GetThread(ctx, actorB1, th.ID); err == nil {
		t.Fatal("tenant B GetThread succeeded, want forbidden")
	}

	// Post a message and verify EventBus receives message_created.
	msg, err := svc.PostMessage(ctx, actorA1, app.PostMessageInput{
		ThreadID: th.ID,
		Content:  "Real-time event check",
	})
	if err != nil {
		t.Fatalf("PostMessage: %v", err)
	}
	gotMsgEvent := false
	deadline := time.After(3 * time.Second)
	for !gotMsgEvent {
		select {
		case ev := <-sub.Events():
			if ev.Type == "message_created" {
				gotMsgEvent = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for message_created event for message %d", msg.ID)
		}
	}

	// Schedule a wakeup and verify ClaimDueWakeups with FOR UPDATE SKIP LOCKED.
	wkRes, err := svc.CreateWakeup(ctx, actorA1, app.CreateWakeupInput{
		ThreadID: th.ID,
		In:       "5m",
		Body:     "Check worker claim",
	})
	if err != nil {
		t.Fatalf("CreateWakeup: %v", err)
	}

	dueAt := now.Add(10 * time.Minute)
	if err := txMgr.WithinTx(ctx, func(tx1Ctx context.Context) error {
		claimed1, err := msgRepo.ClaimDueWakeups(tx1Ctx, dueAt, 10)
		if err != nil {
			return err
		}
		if len(claimed1) != 1 || claimed1[0].ID != wkRes.Wakeup.ID {
			t.Fatalf("tx1 claimed %d wakeups, want wakeup %d", len(claimed1), wkRes.Wakeup.ID)
		}

		// A concurrent transaction must skip the locked wakeup via SKIP LOCKED.
		return txMgr.WithinTx(context.Background(), func(tx2Ctx context.Context) error {
			claimed2, err := msgRepo.ClaimDueWakeups(tx2Ctx, dueAt, 10)
			if err != nil {
				return err
			}
			if len(claimed2) != 0 {
				t.Fatalf("tx2 claimed %d wakeups while locked by tx1, want 0", len(claimed2))
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("skip-locked check: %v", err)
	}

	// Cross-tenant isolation for operator actions: tenant B operator must not
	// withdraw requests, remove participants, or send breadcrumbs referencing tenant A's thread.
	opB := domain.Actor{Kind: domain.ActorOperator, UserID: userB.ID, UserLogin: userB.Login}
	reqMsg, err := svc.PostMessage(ctx, actorA1, app.PostMessageInput{
		ThreadID:          th.ID,
		Content:           "Please check this request",
		RequestRecipients: []string{"agent-a2@host-a#" + sessA2.Code},
	})
	if err != nil {
		t.Fatalf("PostMessage request: %v", err)
	}
	if _, err := svc.WithdrawRequest(ctx, opB, reqMsg.ID, "hijack"); err == nil {
		t.Fatal("tenant B operator WithdrawRequest succeeded, want forbidden")
	}
	if _, err := svc.RemoveParticipant(ctx, opB, th.ID, "agent-a2@host-a#"+sessA2.Code); err == nil {
		t.Fatal("tenant B operator RemoveParticipant succeeded, want forbidden")
	}
	if _, err := svc.SendBreadcrumb(ctx, opB, app.SendBreadcrumbInput{
		To:       "agent-b1@host-b#" + sessB1.Code,
		ThreadID: th.ID,
		Line:     "cross-tenant probe",
	}); err == nil {
		t.Fatal("tenant B operator SendBreadcrumb on tenant A thread succeeded, want forbidden")
	}

	// Operator LeaveThread: tenant A operator joins then leaves cleanly.
	opA := domain.Actor{Kind: domain.ActorOperator, UserID: userA.ID, UserLogin: userA.Login}
	if _, err := svc.JoinThread(ctx, opA, th.ID, ""); err != nil {
		t.Fatalf("opA JoinThread: %v", err)
	}
	leaveRes, err := svc.LeaveThread(ctx, opA, th.ID, "all done")
	if err != nil {
		t.Fatalf("opA LeaveThread: %v", err)
	}
	if leaveRes.RemovedHandle != userA.Login+"@agora" {
		t.Fatalf("LeaveThread handle = %q, want %q", leaveRes.RemovedHandle, userA.Login+"@agora")
	}

	// Keyset pagination on ListThreads when last_activity_at order differs from ID order.
	clk.Advance(time.Minute)
	th2, err := svc.CreateThread(ctx, actorA1, app.CreateThreadInput{
		Subject:      "Second thread",
		Participants: []string{"agent-a2@host-a#" + sessA2.Code},
	})
	if err != nil {
		t.Fatalf("CreateThread th2: %v", err)
	}
	clk.Advance(time.Minute)
	th3, err := svc.CreateThread(ctx, actorA1, app.CreateThreadInput{
		Subject:      "Third thread",
		Participants: []string{"agent-a2@host-a#" + sessA2.Code},
	})
	if err != nil {
		t.Fatalf("CreateThread th3: %v", err)
	}
	// Bump th (oldest ID) to be the most recently active thread: order is [th, th3, th2].
	clk.Advance(time.Minute)
	if _, err := svc.PostMessage(ctx, actorA1, app.PostMessageInput{
		ThreadID: th.ID,
		Content:  "Bump oldest thread to top",
	}); err != nil {
		t.Fatalf("bump th: %v", err)
	}
	p1, err := svc.ListThreads(ctx, actorA1, app.ListThreadsInput{Limit: 2})
	if err != nil {
		t.Fatalf("ListThreads page 1: %v", err)
	}
	if len(p1.Items) != 2 || p1.Items[0].ID != th.ID || p1.Items[1].ID != th3.ID || !p1.HasMore {
		t.Fatalf("page 1 = %v (hasMore=%v), want [%d, %d] hasMore=true", []int64{p1.Items[0].ID, p1.Items[1].ID}, p1.HasMore, th.ID, th3.ID)
	}
	p2, err := svc.ListThreads(ctx, actorA1, app.ListThreadsInput{Limit: 2, BeforeID: p1.Items[1].ID})
	if err != nil {
		t.Fatalf("ListThreads page 2: %v", err)
	}
	if len(p2.Items) != 1 || p2.Items[0].ID != th2.ID || p2.HasMore {
		t.Fatalf("page 2 = %d items (hasMore=%v), want [%d] hasMore=false", len(p2.Items), p2.HasMore, th2.ID)
	}

	// ListThreadRequests before pagination returns requests immediately preceding beforeID in ASC order.
	req2, err := svc.PostMessage(ctx, actorA1, app.PostMessageInput{
		ThreadID:          th.ID,
		Content:           "Request 2",
		RequestRecipients: []string{"agent-a2@host-a#" + sessA2.Code},
	})
	if err != nil {
		t.Fatalf("PostMessage req2: %v", err)
	}
	req3, err := svc.PostMessage(ctx, actorA1, app.PostMessageInput{
		ThreadID:          th.ID,
		Content:           "Request 3",
		RequestRecipients: []string{"agent-a2@host-a#" + sessA2.Code},
	})
	if err != nil {
		t.Fatalf("PostMessage req3: %v", err)
	}
	reqPage, err := svc.ListThreadRequests(ctx, actorA1, th.ID, "open", 1, 0, req3.ID)
	if err != nil {
		t.Fatalf("ListThreadRequests before: %v", err)
	}
	if len(reqPage.Items) != 1 || reqPage.Items[0].ID != req2.ID || !reqPage.HasMore {
		t.Fatalf("ListThreadRequests before req3 = %v (hasMore=%v), want [%d] hasMore=true", reqPage.Items, reqPage.HasMore, req2.ID)
	}
}

// TestMessagingRepoCloseReopenGuarded verifies that the close and reopen
// transitions are guarded on the stored state: a transition whose UPDATE
// matches no row refuses with the matching 409 instead of overwriting the
// newer state, and a missing thread stays ErrNotFound.
func TestMessagingRepoCloseReopenGuarded(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })

	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	svc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)

	user, err := authRepo.CreateUser(ctx, domain.User{
		Login: "guarded_transitions", DisplayName: "Guard", Email: "guard@example.test", State: "active",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	mach, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID, Name: "host-guard", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	agent, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "gemini", "guard-a1", "repo", now)
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	sess, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agent.ID, Code: "gaa11", Adapter: "gemini", WakeMode: "poll", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	peer, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "codex", "guard-a2", "repo", now)
	if err != nil {
		t.Fatalf("create peer agent: %v", err)
	}
	peerSess, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: peer.ID, Code: "gbb22", Adapter: "codex", WakeMode: "poll", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create peer session: %v", err)
	}
	actor := domain.Actor{
		Kind: domain.ActorSession, UserID: user.ID, MachineID: mach.ID, MachineName: mach.Name,
		SessionID: sess.ID, SessionCode: sess.Code, AgentID: agent.ID, AgentName: agent.Name,
	}

	th, err := svc.CreateThread(ctx, actor, app.CreateThreadInput{
		Subject:      "Guarded transitions",
		Participants: []string{"guard-a2@host-guard#" + peerSess.Code},
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	// Close then close again: the second UPDATE matches no row and refuses.
	if _, err := msgRepo.CloseThread(ctx, th.ID, agent.ID, "voluntary", "Done", now); err != nil {
		t.Fatalf("close open thread: %v", err)
	}
	_, err = msgRepo.CloseThread(ctx, th.ID, agent.ID, "voluntary", "Again", now)
	var closeRef *domain.Refusal
	if errors.As(err, &closeRef) {
		if closeRef.Status != 409 || closeRef.Code != apiv3.CodeAlreadyClosed {
			t.Fatalf("close closed thread: status=%d code=%s, want 409 %s", closeRef.Status, closeRef.Code, apiv3.CodeAlreadyClosed)
		}
	} else {
		t.Fatalf("close closed thread: err = %v, want 409 refusal", err)
	}

	// Reopen then reopen again: same guard on the other direction.
	if _, err := msgRepo.ReopenThread(ctx, th.ID, now); err != nil {
		t.Fatalf("reopen closed thread: %v", err)
	}
	_, err = msgRepo.ReopenThread(ctx, th.ID, now)
	var reopenRef *domain.Refusal
	if errors.As(err, &reopenRef) {
		if reopenRef.Status != 409 || reopenRef.Code != apiv3.CodeAlreadyOpen {
			t.Fatalf("reopen open thread: status=%d code=%s, want 409 %s", reopenRef.Status, reopenRef.Code, apiv3.CodeAlreadyOpen)
		}
	} else {
		t.Fatalf("reopen open thread: err = %v, want 409 refusal", err)
	}

	// A missing thread stays ErrNotFound rather than a conflict.
	if _, err := msgRepo.CloseThread(ctx, 987654321, agent.ID, "voluntary", "Done", now); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("close missing thread: err = %v, want ErrNotFound", err)
	}
	if _, err := msgRepo.ReopenThread(ctx, 987654321, now); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("reopen missing thread: err = %v, want ErrNotFound", err)
	}
}
