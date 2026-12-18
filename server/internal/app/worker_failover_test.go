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
	kv        map[string][]byte
}

func (e *failoverStubEphemeral) GetKV(_ context.Context, key string) ([]byte, bool, error) {
	v, ok := e.kv[key]
	return v, ok, nil
}

func (e *failoverStubEphemeral) SetKV(_ context.Context, key string, value []byte, _ time.Duration) error {
	if e.kv == nil {
		e.kv = make(map[string][]byte)
	}
	e.kv[key] = value
	return nil
}

// failoverPresences reports the turn state of one session.
func failoverPresences(sessionID int64, inTurn bool) *failoverStubEphemeral {
	return &failoverStubEphemeral{presences: map[int64]ports.SessionPresence{sessionID: {SessionID: sessionID, InTurn: &inTurn}}}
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
	owners         []int64
	autoSwitch     map[int64]bool
	accounts       map[int64][]domain.ToolAccount
	quotas         map[int64][]domain.QuotaWindow
	installations  map[int64][]domain.Installation
	choices        map[int64][]domain.InventoryChoice
	overrides      []domain.UserLevelOverride
	levelChoices   []domain.LevelModelChoice
	launchOutcomes map[int64][]domain.ProviderLaunchOutcome
	recentSwitches map[int64][]domain.RecentCreditSwitch
	pausePosted    map[string]bool
	creditSess     map[int64][]ports.WorkerCreditSession
	held           map[int64]ports.WorkerHeldMessages
	threadless     []ports.WorkerThreadlessSession
	warnedAt       map[int64]*time.Time

	actions        []domain.Action
	handoffs       []domain.Handoff
	sysMsgs        int
	sysMsgContents []string
	laterLaunches  int
	bcMsgs         int
	nextActID      int64
	left           []domain.LeftAccount
	cutCleared     int
}

