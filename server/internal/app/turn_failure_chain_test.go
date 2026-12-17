package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type chainClose struct {
	id     int64
	reason string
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

func (r *chainSessions) CloseSession(_ context.Context, sessionID int64, reason string, _ time.Time) (domain.SessionDetail, error) {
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
	params := `{"machine_id":10,"machine":"workstation","tool":"claude-code","model":"claude-sonnet-5-5","tool_account_id":7,"level":"standard","rank":20,"role":"Builder","thread_id":101,"origin_thread_id":101,"choice":"odea"}`
	svc, repo, sessions := chainEnv(t, params)

	in := TurnFailureInput{SessionKey: "key", Cause: "quota exhausted", Kind: "quota", FirstTurn: true}
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatalf("ReportTurnFailure: %v", err)
	}
	if repo.spawn.State != domain.ActionStateFailed {
		t.Fatalf("the spawn must count as failed, got %q", repo.spawn.State)
	}
	created := repo.createdActions
	if len(created) != 1 {
		t.Fatalf("created actions = %d, want 1 (the chain's next launch)", len(created))
	}
	next := created[0]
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
	// The failed session left the thread and ended, in the same transaction.
	if len(sessions.closed) != 1 || sessions.closed[0].id != 5 {
		t.Errorf("closed sessions = %+v, want session 5", sessions.closed)
	}
	if len(repo.removedSessions) != 1 || repo.removedSessions[0] != 5 {
		t.Errorf("removed from threads = %+v, want session 5", repo.removedSessions)
	}
	// Two reports of the same failure create one launch only.
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatal(err)
	}
	if len(repo.createdActions) != 1 {
		t.Errorf("a second report created another launch: %d actions", len(repo.createdActions))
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
	params := `{"machine_id":10,"tool":"claude-code","model":"claude-sonnet-5-5","tool_account_id":7,"rank":20,"choice":"odea","thread_id":101,"origin_thread_id":101,"tried":[{"account":7},{"account":8}]}`
	svc, repo, _ := chainEnv(t, params)
	in := TurnFailureInput{SessionKey: "key", Cause: "quota exhausted", Kind: "quota", FirstTurn: true}
	if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
		t.Fatal(err)
	}
	if len(repo.createdActions) != 0 {
		t.Fatalf("every candidate was tried: no new launch, got %+v", repo.createdActions)
	}
	if repo.spawn.State != domain.ActionStateFailed {
		t.Fatalf("the spawn must count as failed, got %q", repo.spawn.State)
	}
}
