package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

type endWritersSessionStub struct {
	ports.SessionRepository
	detail         domain.SessionDetail
	openTerminate  *domain.Action
	findOpenErr    error
	closedReasons  []apiv3.SessionEndReason
	replacedReason []apiv3.SessionEndReason
}

func (s *endWritersSessionStub) GetSessionByID(_ context.Context, id int64) (domain.SessionDetail, error) {
	if s.detail.ID != id {
		return domain.SessionDetail{}, domain.ErrNotFound
	}
	return s.detail, nil
}

func (s *endWritersSessionStub) FindOpenTerminateAction(_ context.Context, _ int64) (*domain.Action, error) {
	if s.findOpenErr != nil {
		return nil, s.findOpenErr
	}
	return s.openTerminate, nil
}

func (s *endWritersSessionStub) CloseSession(_ context.Context, _ int64, reason apiv3.SessionEndReason, now time.Time) (domain.SessionDetail, error) {
	s.closedReasons = append(s.closedReasons, reason)
	s.detail.EndedAt = &now
	s.detail.EndReason = reason
	return s.detail, nil
}

func (s *endWritersSessionStub) ReplaceHibernatedEndReason(_ context.Context, _ int64, reason apiv3.SessionEndReason) error {
	s.replacedReason = append(s.replacedReason, reason)
	s.detail.EndReason = reason
	return nil
}

type endWritersOrchStub struct {
	ports.OrchestrationRepository
	actions          map[int64]domain.Action
	created          []domain.Action
	nextID           int64
	hibernated       bool
	abandonMoved     bool
	removedSessions  []int64
	lastSpawn        *domain.Action
	handoffEndCalled bool
}

func (o *endWritersOrchStub) FindSpawnActionForSession(_ context.Context, _ int64, _ int64, _ string) (domain.Action, error) {
	return domain.Action{}, domain.ErrNotFound
}

func (o *endWritersOrchStub) GetSessionLineage(_ context.Context, _ int64) ([]int64, error) {
	return nil, nil
}

func (o *endWritersOrchStub) GetSessionTerminationState(_ context.Context, _ int64) (domain.SessionTerminationState, error) {
	return domain.SessionTerminationState{}, domain.ErrNotFound
}

func (o *endWritersOrchStub) HibernatedHandoffExists(_ context.Context, _ int64) (bool, error) {
	return o.hibernated, nil
}

func (o *endWritersOrchStub) AbandonHibernatedHandoff(_ context.Context, _ int64, _ string, _ time.Time) (bool, error) {
	return o.abandonMoved, nil
}

func (o *endWritersOrchStub) SilentlyCancelPendingHandoffNotes(_ context.Context, _ int64, _ string, _ time.Time) (int64, error) {
	return 0, nil
}

func (o *endWritersOrchStub) RemoveSessionFromOpenThreads(_ context.Context, sessionID int64) error {
	o.removedSessions = append(o.removedSessions, sessionID)
	return nil
}

func (o *endWritersOrchStub) GetSessionLastSpawnAction(_ context.Context, _ int64) (*domain.Action, error) {
	return o.lastSpawn, nil
}

func (o *endWritersOrchStub) GetSessionHandoffMetadata(_ context.Context, _ int64) (string, string, *int64, error) {
	return "", "", nil, domain.ErrNotFound
}

func (o *endWritersOrchStub) SetHandoffEnd(_ context.Context, _ int64, _ string, _ *int64) error {
	o.handoffEndCalled = true
	return nil
}

func (o *endWritersOrchStub) CreateAction(_ context.Context, a domain.Action) (domain.Action, error) {
	o.nextID++
	a.ID = o.nextID
	o.created = append(o.created, a)
	return a, nil
}

func (o *endWritersOrchStub) GetActionByID(_ context.Context, id int64) (domain.Action, error) {
	if a, ok := o.actions[id]; ok {
		return a, nil
	}
	return domain.Action{}, domain.ErrNotFound
}

func (o *endWritersOrchStub) GetActionOwnership(_ context.Context, _ int64) (int64, int64, error) {
	return 10, 1, nil
}

func (o *endWritersOrchStub) CompleteAction(_ context.Context, id int64, state string, result []byte, finishedAt time.Time) (domain.Action, error) {
	a, ok := o.actions[id]
	if !ok {
		return domain.Action{}, domain.ErrNotFound
	}
	a.State = state
	a.Result = result
	a.FinishedAt = &finishedAt
	o.actions[id] = a
	return a, nil
}