func (r *failoverStubWorkerRepo) WithAdvisoryLock(ctx context.Context, _ int64, fn func(context.Context) error) (bool, error) {
	return true, fn(ctx)
}
func (r *failoverStubWorkerRepo) ListToolAccountOwners(context.Context) ([]int64, error) {
	return r.owners, nil
}
func (r *failoverStubWorkerRepo) GetOwnerAutoSwitchOnUnavailable(_ context.Context, ownerID int64) (bool, error) {
	return r.autoSwitch[ownerID], nil
}
func (r *failoverStubWorkerRepo) ListRecentProviderLaunchOutcomes(_ context.Context, ownerID int64, _ time.Time) ([]domain.ProviderLaunchOutcome, error) {
	return r.launchOutcomes[ownerID], nil
}
func (r *failoverStubWorkerRepo) ListRecentCreditSwitches(_ context.Context, ownerID int64, _ time.Time) ([]domain.RecentCreditSwitch, error) {
	return r.recentSwitches[ownerID], nil
}
func (r *failoverStubWorkerRepo) CreditPauseNoticeAlreadyPosted(_ context.Context, threadID int64, provider, resetCycle string) (bool, error) {
	if r.pausePosted == nil {
		return false, nil
	}
	return r.pausePosted[provider+":"+resetCycle+":"+string(rune(threadID))], nil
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
func (r *failoverStubWorkerRepo) ListUserLevelOverrides(context.Context, int64) ([]domain.UserLevelOverride, error) {
	return r.overrides, nil
}
func (r *failoverStubWorkerRepo) ListUserLevelModelChoices(context.Context, int64) ([]domain.LevelModelChoice, error) {
	return r.levelChoices, nil
}
func (r *failoverStubWorkerRepo) ListHeldMessages(context.Context, int64, time.Time) (map[int64]ports.WorkerHeldMessages, error) {
	return r.held, nil
}
func (r *failoverStubWorkerRepo) ListOpenCreditSessions(_ context.Context, ownerID int64, _ time.Time) ([]ports.WorkerCreditSession, error) {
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
func (r *failoverStubWorkerRepo) InsertSystemMessage(_ context.Context, _ int64, content, _ string, _ []byte, _, _ *int64, _ time.Time) (int64, bool, error) {
	r.sysMsgs++
	r.sysMsgContents = append(r.sysMsgContents, content)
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
func (r *failoverStubWorkerRepo) CountLaterThreadLaunches(_ context.Context, _, _ int64, _ string, _ time.Time, _ int64) (int, error) {
	return r.laterLaunches, nil
}

func (r *failoverStubWorkerRepo) ListLineageLeftAccounts(context.Context, int64, time.Time) ([]domain.LeftAccount, error) {
	return r.left, nil
}
func (r *failoverStubWorkerRepo) SetSessionTurnWait(_ context.Context, sessionID int64, until time.Time) error {
	for i := range r.creditSess[1] {
		if r.creditSess[1][i].SessionID == sessionID {
			r.creditSess[1][i].TurnWaitUntil = &until
		}
	}
	return nil
}
func (r *failoverStubWorkerRepo) ClearSessionTurnCut(_ context.Context, sessionID int64) error {
	for i := range r.creditSess[1] {
		if r.creditSess[1][i].SessionID == sessionID {
			r.creditSess[1][i].TurnCutAt, r.creditSess[1][i].TurnWaitUntil = nil, nil
		}
	}
	r.cutCleared++
	return nil
}

func (r *failoverStubWorkerRepo) FindSpawnActionForSession(context.Context, int64, int64, string) (domain.Action, error) {
	return domain.Action{}, domain.ErrNotFound
}

// failoverScenario is a session on an exhausted Claude subscription, at rest, with
// a message waiting, while Gemini has room: it must be switched.
// pauseSource makes the session's account a free one paused for reason, with no
// measured window of its own.
func pauseSource(repo *failoverStubWorkerRepo, now time.Time, reason string) {
	acc := &repo.accounts[1][0]
	acc.BillingTier = domain.BillingTierFree
	acc.Capabilities = domain.WriteAccountBackoff(nil, &domain.AccountBackoff{N: 1, Until: now.Add(30 * time.Minute), Reason: reason})
	repo.quotas[1] = repo.quotas[1][1:]
}

func failoverScenario(now time.Time) (*failoverStubWorkerRepo, *failoverStubEphemeral) {
	waiting := now.Add(-time.Minute)
	originTID := int64(42)
	win := func(account int64, util float64) domain.QuotaWindow {
		return domain.QuotaWindow{ToolAccountID: account, WindowName: "5h", Utilization: &util, MeasuredAt: now}
	}
	repo := &failoverStubWorkerRepo{
		owners:     []int64{1},
		autoSwitch: map[int64]bool{1: true},
		accounts: map[int64][]domain.ToolAccount{1: {
			{ID: 1, OwnerUserID: 1, Provider: "anthropic", Type: "subscription", Key: "a1"},
			{ID: 2, OwnerUserID: 1, Provider: "google", Type: "subscription", Key: "g1"},
			{ID: 3, OwnerUserID: 1, Provider: "zai", Type: "subscription", Key: "z1"},
		}},
		quotas: map[int64][]domain.QuotaWindow{1: {win(1, 100), win(2, 20), win(3, 5)}},
		installations: map[int64][]domain.Installation{1: {
			{ID: 10, MachineID: 5, Tool: "gemini", Capabilities: json.RawMessage(`{"state":"confirmed"}`)},
			{ID: 11, MachineID: 5, Tool: "zcode", Capabilities: json.RawMessage(`{"state":"confirmed"}`)},
		}},
		creditSess: map[int64][]ports.WorkerCreditSession{1: {{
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
			WaitingSince:         &waiting,
			WaitingThreadIDs:     []int64{42, 43},
			LaunchedByAgora:      true,
			LaunchOriginThreadID: &originTID,
		}}},
	}
	return repo, failoverPresences(100, false)
}

func TestCreditFailoverRule(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	old, recent, longAgo := now.Add(-2*time.Hour), now.Add(-20*time.Minute), now.Add(-3*time.Hour)
	justNow := now.Add(-30 * time.Second)
	busy := true

	type scenario struct {
		repo *failoverStubWorkerRepo
		eph  *failoverStubEphemeral
	}
	sess := func(sc scenario) *ports.WorkerCreditSession { return &sc.repo.creditSess[1][0] }
	setUtil := func(sc scenario, i int, util float64) { sc.repo.quotas[1][i].Utilization = &util }

	for _, tc := range []struct {
		name       string
		mutate     func(scenario)
		wantTool   string // "": not switched
		wantAlerts int
	}{
		{"all conditions hold", func(scenario) {}, "gemini", 0},
		{"free account paused for quota", func(sc scenario) { pauseSource(sc.repo, now, "usage limit reached") }, "gemini", 0},
		{"free account paused for a gone model", func(sc scenario) { pauseSource(sc.repo, now, "model does not exist (HTTP 404)") }, "", 0},
		{"switch off: told, not switched", func(sc scenario) { sc.repo.autoSwitch[1] = false }, "", 2},
		{"nearly exhausted", func(sc scenario) { setUtil(sc, 0, 99) }, "", 0},
		{"old measure", func(sc scenario) { sc.repo.quotas[1][0].MeasuredAt = old }, "", 0},
		{"no message waiting", func(sc scenario) { sess(sc).WaitingSince = nil }, "", 0},
		{"message left for hours", func(sc scenario) { sess(sc).WaitingSince = &old }, "", 0},
		{"lineage already switched, no account left", func(sc scenario) { sess(sc).CreditSwitchedLineage = true }, "gemini", 0},
		{"already relayed", func(sc scenario) { sess(sc).AlreadyRelayed = true }, "", 2},
		{"breaker tripped by repeated abandons", func(sc scenario) {
			sess(sc).AbandonedAutoCount, sess(sc).LastAbandonedAt = domain.AutoHandoffMaxAbandons, &longAgo
		}, "", 2},
		{"pending terminate", func(sc scenario) { sess(sc).HasPendingTerminate = true }, "", 0},
		{"re-enabled after old abandons", func(sc scenario) { sess(sc).LastAbandonedAt = &longAgo }, "gemini", 0},
		{"recent abandon", func(sc scenario) { sess(sc).LastAbandonedAt = &recent }, "", 2},
		{"another switch just now", func(sc scenario) { sess(sc).LastGlobalAutoAt = &justNow }, "", 0},
		{"target above the limit", func(sc scenario) { setUtil(sc, 1, 71) }, "", 2},
		{"target measure too old", func(sc scenario) { sc.repo.quotas[1][1].MeasuredAt = old }, "", 2},
		{"only a weaker model is free", func(sc scenario) { setUtil(sc, 1, 100) }, "", 2},
		{"basic session goes to a basic model", func(sc scenario) {
			sess(sc).Model = "claude-haiku-5-5"
			setUtil(sc, 1, 71)
		}, "zcode", 0},
		{"level disabled by the owner", func(sc scenario) {
			for _, m := range domain.ShippedModels() {
				if m.Tool == "gemini" {
					sc.repo.overrides = append(sc.repo.overrides, domain.UserLevelOverride{Tool: m.Tool, ModelID: m.ID, Rank: 0})
				}
			}
		}, "", 2},
		{"in the middle of a turn", func(sc scenario) {
			sc.eph.presences[100] = ports.SessionPresence{InTurn: &busy}
		}, "", 0},
		{"turns unknown", func(sc scenario) { delete(sc.eph.presences, 100) }, "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, eph := failoverScenario(now)
			tc.mutate(scenario{repo, eph})
			svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
			if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
				t.Fatalf("RunCreditFailoverTick: %v", err)
			}
			got := ""
			if len(repo.actions) > 0 {
				var params map[string]any
				if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
					t.Fatalf("unmarshal params: %v", err)
				}
				got, _ = params["tool"].(string)
				if params["folder"] != "/srv/repo" {
					t.Errorf("folder = %v, want /srv/repo", params["folder"])
				}
				if _, has := params["repository"]; has {
					t.Errorf("repository must be omitted when folder is set, got %v", params)
				}
				if params[domain.HandoffParamCreditSwitch] != true {
					t.Errorf("the launch must be marked as a credit switch, got %v", params)
				}
			}
			if got != tc.wantTool || len(repo.handoffs) != len(repo.actions) {
				t.Errorf("switched to %q with %d handoffs, want %q", got, len(repo.handoffs), tc.wantTool)
			}
			if repo.sysMsgs != tc.wantAlerts {
				t.Errorf("alerts = %d, want %d", repo.sysMsgs, tc.wantAlerts)
			}
			// Told once: the next tick says nothing more.
			before := repo.sysMsgs
			if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
				t.Fatalf("second RunCreditFailoverTick: %v", err)
			}
			if tc.wantTool == "" && repo.sysMsgs != before {
				t.Errorf("alerts after a second tick = %d, want %d", repo.sysMsgs, before)
			}
		})
	}
}

