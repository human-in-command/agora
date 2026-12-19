package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

type lot1aOrchRepo struct {
	ports.OrchestrationRepository

	installations []domain.Installation
	choices       []domain.InventoryChoice
	toolAccounts  []domain.ToolAccount
	quotas        []domain.QuotaWindow
	liaisonIDs    map[int64]bool
	postedThreads []int64
	lineages      map[int64][]int64
	termStates    map[int64]domain.SessionTerminationState
	spawnActions  map[int64]domain.Action
	// aliveChainLaunch, when set, is the alive chain launch FindAliveChainLaunch
	// returns (#1007 C tests).
	aliveChainLaunch *domain.Action
	handoffs         map[int64]domain.Handoff
	autoCfg          domain.UserAutoSuccessorConfig
	autoGuard        domain.AutoHandoffGuard

	createdActions  []domain.Action
	removedSessions []int64
	nextActionID    int64
	nextHandoffID   int64
}

var _ ports.OrchestrationAuthzRepository = (*lot1aOrchRepo)(nil)

func (r *lot1aOrchRepo) ListInstallationsByMachine(_ context.Context, _ int64) ([]domain.Installation, error) {
	return r.installations, nil
}

func (r *lot1aOrchRepo) ListInventoryChoicesByMachine(_ context.Context, _ int64) ([]domain.InventoryChoice, error) {
	return r.choices, nil
}

func (r *lot1aOrchRepo) ListToolAccountsByOwner(_ context.Context, _ int64) ([]domain.ToolAccount, error) {
	return r.toolAccounts, nil
}

func (r *lot1aOrchRepo) ListQuotasByOwner(_ context.Context, _ int64) ([]domain.QuotaWindow, error) {
	return r.quotas, nil
}

func (r *lot1aOrchRepo) FindInstallationByMachineAndTool(_ context.Context, _ int64, tool string) (domain.Installation, error) {
	for _, inst := range r.installations {
		if inst.Tool == tool {
			return inst, nil
		}
	}
	return domain.Installation{}, domain.ErrNotFound
}

func (r *lot1aOrchRepo) UpsertInstallation(_ context.Context, inst domain.Installation) (domain.Installation, error) {
	if inst.ID == 0 {
		inst.ID = 900
	}
	return inst, nil
}

func (r *lot1aOrchRepo) CreateAction(_ context.Context, a domain.Action) (domain.Action, error) {
	r.nextActionID++
	if a.ID == 0 {
		a.ID = r.nextActionID
	}
	r.createdActions = append(r.createdActions, a)
	return a, nil
}

func (r *lot1aOrchRepo) PostLaunchBriefMessage(_ context.Context, _, _ int64, _ domain.Actor, _, _ string, _ time.Time) (int64, error) {
	return 0, nil
}

func (r *lot1aOrchRepo) PostThreadSystemMessage(_ context.Context, threadID int64, _, _ string, _ []byte, _ time.Time) (int64, error) {
	r.postedThreads = append(r.postedThreads, threadID)
	return 0, nil
}

func (r *lot1aOrchRepo) FindSpawnActionForSession(_ context.Context, sessionID, _ int64, _ string) (domain.Action, error) {
	if act, ok := r.spawnActions[sessionID]; ok {
		return act, nil
	}
	return domain.Action{}, domain.ErrNotFound
}

func (r *lot1aOrchRepo) CreateHandoff(_ context.Context, h domain.Handoff) (domain.Handoff, error) {
	r.nextHandoffID++
	h.ID = r.nextHandoffID
	if r.handoffs == nil {
		r.handoffs = make(map[int64]domain.Handoff)
	}
	r.handoffs[h.SessionID] = h
	return h, nil
}

func (r *lot1aOrchRepo) InsertSessionBreadcrumb(_ context.Context, _ int64, _ *int64, _, _ string, _ time.Time) (int64, error) {
	return 1, nil
}

func (r *lot1aOrchRepo) GetActiveHandoffBySession(_ context.Context, sessionID int64) (domain.Handoff, error) {
	if h, ok := r.handoffs[sessionID]; ok {
		return h, nil
	}
	return domain.Handoff{}, domain.ErrNotFound
}