type endWritersWorkerRepoStub struct {
	ports.WorkerRepository
	created []domain.Action
	nextID  int64
}

func (w *endWritersWorkerRepoStub) FindSpawnActionForSession(_ context.Context, _ int64, _ int64, _ string) (domain.Action, error) {
	return domain.Action{}, domain.ErrNotFound
}

func (w *endWritersWorkerRepoStub) CreateWorkerAction(_ context.Context, a domain.Action) (domain.Action, error) {
	w.nextID++
	a.ID = w.nextID
	w.created = append(w.created, a)
	return a, nil
}

func (w *endWritersWorkerRepoStub) CompletePendingHandoffEnd(_ context.Context, _ int64, _ string, _ *int64) (bool, error) {
	return true, nil
}

func (w *endWritersWorkerRepoStub) ClearSessionWithoutThreadWarnedAt(_ context.Context, _ int64) error {
	return nil
}

func (w *endWritersWorkerRepoStub) InsertSystemMessage(_ context.Context, _ int64, _, _ string, _ []byte, _, _ *int64, _ time.Time) (int64, bool, error) {
	return 1, true, nil
}

func TestCloseSessionObservedEndRule(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	actor := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "box"}

	for _, openCode := range apiv3.WrittenSessionEndReasons() {
		t.Run("open stop wins/"+string(openCode), func(t *testing.T) {
			rawParams, _ := json.Marshal(map[string]any{"end_reason": string(openCode)})
			sessStub := &endWritersSessionStub{
				detail: domain.SessionDetail{
					Session:     domain.Session{ID: 55, Code: "s55"},
					MachineID:   10,
					OwnerUserID: 1,
				},
				openTerminate: &domain.Action{
					ID:         9,
					Type:       domain.ActionTypeSessionTerminate,
					State:      domain.ActionStateRequested,
					Parameters: rawParams,
				},
			}
			svc := NewSessionService(stubTxManager{}, sessStub, nil, &stubClock{now: now}, "test")
			closed, err := svc.CloseSession(ctx, actor, 55, "detached")
			if err != nil {
				t.Fatalf("CloseSession: %v", err)
			}
			if closed.EndReason != openCode {
				t.Fatalf("EndReason = %q, want %q", closed.EndReason, openCode)
			}
		})
	}

	t.Run("no open terminate writes session_left ignoring free-text reason", func(t *testing.T) {
		for _, rawNote := range []string{"", "detached", "restarted", "expired", "operator note"} {
			sessStub := &endWritersSessionStub{
				detail: domain.SessionDetail{
					Session:     domain.Session{ID: 56, Code: "s56"},
					MachineID:   10,
					OwnerUserID: 1,
				},
			}
			svc := NewSessionService(stubTxManager{}, sessStub, nil, &stubClock{now: now}, "test")
			closed, err := svc.CloseSession(ctx, actor, 56, rawNote)
			if err != nil {
				t.Fatalf("CloseSession(%q): %v", rawNote, err)
			}
			if closed.EndReason != apiv3.SessionEndSessionLeft {
				t.Fatalf("CloseSession(%q) EndReason = %q, want %q", rawNote, closed.EndReason, apiv3.SessionEndSessionLeft)
			}
		}
	})

	t.Run("open terminate missing or invalid end_reason returns error", func(t *testing.T) {
		for _, params := range []string{`{}`, `{"end_reason":"detached"}`, `{"end_reason":"banana"}`} {
			sessStub := &endWritersSessionStub{
				detail: domain.SessionDetail{
					Session:     domain.Session{ID: 57, Code: "s57"},
					MachineID:   10,
					OwnerUserID: 1,
				},
				openTerminate: &domain.Action{
					ID:         11,
					Type:       domain.ActionTypeSessionTerminate,
					State:      domain.ActionStateRequested,
					Parameters: json.RawMessage(params),
				},
			}
			svc := NewSessionService(stubTxManager{}, sessStub, nil, &stubClock{now: now}, "test")
			if _, err := svc.CloseSession(ctx, actor, 57, ""); err == nil {
				t.Fatalf("CloseSession with params %s succeeded, want error", params)
			}
			if len(sessStub.closedReasons) != 0 {
				t.Fatalf("CloseSession must not close on invalid open terminate params, got %v", sessStub.closedReasons)
			}
		}
	})
}

