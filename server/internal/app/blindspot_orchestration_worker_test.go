package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

type stubTxManager struct{}

func (stubTxManager) WithinTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	return fn(ctx)
}

func (stubTxManager) WithinTxOptions(ctx context.Context, _ ports.TxOptions, fn func(txCtx context.Context) error) error {
	return fn(ctx)
}

type stubClock struct {
	now time.Time
}

func (c *stubClock) Now() time.Time { return c.now }

type recordingEventBus struct {
	events []ports.Event
}

func (b *recordingEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	ev.Channel = channel
	b.events = append(b.events, ev)
	return nil
}

func (b *recordingEventBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, nil
}

type stubSessionRepo struct {
	ports.SessionRepository
	sessions         map[int64]domain.SessionDetail
	updatedReasoning map[int64]string
}

func (r *stubSessionRepo) GetSessionByID(_ context.Context, id int64) (domain.SessionDetail, error) {
	s, ok := r.sessions[id]
	if !ok {
		return domain.SessionDetail{}, domain.ErrNotFound
	}
	return s, nil
}

func (r *stubSessionRepo) UpdateSessionReasoning(_ context.Context, sessionID int64, reasoning string, _ time.Time) error {
	if r.updatedReasoning == nil {
		r.updatedReasoning = make(map[int64]string)
	}
	r.updatedReasoning[sessionID] = reasoning
	return nil
}

type stubOrchRepo struct {
	ports.OrchestrationRepository
	spawnActions map[int64]domain.Action
	handoffs     map[int64]domain.Handoff
	created      []domain.Action
	nextActionID int64
}

// No account is suspended in these scenarios (#121 reads the owner's accounts).
func (r *stubOrchRepo) ListQuotasByOwner(_ context.Context, _ int64) ([]domain.QuotaWindow, error) {
	return nil, nil
}

func (r *stubOrchRepo) ListToolAccountsByOwner(_ context.Context, _ int64) ([]domain.ToolAccount, error) {
	return nil, nil
}

func (r *stubOrchRepo) FindInstallationByMachineAndTool(_ context.Context, _ int64, _ string) (domain.Installation, error) {
	return domain.Installation{}, domain.ErrNotFound
}

func (r *stubOrchRepo) FindSpawnActionForSession(_ context.Context, sessionID, _ int64, _ string) (domain.Action, error) {
	if act, ok := r.spawnActions[sessionID]; ok {
		return act, nil
	}
	return domain.Action{}, domain.ErrNotFound
}

func (r *stubOrchRepo) CreateAction(_ context.Context, a domain.Action) (domain.Action, error) {
	r.nextActionID++
	if a.ID == 0 {
		a.ID = r.nextActionID
	}
	r.created = append(r.created, a)
	return a, nil
}

func (r *stubOrchRepo) GetActiveHandoffBySession(_ context.Context, sessionID int64) (domain.Handoff, error) {
	if h, ok := r.handoffs[sessionID]; ok {
		return h, nil
	}
	return domain.Handoff{}, domain.ErrNotFound
}

func (r *stubOrchRepo) UpdateHandoffNoteAndLaunch(_ context.Context, handoffID int64, note string, actionID int64, now time.Time) (domain.Handoff, error) {
	for sid, h := range r.handoffs {
		if h.ID == handoffID {
			h.State = domain.HandoffStateLaunch
			h.HandoffNote = note
			h.ActionID = &actionID
			h.DepositedAt = &now
			r.handoffs[sid] = h
			return h, nil
		}
	}
	return domain.Handoff{}, domain.ErrNotFound
}

type stubWorkerRepo struct {
	ports.WorkerRepository

	// Credit failover fixtures.
	owners        []int64
	autoSwitch    map[int64]bool
	toolAccounts  map[int64][]domain.ToolAccount
	quotas        map[int64][]domain.QuotaWindow
	installations map[int64][]domain.Installation
	creditSess    map[int64][]ports.WorkerCreditSession

	// End-without-thread fixtures.
	threadless            []ports.WorkerThreadlessSession
	activeThreadSessionID map[int64]bool
	endPromptAt           map[int64]*time.Time
	clearActiveCalls      int

	// Handoff gentle end fixtures.
	pendingEnds []ports.WorkerPendingHandoffEnd

	// Shared fixtures and recordings.
	spawnActions map[int64]domain.Action
	actions      []domain.Action
	handoffs     []domain.Handoff
	rescueCalls  []int64
	sysMessages  []string
	breadcrumbs  []string
	nextActionID int64
	nextMsgID    int64
}

