package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

type chainClose struct {
	id     int64
	reason apiv3.SessionEndReason
}

type chainSessions struct {
	ports.SessionRepository
	sess   *domain.SessionDetail
	closed []chainClose
}

func (r *chainSessions) FindActiveSessionByKey(_ context.Context, machineID int64, key string) (domain.SessionDetail, error) {
	if r.sess == nil || r.sess.MachineID != machineID || r.sess.SessionKey != key {
		return domain.SessionDetail{}, domain.ErrNotFound
	}
	return *r.sess, nil
}

func (r *chainSessions) CloseSession(_ context.Context, sessionID int64, reason apiv3.SessionEndReason, _ time.Time) (domain.SessionDetail, error) {
	r.closed = append(r.closed, chainClose{sessionID, reason})
	return domain.SessionDetail{Session: domain.Session{ID: sessionID}}, nil
}

// chainEnv builds a service whose machine offers one paid and one free
// subscription; the failed launch ran on the paid one.
func chainEnv(t *testing.T, spawnParams string) (*OrchestrationService, *turnFailureRepo, *chainSessions) {
	t.Helper()
	installations := []domain.Installation{
		{ID: 1, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{"models":["claude-sonnet-5-5"]}`),
			Accounts: []domain.InstallationAccount{{ToolAccountID: 7, Models: []byte(`["claude-sonnet-5-5"]`)}}},
		{ID: 2, MachineID: 10, Tool: "gemini", Capabilities: []byte(`{"models":["gemini-4-neon-medium"]}`),
			Accounts: []domain.InstallationAccount{{ToolAccountID: 8, Models: []byte(`["gemini-4-neon-medium"]`)}}},
	}
	base := &lot1aOrchRepo{
		installations: installations,
		toolAccounts: []domain.ToolAccount{
			{ID: 7, OwnerUserID: 1, Provider: "anthropic", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid},
			{ID: 8, OwnerUserID: 1, Provider: "google", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		},
	}
	repo := &turnFailureRepo{
		spawnCatalogTestOrchRepo: &spawnCatalogTestOrchRepo{lot1aOrchRepo: *base, actions: map[int64]domain.Action{}},
		wakeThread:               202,
		spawn: domain.Action{
			ID: 7, Type: domain.ActionTypeSessionSpawn, State: domain.ActionStateDone, Depth: 1,
			OriginThreadID: func() *int64 { o := int64(101); return &o }(),
			Parameters:     []byte(spawnParams),
		},
	}
	sessions := &chainSessions{sess: &domain.SessionDetail{
		Session:   domain.Session{ID: 5, Code: "abcde", SessionKey: "key", Adapter: "claude-code"},
		AgentName: "builder", MachineID: 10, MachineName: "workstation",
	}}
	svc, _, _ := newSpawnCatalogTestEnv(installations, map[int64]domain.Thread{101: {ID: 101}, 202: {ID: 202}}, nil)
	svc.repo, svc.sessions = repo, sessions
	return svc, repo, sessions
}

func TestReportTurnFailureChainRetriesOnNextSubscription(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	// The incident's launch: a level, nothing imposed, so choice is "odea"; the
	// stored tool/model are the resolved ones.
	params := `{"machine_id":10,"machine":"workstation","tool":"claude-code","model":"claude-sonnet-5-5","tool_account_id":7,"provider":"xai","account_label":"GLM old","account_key":"sk-old","account_type":"subscription","level":"standard","rank":20,"role":"Builder","thread_id":101,"origin_thread_id":101,"choice":"odea"}`
	svc, repo, sessions := chainEnv(t, params)

	in := TurnFailureInput{SessionKey: "key", Cause: "quota exhausted", Kind: "quota", FirstTurn: true}
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatalf("ReportTurnFailure: %v", err)
	}
	if repo.spawn.State != domain.ActionStateFailed {
		t.Fatalf("the spawn must count as failed, got %q", repo.spawn.State)
	}
	// Two actions in the same transaction: the terminate that ends the failed
	// session on the connector, and the chain's next launch.
	created := repo.createdActions
	if len(created) != 2 {
		t.Fatalf("created actions = %d, want 2 (terminate + next launch): %+v", len(created), created)
	}
	var next domain.Action
	var term domain.Action
	for _, a := range created {
		if a.Type == domain.ActionTypeSessionSpawn {
			next = a
		} else if a.Type == domain.ActionTypeSessionTerminate {
			if a.TargetSessionID == nil || *a.TargetSessionID != 5 {
				t.Fatalf("terminate targets %v, want the failed session 5", a.TargetSessionID)
			}
			term = a
		}
	}
	var tp map[string]any
	if err := json.Unmarshal(term.Parameters, &tp); err != nil {
		t.Fatalf("unmarshal terminate parameters: %v", err)
	}
	if tp["end_reason"] != string(apiv3.SessionEndFailed) {
		t.Fatalf("terminate end_reason = %v, want %q", tp["end_reason"], apiv3.SessionEndFailed)
	}
	if next.ID == 0 {
		t.Fatalf("no spawn action created: %+v", created)
	}
	if next.ParentActionID == nil || *next.ParentActionID != 7 {
		t.Errorf("parent action = %v, want 7 (the chain link)", next.ParentActionID)
	}
	var np map[string]any
	if err := json.Unmarshal(next.Parameters, &np); err != nil {
		t.Fatal(err)
	}
	if np["choice"] != domain.ChoiceOdea {
		t.Errorf("the retry's choice = %v, want %q (the chain continues)", np["choice"], domain.ChoiceOdea)
	}
	if np["tool"] != "gemini" || np["model"] != "gemini-4-neon-medium" {
		t.Errorf("retry tool/model = %v/%v, want the free subscription's gemini (the tried paid account is out)", np["tool"], np["model"])
	}
	tried := domain.TriedOfParams(next.Parameters)
	if !domain.TriedExcludes(tried, 7, "claude-sonnet-5-5") || domain.TriedExcludes(tried, 8, "gemini-4-neon-medium") {
		t.Errorf("tried = %+v, want account 7 only", tried)
	}
	if next.TargetToolAccountID == nil || *next.TargetToolAccountID != 8 {
		t.Errorf("target account = %v, want 8", next.TargetToolAccountID)
	}
	// The previous attempt's account fields must not ride along: the new ones
	// replace them.
	if np["provider"] != "google" {
		t.Errorf("provider = %v, want the new account's google (not the stale xai)", np["provider"])
	}
	if np["account_label"] == "GLM old" || np["account_key"] == "sk-old" {
		t.Errorf("stale account fields survived: label %v key %v", np["account_label"], np["account_key"])
	}
	// B: no launch_failed line while the chain goes on; the refusal travels on
	// the retry action.
	if len(repo.sysMsgs) != 0 {
		t.Errorf("a launch_failed line was posted while the chain runs: %+v", repo.sysMsgs)
	}
	refusals := domain.RefusalsOfParams(next.Parameters)
	if len(refusals) != 1 || refusals[0].Provider != "anthropic" || refusals[0].Cause != "quota exhausted" {
		t.Errorf("the retry must carry the refusal, got %+v", refusals)
	}
	// The failed session left the thread and ended with reason failed, in the same transaction.
	if len(sessions.closed) != 1 || sessions.closed[0].id != 5 || sessions.closed[0].reason != apiv3.SessionEndFailed {
		t.Errorf("closed sessions = %+v, want session 5 failed", sessions.closed)
	}
	if len(repo.removedSessions) != 1 || repo.removedSessions[0] != 5 {
		t.Errorf("removed from threads = %+v, want session 5", repo.removedSessions)
	}
	// Two reports of the same failure create one launch only.
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatal(err)
	}
	if len(repo.createdActions) != 2 {
		t.Errorf("a second report created another action: %d actions", len(repo.createdActions))
	}
}

func TestReportTurnFailureChainSkippedWhenRequesterImposed(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	for name, params := range map[string]string{
		"requester imposed a tool":       `{"machine_id":10,"tool":"claude-code","model":"claude-sonnet-5-5","tool_account_id":7,"rank":20,"choice":"requester","thread_id":101,"origin_thread_id":101}`,
		"older action without the field": `{"machine_id":10,"tool":"claude-code","model":"claude-sonnet-5-5","tool_account_id":7,"rank":20,"thread_id":101,"origin_thread_id":101}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc, repo, sessions := chainEnv(t, params)
			in := TurnFailureInput{SessionKey: "key", Cause: "quota exhausted", Kind: "quota", FirstTurn: true}
			if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
				t.Fatal(err)
			}
			if len(repo.createdActions) != 0 {
				t.Fatalf("an imposed launch must not be retried: %+v", repo.createdActions)
			}
			if len(sessions.closed) != 0 || len(repo.removedSessions) != 0 {
				t.Fatalf("no session end without a retry: closed=%+v removed=%+v", sessions.closed, repo.removedSessions)
			}
			if repo.spawn.State != domain.ActionStateFailed {
				t.Fatalf("the spawn must still count as failed, got %q", repo.spawn.State)
			}
		})
	}
}