func TestCloseTerminatedSessionAfterResult(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	actor := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "box"}

	t.Run("uses written end_reason from action parameters", func(t *testing.T) {
		sessStub := &endWritersSessionStub{
			detail: domain.SessionDetail{
				Session:   domain.Session{ID: 77, Code: "s77"},
				MachineID: 10,
			},
		}
		orchStub := &endWritersOrchStub{
			actions: map[int64]domain.Action{
				10: {
					ID:              10,
					Type:            domain.ActionTypeSessionTerminate,
					TargetSessionID: func() *int64 { v := int64(77); return &v }(),
					State:           domain.ActionStateInProgress,
					Parameters:      json.RawMessage(`{"session_id":77,"end_reason":"handoff"}`),
				},
			},
		}
		svc := NewOrchestrationService(stubTxManager{}, orchStub, nil, sessStub, nil, &recordingEventBus{}, &stubClock{now: now})
		if _, err := svc.ReportActionResult(ctx, actor, 10, ActionResultInput{State: "done"}); err != nil {
			t.Fatalf("ReportActionResult: %v", err)
		}
		if len(sessStub.closedReasons) != 1 || sessStub.closedReasons[0] != apiv3.SessionEndHandoff {
			t.Fatalf("closedReasons = %v, want [handoff]", sessStub.closedReasons)
		}
	})

	t.Run("rejects missing, legacy, or invalid end_reason without fallback", func(t *testing.T) {
		for _, params := range []string{`{"session_id":77}`, `{"session_id":77,"end_reason":"detached"}`, `{"session_id":77,"end_reason":"banana"}`} {
			sessStub := &endWritersSessionStub{
				detail: domain.SessionDetail{
					Session:   domain.Session{ID: 77, Code: "s77"},
					MachineID: 10,
				},
			}
			orchStub := &endWritersOrchStub{
				actions: map[int64]domain.Action{
					10: {
						ID:              10,
						Type:            domain.ActionTypeSessionTerminate,
						TargetSessionID: func() *int64 { v := int64(77); return &v }(),
						State:           domain.ActionStateInProgress,
						Parameters:      json.RawMessage(params),
					},
				},
			}
			svc := NewOrchestrationService(stubTxManager{}, orchStub, nil, sessStub, nil, &recordingEventBus{}, &stubClock{now: now})
			if _, err := svc.ReportActionResult(ctx, actor, 10, ActionResultInput{State: "done"}); err == nil {
				t.Fatalf("ReportActionResult with %s succeeded, want error", params)
			}
			if orchStub.actions[10].State != domain.ActionStateInProgress {
				t.Fatalf("action state = %q after invalid end_reason %s, want %q (must not complete)", orchStub.actions[10].State, params, domain.ActionStateInProgress)
			}
			if len(sessStub.closedReasons) != 0 {
				t.Fatalf("CloseSession must not be called on invalid end_reason %s, got %v", params, sessStub.closedReasons)
			}
		}
	})
}