func (r *stubWorkerRepo) CountLaterThreadLaunches(context.Context, int64, int64, string, time.Time, int64) (int, error) {
	return 0, nil
}

func (r *stubWorkerRepo) WithAdvisoryLock(ctx context.Context, _ int64, fn func(ctx context.Context) error) (bool, error) {
	return true, fn(ctx)
}

func (r *stubWorkerRepo) InsertSystemMessage(_ context.Context, _ int64, content, event string, _ []byte, _, _ *int64, _ time.Time) (int64, bool, error) {
	r.nextMsgID++
	r.sysMessages = append(r.sysMessages, event+":"+content)
	return r.nextMsgID, true, nil
}

func (r *stubWorkerRepo) GetThreadAudience(_ context.Context, _ int64) (ports.WorkerThreadAudience, error) {
	return ports.WorkerThreadAudience{}, nil
}

func (r *stubWorkerRepo) InsertBreadcrumb(_ context.Context, _ int64, _, _ *int64, kind, line string, _ *int64, _ time.Time) (int64, error) {
	r.breadcrumbs = append(r.breadcrumbs, kind+":"+line)
	return int64(len(r.breadcrumbs)), nil
}

func (r *stubWorkerRepo) ListToolAccountOwners(_ context.Context) ([]int64, error) {
	return r.owners, nil
}

func (r *stubWorkerRepo) GetOwnerAutoSwitchOnUnavailable(_ context.Context, ownerID int64) (bool, error) {
	return r.autoSwitch[ownerID], nil
}

func (r *stubWorkerRepo) ListRecentProviderLaunchOutcomes(context.Context, int64, time.Time) ([]domain.ProviderLaunchOutcome, error) {
	return nil, nil
}

func (r *stubWorkerRepo) ListOwnerToolAccounts(_ context.Context, ownerID int64) ([]domain.ToolAccount, error) {
	return r.toolAccounts[ownerID], nil
}

func (r *stubWorkerRepo) ListOwnerQuotas(_ context.Context, ownerID int64) ([]domain.QuotaWindow, error) {
	return r.quotas[ownerID], nil
}

func (r *stubWorkerRepo) ListOwnerInstallations(_ context.Context, ownerID int64) ([]domain.Installation, error) {
	return r.installations[ownerID], nil
}

func (r *stubWorkerRepo) ListUserLevelOverrides(context.Context, int64) ([]domain.UserLevelOverride, error) {
	return nil, nil
}

func (r *stubWorkerRepo) ListUserLevelModelChoices(context.Context, int64) ([]domain.LevelModelChoice, error) {
	return nil, nil
}

func (r *stubWorkerRepo) ListOpenCreditSessions(_ context.Context, ownerID int64, _ time.Time) ([]ports.WorkerCreditSession, error) {
	return r.creditSess[ownerID], nil
}

func (r *stubWorkerRepo) CreateAutoHandoff(_ context.Context, h domain.Handoff) (domain.Handoff, error) {
	h.ID = int64(len(r.handoffs) + 1)
	r.handoffs = append(r.handoffs, h)
	return h, nil
}

func (r *stubWorkerRepo) UpdateHandoffRescueLaunch(_ context.Context, handoffID int64, _ string, _ int64, _ time.Time) (bool, error) {
	r.rescueCalls = append(r.rescueCalls, handoffID)
	return true, nil
}

func (r *stubWorkerRepo) CreateWorkerAction(_ context.Context, a domain.Action) (domain.Action, error) {
	r.nextActionID++
	if a.ID == 0 {
		a.ID = r.nextActionID
	}
	r.actions = append(r.actions, a)
	return a, nil
}

func (r *stubWorkerRepo) FindSpawnActionForSession(_ context.Context, sessionID, _ int64, _ string) (domain.Action, error) {
	if act, ok := r.spawnActions[sessionID]; ok {
		return act, nil
	}
	return domain.Action{}, domain.ErrNotFound
}

