package app

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type preDeclLaunchOrchRepo struct {
	*lot1aOrchRepo
	actions     map[int64]domain.Action
	ownerMachID int64
	ownerUserID int64
}

func (r *preDeclLaunchOrchRepo) GetActionByID(_ context.Context, actionID int64) (domain.Action, error) {
	if act, ok := r.actions[actionID]; ok {
		return act, nil
	}
	return domain.Action{}, domain.ErrNotFound
}

func (r *preDeclLaunchOrchRepo) GetActionOwnership(_ context.Context, _ int64) (int64, int64, error) {
	return r.ownerMachID, r.ownerUserID, nil
}

func TestTerminateLaunchAction_PreDeclarationAuthZ(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	bus := &recordingEventBus{}

	coordSessionID := int64(50)
	baseRepo := &lot1aOrchRepo{
		lineages: map[int64][]int64{
			50:  {50},
			51:  {51, 50}, // handoff successor of coordinator 50
			999: {999},    // unrelated standard worker session
		},
	}
	repo := &preDeclLaunchOrchRepo{
		lot1aOrchRepo: baseRepo,
		ownerMachID:   10,
		ownerUserID:   1,
		actions: map[int64]domain.Action{
			// Launch initiated by coordinator session 50, session not yet declared (empty Result).
			701: {
				ID:                 701,
				Type:               domain.ActionTypeSessionSpawn,
				State:              domain.ActionStateRequested,
				RequesterSessionID: &coordSessionID,
				Parameters:         []byte(`{"machine_id":10,"tool":"claude-code"}`),
			},
			// Launch initiated by human operator (RequesterSessionID == nil), session not yet declared.
			702: {
				ID:         702,
				Type:       domain.ActionTypeSessionSpawn,
				State:      domain.ActionStateRequested,
				Parameters: []byte(`{"machine_id":10,"tool":"gemini"}`),
			},
		},
	}

	svc := NewOrchestrationService(stubTxManager{}, repo, nil, &lot1aSessionRepo{}, nil, bus, clk)

	standardWorker := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 9, SessionID: 999}
	coordinator := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 1, SessionID: 50}
	coordSuccessor := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 1, SessionID: 51}
	ownerOperator := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}

	// Standard agent of the same owner MUST NOT kill an undeclared coordinator launch.
	if _, _, err := svc.TerminateLaunchAction(ctx, standardWorker, 701, "unauthorized cancel"); err == nil {
		t.Fatalf("expected 403 not_launcher when standard worker terminates coordinator launch 701")
	} else {
		assertRefusal(t, err, 403, domain.CodeNotLauncher)
	}

	// Standard agent of the same owner MUST NOT kill an undeclared human-initiated launch.
	if _, _, err := svc.TerminateLaunchAction(ctx, standardWorker, 702, "unauthorized cancel"); err == nil {
		t.Fatalf("expected 403 not_launcher when standard worker terminates human launch 702")
	} else {
		assertRefusal(t, err, 403, domain.CodeNotLauncher)
	}

	// Initiating coordinator session CAN cancel its own undeclared launch.
	if act, sid, err := svc.TerminateLaunchAction(ctx, coordinator, 701, "cancel by launcher"); err != nil {
		t.Fatalf("coordinator terminate launch 701 failed: %v", err)
	} else if sid != nil || act.Type != domain.ActionTypeSessionTerminate {
		t.Fatalf("unexpected terminate action: sid=%v type=%q", sid, act.Type)
	}

	// Handoff successor of the initiating session CAN cancel the undeclared launch.
	if act, sid, err := svc.TerminateLaunchAction(ctx, coordSuccessor, 701, "cancel by successor"); err != nil {
		t.Fatalf("successor terminate launch 701 failed: %v", err)
	} else if sid != nil || act.Type != domain.ActionTypeSessionTerminate {
		t.Fatalf("unexpected terminate action: sid=%v type=%q", sid, act.Type)
	}

	// Owning human operator CAN cancel any undeclared launch in their workspace.
	if act, sid, err := svc.TerminateLaunchAction(ctx, ownerOperator, 702, "cancel by human"); err != nil {
		t.Fatalf("operator terminate launch 702 failed: %v", err)
	} else if sid != nil || act.Type != domain.ActionTypeSessionTerminate {
		t.Fatalf("unexpected terminate action: sid=%v type=%q", sid, act.Type)
	}
}