func TestReportTurnFailureChainStopsWhenEveryCandidateIsTried(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	// The second link of a chain: it has a parent, carries the first refusal, and
	// every account is tried.
	parent := int64(6)
	params := `{"machine_id":10,"tool":"claude-code","model":"claude-sonnet-5-5","tool_account_id":7,"rank":20,"choice":"odea","thread_id":101,"origin_thread_id":101,"provider":"anthropic","tried":[{"account":7},{"account":8}],"refusals":[{"provider":"google","label":"Gemini free","cause":"quota exhausted"}]}`
	svc, repo, _ := chainEnv(t, params)
	repo.spawn.ParentActionID = &parent
	in := TurnFailureInput{SessionKey: "key", Cause: "network unreachable", Kind: "network", FirstTurn: true}
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatal(err)
	}
	if len(repo.createdActions) != 0 {
		t.Fatalf("every candidate was tried: no new launch, got %+v", repo.createdActions)
	}
	if repo.spawn.State != domain.ActionStateFailed {
		t.Fatalf("the spawn must count as failed, got %q", repo.spawn.State)
	}
	// B: exactly one failure line, listing the chain's refusals with their causes.
	if len(repo.sysMsgs) != 1 || repo.sysMsgs[0].event != "launch_failed" {
		t.Fatalf("one failure line at chain end, got %+v", repo.sysMsgs)
	}
	line := repo.sysMsgs[0].content
	if !strings.Contains(line, "Gemini free refused: quota exhausted") || !strings.Contains(line, "anthropic refused: network unreachable") {
		t.Errorf("the failure line must list the refusals and causes, got %q", line)
	}
	// The event's refusals carry only the attempts before this one: the line
	// already gives the last cause, it must not be said twice (#1007 B).
	evRefusals, _ := repo.sysMsgs[0].eventData["refusals"].([]any)
	if len(evRefusals) != 1 || evRefusals[0].(map[string]any)["provider"] != "google" {
		t.Errorf("event refusals must hold only the prior attempts, got %+v", evRefusals)
	}
}