// #1007: when the requester launched the same work again in the same thread under
// the same role, the failed session is ended, not relayed.
func TestCreditFailoverDuplicateRelaunchEndsSession(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo, eph := failoverScenario(now)
	repo.laterLaunches = 1                   // the requester relaunched the same role in thread 42
	repo.creditSess[1][0].NeverWorked = true // never wrote, never finished a turn
	svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
	if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
		t.Fatalf("RunCreditFailoverTick: %v", err)
	}
	if len(repo.handoffs) != 0 {
		t.Fatalf("a duplicate relaunch was relayed: %d handoffs, want none", len(repo.handoffs))
	}
	if len(repo.actions) != 1 || repo.actions[0].Type != domain.ActionTypeSessionTerminate {
		t.Fatalf("actions = %+v, want one terminate action", repo.actions)
	}
	if repo.actions[0].TargetSessionID == nil || *repo.actions[0].TargetSessionID != 100 {
		t.Errorf("terminate target = %v, want session 100", repo.actions[0].TargetSessionID)
	}
	joined := strings.Join(repo.sysMsgContents, "\n")
	if !strings.Contains(joined, "launched again in thread #42") {
		t.Errorf("no end line in the origin thread, got %q", joined)
	}
	// Without a later launch, the same session is relayed as usual.
	repo2, eph2 := failoverScenario(now)
	svc2 := NewWorkerService(failoverStubTx{}, repo2, nil, eph2, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
	if _, err := svc2.RunCreditFailoverTick(ctx); err != nil {
		t.Fatalf("second RunCreditFailoverTick: %v", err)
	}
	if len(repo2.actions) != 1 || repo2.actions[0].Type != domain.ActionTypeSessionSpawn {
		t.Fatalf("without a duplicate, actions = %+v, want one spawn (relay)", repo2.actions)
	}
	// A session with real work (wrote or finished a turn) is not ended, even
	// with a later launch of the same role.
	repo3, eph3 := failoverScenario(now)
	repo3.laterLaunches = 1
	repo3.creditSess[1][0].NeverWorked = false
	svc3 := NewWorkerService(failoverStubTx{}, repo3, nil, eph3, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
	if _, err := svc3.RunCreditFailoverTick(ctx); err != nil {
		t.Fatalf("third RunCreditFailoverTick: %v", err)
	}
	if len(repo3.actions) != 1 || repo3.actions[0].Type != domain.ActionTypeSessionSpawn {
		t.Fatalf("a worked session must be relayed, not ended: %+v", repo3.actions)
	}
}

// #1007 C: the emergency relay leaves the sessions of a running launch chain
// alone — the chain answers the failure with its own next launch.
func TestCreditFailoverLeavesRunningChainSessionsAlone(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo, eph := failoverScenario(now)
	repo.creditSess[1][0].ChainRunning = true
	svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
	if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
		t.Fatalf("RunCreditFailoverTick: %v", err)
	}
	if len(repo.handoffs) != 0 || len(repo.actions) != 0 {
		t.Fatalf("a running chain's session was relayed or ended: %d handoffs, actions %+v", len(repo.handoffs), repo.actions)
	}
}

