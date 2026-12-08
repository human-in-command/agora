package app

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/domain"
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