// chainFixture carries the world a chain test runs in.
type chainFixture struct {
	installations []domain.Installation
	accounts      []domain.ToolAccount
	quotas        []domain.QuotaWindow
	projects      []domain.ProjectIndexRepo
	presences     []domain.ProjectIndexPresence
}

func chainEnvF(t *testing.T, fx chainFixture, spawnParams string) (*OrchestrationService, *turnFailureRepo, *chainSessions) {
	t.Helper()
	if fx.installations == nil {
		fx.installations = []domain.Installation{
			{ID: 1, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{"models":["claude-sonnet-5-5"]}`),
				Accounts: []domain.InstallationAccount{{ToolAccountID: 7, Models: []byte(`["claude-sonnet-5-5"]`)}}},
			{ID: 2, MachineID: 10, Tool: "gemini", Capabilities: []byte(`{"models":["gemini-4-neon-medium"]}`),
				Accounts: []domain.InstallationAccount{{ToolAccountID: 8, Models: []byte(`["gemini-4-neon-medium"]`)}}},
		}
	}
	if fx.accounts == nil {
		fx.accounts = []domain.ToolAccount{
			{ID: 7, OwnerUserID: 1, Provider: "anthropic", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid},
			{ID: 8, OwnerUserID: 1, Provider: "google", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		}
	}
	base := &lot1aOrchRepo{installations: fx.installations, toolAccounts: fx.accounts, quotas: fx.quotas}
	repo := &turnFailureRepo{
		spawnCatalogTestOrchRepo: &spawnCatalogTestOrchRepo{lot1aOrchRepo: *base, actions: map[int64]domain.Action{}},
		wakeThread:               202,
		spawn: domain.Action{
			ID: 7, Type: domain.ActionTypeSessionSpawn, State: domain.ActionStateDone, Depth: 1,
			OriginThreadID: func() *int64 { o := int64(101); return &o }(),
			Parameters:     []byte(spawnParams),
		},
	}
	if len(fx.projects) > 0 {
		repo.projIndex = domain.NewProjectIndex(fx.projects, nil, nil, fx.presences)
	}
	sessions := &chainSessions{sess: &domain.SessionDetail{
		Session:   domain.Session{ID: 5, Code: "abcde", SessionKey: "key", Adapter: "claude-code"},
		AgentName: "builder", MachineID: 10, MachineName: "workstation",
	}}
	svc, _, _ := newSpawnCatalogTestEnv(fx.installations, map[int64]domain.Thread{101: {ID: 101}, 202: {ID: 202}}, nil)
	svc.repo, svc.sessions = repo, sessions
	return svc, repo, sessions
}

func chainSpawnOf(repo *turnFailureRepo) *domain.Action {
	for i := range repo.createdActions {
		if repo.createdActions[i].Type == domain.ActionTypeSessionSpawn {
			return &repo.createdActions[i]
		}
	}
	return nil
}

// A project that refuses supervised subscriptions, whose only remaining candidate
// is supervised: no retry, the failure is said as usual.
func TestChainRetryRefusedByNoSupervisedProject(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	repoCaps := []byte(`{"repositories":[{"name":"personal","path":"/home/dev/personal"}]}`)
	fx := chainFixture{
		installations: []domain.Installation{
			{ID: 1, MachineID: 10, Tool: "claude-code", Capabilities: repoCaps,
				Accounts: []domain.InstallationAccount{{ToolAccountID: 7, Models: []byte(`["claude-sonnet-5-5"]`)}}},
			{ID: 2, MachineID: 10, Tool: "gemini", Capabilities: repoCaps,
				Accounts: []domain.InstallationAccount{{ToolAccountID: 8, Models: []byte(`["gemini-4-neon-medium"]`)}}},
		},
		accounts: []domain.ToolAccount{
			{ID: 7, OwnerUserID: 1, Provider: "anthropic", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid, Supervised: true},
			{ID: 8, OwnerUserID: 1, Provider: "google", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		},
		projects:  []domain.ProjectIndexRepo{{ID: 1, CanonicalKey: "personal", NoSupervised: true}},
		presences: []domain.ProjectIndexPresence{{RepositoryID: 1, MachineID: 10, Path: "/home/dev/personal"}},
	}
	// The launch ran on the free google account, in the personal project.
	params := `{"machine_id":10,"machine":"workstation","tool":"gemini","model":"gemini-4-neon-medium","tool_account_id":8,"level":"standard","rank":20,"role":"Builder","thread_id":101,"origin_thread_id":101,"repo":"personal","cwd":"/home/dev/personal","choice":"odea"}`
	svc, repo, _ := chainEnvF(t, fx, params)
	in := TurnFailureInput{SessionKey: "key", Cause: "quota exhausted", Kind: "quota", FirstTurn: true}
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatal(err)
	}
	if spawn := chainSpawnOf(repo); spawn != nil {
		t.Fatalf("a supervised subscription was retried for a NoSupervised project: %+v", spawn)
	}
	if repo.spawn.State != domain.ActionStateFailed {
		t.Fatalf("the spawn must count as failed, got %q", repo.spawn.State)
	}
	if len(repo.sysMsgs) == 0 || repo.sysMsgs[0].event != "launch_failed" {
		t.Fatalf("the failure must still be said: %+v", repo.sysMsgs)
	}
}

// A client-data project: the only remaining candidate has no zero-retention mark,
// no retry.
func TestChainRetryRefusedByClientZDRProject(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	repoCaps := []byte(`{"repositories":[{"name":"client","path":"/home/dev/client"}]}`)
	fx := chainFixture{
		installations: []domain.Installation{
			{ID: 1, MachineID: 10, Tool: "claude-code", Capabilities: repoCaps,
				Accounts: []domain.InstallationAccount{{ToolAccountID: 7, Models: []byte(`["claude-sonnet-5-5"]`)}}},
			{ID: 2, MachineID: 10, Tool: "gemini", Capabilities: repoCaps,
				Accounts: []domain.InstallationAccount{{ToolAccountID: 8, Models: []byte(`["gemini-4-neon-medium"]`)}}},
		},
		accounts: []domain.ToolAccount{
			{ID: 7, OwnerUserID: 1, Provider: "anthropic", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid},
			{ID: 8, OwnerUserID: 1, Provider: "google", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree, ZDR: domain.ZDRMarkYes},
		},
		projects:  []domain.ProjectIndexRepo{{ID: 1, CanonicalKey: "client", ClientZDR: true}},
		presences: []domain.ProjectIndexPresence{{RepositoryID: 1, MachineID: 10, Path: "/home/dev/client"}},
	}
	params := `{"machine_id":10,"machine":"workstation","tool":"gemini","model":"gemini-4-neon-medium","tool_account_id":8,"level":"standard","rank":20,"role":"Builder","thread_id":101,"origin_thread_id":101,"repo":"client","cwd":"/home/dev/client","choice":"odea"}`
	svc, repo, _ := chainEnvF(t, fx, params)
	in := TurnFailureInput{SessionKey: "key", Cause: "quota exhausted", Kind: "quota", FirstTurn: true}
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatal(err)
	}
	if spawn := chainSpawnOf(repo); spawn != nil {
		t.Fatalf("a non-ZDR subscription was retried for a client-data project: %+v", spawn)
	}
	if repo.spawn.State != domain.ActionStateFailed {
		t.Fatalf("the spawn must count as failed, got %q", repo.spawn.State)
	}
}

// Two accounts of the same provider (xAI: 9 and 48427): the failure was on 48427,
// the retry resolves the other one, not the tried account again.
func TestChainRetryTwoAccountsSameProvider(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	fx := chainFixture{
		installations: []domain.Installation{
			{ID: 1, MachineID: 10, Tool: "grok", Capabilities: []byte(`{"models":["grok-4.7"]}`),
				Accounts: []domain.InstallationAccount{
					{ToolAccountID: 9, Models: []byte(`["grok-4.7"]`)},
					{ToolAccountID: 48427, Models: []byte(`["grok-4.7"]`)},
				}},
		},
		accounts: []domain.ToolAccount{
			{ID: 9, OwnerUserID: 1, Provider: "xai", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
			{ID: 48427, OwnerUserID: 1, Provider: "xai", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		},
	}
	params := `{"machine_id":10,"machine":"workstation","tool":"grok","model":"grok-4.7","tool_account_id":48427,"level":"standard","rank":20,"role":"Builder","thread_id":101,"origin_thread_id":101,"choice":"odea"}`
	svc, repo, _ := chainEnvF(t, fx, params)
	in := TurnFailureInput{SessionKey: "key", Cause: "quota exhausted", Kind: "quota", FirstTurn: true}
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatal(err)
	}
	spawn := chainSpawnOf(repo)
	if spawn == nil {
		t.Fatalf("no retry: %+v", repo.createdActions)
	}
	if spawn.TargetToolAccountID == nil || *spawn.TargetToolAccountID != 9 {
		t.Errorf("retry account = %v, want 9 (the other xAI account), not 48427", spawn.TargetToolAccountID)
	}
	var np map[string]any
	_ = json.Unmarshal(spawn.Parameters, &np)
	if np["tool"] != "grok" {
		t.Errorf("retry tool = %v, want grok on the other account", np["tool"])
	}
}

// A full free account is not retried: the paid one with room is taken instead.
func TestChainRetryFullFreeAccountThenPaid(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	now := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	full := 100.0
	fx := chainFixture{
		installations: []domain.Installation{
			{ID: 1, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{"models":["claude-sonnet-5-5"]}`),
				Accounts: []domain.InstallationAccount{{ToolAccountID: 7, Models: []byte(`["claude-sonnet-5-5"]`)}}},
			{ID: 2, MachineID: 10, Tool: "gemini", Capabilities: []byte(`{"models":["gemini-4-hydrogen-medium"]}`),
				Accounts: []domain.InstallationAccount{{ToolAccountID: 8, Models: []byte(`["gemini-4-hydrogen-medium"]`)}}},
			{ID: 3, MachineID: 10, Tool: "pi", Capabilities: []byte(`{"models":["free"]}`),
				Accounts: []domain.InstallationAccount{{ToolAccountID: 9, Models: []byte(`["free"]`)}}},
		},
		accounts: []domain.ToolAccount{
			{ID: 7, OwnerUserID: 1, Provider: "anthropic", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid},
			{ID: 8, OwnerUserID: 1, Provider: "google", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
			{ID: 9, OwnerUserID: 1, Provider: "openrouter", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
		},
		quotas: []domain.QuotaWindow{
			// the other free account is at the wall
			{ToolAccountID: 9, WindowName: "5h", Utilization: &full, MeasuredAt: now},
		},
	}
	params := `{"machine_id":10,"machine":"workstation","tool":"gemini","model":"gemini-4-hydrogen-medium","tool_account_id":8,"level":"standard","rank":20,"role":"Builder","thread_id":101,"origin_thread_id":101,"choice":"odea"}`
	svc, repo, _ := chainEnvF(t, fx, params)
	in := TurnFailureInput{SessionKey: "key", Cause: "quota exhausted", Kind: "quota", FirstTurn: true}
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatal(err)
	}
	spawn := chainSpawnOf(repo)
	if spawn == nil {
		t.Fatalf("no retry: %+v", repo.createdActions)
	}
	var np map[string]any
	_ = json.Unmarshal(spawn.Parameters, &np)
	if np["tool"] != "claude-code" || spawn.TargetToolAccountID == nil || *spawn.TargetToolAccountID != 7 {
		t.Errorf("retry = tool %v account %v, want claude-code on the paid account 7 (the full free one is skipped)", np["tool"], spawn.TargetToolAccountID)
	}
}