func (r *lot1aOrchRepo) UpdateHandoffNoteAndLaunch(_ context.Context, handoffID int64, note string, actionID int64, now time.Time) (domain.Handoff, error) {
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

func (r *lot1aOrchRepo) GetUserAutoSuccessorConfig(_ context.Context, _ int64) (domain.UserAutoSuccessorConfig, error) {
	return r.autoCfg, nil
}

func (r *lot1aOrchRepo) UpsertSessionMetrics(_ context.Context, _ domain.SessionMetricRecord) error {
	return nil
}

func (r *lot1aOrchRepo) GetSessionAutoHandoffGuard(_ context.Context, _ int64) (domain.AutoHandoffGuard, error) {
	return r.autoGuard, nil
}

func (r *lot1aOrchRepo) CreateTurnWait(_ context.Context, sessionID, threadID, lineID int64, messageIDs []int64, since, now time.Time) (domain.TurnWait, error) {
	return domain.TurnWait{SessionID: sessionID, ThreadID: threadID, LineID: lineID, MessageIDs: messageIDs, Since: since, CreatedAt: now}, nil
}

func (r *lot1aOrchRepo) IsLiaisonSession(_ context.Context, sessionID int64) (bool, error) {
	return r.liaisonIDs[sessionID], nil
}

func (r *lot1aOrchRepo) TakesPartInTeamThread(_ context.Context, _ int64) (bool, error) {
	return false, nil
}

func (r *lot1aOrchRepo) GetSessionLineage(_ context.Context, sessionID int64) ([]int64, error) {
	if lin, ok := r.lineages[sessionID]; ok {
		return lin, nil
	}
	return []int64{sessionID}, nil
}

func (r *lot1aOrchRepo) GetSessionTerminationState(_ context.Context, sessionID int64) (domain.SessionTerminationState, error) {
	if st, ok := r.termStates[sessionID]; ok {
		return st, nil
	}
	return domain.SessionTerminationState{}, domain.ErrNotFound
}

func (r *lot1aOrchRepo) RemoveSessionFromOpenThreads(_ context.Context, sessionID int64) error {
	r.removedSessions = append(r.removedSessions, sessionID)
	return nil
}

type lot1aMachineRepo struct {
	ports.MachineRepository
	machines map[string]domain.Machine
}

func (r *lot1aMachineRepo) GetMachineByOwnerAndName(_ context.Context, _ int64, name string) (domain.Machine, error) {
	if m, ok := r.machines[name]; ok {
		return m, nil
	}
	return domain.Machine{}, domain.ErrNotFound
}

type lot1aMsgRepo struct {
	ports.MessagingRepository
	threads      map[int64]domain.Thread
	messages     map[int64]domain.Message
	participants map[[3]int64]bool
	teamMembers  map[int64]bool
	nextMsgID    int64
}

func (r *lot1aMsgRepo) GetThread(_ context.Context, threadID int64) (domain.Thread, error) {
	if th, ok := r.threads[threadID]; ok {
		return th, nil
	}
	return domain.Thread{}, domain.ErrNotFound
}

func (r *lot1aMsgRepo) IsTeamMember(_ context.Context, _, userID int64) (bool, error) {
	return r.teamMembers[userID], nil
}

func (r *lot1aMsgRepo) ListThreads(_ context.Context, _ domain.ThreadFilter) ([]domain.Thread, int, error) {
	return nil, 0, nil
}

func (r *lot1aMsgRepo) GetMessage(_ context.Context, msgID int64) (domain.Message, error) {
	if m, ok := r.messages[msgID]; ok {
		return m, nil
	}
	return domain.Message{}, domain.ErrNotFound
}

func (r *lot1aMsgRepo) FindParticipant(_ context.Context, threadID, agentID int64, sessionID *int64) (domain.ThreadParticipant, bool, error) {
	sid := int64(0)
	if sessionID != nil {
		sid = *sessionID
	}
	if r.participants[[3]int64{threadID, agentID, sid}] {
		return domain.ThreadParticipant{ThreadID: threadID, AgentID: agentID, SessionID: sessionID}, true, nil
	}
	return domain.ThreadParticipant{}, false, nil
}

func (r *lot1aMsgRepo) CreateMessage(_ context.Context, m domain.Message) (domain.Message, error) {
	r.nextMsgID++
	m.ID = r.nextMsgID
	return m, nil
}

type lot1aSessionRepo struct {
	ports.SessionRepository
	sessions map[int64]domain.SessionDetail
	closed   map[int64]apiv3.SessionEndReason
}

func (r *lot1aSessionRepo) GetSessionByID(_ context.Context, id int64) (domain.SessionDetail, error) {
	if s, ok := r.sessions[id]; ok {
		return s, nil
	}
	return domain.SessionDetail{}, domain.ErrNotFound
}

func (r *lot1aSessionRepo) CloseSession(_ context.Context, id int64, reason apiv3.SessionEndReason, now time.Time) (domain.SessionDetail, error) {
	if r.closed == nil {
		r.closed = make(map[int64]apiv3.SessionEndReason)
	}
	r.closed[id] = reason
	s := r.sessions[id]
	s.EndedAt = &now
	s.EndReason = reason
	r.sessions[id] = s
	return s, nil
}

func assertRefusal(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected refusal %d/%s, got nil", wantStatus, wantCode)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal (%d/%s), got %T: %v", wantStatus, wantCode, err, err)
	}
	if ref.HTTPStatus() != wantStatus || ref.Code != wantCode {
		t.Fatalf("got refusal %d/%s (%s), want %d/%s", ref.HTTPStatus(), ref.Code, ref.Why, wantStatus, wantCode)
	}
}