func TestTerminateSessionAndAction_TargetHandoffLineage(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	endedAt := now.Add(-10 * time.Minute)
	clk := &stubClock{now: now}
	bus := &recordingEventBus{}

	launcherSID := int64(50)
	workerASID := int64(200)
	workerBSID := int64(201)
	workerCSID := int64(202)
	deadASID := int64(300)
	deadBSID := int64(301)

	sessRepo := &lot1aSessionRepo{
		sessions: map[int64]domain.SessionDetail{
			50:  {Session: domain.Session{ID: 50, AgentID: 1, Code: "coord", Adapter: "claude-code", LastSeenAt: now}, AgentName: "coord", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			51:  {Session: domain.Session{ID: 51, AgentID: 1, Code: "crd02", Adapter: "claude-code", LastSeenAt: now}, AgentName: "coord", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			200: {Session: domain.Session{ID: 200, AgentID: 2, Code: "wrk01", Adapter: "claude-code", LastSeenAt: endedAt, EndedAt: &endedAt}, AgentName: "worker", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			201: {Session: domain.Session{ID: 201, AgentID: 2, Code: "wrk02", Adapter: "claude-code", LastSeenAt: endedAt, EndedAt: &endedAt}, AgentName: "worker", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			202: {Session: domain.Session{ID: 202, AgentID: 2, Code: "wrk03", Adapter: "claude-code", LastSeenAt: now}, AgentName: "worker", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			300: {Session: domain.Session{ID: 300, AgentID: 3, Code: "end01", Adapter: "claude-code", LastSeenAt: endedAt, EndedAt: &endedAt}, AgentName: "ended", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			301: {Session: domain.Session{ID: 301, AgentID: 3, Code: "end02", Adapter: "claude-code", LastSeenAt: endedAt, EndedAt: &endedAt}, AgentName: "ended", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
		},
	}

	baseRepo := &lot1aOrchRepo{
		spawnActions: map[int64]domain.Action{
			// Action 801 spawned worker A (200) on behalf of launcher 50.
			200: {ID: 801, RequesterSessionID: &launcherSID},
			// Handoff spawns for B (201) and C (202) were initiated by predecessor / auto handoff, not by 50.
			201: {ID: 802, RequesterSessionID: &workerASID},
			202: {ID: 803, RequesterSessionID: nil},
			300: {ID: 804, RequesterSessionID: &launcherSID},
		},
		lineages: map[int64][]int64{
			50:  {50, 51},
			51:  {50, 51},
			200: {200, 201, 202},
			201: {200, 201, 202},
			202: {200, 201, 202},
			300: {300, 301},
			301: {300, 301},
			999: {999},
		},
		termStates: map[int64]domain.SessionTerminationState{
			50:  {LastSeenAt: now},
			202: {LastSeenAt: now},
		},
	}
	repo := &preDeclLaunchOrchRepo{
		lot1aOrchRepo: baseRepo,
		ownerMachID:   10,
		ownerUserID:   1,
		actions: map[int64]domain.Action{
			801: {
				ID:                 801,
				Type:               domain.ActionTypeSessionSpawn,
				State:              domain.ActionStateDone,
				RequesterSessionID: &launcherSID,
				Result:             []byte(`{"session_id":200}`),
			},
			804: {
				ID:                 804,
				Type:               domain.ActionTypeSessionSpawn,
				State:              domain.ActionStateDone,
				RequesterSessionID: &launcherSID,
				Result:             []byte(`{"session_id":300}`),
			},
		},
	}

	svc := NewOrchestrationService(stubTxManager{}, repo, nil, sessRepo, nil, bus, clk)

	launcher := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 1, SessionID: launcherSID}
	launcherSucc := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 1, SessionID: 51}
	outsider := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 9, SessionID: 999}
	workerC := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 2, SessionID: workerCSID}
	_ = workerBSID
	_ = deadASID
	_ = deadBSID

	// 1. Launcher 50 CAN terminate successor 202 directly after handoffs 200 -> 201 -> 202.
	if act, err := svc.TerminateSession(ctx, launcher, workerCSID, "work complete"); err != nil {
		t.Fatalf("launcher terminate successor 202 failed: %v", err)
	} else if act.TargetSessionID == nil || *act.TargetSessionID != workerCSID {
		t.Fatalf("terminate target = %v, want %d", act.TargetSessionID, workerCSID)
	}

	// 2. Launcher's own successor 51 CAN also terminate 202 via action 801.
	if act, sid, err := svc.TerminateLaunchAction(ctx, launcherSucc, 801, "batch done"); err != nil {
		t.Fatalf("launcher successor terminate action 801 failed: %v", err)
	} else if sid == nil || *sid != workerCSID || act.TargetSessionID == nil || *act.TargetSessionID != workerCSID {
		t.Fatalf("terminate action 801 resolved sid=%v target=%v, want %d", sid, act.TargetSessionID, workerCSID)
	}

	// 3. Outsider 999 is still refused 403 not_launcher both directly and via action 801.
	if _, err := svc.TerminateSession(ctx, outsider, workerCSID, "nope"); err == nil {
		t.Fatal("expected 403 not_launcher for outsider terminating successor 202")
	} else {
		assertRefusal(t, err, 403, domain.CodeNotLauncher)
	}
	if _, _, err := svc.TerminateLaunchAction(ctx, outsider, 801, "nope"); err == nil {
		t.Fatal("expected 403 not_launcher for outsider terminating action 801")
	} else {
		assertRefusal(t, err, 403, domain.CodeNotLauncher)
	}

	// 4. Successor 202 cannot terminate its launcher 50.
	if _, err := svc.TerminateSession(ctx, workerC, launcherSID, "mutiny"); err == nil {
		t.Fatal("expected 403 not_launcher for successor terminating launcher")
	} else {
		assertRefusal(t, err, 403, domain.CodeNotLauncher)
	}

	// 5. When every session in the action's lineage has ended (300 -> 301), terminate --action returns 409 session_ended.
	if _, _, err := svc.TerminateLaunchAction(ctx, launcher, 804, "too late"); err == nil {
		t.Fatal("expected 409 session_ended when all sessions in lineage have ended")
	} else {
		assertRefusal(t, err, 409, apiv3.CodeSessionEnded)
	}
}