func (r *stubWorkerRepo) ListThreadlessSessions(_ context.Context) ([]ports.WorkerThreadlessSession, error) {
	var out []ports.WorkerThreadlessSession
	for _, ts := range r.threadless {
		if r.activeThreadSessionID[ts.SessionID] {
			continue
		}
		if t, ok := r.endPromptAt[ts.SessionID]; ok {
			ts.WithoutThreadWarnedAt = t
		}
		out = append(out, ts)
	}
	return out, nil
}

func (r *stubWorkerRepo) SetSessionWithoutThreadWarnedAt(_ context.Context, sessionID int64, now time.Time) (bool, error) {
	if r.endPromptAt == nil {
		r.endPromptAt = make(map[int64]*time.Time)
	}
	if r.endPromptAt[sessionID] != nil {
		return false, nil
	}
	ts := now
	r.endPromptAt[sessionID] = &ts
	return true, nil
}

func (r *stubWorkerRepo) ClearSessionWithoutThreadWarnedAt(_ context.Context, sessionID int64) error {
	if r.endPromptAt != nil {
		r.endPromptAt[sessionID] = nil
	}
	return nil
}

func (r *stubWorkerRepo) ClearWithoutThreadWarnedForActiveThreadSessions(_ context.Context) error {
	r.clearActiveCalls++
	for sid, active := range r.activeThreadSessionID {
		if active && r.endPromptAt != nil {
			r.endPromptAt[sid] = nil
		}
	}
	return nil
}

func (r *stubWorkerRepo) ListActiveHandoffs(_ context.Context) ([]ports.WorkerActiveHandoff, error) {
	return nil, nil
}

func (r *stubWorkerRepo) ListPendingHandoffEnds(_ context.Context) ([]ports.WorkerPendingHandoffEnd, error) {
	return r.pendingEnds, nil
}

func (r *stubWorkerRepo) CompletePendingHandoffEnd(_ context.Context, _ int64, _ string, _ *int64) (bool, error) {
	return true, nil
}

func TestBuildTerminateActionParams_SpawnedAndOutsideLaunch(t *testing.T) {
	pid := 4242

	t.Run("spawned with top-level job", func(t *testing.T) {
		spawn := domain.Action{
			ID:     77,
			Result: json.RawMessage(`{"job":"bg-abc123","session_key":"sk-from-spawn"}`),
		}
		got, err := buildTerminateActionParams(terminatePayloadInput{
			MachineID: 3,
			SessionID: 10,
			Tool:      "claude-code",
			Code:      "c10",
			PID:       &pid,
			CWD:       "/srv/repo",
			Reason:    "done",
			EndReason: apiv3.SessionEndStopRequested,
			SpawnAct:  &spawn,
		})
		if err != nil {
			t.Fatalf("buildTerminateActionParams: %v", err)
		}
		if got["mode"] != "launch" {
			t.Fatalf("expected mode=launch, got %v", got["mode"])
		}
		if got["end_reason"] != string(apiv3.SessionEndStopRequested) {
			t.Fatalf("expected end_reason=stop_requested, got %v", got["end_reason"])
		}
		if got["launch"] != int64(77) {
			t.Fatalf("expected launch=77, got %v", got["launch"])
		}
		if got["job"] != "bg-abc123" {
			t.Fatalf("expected job=bg-abc123, got %v", got["job"])
		}
		if got["session_key"] != "sk-from-spawn" {
			t.Fatalf("expected fallback session_key, got %v", got["session_key"])
		}
		if _, hasVia := got["via"]; hasVia {
			t.Fatalf("did not expect via in launch mode: %v", got)
		}
	})

	t.Run("spawned with nested data.job", func(t *testing.T) {
		spawn := domain.Action{
			ID:     88,
			Result: json.RawMessage(`{"status":"done","data":{"job":"job-nested-9"}}`),
		}
		got, err := buildTerminateActionParams(terminatePayloadInput{
			MachineID:  3,
			SessionID:  11,
			Tool:       "claude-code",
			SessionKey: "sk-11",
			EndReason:  apiv3.SessionEndHandoff,
			SpawnAct:   &spawn,
		})
		if err != nil {
			t.Fatalf("buildTerminateActionParams: %v", err)
		}
		if got["mode"] != "launch" || got["job"] != "job-nested-9" || got["launch"] != int64(88) {
			t.Fatalf("unexpected launch params for nested data.job: %v", got)
		}
	})

	t.Run("outside launch via session key", func(t *testing.T) {
		got, err := buildTerminateActionParams(terminatePayloadInput{
			MachineID:  3,
			SessionID:  12,
			Tool:       "claude-code",
			SessionKey: "sk-manual-12",
			Code:       "m12",
			PID:        &pid,
			CWD:        "/home/dev/project",
			Reason:     "operator stop",
			EndReason:  apiv3.SessionEndStopRequested,
		})
		if err != nil {
			t.Fatalf("buildTerminateActionParams: %v", err)
		}
		if got["mode"] != "outside_launch" {
			t.Fatalf("expected mode=outside_launch, got %v", got["mode"])
		}
		if got["via"] != "key" {
			t.Fatalf("expected via=key, got %v", got["via"])
		}
		if got["pid"] != pid || got["cwd"] != "/home/dev/project" || got["code"] != "m12" {
			t.Fatalf("missing outside_launch metadata: %v", got)
		}
	})

	t.Run("outside launch via pid when session key empty", func(t *testing.T) {
		got, err := buildTerminateActionParams(terminatePayloadInput{
			MachineID: 3,
			SessionID: 13,
			Tool:      "claude-code",
			Code:      "m13",
			PID:       &pid,
			CWD:       "/home/dev/project",
			EndReason: apiv3.SessionEndStopRequested,
		})
		if err != nil {
			t.Fatalf("buildTerminateActionParams: %v", err)
		}
		if got["mode"] != "outside_launch" || got["via"] != "pid" || got["pid"] != pid {
			t.Fatalf("expected outside_launch via pid, got %v", got)
		}
	})

	t.Run("rejects missing or legacy end_reason", func(t *testing.T) {
		for _, bad := range []apiv3.SessionEndReason{"", apiv3.SessionEndDetached, apiv3.SessionEndRestarted, "banana"} {
			if _, err := buildTerminateActionParams(terminatePayloadInput{
				MachineID: 3,
				SessionID: 14,
				Tool:      "claude-code",
				EndReason: bad,
			}); err == nil {
				t.Fatalf("buildTerminateActionParams(%q) succeeded, expected error", bad)
			}
		}
	})
}

