package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type failoverStubTx struct{}

func (failoverStubTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func (failoverStubTx) WithinTxOptions(ctx context.Context, _ ports.TxOptions, fn func(context.Context) error) error {
	return fn(ctx)
}

type failoverStubClock struct {
	now time.Time
}

func (c *failoverStubClock) Now() time.Time { return c.now }

type failoverStubEphemeral struct {
	ports.EphemeralStore
	presences map[int64]ports.SessionPresence
}

func (e *failoverStubEphemeral) GetPresences(_ context.Context, ids []int64) (map[int64]ports.SessionPresence, error) {
	out := make(map[int64]ports.SessionPresence, len(ids))
	for _, id := range ids {
		if p, ok := e.presences[id]; ok {
			out[id] = p
		}
	}
	return out, nil
}

type failoverStubWorkerRepo struct {
	ports.WorkerRepository
	owners        []int64
	autoSwitch    map[int64]bool
	accounts      map[int64][]domain.ToolAccount
	quotas        map[int64][]domain.QuotaWindow
	installations map[int64][]domain.Installation
	choices       map[int64][]domain.InventoryChoice
	creditSess    map[int64][]ports.WorkerCreditSession
	threadless    []ports.WorkerThreadlessSession
	warnedAt      map[int64]*time.Time

	actions   []domain.Action
	handoffs  []domain.Handoff
	sysMsgs   int
	bcMsgs    int
	nextActID int64
}

func (r *failoverStubWorkerRepo) WithAdvisoryLock(ctx context.Context, _ int64, fn func(context.Context) error) (bool, error) {
	return true, fn(ctx)
}
func (r *failoverStubWorkerRepo) ListToolAccountOwners(context.Context) ([]int64, error) {
	return r.owners, nil
}
func (r *failoverStubWorkerRepo) GetOwnerAutoSwitchOnQuota(_ context.Context, ownerID int64) (bool, error) {
	return r.autoSwitch[ownerID], nil
}
func (r *failoverStubWorkerRepo) ListOwnerToolAccounts(_ context.Context, ownerID int64) ([]domain.ToolAccount, error) {
	return r.accounts[ownerID], nil
}
func (r *failoverStubWorkerRepo) ListOwnerQuotas(_ context.Context, ownerID int64) ([]domain.QuotaWindow, error) {
	return r.quotas[ownerID], nil
}
func (r *failoverStubWorkerRepo) ListOwnerInstallations(_ context.Context, ownerID int64) ([]domain.Installation, error) {
	return r.installations[ownerID], nil
}
func (r *failoverStubWorkerRepo) ListInventoryChoicesByMachine(_ context.Context, machineID int64) ([]domain.InventoryChoice, error) {
	return r.choices[machineID], nil
}
func (r *failoverStubWorkerRepo) ListOpenCreditSessions(_ context.Context, ownerID int64) ([]ports.WorkerCreditSession, error) {
	return r.creditSess[ownerID], nil
}
func (r *failoverStubWorkerRepo) CreateAutoHandoff(_ context.Context, h domain.Handoff) (domain.Handoff, error) {
	h.ID = int64(len(r.handoffs) + 1)
	r.handoffs = append(r.handoffs, h)
	return h, nil
}
func (r *failoverStubWorkerRepo) UpdateHandoffRescueLaunch(_ context.Context, handoffID int64, note string, actionID int64, now time.Time) (bool, error) {
	for i := range r.handoffs {
		if r.handoffs[i].ID == handoffID && r.handoffs[i].State == domain.HandoffStateNote {
			r.handoffs[i].State = domain.HandoffStateLaunch
			r.handoffs[i].HandoffNote = note
			r.handoffs[i].ActionID = &actionID
			r.handoffs[i].DepositedAt = &now
			return true, nil
		}
	}
	return false, nil
}
func (r *failoverStubWorkerRepo) CreateWorkerAction(_ context.Context, a domain.Action) (domain.Action, error) {
	r.nextActID++
	a.ID = r.nextActID
	r.actions = append(r.actions, a)
	return a, nil
}
func (r *failoverStubWorkerRepo) InsertSystemMessage(_ context.Context, _ int64, _, _ string, _ []byte, _, _ *int64, _ time.Time) (int64, bool, error) {
	r.sysMsgs++
	return int64(r.sysMsgs), true, nil
}
func (r *failoverStubWorkerRepo) InsertBreadcrumb(_ context.Context, _ int64, _, _ *int64, _, _ string, _ *int64, _ time.Time) (int64, error) {
	r.bcMsgs++
	return int64(r.bcMsgs), nil
}
func (r *failoverStubWorkerRepo) ClearWithoutThreadWarnedForActiveThreadSessions(context.Context) error {
	return nil
}
func (r *failoverStubWorkerRepo) ListThreadlessSessions(context.Context) ([]ports.WorkerThreadlessSession, error) {
	out := make([]ports.WorkerThreadlessSession, len(r.threadless))
	for i, s := range r.threadless {
		if ts, ok := r.warnedAt[s.SessionID]; ok {
			s.WithoutThreadWarnedAt = ts
		}
		out[i] = s
	}
	return out, nil
}
func (r *failoverStubWorkerRepo) SetSessionWithoutThreadWarnedAt(_ context.Context, sessionID int64, now time.Time) (bool, error) {
	if r.warnedAt == nil {
		r.warnedAt = make(map[int64]*time.Time)
	}
	if r.warnedAt[sessionID] != nil {
		return false, nil
	}
	t := now
	r.warnedAt[sessionID] = &t
	return true, nil
}
func (r *failoverStubWorkerRepo) ClearSessionWithoutThreadWarnedAt(_ context.Context, sessionID int64) error {
	if r.warnedAt != nil {
		r.warnedAt[sessionID] = nil
	}
	return nil
}
func (r *failoverStubWorkerRepo) FindSpawnActionForSession(context.Context, int64, int64, string) (domain.Action, error) {
	return domain.Action{}, domain.ErrNotFound
}

func TestCreditFailoverAntiLoopGuardsAndTargetSelection(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := &failoverStubClock{now: now}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	utilWall := 100.0
	utilPrev := 92.0
	utilOK := 20.0
	recentMsg := now.Add(-1 * time.Minute)
	recentAbandon := now.Add(-20 * time.Minute)
	recentGlobal := now.Add(-30 * time.Second)
	originTID := int64(42)

	makeBaseRepo := func(sess ports.WorkerCreditSession, googleUtil float64) *failoverStubWorkerRepo {
		return &failoverStubWorkerRepo{
			owners:     []int64{1},
			autoSwitch: map[int64]bool{1: true},
			accounts: map[int64][]domain.ToolAccount{
				1: {
					{ID: 1, OwnerUserID: 1, Provider: "anthropic", Type: "subscription", Key: "a1"},
					{ID: 2, OwnerUserID: 1, Provider: "google", Type: "subscription", Key: "g1"},
					{ID: 3, OwnerUserID: 1, Provider: "zai", Type: "subscription", Key: "z1"},
				},
			},
			quotas: map[int64][]domain.QuotaWindow{
				1: {
					{ToolAccountID: 1, Scope: "", WindowName: "5h", Utilization: &utilWall, MeasuredAt: now},
					{ToolAccountID: 2, Scope: "", WindowName: "5h", Utilization: &googleUtil, MeasuredAt: now},
					{ToolAccountID: 3, Scope: "", WindowName: "5h", Utilization: &utilOK, MeasuredAt: now},
				},
			},
			installations: map[int64][]domain.Installation{
				1: {
					{ID: 10, MachineID: 5, Tool: "gemini", Capabilities: json.RawMessage(`{"state":"confirmed"}`)},
					{ID: 11, MachineID: 5, Tool: "zcode", Capabilities: json.RawMessage(`{"state":"confirmed"}`)},
				},
			},
			creditSess: map[int64][]ports.WorkerCreditSession{1: {sess}},
		}
	}

	baseSess := ports.WorkerCreditSession{
		SessionID:            100,
		AgentID:              10,
		AgentName:            "worker",
		AgentType:            "claude-code",
		MachineID:            5,
		MachineName:          "host-a",
		OwnerUserID:          1,
		Code:                 "w100",
		Role:                 "coordinator",
		Adapter:              "claude-code",
		Model:                "claude-opus-5-5",
		CWD:                  "/srv/repo",
		Repo:                 "repo",
		StartedAt:            now.Add(-20 * time.Minute),
		LastOwnMessageAt:     &recentMsg,
		LaunchedByAgora:      true,
		LaunchOriginThreadID: &originTID,
	}

	guardCases := []struct {
		name   string
		mutate func(*ports.WorkerCreditSession)
	}{
		{"already_relayed", func(s *ports.WorkerCreditSession) { s.AlreadyRelayed = true }},
		{"pending_terminate", func(s *ports.WorkerCreditSession) { s.HasPendingTerminate = true }},
		{"repeated_abandons", func(s *ports.WorkerCreditSession) { s.AbandonedAutoCount = 2 }},
		{"recent_abandon_cooldown", func(s *ports.WorkerCreditSession) { s.LastAbandonedAt = &recentAbandon }},
		{"global_burst_cooldown", func(s *ports.WorkerCreditSession) { s.LastGlobalAutoAt = &recentGlobal }},
	}

	for _, tc := range guardCases {
		t.Run("guard_"+tc.name, func(t *testing.T) {
			sess := baseSess
			tc.mutate(&sess)
			repo := makeBaseRepo(sess, utilOK)
			svc := NewWorkerService(failoverStubTx{}, repo, nil, nil, clk, logger, DefaultWorkerConfig())
			if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
				t.Fatalf("RunCreditFailoverTick: %v", err)
			}
			if len(repo.handoffs) != 0 || len(repo.actions) != 0 {
				t.Fatalf("expected 0 handoffs and 0 actions when %s guard is active; got handoffs=%d actions=%d",
					tc.name, len(repo.handoffs), len(repo.actions))
			}
		})
	}

	t.Run("skips_preventive_target_and_omits_conflicting_repository", func(t *testing.T) {
		// Google is at 92% (preventive) -> must NOT be chosen; ZAI at 20% (ok) must be chosen instead.
		repo := makeBaseRepo(baseSess, utilPrev)
		svc := NewWorkerService(failoverStubTx{}, repo, nil, nil, clk, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		if len(repo.actions) != 1 {
			t.Fatalf("expected 1 rescue spawn action, got %d", len(repo.actions))
		}
		var params map[string]any
		if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
			t.Fatalf("unmarshal params: %v", err)
		}
		if params["tool"] != "zcode" {
			t.Fatalf("expected failover to zcode (skipping preventive google), got tool=%v", params["tool"])
		}
		if params["folder"] != "/srv/repo" {
			t.Fatalf("expected folder=/srv/repo, got %v", params["folder"])
		}
		if _, hasRepo := params["repository"]; hasRepo {
			t.Fatalf("expected repository omitted when folder is set, got %v", params)
		}
	})
}