// B: the line announcing a chained session's start says what was refused before.
func TestSpawnJoinMessageCarriesChainRefusals(t *testing.T) {
	act := domain.Action{
		ID:         9,
		Parameters: []byte(`{"provider":"openrouter","refusals":[{"provider":"grok","label":"Grok free","cause":"quota exhausted"}]}`),
	}
	sess := domain.SessionDetail{Session: domain.Session{ID: 5, Code: "abcde"}}
	sess.AgentName = "worker"
	content, evData := buildSpawnJoinMessage(act, sess, spawnAttachParams{})
	if !strings.Contains(content, "started with openrouter; Grok free refused: quota exhausted") {
		t.Errorf("the start line must carry the refusals, got %q", content)
	}
	var ev map[string]any
	_ = json.Unmarshal(evData, &ev)
	if ev["provider"] != "openrouter" || ev["refusals"] == nil {
		t.Errorf("the event data must carry provider and refusals, got %v", ev)
	}
	// Without a chain, the line is unchanged.
	act2 := domain.Action{ID: 10, Parameters: []byte(`{"provider":"grok"}`)}
	content2, _ := buildSpawnJoinMessage(act2, sess, spawnAttachParams{})
	if strings.Contains(content2, "started with") {
		t.Errorf("a plain launch must not carry a chain note, got %q", content2)
	}
}