func TestZDRLaunchHandoffDepositMetricsAndFailover(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	bus := &recordingEventBus{}

	repoCaps := []byte(`{"repositories":[
		{"name":"private-app","path":"/home/dev/private-app"},
		{"name":"public-oss","path":"/home/dev/public-oss"}
	]}`)

	baseRepo := &lot1aOrchRepo{
		installations: []domain.Installation{
			{ID: 1, MachineID: 10, MachineName: "devbox", Tool: "codex", Capabilities: repoCaps},
			{ID: 2, MachineID: 10, MachineName: "devbox", Tool: "claude-code", Capabilities: repoCaps},
		},
		choices: []domain.InventoryChoice{
			{MachineID: 10, Kind: "repository", Key: "/home/dev/private-app", State: "confirmed"},
			{MachineID: 10, Kind: "repository", Key: "/home/dev/public-oss", State: "confirmed"},
		},
		toolAccounts: []domain.ToolAccount{
			{ID: 1, OwnerUserID: 1, Provider: "anthropic", ZDR: domain.ZDRMarkYes},
		},
		autoCfg: domain.UserAutoSuccessorConfig{Enabled: true, Threshold: 100000},
		autoGuard: domain.AutoHandoffGuard{
			LaunchedByAgora: true,
		},
	}
	orchRepo := &markedOrchRepo{
		lot1aOrchRepo: baseRepo,
		projects: []domain.ProjectIndexRepo{
			{ID: 1, CanonicalKey: "private-app", DisplayName: "private-app", ClientZDR: true},
			{ID: 2, CanonicalKey: "public-oss", DisplayName: "public-oss", ClientZDR: false},
		},
		sessionCWDs: map[int64]string{
			301: "/home/dev/private-app",
			302: "/home/dev/public-oss",
		},
	}
	machRepo := &lot1aMachineRepo{
		machines: map[string]domain.Machine{
			"devbox": {ID: 10, OwnerUserID: 1, Name: "devbox"},
		},
	}
	sessRepo := &lot1aSessionRepo{
		sessions: map[int64]domain.SessionDetail{
			301: {
				Session: domain.Session{
					ID:         301,
					AgentID:    11,
					Code:       "s301x",
					Adapter:    "codex",
					CWD:        "/home/dev/private-app",
					LastSeenAt: now,
				},
				AgentName:   "codex-priv",
				AgentType:   "codex",
				Repo:        "private-app",
				MachineID:   10,
				MachineName: "devbox",
				OwnerUserID: 1,
			},
			302: {
				Session: domain.Session{
					ID:         302,
					AgentID:    12,
					Code:       "s302x",
					Adapter:    "codex",
					CWD:        "/home/dev/public-oss",
					LastSeenAt: now,
				},
				AgentName:   "codex-pub",
				AgentType:   "codex",
				Repo:        "public-oss",
				MachineID:   10,
				MachineName: "devbox",
				OwnerUserID: 1,
			},
		},
	}

	svc := NewOrchestrationService(stubTxManager{}, orchRepo, machRepo, sessRepo, nil, bus, clk)
	op := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}

	// 1a. LaunchSession: codex (unmarked) on private-app (client_zdr=true) refused 409 client_zdr_required.
	_, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox",
		Tool:    "codex",
		Repo:    "private-app",
		Role:    "worker",
	})
	assertRefusal(t, err, 409, domain.CodeClientZDRRequired)

	// 1a. LaunchSession: codex on public-oss (client_zdr=false) allowed.
	res, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox",
		Tool:    "codex",
		Repo:    "public-oss",
		Role:    "worker",
	})
	if err != nil || res.ChosenTool != "codex" {
		t.Fatalf("LaunchSession codex on public-oss: res=%+v err=%v", res, err)
	}

	// 1a. LaunchSession: claude-code (ZDR-marked) on private-app allowed.
	res, err = svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox",
		Tool:    "claude-code",
		Repo:    "private-app",
		Role:    "worker",
	})
	if err != nil || res.ChosenTool != "claude-code" {
		t.Fatalf("LaunchSession claude-code on private-app: res=%+v err=%v", res, err)
	}

	// 1b. arbitrateForRank: when ClientZDR is true, picks ZDR-marked claude-code, never unmarked codex.
	choice, err := svc.arbitrateForRank(ctx, 1, domain.StandardRank, baseRepo.installations, domain.ProjectMarks{ClientZDR: true}, "spawn", nil)
	if err != nil || choice == nil || choice.Model.Account != "anthropic" {
		t.Fatalf("arbitrateForRank(ClientZDR=true) = (%+v, %v), want anthropic ZDR model", choice, err)
	}

	// 1c. RequestHandoff: non-ZDR session on private-app refused 409 client_zdr_required.
	_, err = svc.RequestHandoff(ctx, op, 301, RequestHandoffInput{Reason: "context full"})
	assertRefusal(t, err, 409, domain.CodeClientZDRRequired)

	// A level with an explicit model is refused before anything else (#125).
	_, err = svc.RequestHandoff(ctx, op, 301, RequestHandoffInput{Model: "claude-sonnet-5-5", Level: "advanced", Reason: "relay"})
	assertRefusal(t, err, 422, apiv3.CodeInvalidField)

	// 1c. RequestHandoff: overriding to claude-code on private-app allowed.
	if _, err := svc.RequestHandoff(ctx, op, 301, RequestHandoffInput{Tool: "claude-code", Reason: "switch to ZDR"}); err != nil {
		t.Fatalf("RequestHandoff to claude-code failed: %v", err)
	}

	// 1d. DepositHandoffNote: create handoff for public-oss codex, then enable ClientZDR -> deposit fails 409 client_zdr_required.
	if _, err := svc.RequestHandoff(ctx, op, 302, RequestHandoffInput{Tool: "codex", Reason: "handoff"}); err != nil {
		t.Fatalf("RequestHandoff codex on public-oss failed: %v", err)
	}
	orchRepo.projects[1].ClientZDR = true
	_, _, err = svc.DepositHandoffNote(ctx, op, 302, "continue work")
	assertRefusal(t, err, 409, domain.CodeClientZDRRequired)
	orchRepo.projects[1].ClientZDR = false

	// The owner's approval of the project is read for launches and handoffs, with any tool.
	baseRepo.choices = []domain.InventoryChoice{
		{MachineID: 10, Kind: "repository", Key: "/home/dev/private-app", State: "confirmed"},
		{MachineID: 10, Kind: "repository", Key: "/home/dev/public-oss", State: "excluded"},
	}
	for _, tool := range []string{"codex", "claude-code"} {
		_, err = svc.LaunchSession(ctx, op, LaunchSessionInput{Machine: "devbox", Tool: tool, Repo: "public-oss", Role: "worker"})
		assertRefusal(t, err, 409, apiv3.CodeRepositoryNeedsApproval)
	}
	_, _, err = svc.DepositHandoffNote(ctx, op, 302, "continue work")
	assertRefusal(t, err, 409, apiv3.CodeRepositoryNeedsApproval)
	_, err = svc.RequestHandoff(ctx, op, 302, RequestHandoffInput{Tool: "codex", Reason: "handoff"})
	assertRefusal(t, err, 409, apiv3.CodeRepositoryNeedsApproval)

	// Approved again -> DepositHandoffNote succeeds.
	baseRepo.choices = []domain.InventoryChoice{
		{MachineID: 10, Kind: "repository", Key: "/home/dev/private-app", State: "confirmed"},
		{MachineID: 10, Kind: "repository", Key: "/home/dev/public-oss", State: "confirmed"},
	}
	if _, _, err := svc.DepositHandoffNote(ctx, op, 302, "continue work"); err != nil {
		t.Fatalf("DepositHandoffNote after approval failed: %v", err)
	}

	// 1e. PutConnectorSessionMetrics: when only non-ZDR tool is installed on a ClientZDR repo,
	// auto-handoff is suppressed while the metric is still recorded.
	delete(baseRepo.handoffs, 301)
	baseRepo.installations = []domain.Installation{
		{ID: 1, MachineID: 10, MachineName: "devbox", Tool: "codex", Capabilities: repoCaps},
	}
	machActor := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "devbox"}
	highCtx := 150000
	inTurnFalse := false
	acks, err := svc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: 301, Tool: "codex", ContextUsed: &highCtx, InTurn: &inTurnFalse, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics: %v", err)
	}
	if len(acks) != 1 || !acks[0].Taken || acks[0].AutoHandoffTriggered {
		t.Fatalf("expected metric taken without auto-handoff on ZDR-blocked session, got %+v", acks)
	}

	// 1f. pickFailoverTarget: excludes unmarked provider when ClientZDR=true, allows when ClientZDR=false.
	customCatalog := []domain.AvailableModel{
		{ID: "gpt-5.3-codex", Rank: domain.StandardRank, Account: "openai", Tool: "codex"},
	}
	arb := domain.NewDefaultArbiter()
	insts := []domain.Installation{{ID: 1, MachineID: 10, Tool: "codex"}}
	used := 10.0
	windows := map[string][]domain.QuotaWindow{"openai": {{WindowName: "5h", Utilization: &used, MeasuredAt: now}}}
	pick := func(clientZDR bool) *domain.Installation {
		p := domain.ProjectMarks{ClientZDR: clientZDR}
		usable := domain.InstallationsForProject(insts, nil, p)
		inst, _ := pickFailoverTarget(arb.ForProject(p, nil), customCatalog, nil, windows, nil, usable, nil, 10, "anthropic", "claude-code", domain.StandardRank, domain.UnavailableCauseExhausted, nil, now)
		return inst
	}
	if inst := pick(true); inst != nil {
		t.Fatalf("expected nil failover target when ClientZDR=true and only unmarked tool available, got %v", inst)
	}
	if inst := pick(false); inst == nil || inst.Tool != "codex" {
		t.Fatalf("expected codex failover target when ClientZDR=false, got %v", inst)
	}
}