func TestTerminateSession_OutsideLaunchAndSpawnedParity(t *testing.T) {
	ctx := context.Background()
	clk := &stubClock{now: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
	bus := &recordingEventBus{}
	pid := 9001

	sessRepo := &stubSessionRepo{
		sessions: map[int64]domain.SessionDetail{
			101: {
				Session: domain.Session{
					ID:         101,
					Code:       "s101",
					SessionKey: "sk-manual-101",
					Adapter:    "claude-code",
					PID:        &pid,
					CWD:        "/workspace/manual",
				},
				AgentName:   "dev-agent",
				AgentType:   "claude-code",
				MachineID:   5,
				MachineName: "workstation",
				OwnerUserID: 1,
			},
		},
	}
	orchRepo := &stubOrchRepo{spawnActions: map[int64]domain.Action{}}
	svc := NewOrchestrationService(stubTxManager{}, orchRepo, nil, sessRepo, nil, bus, clk)

	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "operator"}
	act, err := svc.TerminateSession(ctx, actor, 101, "manual cleanup")
	if err != nil {
		t.Fatalf("TerminateSession: %v", err)
	}
	var params map[string]any
	if err := json.Unmarshal(act.Parameters, &params); err != nil {
		t.Fatalf("unmarshal params: %v", err)
	}
	if params["mode"] != "outside_launch" || params["via"] != "key" {
		t.Fatalf("expected outside_launch via key, got %v", params)
	}
	if params["cwd"] != "/workspace/manual" || params["code"] != "s101" || params["pid"] != float64(pid) {
		t.Fatalf("expected cwd/code/pid in outside_launch params, got %v", params)
	}
}