// Two nearly exhausted subscriptions and several sessions: the previous rule moved
// them back and forth, each move changing the thresholds of both subscriptions.
func TestCreditFailoverNoBackAndForthNearTheLimit(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := &failoverStubClock{now: start}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo, eph := failoverScenario(start)
	inTurn := false
	base := repo.creditSess[1][0]
	repo.creditSess[1] = nil
	for id := int64(101); id <= 106; id++ {
		s := base
		s.SessionID, s.AgentType, s.Adapter, s.Model = id, "gemini", "gemini", "gemini-4-neon-medium"
		repo.creditSess[1] = append(repo.creditSess[1], s)
		eph.presences[id] = ports.SessionPresence{InTurn: &inTurn}
	}
	svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, clk, logger, DefaultWorkerConfig())
	for minute := 0; minute < 120; minute++ {
		clk.now = start.Add(time.Duration(minute) * time.Minute)
		waiting := clk.now.Add(-time.Minute)
		for i := range repo.creditSess[1] {
			repo.creditSess[1][i].WaitingSince = &waiting
		}
		google, zai := 86.0, 84.0
		for i, util := range []*float64{nil, &google, &zai} {
			repo.quotas[1][i].MeasuredAt = clk.now
			if util != nil {
				repo.quotas[1][i].Utilization = util
			}
		}
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
	}
	if len(repo.actions) != 0 || len(repo.handoffs) != 0 || repo.sysMsgs != 0 {
		t.Fatalf("near the limit: %d switches, %d handoffs, %d alerts; want none", len(repo.actions), len(repo.handoffs), repo.sysMsgs)
	}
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
	inventory     []domain.HandoffThreadInventory
	launched      []domain.HandoffLaunchedSession
	originalRole  string
	originalBrief string
}

