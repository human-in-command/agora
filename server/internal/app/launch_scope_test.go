package app

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// A launch aimed at another machine leaves nothing behind, and its refusal does not say
// whether that machine exists.
func TestLaunchStaysOnTheMachineOfItsSession(t *testing.T) {
	threads := map[int64]domain.Thread{303: {ID: 303, State: domain.ThreadStateOpen, Scope: domain.ThreadScopePersonal}}
	svc, orchRepo, bus := newSpawnCatalogTestEnv([]domain.Installation{
		{ID: 1, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{"models":["claude-sonnet-5-5"]}`)},
	}, threads, []domain.Thread{threads[303]})
	ctx := context.Background()
	session := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 5, SessionID: 55, MachineID: 11, MachineName: "laptop"}
	machine := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation", LaunchesElsewhere: true}
	launch := func(actor domain.Actor, target string) error {
		_, err := svc.LaunchSession(ctx, actor, LaunchSessionInput{
			Machine: target, Tool: "claude-code", Level: "standard", Role: "Helper", Brief: "Do this.", Because: "test",
		})
		return err
	}

	elsewhere, unknown := launch(session, "workstation"), launch(session, "nowhere")
	assertRefusal(t, elsewhere, 403, domain.CodeLaunchElsewhere)
	assertRefusal(t, unknown, 403, domain.CodeLaunchElsewhere)
	var a, b *domain.Refusal
	if !errors.As(elsewhere, &a) || !errors.As(unknown, &b) || !reflect.DeepEqual(a, b) {
		t.Fatalf("refusals differ: %+v / %+v", elsewhere, unknown)
	}
	assertRefusal(t, launch(machine, "workstation"), 403, apiv3.CodeSessionRequired)
	assertRefusal(t, launch(machine, ""), 403, apiv3.CodeSessionRequired)
	if len(orchRepo.createdActions) != 0 || len(orchRepo.actions) != 0 || len(bus.events) != 0 {
		t.Fatalf("a refused launch left actions %+v, %+v or events %+v", orchRepo.createdActions, orchRepo.actions, bus.events)
	}

	session.LaunchesElsewhere = true
	if err := launch(session, "workstation"); err != nil {
		t.Fatalf("launch elsewhere, allowed: %v", err)
	}
	session.LaunchesElsewhere, session.MachineName = false, "workstation"
	if err := launch(session, "workstation"); err != nil {
		t.Fatalf("launch on its own machine: %v", err)
	}
}

// A machine token alone acts on the sessions of its own machine; a session asks the
// handoff of one that runs elsewhere only when its machine may launch there.
func TestSessionActionsStayOnTheirMachine(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	sessRepo := &lot1aSessionRepo{sessions: map[int64]domain.SessionDetail{
		200: {
			Session:   domain.Session{ID: 200, AgentID: 2, Code: "work1", Adapter: "claude-code", LastSeenAt: now},
			AgentName: "worker", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1,
		},
	}}
	orchRepo := &lot1aOrchRepo{
		handoffs:   map[int64]domain.Handoff{200: {ID: 7, SessionID: 200, State: domain.HandoffStateNote}},
		termStates: map[int64]domain.SessionTerminationState{200: {LastSeenAt: now}},
	}
	svc := NewOrchestrationService(stubTxManager{}, orchRepo, nil, sessRepo, nil, &recordingEventBus{}, &stubClock{now: now})
	machine := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 11, MachineName: "laptop", LaunchesElsewhere: true}
	session := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 9, SessionID: 90, MachineID: 11, MachineName: "laptop"}

	_, err := svc.RequestHandoff(ctx, machine, 200, RequestHandoffInput{Reason: "relay", HandoffNote: "Do this."})
	assertRefusal(t, err, 403, apiv3.CodeForeignSession)
	_, err = svc.RequestHandoff(ctx, session, 200, RequestHandoffInput{Reason: "relay", HandoffNote: "Do this."})
	assertRefusal(t, err, 403, domain.CodeLaunchElsewhere)
	_, _, err = svc.DepositHandoffNote(ctx, machine, 200, "Do this.")
	assertRefusal(t, err, 403, apiv3.CodeForeignSession)
	_, err = svc.SetSessionEffort(ctx, machine, 200, "low")
	assertRefusal(t, err, 403, apiv3.CodeForeignSession)
	_, err = svc.TerminateSession(ctx, machine, 200, "nope")
	assertRefusal(t, err, 403, domain.CodeNotLauncher)
	if len(orchRepo.createdActions) != 0 {
		t.Fatalf("a refused gesture left actions: %+v", orchRepo.createdActions)
	}

	machine.MachineID, machine.MachineName = 10, "devbox"
	if _, err := svc.TerminateSession(ctx, machine, 200, "asked on the machine"); err != nil {
		t.Fatalf("a machine ends its own session: %v", err)
	}
}