// zdrUnreadableChoicesRepo overrides the inventory choices read with a failure.
type zdrUnreadableChoicesRepo struct {
	*lot1aOrchRepo
}

func (r *zdrUnreadableChoicesRepo) ListInventoryChoicesByMachine(_ context.Context, _ int64) ([]domain.InventoryChoice, error) {
	return nil, errors.New("inventory choices unreadable")
}

// A guard read that fails refuses the launch and the relay.
func TestZDRGuardReadFailureRefuses(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	bus := &recordingEventBus{}

	repoCaps := []byte(`{"repositories":[
		{"name":"private-app","path":"/home/dev/private-app"},
		{"name":"public-oss","path":"/home/dev/public-oss"}
	]}`)

	repo := &zdrUnreadableChoicesRepo{lot1aOrchRepo: &lot1aOrchRepo{
		installations: []domain.Installation{
			{ID: 1, MachineID: 10, MachineName: "devbox", Tool: "codex", Capabilities: repoCaps},
			{ID: 2, MachineID: 10, MachineName: "devbox", Tool: "claude-code", Capabilities: repoCaps},
		},
		choices: []domain.InventoryChoice{
			{MachineID: 10, Kind: "repository", Key: "/home/dev/private-app", State: "confirmed"},
			{MachineID: 10, Kind: "repository", Key: "/home/dev/public-oss", State: "confirmed"},
		},
		autoCfg:   domain.UserAutoSuccessorConfig{Enabled: true, Threshold: 100000},
		autoGuard: domain.AutoHandoffGuard{LaunchedByAgora: true},
	}}
	machRepo := &lot1aMachineRepo{
		machines: map[string]domain.Machine{
			"devbox": {ID: 10, OwnerUserID: 1, Name: "devbox"},
		},
	}
	sessRepo := &lot1aSessionRepo{
		sessions: map[int64]domain.SessionDetail{
			301: {
				Session: domain.Session{
					ID: 301, AgentID: 11, Code: "s301x", Adapter: "codex",
					CWD: "/home/dev/private-app", LastSeenAt: now,
				},
				AgentName: "codex-priv", AgentType: "codex",
				Repo: "private-app", MachineID: 10, MachineName: "devbox", OwnerUserID: 1,
			},
			302: {
				Session: domain.Session{
					ID: 302, AgentID: 12, Code: "s302x", Adapter: "codex",
					CWD: "/home/dev/public-oss", LastSeenAt: now,
				},
				AgentName: "codex-pub", AgentType: "codex",
				Repo: "public-oss", MachineID: 10, MachineName: "devbox", OwnerUserID: 1,
			},
		},
	}

	svc := NewOrchestrationService(stubTxManager{}, repo, machRepo, sessRepo, nil, bus, clk)
	op := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}

	// LaunchSession refuses with a plain error and creates nothing.
	_, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox",
		Tool:    "codex",
		Repo:    "public-oss",
		Role:    "worker",
	})
	if err == nil {
		t.Fatalf("expected a refused launch when inventory choices are unreadable")
	}
	var ref *domain.Refusal
	if errors.As(err, &ref) {
		t.Fatalf("expected an infrastructure error, got refusal %s: %s", ref.Code, ref.Why)
	}
	if len(repo.createdActions) != 0 {
		t.Fatalf("a refused launch created actions: %+v", repo.createdActions)
	}

	// RequestHandoff refuses before creating the handoff record.
	_, err = svc.RequestHandoff(ctx, op, 301, RequestHandoffInput{Tool: "codex", Reason: "context full"})
	if err == nil {
		t.Fatalf("expected a refused handoff when inventory choices are unreadable")
	}
	if errors.As(err, &ref) {
		t.Fatalf("expected an infrastructure error, got refusal %s: %s", ref.Code, ref.Why)
	}
	if len(repo.handoffs) != 0 {
		t.Fatalf("a refused handoff created handoff records: %+v", repo.handoffs)
	}

	// DepositHandoffNote refuses on an existing note-state handoff and leaves it in place.
	handoffParams, _ := json.Marshal(map[string]any{"tool": "codex"})
	repo.handoffs = map[int64]domain.Handoff{
		302: {ID: 7, SessionID: 302, State: domain.HandoffStateNote, Parameters: handoffParams, TriggerKind: "manual"},
	}
	_, _, err = svc.DepositHandoffNote(ctx, op, 302, "continue work")
	if err == nil {
		t.Fatalf("expected a refused deposit when inventory choices are unreadable")
	}
	if errors.As(err, &ref) {
		t.Fatalf("expected an infrastructure error, got refusal %s: %s", ref.Code, ref.Why)
	}
	if repo.handoffs[302].State != domain.HandoffStateNote || repo.handoffs[302].ActionID != nil {
		t.Fatalf("a refused deposit still launched the handoff: %+v", repo.handoffs[302])
	}

	// The automatic relay is suppressed while the metric is still taken.
	machActor := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "devbox"}
	highCtx := 150000
	inTurnFalse := false
	acks, err := svc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: 301, Tool: "codex", ContextUsed: &highCtx, InTurn: &inTurnFalse, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics: %v", err)
	}
	if len(acks) != 1 || !acks[0].Taken || acks[0].AutoHandoffTriggered {
		t.Fatalf("expected metric taken without auto-handoff when choices are unreadable, got %+v", acks)
	}
	if _, relayed := repo.handoffs[301]; relayed {
		t.Fatalf("an automatic handoff was created despite the unreadable guard: %+v", repo.handoffs[301])
	}
}