func (r *failoverStubRescueRepo) BuildSessionThreadInventory(_ context.Context, _, _ int64, _ time.Time) ([]domain.HandoffThreadInventory, error) {
	return r.inventory, nil
}
func (r *failoverStubRescueRepo) ListAliveSpawnedSessions(_ context.Context, _ int64) ([]domain.HandoffLaunchedSession, error) {
	return r.launched, nil
}
func (r *failoverStubRescueRepo) ResolveHandoffOriginalContext(context.Context, int64) (string, string, error) {
	return r.originalRole, r.originalBrief, nil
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
						WaitingSince:         &recentMsg,
						LaunchBrief:          "Implement failover rescue context.",
						LaunchedByAgora:      true,
						LaunchOriginThreadID: &originTID,
						WaitingThreadIDs:     []int64{originTID},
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
				Attachments:    []domain.HandoffAttachment{{ID: 55, Name: "schema.sql", ContentType: "text/plain", SizeBytes: 1024}},
			},
		},
	}

	svc := NewWorkerService(failoverStubTx{}, repo, nil, failoverPresences(401, false), clk, logger, DefaultWorkerConfig())
	effects, err := svc.RunCreditFailoverTick(ctx)
	if err != nil {
		t.Fatalf("RunCreditFailoverTick: %v", err)
	}
	if effects != 1 {
		t.Fatalf("expected 1 failover launch effect, got %d", effects)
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
		"⚠️ EMERGENCY RELAUNCH — there was a cut-off (subscription credit exhausted)",
		"Cause: subscription credit exhausted.",
		"Odea did not summarize or guess what happened before.",
		"## Original role (verbatim)",
		"backend worker",
		"## Original brief (verbatim)",
		"Implement failover rescue context.",
		"## Fetch your context from Odea",
	} {
		if !strings.Contains(instr, want) {
			t.Errorf("rescue instruction missing %q\nfull instruction:\n%s", want, instr)
		}
	}
}