// #1007 C: while a launch chain of the requester is alive for the thread and
// role, the same ask again is a 409 — unless the confirmation flag is set.
func TestLaunchSession409WhileChainAlive(t *testing.T) {
	ctx := context.Background()
	installations := []domain.Installation{
		{ID: 1, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{"models":["claude-sonnet-5-5"]}`),
			Accounts: []domain.InstallationAccount{{ToolAccountID: 7, Models: []byte(`["claude-sonnet-5-5"]`)}}},
	}
	svc, repo, _ := newSpawnCatalogTestEnv(installations, map[int64]domain.Thread{101: {ID: 101}}, nil)
	repo.toolAccounts = []domain.ToolAccount{
		{ID: 7, OwnerUserID: 1, Provider: "anthropic", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid},
	}
	repo.aliveChainLaunch = &domain.Action{
		ID: 42, State: domain.ActionStateRequested,
		Parameters: []byte(`{"tool":"claude-code","model":"claude-sonnet-5-5","choice":"odea","thread_id":101,"role":"Builder"}`),
	}
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}
	in := LaunchSessionInput{ThreadID: 101, Machine: "workstation", Level: "standard", Role: "Builder"}

	_, err := svc.LaunchSession(ctx, actor, in)
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.HTTPStatus() != http.StatusConflict || ref.Code != apiv3.CodeLaunchChainRunning {
		t.Fatalf("LaunchSession while the chain is alive: err = %v, want 409 launch_chain_running", err)
	}
	if !strings.Contains(ref.Why, "Builder") || !strings.Contains(ref.Why, "#42") {
		t.Errorf("why must say what Odea is already trying: %q", ref.Why)
	}
	if !strings.Contains(ref.WhatToDo, "confirm_running=true") {
		t.Errorf("what_to_do must name the confirmation flag: %q", ref.WhatToDo)
	}

	// --confirm alone (long brief) does not pass this 409: it has its own flag.
	inBrief := in
	inBrief.Confirm = true
	if _, err := svc.LaunchSession(ctx, actor, inBrief); err == nil {
		t.Fatalf("Confirm alone must not skip the launch_chain_running 409")
	} else {
		var r2 *domain.Refusal
		if !errors.As(err, &r2) || r2.Code != apiv3.CodeLaunchChainRunning {
			t.Fatalf("Confirm alone: err = %v, want 409 launch_chain_running", err)
		}
	}
	// The chain's own confirmation flag passes.
	inConfirm := in
	inConfirm.ConfirmRunning = true
	if _, err := svc.LaunchSession(ctx, actor, inConfirm); err != nil {
		t.Fatalf("confirm_running launch refused: %v", err)
	}

	// No alive chain: the same ask launches normally.
	repo.aliveChainLaunch = nil
	if _, err := svc.LaunchSession(ctx, actor, in); err != nil {
		t.Fatalf("launch without an alive chain refused: %v", err)
	}
}

// #1007 A: a chain whose remaining candidates are all refused or known-empty ends
// after as many attempts as there are subscriptions with room — one failure line,
// no relaunch on a tried account. Here the only remaining subscription is at 100 %.
func TestReportTurnFailureChainSkipsSaturatedSubscriptionAndStops(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	parent := int64(6)
	params := `{"machine_id":10,"tool":"claude-code","model":"claude-sonnet-5-5","tool_account_id":7,"rank":20,"choice":"odea","thread_id":101,"origin_thread_id":101,"tried":[{"account":7}]}`
	svc, repo, _ := chainEnv(t, params)
	repo.spawn.ParentActionID = &parent
	// The only other subscription is known to be full.
	full := 100.0
	resets := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	repo.quotas = []domain.QuotaWindow{{ToolAccountID: 8, WindowName: "5h", Utilization: &full, MeasuredAt: time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC), ResetsAt: &resets}}
	in := TurnFailureInput{SessionKey: "key", Cause: "quota exhausted", Kind: "quota", FirstTurn: true}
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatal(err)
	}
	if len(repo.createdActions) != 0 {
		t.Fatalf("a saturated subscription must not be retried: %+v", repo.createdActions)
	}
	if repo.spawn.State != domain.ActionStateFailed {
		t.Fatalf("the spawn must count as failed, got %q", repo.spawn.State)
	}
	if len(repo.sysMsgs) != 1 || repo.sysMsgs[0].event != "launch_failed" {
		t.Fatalf("one failure line at chain end, got %+v", repo.sysMsgs)
	}
}