func TestLaunchAuthZGuards(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	bus := &recordingEventBus{}

	teamID := int64(42)
	msgRepo := &lot1aMsgRepo{
		threads: map[int64]domain.Thread{
			10: {ID: 10, State: domain.ThreadStateOpen, Scope: domain.ThreadScopePersonal},
			11: {ID: 11, State: domain.ThreadStateArchived, Scope: domain.ThreadScopePersonal},
			12: {ID: 12, State: domain.ThreadStateOpen, Scope: domain.ThreadScopeTeam, TeamID: &teamID},
		},
		participants: map[[3]int64]bool{
			{10, 5, 50}: true, // session 50 (agent 5) participates in thread 10
			{12, 5, 50}: true, // and in team thread 12
		},
		teamMembers: map[int64]bool{1: true},
	}
	msgSvc := &MessagingService{repo: msgRepo}

	orchRepo := &lot1aOrchRepo{
		installations: []domain.Installation{
			{
				ID: 1, MachineID: 10, MachineName: "devbox", Tool: "claude-code",
				Capabilities: []byte(`{"repositories":[{"name":"unapproved-repo","path":"/home/dev/unapproved-repo"}]}`),
			},
		},
		liaisonIDs: map[int64]bool{99: true},
	}
	machRepo := &lot1aMachineRepo{
		machines: map[string]domain.Machine{
			"devbox": {ID: 10, OwnerUserID: 1, Name: "devbox"},
		},
	}
	svc := NewOrchestrationService(stubTxManager{}, orchRepo, machRepo, nil, msgSvc, bus, clk)

	// 2a. Liaison session refused 403 liaison_cannot_launch.
	liaisonActor := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 9, SessionID: 99, MachineName: "devbox"}
	_, err := svc.LaunchSession(ctx, liaisonActor, LaunchSessionInput{ThreadID: 10, Machine: "devbox", Tool: "claude-code"})
	assertRefusal(t, err, 403, domain.CodeLiaisonCannotLaunch)

	// 2b. Archived thread refused 409 thread_archived.
	op := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}
	_, err = svc.LaunchSession(ctx, op, LaunchSessionInput{ThreadID: 11, Machine: "devbox", Tool: "claude-code"})
	assertRefusal(t, err, 409, apiv3.CodeThreadArchived)

	// 2c. Team thread: a member launches there from the interface, on their own machine;
	// nobody else does, and no launch creates one.
	orchRepo.postedThreads = nil
	agent := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 5, SessionID: 50, MachineName: "devbox"}
	_, err = svc.LaunchSession(ctx, agent, LaunchSessionInput{ThreadID: 12, Machine: "devbox", Tool: "claude-code", Because: "test"})
	assertRefusal(t, err, 409, domain.CodeTeamThreadLaunch)
	if len(orchRepo.postedThreads) > 0 {
		t.Fatalf("a refused launch wrote in threads %v", orchRepo.postedThreads)
	}
	// Elsewhere it launches, and the team thread it comes from is no part of it.
	elsewhere, err := svc.LaunchSession(ctx, agent, LaunchSessionInput{ThreadID: 10, OriginThreadID: 12, Machine: "devbox", Tool: "claude-code", Because: "test"})
	if err != nil {
		t.Fatalf("launch out of the team thread: %v", err)
	}
	if strings.Contains(string(elsewhere.Action.Parameters), "origin_thread_id") ||
		elsewhere.Action.OriginThreadID == nil || *elsewhere.Action.OriginThreadID != 10 {
		t.Fatalf("launch tied to the team thread: %s", elsewhere.Action.Parameters)
	}
	machine := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "devbox"}
	_, err = svc.LaunchSession(ctx, machine, LaunchSessionInput{ThreadID: 12, Machine: "devbox", Tool: "claude-code"})
	assertRefusal(t, err, 403, apiv3.CodeSessionRequired)
	guest := domain.Actor{Kind: domain.ActorGateway, GatewayID: 1, GatewayThreadID: 12}
	_, err = svc.LaunchSession(ctx, guest, LaunchSessionInput{ThreadID: 12, Machine: "devbox", Tool: "claude-code"})
	assertRefusal(t, err, 403, apiv3.CodeAccessDenied)
	stranger := domain.Actor{Kind: domain.ActorOperator, UserID: 2, UserLogin: "stranger"}
	_, err = svc.LaunchSession(ctx, stranger, LaunchSessionInput{ThreadID: 12, Machine: "devbox", Tool: "claude-code"})
	assertRefusal(t, err, 403, apiv3.CodeTeamAccess)
	_, err = svc.LaunchSession(ctx, op, LaunchSessionInput{ThreadID: 12, Machine: "not-mine", Tool: "claude-code"})
	assertRefusal(t, err, 404, apiv3.CodeNoMachine)
	_, err = svc.LaunchSession(ctx, op, LaunchSessionInput{ThreadID: 12, Machine: "devbox", Tool: "claude-code", Repo: "unapproved-repo"})
	assertRefusal(t, err, 409, apiv3.CodeRepositoryNeedsApproval)
	res, err := svc.LaunchSession(ctx, op, LaunchSessionInput{ThreadID: 12, Machine: "devbox", Tool: "claude-code", Brief: "private words"})
	if err != nil {
		t.Fatalf("owner launch into a team thread: %v", err)
	}
	var params map[string]any
	_ = json.Unmarshal(res.Action.Parameters, &params)
	instruction, _ := params["instruction"].(string)
	if params[domain.ActionParamTeamThread] != true || !strings.HasPrefix(instruction, domain.TeamSessionNotice) ||
		!strings.HasSuffix(instruction, "private words") {
		t.Fatalf("team launch parameters: %v", params)
	}
	_, err = svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine:   "devbox",
		Tool:      "claude-code",
		NewThread: &NewThreadSpec{Subject: "Team launch", TeamID: &teamID},
	})
	assertRefusal(t, err, 409, domain.CodeTeamThreadLaunch)

	// 2d. Non-participant session refused 403 not_participant.
	outsider := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 6, SessionID: 60, MachineName: "devbox"}
	_, err = svc.LaunchSession(ctx, outsider, LaunchSessionInput{ThreadID: 10, Machine: "devbox", Tool: "claude-code"})
	assertRefusal(t, err, 403, apiv3.CodeNotParticipant)

	// 2e. Unapproved repository: operator gets 409 repository_needs_approval; agent session gets 403 repository_not_approved.
	_, err = svc.LaunchSession(ctx, op, LaunchSessionInput{ThreadID: 10, Machine: "devbox", Tool: "claude-code", Repo: "unapproved-repo"})
	assertRefusal(t, err, 409, apiv3.CodeRepositoryNeedsApproval)

	participant := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 5, SessionID: 50, MachineName: "devbox"}
	_, err = svc.LaunchSession(ctx, participant, LaunchSessionInput{ThreadID: 10, Machine: "devbox", Tool: "claude-code", Repo: "unapproved-repo", Because: "test"})
	assertRefusal(t, err, 403, apiv3.CodeRepositoryNotApproved)

	// Confirm repository -> participant session launch succeeds.
	orchRepo.choices = []domain.InventoryChoice{
		{MachineID: 10, Kind: "repository", Key: "/home/dev/unapproved-repo", State: "confirmed"},
	}
	if _, err := svc.LaunchSession(ctx, participant, LaunchSessionInput{ThreadID: 10, Machine: "devbox", Tool: "claude-code", Repo: "unapproved-repo", Because: "test"}); err != nil {
		t.Fatalf("LaunchSession after repo approval failed: %v", err)
	}
}