func TestDepositHandoffNote_HonorsHandoffParameters(t *testing.T) {
	ctx := context.Background()
	clk := &stubClock{now: time.Date(2026, 12, 3, 10, 5, 0, 0, time.UTC)}
	bus := &recordingEventBus{}

	sessRepo := &stubSessionRepo{
		sessions: map[int64]domain.SessionDetail{
			201: {
				Session: domain.Session{
					ID:      201,
					AgentID: 11,
					Role:    "reviewer",
					Adapter: "claude-code",
					CWD:     "/workspace/app",
				},
				AgentName:   "claude-reviewer",
				AgentType:   "claude-code",
				Repo:        "org/app",
				MachineID:   7,
				MachineName: "build-host",
				OwnerUserID: 1,
			},
		},
	}
	handoffParams, _ := json.Marshal(map[string]any{
		"tool":      "codex",
		"model":     "gpt-5.3-codex",
		"reasoning": "xhigh",
		"thread_id": 55,
	})
	orchRepo := &stubOrchRepo{
		handoffs: map[int64]domain.Handoff{
			201: {
				ID:         9,
				SessionID:  201,
				AgentID:    11,
				State:      domain.HandoffStateNote,
				Parameters: handoffParams,
			},
		},
	}
	svc := NewOrchestrationService(stubTxManager{}, orchRepo, nil, sessRepo, nil, bus, clk)

	actor := domain.Actor{Kind: domain.ActorSession, UserID: 1, SessionID: 201, AgentID: 11, AgentName: "claude-reviewer", MachineName: "build-host"}
	_, launchAct, err := svc.DepositHandoffNote(ctx, actor, 201, "Continue the review from module B.")
	if err != nil {
		t.Fatalf("DepositHandoffNote: %v", err)
	}
	var params map[string]any
	if err := json.Unmarshal(launchAct.Parameters, &params); err != nil {
		t.Fatalf("unmarshal launch params: %v", err)
	}
	if params["tool"] != "codex" {
		t.Fatalf("expected handoff tool=codex, got %v", params["tool"])
	}
	if params["model"] != "gpt-5.3-codex" {
		t.Fatalf("expected handoff model=gpt-5.3-codex, got %v", params["model"])
	}
	if params["reasoning"] != "xhigh" {
		t.Fatalf("expected handoff reasoning=xhigh, got %v", params["reasoning"])
	}
	if params["thread_id"] != float64(55) {
		t.Fatalf("expected handoff thread_id=55, got %v", params["thread_id"])
	}
	if launchAct.OriginThreadID == nil || *launchAct.OriginThreadID != 55 {
		t.Fatalf("expected launch OriginThreadID=55, got %v", launchAct.OriginThreadID)
	}
	if params["name"] != "reviewer" {
		t.Fatalf("expected name=reviewer preserved, got %v", params["name"])
	}
}