func TestTerminateCreatorsWriteClosedEndReason(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	op := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}

	assertActionReason := func(t *testing.T, act domain.Action, want apiv3.SessionEndReason) {
		t.Helper()
		var p map[string]any
		if err := json.Unmarshal(act.Parameters, &p); err != nil {
			t.Fatalf("unmarshal parameters: %v", err)
		}
		if p["end_reason"] != string(want) {
			t.Fatalf("action end_reason = %v, want %q", p["end_reason"], want)
		}
	}

	t.Run("TerminateSession live and hibernate", func(t *testing.T) {
		liveSess := domain.SessionDetail{
			Session:     domain.Session{ID: 101, Code: "c101", SessionKey: "k101", Adapter: "gemini", LastSeenAt: now},
			AgentName:   "dev",
			MachineID:   5,
			MachineName: "box",
			OwnerUserID: 1,
		}
		orchStub := &endWritersOrchStub{}
		svc := NewOrchestrationService(stubTxManager{}, orchStub, nil, &endWritersSessionStub{detail: liveSess}, nil, &recordingEventBus{}, &stubClock{now: now})
		act, err := svc.TerminateSession(ctx, op, 101, "operator stop")
		if err != nil {
			t.Fatalf("TerminateSession: %v", err)
		}
		assertActionReason(t, act, apiv3.SessionEndStopRequested)

		hibAct, err := svc.terminateSessionWithReason(ctx, op, 101, "hibernate", apiv3.SessionEndHibernated)
		if err != nil {
			t.Fatalf("terminateSessionWithReason(hibernated): %v", err)
		}
		assertActionReason(t, hibAct, apiv3.SessionEndHibernated)
	})

	t.Run("endSleepingSession replaces hibernated with stop_requested", func(t *testing.T) {
		sessStub := &endWritersSessionStub{
			detail: domain.SessionDetail{
				Session: domain.Session{ID: 102, Code: "c102", EndedAt: &now, EndReason: apiv3.SessionEndHibernated},
			},
		}
		orchStub := &endWritersOrchStub{hibernated: true, abandonMoved: true}
		svc := NewOrchestrationService(stubTxManager{}, orchStub, nil, sessStub, nil, &recordingEventBus{}, &stubClock{now: now})
		act, moved, err := svc.endSleepingSession(ctx, sleepingEndInput{
			SessionID:       102,
			Reason:          "cancel sleep",
			CancelReason:    "sleep cancelled",
			RequesterKind:   "operator",
			RequesterHandle: "owner",
		}, now)
		if err != nil || !moved {
			t.Fatalf("endSleepingSession = (moved=%v, err=%v), want (true, nil)", moved, err)
		}
		assertActionReason(t, act, apiv3.SessionEndStopRequested)
		if len(sessStub.replacedReason) != 1 || sessStub.replacedReason[0] != apiv3.SessionEndStopRequested {
			t.Fatalf("replacedReason = %v, want [stop_requested]", sessStub.replacedReason)
		}
		if len(sessStub.closedReasons) != 1 || sessStub.closedReasons[0] != apiv3.SessionEndStopRequested {
			t.Fatalf("closedReasons = %v, want [stop_requested]", sessStub.closedReasons)
		}
	})

	t.Run("finishOldSession writes handoff", func(t *testing.T) {
		orchStub := &endWritersOrchStub{lastSpawn: &domain.Action{ID: 5}}
		svc := NewOrchestrationService(stubTxManager{}, orchStub, nil, nil, nil, &recordingEventBus{}, &stubClock{now: now})
		svc.finishOldSession(ctx, domain.Handoff{ID: 9, RequesterKind: "operator", RequesterHandle: "Odea"}, domain.SessionDetail{
			Session:   domain.Session{ID: 103, Code: "c103", SessionKey: "k103", Adapter: "gemini"},
			MachineID: 5,
		}, "succ", false, now)
		if len(orchStub.created) != 1 {
			t.Fatalf("created = %d, want 1", len(orchStub.created))
		}
		assertActionReason(t, orchStub.created[0], apiv3.SessionEndHandoff)
	})

	t.Run("worker terminate creators write expected reasons", func(t *testing.T) {
		wRepo := &endWritersWorkerRepoStub{}
		wSvc := NewWorkerService(stubTxManager{}, wRepo, nil, nil, &stubClock{now: now}, nil, WorkerConfig{})

		var act domain.Action
		var done bool
		if err := wSvc.launchPendingHandoffEnd(ctx, ports.WorkerPendingHandoffEnd{
			ID: 12, SessionID: 201, MachineID: 5, Adapter: "gemini", Code: "c201",
		}, now, &act, &done); err != nil {
			t.Fatalf("launchPendingHandoffEnd: %v", err)
		}
		assertActionReason(t, act, apiv3.SessionEndHandoff)

		if _, err := wSvc.requestThreadlessTermination(ctx, ports.WorkerThreadlessSession{
			SessionID: 202, MachineID: 5, Adapter: "gemini", Code: "c202",
		}, "dev@box#c202", now); err != nil {
			t.Fatalf("requestThreadlessTermination: %v", err)
		}
		assertActionReason(t, wRepo.created[len(wRepo.created)-1], apiv3.SessionEndStopRequested)

		if _, err := wSvc.endDuplicateRelaunchSession(ctx, creditBlockedSession{
			tool: "gemini",
			sess: ports.WorkerCreditSession{SessionID: 203, MachineID: 5, AgentName: "dev", MachineName: "box", Code: "c203"},
		}, now); err != nil {
			t.Fatalf("endDuplicateRelaunchSession: %v", err)
		}
		assertActionReason(t, wRepo.created[len(wRepo.created)-1], apiv3.SessionEndFailed)
	})
}