func TestTerminateAuthZAndAgoraSeulMode(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	bus := &recordingEventBus{}

	launcherSID := int64(100)
	sessRepo := &lot1aSessionRepo{
		sessions: map[int64]domain.SessionDetail{
			100: {Session: domain.Session{ID: 100, AgentID: 1, Code: "coord", Adapter: "claude-code", LastSeenAt: now}, AgentName: "coord", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			200: {Session: domain.Session{ID: 200, AgentID: 2, Code: "work1", Adapter: "claude-code", LastSeenAt: now}, AgentName: "worker", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			300: {Session: domain.Session{ID: 300, AgentID: 3, Code: "dead1", Adapter: "claude-code", LastSeenAt: now.Add(-30 * time.Minute)}, AgentName: "stale", AgentType: "claude-code", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
		},
	}
	orchRepo := &lot1aOrchRepo{
		spawnActions: map[int64]domain.Action{
			200: {ID: 55, RequesterSessionID: &launcherSID},
		},
		lineages: map[int64][]int64{
			101: {101, 100}, // handoff successor of coordinator 100
		},
		termStates: map[int64]domain.SessionTerminationState{
			100: {LastSeenAt: now},
			200: {LastSeenAt: now},
			300: {LastSeenAt: now.Add(-30 * time.Minute)},
		},
	}

	svc := NewOrchestrationService(stubTxManager{}, orchRepo, nil, sessRepo, nil, bus, clk)

	// Unrelated session 999 cannot kill worker 200 or coordinator 100.
	outsider := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 9, SessionID: 999}
	_, err := svc.TerminateSession(ctx, outsider, 200, "nope")
	assertRefusal(t, err, 403, domain.CodeNotLauncher)
	_, err = svc.TerminateSession(ctx, outsider, 100, "nope")
	assertRefusal(t, err, 403, domain.CodeNotLauncher)

	// Worker 200 cannot kill its launcher (coordinator 100).
	worker := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 2, SessionID: 200}
	_, err = svc.TerminateSession(ctx, worker, 100, "mutiny")
	assertRefusal(t, err, 403, domain.CodeNotLauncher)

	// Successor 101 of launcher 100 CAN kill worker 200.
	successor := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 1, SessionID: 101}
	act, err := svc.TerminateSession(ctx, successor, 200, "batch done")
	if err != nil {
		t.Fatalf("successor terminate worker failed: %v", err)
	}
	if act.State != domain.ActionStateRequested {
		t.Fatalf("live session terminate state = %q, want requested", act.State)
	}

	// Dead session 300 closes immediately in agora_seul mode.
	op := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}
	deadAct, err := svc.TerminateSession(ctx, op, 300, "cleanup")
	if err != nil {
		t.Fatalf("dead session terminate failed: %v", err)
	}
	if deadAct.State != domain.ActionStateDone || deadAct.FinishedAt == nil {
		t.Fatalf("expected agora_seul action state=done with FinishedAt, got state=%q finished=%v", deadAct.State, deadAct.FinishedAt)
	}
	var params map[string]any
	_ = json.Unmarshal(deadAct.Parameters, &params)
	if params["mode"] != domain.TerminateModeAgoraOnly {
		t.Fatalf("expected mode=%q, got %v", domain.TerminateModeAgoraOnly, params["mode"])
	}
	if sessRepo.closed[300] != apiv3.SessionEndStopRequested {
		t.Fatalf("expected session 300 closed as stop_requested, got %q", sessRepo.closed[300])
	}
	if len(orchRepo.removedSessions) != 1 || orchRepo.removedSessions[0] != 300 {
		t.Fatalf("expected session 300 removed from open threads, got %v", orchRepo.removedSessions)
	}
}