func TestRunCreditFailoverTick_IncludesNameAndReasoning(t *testing.T) {
	ctx := context.Background()
	clk := &stubClock{now: time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)}
	bus := &recordingEventBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	runScenario := func(t *testing.T, withWaitingHandoff bool) map[string]any {
		t.Helper()
		var activeHandoffID *int64
		var activeState string
		if withWaitingHandoff {
			hid := int64(44)
			activeHandoffID = &hid
			activeState = domain.HandoffStateNote
		}
		originTID := int64(80)
		utilWall := 100.0
		utilOK := 15.0
		acc2ID := int64(2)
		recentMsg := clk.now.Add(-1 * time.Minute)
		repo := &stubWorkerRepo{
			owners:     []int64{1},
			autoSwitch: map[int64]bool{1: true},
			toolAccounts: map[int64][]domain.ToolAccount{
				1: {
					{ID: 1, OwnerUserID: 1, Provider: "anthropic", Type: "subscription", Key: "a1"},
					{ID: 2, OwnerUserID: 1, Provider: "google", Type: "subscription", Key: "g1"},
				},
			},
			quotas: map[int64][]domain.QuotaWindow{
				1: {
					{ToolAccountID: 1, Scope: "", WindowName: "5h", Utilization: &utilWall, MeasuredAt: clk.now},
					{ToolAccountID: 2, Scope: "", WindowName: "5h", Utilization: &utilOK, MeasuredAt: clk.now},
				},
			},
			installations: map[int64][]domain.Installation{
				1: {
					{
						ID:            10,
						MachineID:     4,
						Tool:          "gemini",
						ToolAccountID: &acc2ID,
						Capabilities:  json.RawMessage(`{"presentes":{"odea/host.session.spawn":{"via":"cli"}},"modeles":[{"id":"gemini-2.5-pro"}]}`),
					},
				},
			},
			creditSess: map[int64][]ports.WorkerCreditSession{
				1: {
					{
						SessionID:            301,
						AgentID:              21,
						AgentName:            "coder",
						AgentType:            "claude-code",
						MachineID:            4,
						MachineName:          "dev-host",
						OwnerUserID:          1,
						Code:                 "c301",
						Role:                 "backend-dev",
						Adapter:              "claude-code",
						Model:                "claude-sonnet-5-5",
						Reasoning:            "high",
						Repo:                 "org/proj",
						CWD:                  "/srv/proj",
						StartedAt:            clk.now.Add(-20 * time.Minute),
						WaitingSince:         &recentMsg,
						HasActiveHandoff:     withWaitingHandoff,
						ActiveHandoffID:      activeHandoffID,
						ActiveHandoffState:   activeState,
						LaunchedByAgora:      true,
						LaunchOriginThreadID: &originTID,
					},
				},
			},
		}
		svc := NewWorkerService(stubTxManager{}, repo, bus, failoverPresences(301, false), clk, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		if len(repo.actions) != 1 {
			t.Fatalf("expected 1 spawn action, got %d", len(repo.actions))
		}
		var params map[string]any
		if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
			t.Fatalf("unmarshal spawn params: %v", err)
		}
		return params
	}

	t.Run("rescue launch", func(t *testing.T) {
		params := runScenario(t, true)
		if params["name"] != "backend-dev" {
			t.Fatalf("expected name=backend-dev in rescue launch, got %v", params["name"])
		}
		if params["reasoning"] != "high" {
			t.Fatalf("expected reasoning=high in rescue launch, got %v", params["reasoning"])
		}
	})

	t.Run("wall launch", func(t *testing.T) {
		params := runScenario(t, false)
		if params["name"] != "backend-dev" {
			t.Fatalf("expected name=backend-dev in wall launch, got %v", params["name"])
		}
		if params["reasoning"] != "high" {
			t.Fatalf("expected reasoning=high in wall launch, got %v", params["reasoning"])
		}
	})
}

func TestWorkerConfig_WithDefaultsSetsEndWithoutThreadGrace(t *testing.T) {
	cfg := (WorkerConfig{}).withDefaults()
	if cfg.EndWithoutThreadGrace != 30*time.Minute {
		t.Fatalf("expected default EndWithoutThreadGrace=30m, got %v", cfg.EndWithoutThreadGrace)
	}
}