// A suspension switches a session when a message reaches it, whatever the quota
// setting; one made before that rule switches nothing.
func TestSuspendedSubscriptionSwitchesSessions(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	suspendedAt, before := now.Add(-3*time.Hour), now.Add(-4*time.Hour)

	for _, tc := range []struct {
		name       string
		mutate     func(*failoverStubWorkerRepo)
		wantSwitch bool
		wantAlerts int
	}{
		{"message held", func(*failoverStubWorkerRepo) {}, true, 0},
		{"lineage already switched", func(r *failoverStubWorkerRepo) { r.creditSess[1][0].CreditSwitchedLineage = true }, true, 0},
		{"suspended before the rule", func(r *failoverStubWorkerRepo) { r.accounts[1][0].SwitchesSessionsSince = nil }, false, 0},
		{"resumed", func(r *failoverStubWorkerRepo) {
			r.accounts[1][0].Suspended, r.accounts[1][0].SwitchesSessionsSince = false, nil
		}, false, 0},
		// A suspension moves the session as soon as its turn ends: nothing needs to wait.
		{"nothing received", func(r *failoverStubWorkerRepo) { r.held = nil }, true, 0},
		{"message older than the suspension", func(r *failoverStubWorkerRepo) { r.held[100] = ports.WorkerHeldMessages{Since: before} }, true, 0},
		{"target at 95% week still picked on suspension", func(r *failoverStubWorkerRepo) {
			u5h, uWeek := 3.0, 95.0
			r.quotas[1] = []domain.QuotaWindow{
				r.quotas[1][0],
				{ToolAccountID: 2, WindowName: "5h", Utilization: &u5h, MeasuredAt: now},
				{ToolAccountID: 2, WindowName: "week", Utilization: &uWeek, MeasuredAt: now},
			}
		}, true, 0},
		{"nowhere to go", func(r *failoverStubWorkerRepo) {
			full := 100.0
			r.quotas[1][1].Utilization = &full
		}, false, 1},
		{"no measure at all", func(r *failoverStubWorkerRepo) { r.quotas[1] = nil }, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, eph := failoverScenario(now)
			repo.autoSwitch[1] = false
			repo.accounts[1][0].Suspended = true
			repo.accounts[1][0].SwitchesSessionsSince = &suspendedAt
			used, heldSince := 10.0, now.Add(-2*time.Hour)
			repo.quotas[1][0].Utilization = &used
			repo.held = map[int64]ports.WorkerHeldMessages{100: {Since: heldSince, ThreadIDs: []int64{42}}}
			tc.mutate(repo)
			svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
			if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
				t.Fatalf("RunCreditFailoverTick: %v", err)
			}
			if got := len(repo.actions) == 1 && len(repo.handoffs) == 1; got != tc.wantSwitch {
				t.Errorf("switched = %v (%d actions), want %v", got, len(repo.actions), tc.wantSwitch)
			}
			if tc.wantSwitch {
				return
			}
			// The thread says it once.
			if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
				t.Fatalf("second RunCreditFailoverTick: %v", err)
			}
			if repo.sysMsgs != tc.wantAlerts {
				t.Errorf("alerts = %d, want %d", repo.sysMsgs, tc.wantAlerts)
			}
		})
	}
}

// Repeated launch failures on a provider trigger an automatic emergency handoff
// when auto_switch_on_unavailable is enabled, respecting the #342 breaker and
// never selecting another provider that is also failing launches.
func TestRepeatedLaunchFailuresSwitchSessions(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	threeFailures := func(prov string) []domain.ProviderLaunchOutcome {
		return []domain.ProviderLaunchOutcome{
			{Provider: prov, Succeeded: false, FinishedAt: now.Add(-20 * time.Minute)},
			{Provider: prov, Succeeded: false, FinishedAt: now.Add(-10 * time.Minute)},
			{Provider: prov, Succeeded: false, FinishedAt: now.Add(-5 * time.Minute)},
		}
	}

	for _, tc := range []struct {
		name       string
		mutate     func(*failoverStubWorkerRepo)
		wantSwitch bool
	}{
		{"setting on switches to healthy target", func(*failoverStubWorkerRepo) {}, true},
		{"target at 85% week picked", func(r *failoverStubWorkerRepo) {
			u5h, uWeek := 3.0, 85.0
			r.quotas[1] = []domain.QuotaWindow{
				r.quotas[1][0],
				{ToolAccountID: 2, WindowName: "5h", Utilization: &u5h, MeasuredAt: now},
				{ToolAccountID: 2, WindowName: "week", Utilization: &uWeek, MeasuredAt: now},
			}
		}, true},
		{"target at 95% week rejected by anti-cascade margin", func(r *failoverStubWorkerRepo) {
			u5h, uWeek := 3.0, 95.0
			r.quotas[1] = []domain.QuotaWindow{
				r.quotas[1][0],
				{ToolAccountID: 2, WindowName: "5h", Utilization: &u5h, MeasuredAt: now},
				{ToolAccountID: 2, WindowName: "week", Utilization: &uWeek, MeasuredAt: now},
			}
		}, false},
		{"setting off stays put without alert", func(r *failoverStubWorkerRepo) { r.autoSwitch[1] = false }, false},
		{"breaker tripped after two abandons", func(r *failoverStubWorkerRepo) {
			old := now.Add(-2 * time.Hour)
			r.creditSess[1][0].AbandonedAutoCount = domain.AutoHandoffMaxAbandons
			r.creditSess[1][0].LastAbandonedAt = &old
		}, false},
		{"target provider also failing launches is skipped", func(r *failoverStubWorkerRepo) {
			r.launchOutcomes[1] = append(r.launchOutcomes[1], threeFailures("google")...)
		}, false},
		{"no waiting message does not switch", func(r *failoverStubWorkerRepo) { r.creditSess[1][0].WaitingSince = nil }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, eph := failoverScenario(now)
			used := 10.0
			repo.quotas[1][0].Utilization = &used // Anthropic not exhausted; only failing launches.
			repo.launchOutcomes = map[int64][]domain.ProviderLaunchOutcome{1: threeFailures("anthropic")}
			tc.mutate(repo)
			svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
			if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
				t.Fatalf("RunCreditFailoverTick: %v", err)
			}
			if got := len(repo.actions) == 1 && len(repo.handoffs) == 1; got != tc.wantSwitch {
				t.Errorf("switched = %v (%d actions), want %v", got, len(repo.actions), tc.wantSwitch)
			}
			// Launch-failure unavailability never posts a credit-exhausted alert.
			if repo.sysMsgs != 0 {
				t.Errorf("alerts = %d, want 0", repo.sysMsgs)
			}
			if tc.wantSwitch {
				var params map[string]any
				if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
					t.Fatalf("unmarshal spawn params: %v", err)
				}
				if params["unavailable_cause"] != string(domain.UnavailableCauseLaunchFailures) {
					t.Errorf("unavailable_cause = %v, want %q", params["unavailable_cause"], domain.UnavailableCauseLaunchFailures)
				}
				instr, _ := params["instruction"].(string)
				if !strings.Contains(instr, "Cause: repeated launch failures.") {
					t.Errorf("instruction missing repeated launch failures cause:\n%s", instr)
				}
			}
		})
	}
}