func TestEndWithoutThreadNoticeTrailAntiLoop(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	clk := &failoverStubClock{now: t0}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	originTID := int64(77)
	oldActivity := t0.Add(-20 * time.Minute)
	repo := &failoverStubWorkerRepo{
		threadless: []ports.WorkerThreadlessSession{
			{
				SessionID:            501,
				AgentID:              51,
				AgentName:            "worker-x",
				MachineID:            3,
				MachineName:          "host-x",
				Code:                 "x501",
				Adapter:              "gemini",
				AgentType:            "gemini",
				StartedAt:            t0.Add(-1 * time.Hour),
				LastActivityAt:       &oldActivity,
				LaunchOriginThreadID: &originTID,
			},
		},
		warnedAt: map[int64]*time.Time{},
	}
	inTurnTrue := true
	inTurnFalse := false
	eph := &failoverStubEphemeral{
		presences: map[int64]ports.SessionPresence{
			501: {SessionID: 501, InTurn: &inTurnFalse, ActivityState: "idle"},
		},
	}

	svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, clk, logger, DefaultWorkerConfig())

	// 1. Tick 1 at t0: idle & threadless -> warns once and sets without_thread_warned_at = t0.
	if n, err := svc.RunEndWithoutThreadTick(ctx); err != nil || n != 1 {
		t.Fatalf("tick 1: n=%d err=%v", n, err)
	}
	if repo.warnedAt[501] == nil || !repo.warnedAt[501].Equal(t0) {
		t.Fatalf("expected warnedAt=%v, got %v", t0, repo.warnedAt[501])
	}

	// 2. Tick 2 at t0+2m: warning breadcrumb woke the session (inTurn=true, activity at t0+2m within 10m notice trail).
	// Must NOT clear without_thread_warned_at and must NOT re-warn!
	clk.now = t0.Add(2 * time.Minute)
	wakeActivity := t0.Add(2 * time.Minute)
	repo.threadless[0].LastActivityAt = &wakeActivity
	eph.presences[501] = ports.SessionPresence{SessionID: 501, InTurn: &inTurnTrue, ActivityState: "working"}
	if n, err := svc.RunEndWithoutThreadTick(ctx); err != nil || n != 0 {
		t.Fatalf("tick 2 (notice trail wake): n=%d err=%v", n, err)
	}
	if repo.warnedAt[501] == nil || !repo.warnedAt[501].Equal(t0) {
		t.Fatalf("notice trail wake must NOT clear warnedAt; got %v", repo.warnedAt[501])
	}

	// 3. Tick 3 at t0+31m: session is idle again and grace (30m from t0) has elapsed -> terminates without duplicate warning.
	clk.now = t0.Add(31 * time.Minute)
	eph.presences[501] = ports.SessionPresence{SessionID: 501, InTurn: &inTurnFalse, ActivityState: "idle"}
	if n, err := svc.RunEndWithoutThreadTick(ctx); err != nil || n != 1 {
		t.Fatalf("tick 3 (grace elapsed): n=%d err=%v", n, err)
	}
	if repo.sysMsgs != 2 || len(repo.actions) != 1 || repo.actions[0].Type != domain.ActionTypeSessionTerminate {
		t.Fatalf("expected 1 warn + 1 end_requested msg and 1 terminate action; sysMsgs=%d actions=%+v", repo.sysMsgs, repo.actions)
	}

	// 4. Separate check: genuine work AFTER the 10m notice trail DOES reset without_thread_warned_at.
	t1 := t0.Add(2 * time.Hour)
	clk.now = t1
	repo.warnedAt[501] = &t1
	realWork := t1.Add(12 * time.Minute)
	clk.now = realWork
	repo.threadless[0].LastActivityAt = &realWork
	eph.presences[501] = ports.SessionPresence{SessionID: 501, InTurn: &inTurnTrue, ActivityState: "working"}
	if n, err := svc.RunEndWithoutThreadTick(ctx); err != nil || n != 0 {
		t.Fatalf("tick 4 (real work after notice trail): n=%d err=%v", n, err)
	}
	if repo.warnedAt[501] != nil {
		t.Fatalf("expected real work after 10m notice trail to clear warnedAt, got %v", repo.warnedAt[501])
	}
}