func TestRunEndWithoutThreadTick_PersistsAcrossRestartAndClearsOnActiveThread(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	clk := &stubClock{now: t0}
	bus := &recordingEventBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	originTID := int64(90)
	pid := 7777
	repo := &stubWorkerRepo{
		threadless: []ports.WorkerThreadlessSession{
			{
				SessionID:            401,
				AgentID:              31,
				AgentName:            "worker-a",
				MachineID:            8,
				MachineName:          "node-1",
				Code:                 "w401",
				Adapter:              "claude-code",
				AgentType:            "claude-code",
				SessionKey:           "sk-401",
				PID:                  &pid,
				CWD:                  "/srv/work",
				StartedAt:            t0.Add(-1 * time.Hour),
				LaunchOriginThreadID: &originTID,
			},
		},
		activeThreadSessionID: map[int64]bool{},
		endPromptAt:           map[int64]*time.Time{},
		spawnActions: map[int64]domain.Action{
			401: {
				ID:     501,
				Result: json.RawMessage(`{"job":"job-401"}`),
			},
		},
	}

	// First instance warns once and persists end_prompt_at.
	svc1 := NewWorkerService(stubTxManager{}, repo, bus, nil, clk, logger, WorkerConfig{})
	if n, err := svc1.RunEndWithoutThreadTick(ctx); err != nil || n != 1 {
		t.Fatalf("first tick: n=%d err=%v", n, err)
	}
	if repo.endPromptAt[401] == nil || !repo.endPromptAt[401].Equal(t0) {
		t.Fatalf("expected end_prompt_at=%v, got %v", t0, repo.endPromptAt[401])
	}
	if len(repo.sysMessages) != 1 {
		t.Fatalf("expected 1 end_warned message, got %d", len(repo.sysMessages))
	}

	// Simulate server restart with a brand-new WorkerService after 10 minutes (< 30m grace):
	// must NOT re-emit end_warned and must NOT terminate yet.
	clk.now = t0.Add(10 * time.Minute)
	svc2 := NewWorkerService(stubTxManager{}, repo, bus, nil, clk, logger, WorkerConfig{})
	if n, err := svc2.RunEndWithoutThreadTick(ctx); err != nil || n != 0 {
		t.Fatalf("post-restart mid-grace tick: n=%d err=%v", n, err)
	}
	if len(repo.sysMessages) != 1 || len(repo.actions) != 0 {
		t.Fatalf("expected no duplicate warning and no terminate yet; msgs=%d actions=%d", len(repo.sysMessages), len(repo.actions))
	}

	// Session regains an open thread: end_prompt_at must be cleared.
	repo.activeThreadSessionID[401] = true
	clk.now = t0.Add(15 * time.Minute)
	if n, err := svc2.RunEndWithoutThreadTick(ctx); err != nil || n != 0 {
		t.Fatalf("active-thread tick: n=%d err=%v", n, err)
	}
	if repo.endPromptAt[401] != nil {
		t.Fatalf("expected end_prompt_at cleared when session has open thread, got %v", repo.endPromptAt[401])
	}

	// Session becomes threadless again: warns at t0+20m, then terminates at t0+51m with job from spawn action.
	repo.activeThreadSessionID[401] = false
	clk.now = t0.Add(20 * time.Minute)
	if n, err := svc2.RunEndWithoutThreadTick(ctx); err != nil || n != 1 {
		t.Fatalf("re-warn tick: n=%d err=%v", n, err)
	}

	// Restart again right before grace expires, then advance past 30m from t0+20m.
	clk.now = t0.Add(51 * time.Minute)
	svc3 := NewWorkerService(stubTxManager{}, repo, bus, nil, clk, logger, WorkerConfig{})
	if n, err := svc3.RunEndWithoutThreadTick(ctx); err != nil || n != 1 {
		t.Fatalf("grace-elapsed tick: n=%d err=%v", n, err)
	}
	if len(repo.actions) != 1 {
		t.Fatalf("expected 1 terminate action, got %d", len(repo.actions))
	}
	var params map[string]any
	if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
		t.Fatalf("unmarshal terminate params: %v", err)
	}
	if params["mode"] != "launch" || params["job"] != "job-401" || params["launch"] != float64(501) {
		t.Fatalf("expected launch mode with job-401, got %v", params)
	}
}

func TestSweepHandoffs_GentleEndUsesTerminatePayloadBuilder(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 13, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	bus := &recordingEventBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	originTID := int64(95)
	repo := &stubWorkerRepo{
		pendingEnds: []ports.WorkerPendingHandoffEnd{
			{
				ID:              12,
				SessionID:       601,
				AgentID:         41,
				MachineID:       9,
				Adapter:         "claude-code",
				AgentType:       "claude-code",
				SessionKey:      "sk-601",
				Code:            "h601",
				CWD:             "/srv/handoff",
				WaitEndsAt:      now.Add(-10 * time.Minute),
				LaunchedByAgora: true,
				OriginThreadID:  &originTID,
			},
		},
		spawnActions: map[int64]domain.Action{
			601: {
				ID:     701,
				Result: json.RawMessage(`{"job":"job-handoff-601"}`),
			},
		},
	}

	svc := NewWorkerService(stubTxManager{}, repo, bus, nil, clk, logger, DefaultWorkerConfig())
	n, _, err := svc.sweepHandoffs(ctx, now)
	if err != nil || n != 1 {
		t.Fatalf("sweepHandoffs: n=%d err=%v", n, err)
	}
	if len(repo.actions) != 1 {
		t.Fatalf("expected 1 gentle-end terminate action, got %d", len(repo.actions))
	}
	var params map[string]any
	if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
		t.Fatalf("unmarshal gentle-end params: %v", err)
	}
	if params["mode"] != "launch" || params["job"] != "job-handoff-601" || params["handoff_id"] != float64(12) {
		t.Fatalf("expected launch mode with job-handoff-601 and handoff_id=12, got %v", params)
	}
}