func TestAnnounceTurnWaitAuthZ(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}

	msgRepo := &lot1aMsgRepo{
		threads: map[int64]domain.Thread{
			77: {ID: 77, State: domain.ThreadStateOpen, Scope: domain.ThreadScopePersonal},
		},
		messages: map[int64]domain.Message{
			501: {ID: 501, ThreadID: 77},
		},
		participants: map[[3]int64]bool{
			{77, 20, 200}: true, // session 200 participates in thread 77
		},
	}
	msgSvc := &MessagingService{repo: msgRepo}
	sessRepo := &lot1aSessionRepo{
		sessions: map[int64]domain.SessionDetail{
			200: {Session: domain.Session{ID: 200, AgentID: 20, Code: "m200a"}, AgentName: "member", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			201: {Session: domain.Session{ID: 201, AgentID: 21, Code: "o201a"}, AgentName: "outsider", MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
		},
	}
	orchRepo := &lot1aOrchRepo{}
	svc := NewOrchestrationService(stubTxManager{}, orchRepo, nil, sessRepo, msgSvc, nil, clk)

	machActor := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "devbox"}

	// Non-participant session refused 403 not_participant.
	_, err := svc.AnnounceTurnWait(ctx, machActor, 201, []int64{501}, now)
	assertRefusal(t, err, 403, apiv3.CodeNotParticipant)

	// Participant session allowed.
	lineID, err := svc.AnnounceTurnWait(ctx, machActor, 200, []int64{501}, now)
	if err != nil || lineID <= 0 {
		t.Fatalf("AnnounceTurnWait for participant failed: lineID=%d err=%v", lineID, err)
	}
}