type failoverStubRescueRepo struct {
	failoverStubWorkerRepo
	inventory []domain.HandoffThreadInventory
	launched  []domain.HandoffLaunchedSession
	recent    map[int64][]domain.HandoffRecentMessage
	lastN     int
}

func (r *failoverStubRescueRepo) BuildSessionThreadInventory(_ context.Context, _, _ int64, _ time.Time) ([]domain.HandoffThreadInventory, error) {
	return r.inventory, nil
}
func (r *failoverStubRescueRepo) ListAliveSpawnedSessions(_ context.Context, _ int64) ([]domain.HandoffLaunchedSession, error) {
	return r.launched, nil
}
func (r *failoverStubRescueRepo) ListRecentThreadMessages(_ context.Context, _ []int64, perThread int) (map[int64][]domain.HandoffRecentMessage, error) {
	r.lastN = perThread
	return r.recent, nil
}

func TestCreditFailoverRescueInstructionAndReasoningFilter(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)
	clk := &failoverStubClock{now: now}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	fullUtil := 100.0
	okUtil := 20.0
	resetsAt := now.Add(2 * time.Hour)
	recentMsg := now.Add(-1 * time.Minute)
	originTID := int64(77)

	lastAct := now.Add(-5 * time.Minute)
	repo := &failoverStubRescueRepo{
		failoverStubWorkerRepo: failoverStubWorkerRepo{
			owners:     []int64{1},
			autoSwitch: map[int64]bool{1: true},
			accounts: map[int64][]domain.ToolAccount{
				1: {
					{ID: 10, OwnerUserID: 1, Provider: "anthropic", Type: "subscription", Key: "a1"},
					{ID: 11, OwnerUserID: 1, Provider: "google", Type: "subscription", Key: "g1"},
				},
			},
			quotas: map[int64][]domain.QuotaWindow{
				1: {
					{ToolAccountID: 10, Scope: "", WindowName: "5h", Utilization: &fullUtil, ResetsAt: &resetsAt, MeasuredAt: now},
					{ToolAccountID: 11, Scope: "", WindowName: "5h", Utilization: &okUtil, MeasuredAt: now},
				},
			},
			installations: map[int64][]domain.Installation{
				1: {
					{
						ID: 100, MachineID: 5, Tool: "claude-code",
						Capabilities: json.RawMessage(`{"state":"confirmed","present":{"agora/host.session.spawn":{"via":"cli"}}}`),
					},
					{
						ID: 101, MachineID: 5, Tool: "gemini",
						Capabilities: json.RawMessage(`{"state":"confirmed","present":{"agora/host.session.spawn":{"via":"cli"}}}`),
					},
				},
			},
			creditSess: map[int64][]ports.WorkerCreditSession{
				1: {
					{
						SessionID:            401,
						AgentID:              41,
						AgentName:            "worker-claude",
						MachineID:            5,
						MachineName:          "host-a",
						OwnerUserID:          1,
						Code:                 "cl401",
						Adapter:              "claude-code",
						AgentType:            "claude-code",
						Model:                "claude-opus-5-5",
						Reasoning:            "max", // Invalid on gemini; must be stripped.
						Role:                 "backend worker",
						CWD:                  "/srv/repo",
						Repo:                 "repo",
						StartedAt:            now.Add(-20 * time.Minute),
						LastOwnMessageAt:     &recentMsg,
						LaunchBrief:          "Implement failover rescue context.",
						LaunchedByAgora:      true,
						LaunchOriginThreadID: &originTID,
						OpenSessionThreadIDs: []int64{originTID},
					},
				},
			},
		},
		inventory: []domain.HandoffThreadInventory{
			{
				ID:             originTID,
				Subject:        "Credit rescue test thread",
				Goal:           "Ship rescue instruction",
				LastActivityAt: &lastAct,
				Participants:   []string{"coordinator@host-a"},
				PinnedDocs:     []domain.HandoffDocSummary{{ID: 12, Kind: "doc", Title: "Architecture spec", Version: 1}},
				Wakeups:        []domain.HandoffWakeupSummary{{Cadence: "in 30m", Text: "Check status"}},
			},
		},
		recent: map[int64][]domain.HandoffRecentMessage{
			originTID: {
				{ID: 9001, TimeLabel: "22:58", Author: "coordinator@host-a", Text: "Please verify recent messages are included."},
			},
		},
	}

	svc := NewWorkerService(failoverStubTx{}, repo, nil, nil, clk, logger, DefaultWorkerConfig())
	effects, err := svc.RunCreditFailoverTick(ctx)
	if err != nil {
		t.Fatalf("RunCreditFailoverTick: %v", err)
	}
	if effects < 2 {
		t.Fatalf("expected wall alert + failover launch effects >= 2, got %d", effects)
	}
	if repo.lastN != domain.HandoffFallbackLastN {
		t.Fatalf("ListRecentThreadMessages perThread = %d, want %d", repo.lastN, domain.HandoffFallbackLastN)
	}
	if len(repo.actions) != 1 {
		t.Fatalf("expected 1 spawn action, got %d", len(repo.actions))
	}
	var params map[string]any
	if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
		t.Fatalf("unmarshal spawn params: %v", err)
	}
	if _, hasReasoning := params["reasoning"]; hasReasoning {
		t.Fatalf("incompatible claude-code reasoning 'max' must be filtered out for gemini, got params=%+v", params)
	}
	if len(repo.handoffs) != 1 {
		t.Fatalf("expected 1 auto handoff, got %d", len(repo.handoffs))
	}
	if gotHID, _ := params["handoff_id"].(float64); int64(gotHID) != repo.handoffs[0].ID {
		t.Fatalf("spawn action handoff_id = %v, want %d", params["handoff_id"], repo.handoffs[0].ID)
	}
	if repo.handoffs[0].State != domain.HandoffStateLaunch || repo.handoffs[0].ActionID == nil || *repo.handoffs[0].ActionID != repo.actions[0].ID {
		t.Fatalf("expected auto handoff to transition to launch with action_id=%d, got %+v", repo.actions[0].ID, repo.handoffs[0])
	}
	instr, _ := params["instruction"].(string)
	for _, want := range []string{
		"EMERGENCY handoff brief (credit exhausted)",
		"Architecture spec",
		"Check status",
		"Please verify recent messages are included.",
		"Implement failover rescue context.",
	} {
		if !strings.Contains(instr, want) {
			t.Errorf("rescue instruction missing %q\nfull instruction:\n%s", want, instr)
		}
	}
}