type failoverStubBus struct {
	events []ports.Event
}

func (b *failoverStubBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	ev.Channel = channel
	b.events = append(b.events, ev)
	return nil
}

func (b *failoverStubBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, nil
}

func TestCreditFailoverTargetCooldownAndResetWake(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("cooled-down target pauses session instead of cascading", func(t *testing.T) {
		repo, eph := failoverScenario(now)
		// Google received a switch 2m ago and its last measure was 3m ago (pre-switch).
		repo.quotas[1][1].MeasuredAt = now.Add(-3 * time.Minute)
		repo.recentSwitches = map[int64][]domain.RecentCreditSwitch{
			1: {{TargetProvider: "google", SwitchedAt: now.Add(-2 * time.Minute)}},
		}
		svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		if len(repo.actions) != 0 || len(repo.handoffs) != 0 {
			t.Fatalf("expected 0 switches while target is in cooldown, got %d actions / %d handoffs", len(repo.actions), len(repo.handoffs))
		}
		if repo.sysMsgs != len(repo.creditSess[1][0].WaitingThreadIDs) {
			t.Fatalf("expected %d pause system messages (1 per waiting thread), got %d", len(repo.creditSess[1][0].WaitingThreadIDs), repo.sysMsgs)
		}
	})

	t.Run("resets_at + 30s wakes machine delivery channel once", func(t *testing.T) {
		repo, eph := failoverScenario(now)
		bus := &failoverStubBus{}
		resetAt := now.Add(10 * time.Minute)
		u100 := 100.0
		repo.autoSwitch[1] = false
		repo.quotas[1][0].Utilization = &u100
		repo.quotas[1][0].MeasuredAt = now
		repo.quotas[1][0].ResetsAt = &resetAt

		clk := &failoverStubClock{now: resetAt.Add(10 * time.Second)}
		svc := NewWorkerService(failoverStubTx{}, repo, bus, eph, clk, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick (+10s): %v", err)
		}
		if len(bus.events) != 0 {
			t.Fatalf("expected 0 wake events at resets_at+10s, got %d", len(bus.events))
		}

		clk.now = resetAt.Add(30 * time.Second)
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick (+30s): %v", err)
		}
		if len(bus.events) != 1 || bus.events[0].Channel != machineDeliveryChannel(5) || bus.events[0].Type != "credit.resumed" {
			t.Fatalf("events at resets_at+30s = %+v, want 1 credit.resumed on %s", bus.events, machineDeliveryChannel(5))
		}

		// Second tick for the same reset cycle must not duplicate the wake.
		clk.now = resetAt.Add(45 * time.Second)
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick (+45s): %v", err)
		}
		if len(bus.events) != 1 {
			t.Fatalf("expected deduplicated wake (still 1 event), got %d", len(bus.events))
		}
	})
}