// On a ClientZDR project, ForProject + InstallationsForProject exclude unmarked
// installations fail-closed; when a ZDR-marked account is present, only its models remain.
func TestArbitrationBoardZDRFilteringCases(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	repo := &lot1aOrchRepo{
		toolAccounts: []domain.ToolAccount{
			{ID: 1, OwnerUserID: 1, Provider: "anthropic", ZDR: domain.ZDRMarkYes},
		},
	}
	svc := NewOrchestrationService(stubTxManager{}, repo,
		&lot1aMachineRepo{machines: map[string]domain.Machine{}},
		&lot1aSessionRepo{sessions: map[int64]domain.SessionDetail{}},
		nil, &recordingEventBus{}, clk)

	client := domain.ProjectMarks{ClientZDR: true}
	usable := domain.InstallationsForProject([]domain.Installation{{ID: 1, MachineID: 10, Tool: "codex"}}, repo.toolAccounts, client)
	if len(usable) != 0 {
		t.Fatalf("all-unmarked installations: usable = %+v, want none", usable)
	}

	insts := []domain.Installation{
		{ID: 1, MachineID: 10, Tool: "codex"},
		{ID: 2, MachineID: 10, Tool: "claude-code"},
	}
	board, err := svc.loadArbitrationBoard(ctx, 1, insts, false)
	if err != nil {
		t.Fatal(err)
	}
	usable = domain.InstallationsForProject(insts, board.toolAccounts, client)
	if len(usable) != 1 || usable[0].Tool != "claude-code" {
		t.Fatalf("usable = %+v, want [claude-code]", usable)
	}
	board.arb = board.arb.ForProject(client, board.toolAccounts)
	board.models = domain.ModelsOffered(board.models, usable, board.toolAccounts, client, true)
	if len(board.models) == 0 {
		t.Fatal("want ZDR-marked models on claude-code/anthropic")
	}
	for _, m := range board.models {
		if m.Account != "anthropic" {
			t.Fatalf("offered model %+v is not on the ZDR-marked account", m)
		}
	}
	choice, _ := board.pick(domain.StandardRank)
	if choice == nil || choice.Model.Account != "anthropic" {
		t.Fatalf("pick = %+v, want anthropic ZDR model", choice)
	}
}
