package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type mergeRepoStub struct {
	ports.OrchestrationRepository
	facts     []domain.AccountMergeFacts
	discarded []domain.AccountChoice
	merged    []ports.MergeDefaultAccountParams
	audits    []domain.AuditLogEntry
}

func (r *mergeRepoStub) ListAccountMergeFacts(context.Context, int64, string) ([]domain.AccountMergeFacts, error) {
	return r.facts, nil
}

func (r *mergeRepoStub) GetToolAccountByID(_ context.Context, id int64) (domain.ToolAccount, error) {
	return domain.ToolAccount{ID: id, Provider: "openai"}, nil
}

func (r *mergeRepoStub) MergeDefaultAccount(_ context.Context, p ports.MergeDefaultAccountParams) ([]domain.AccountChoice, error) {
	r.merged = append(r.merged, p)
	return r.discarded, nil
}

func (r *mergeRepoStub) RecordAuditLog(_ context.Context, e domain.AuditLogEntry) error {
	r.audits = append(r.audits, e)
	return nil
}

func TestReconcileDefaultAccountMergesAndAudits(t *testing.T) {
	repo := &mergeRepoStub{
		facts:     []domain.AccountMergeFacts{{ID: 7, Key: "openai:default"}, {ID: 47, Key: "openai:account:x", Carried: true}},
		discarded: []domain.AccountChoice{{Kind: "zdr", State: "confirmed"}},
	}
	svc := &OrchestrationService{repo: repo}
	if err := svc.reconcileDefaultAccount(context.Background(), 1, "OpenAI", time.Unix(100, 0)); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(repo.merged) != 1 || repo.merged[0].GhostID != 7 || repo.merged[0].TargetID != 47 || repo.merged[0].GhostKey != "openai:default" {
		t.Fatalf("merge = %+v, want ghost 7 into 47", repo.merged)
	}
	if len(repo.audits) != 1 || repo.audits[0].Action != "tool_account.default_merged" {
		t.Fatalf("audits = %+v", repo.audits)
	}
	var details struct {
		SetAside []map[string]string `json:"set_aside_marks"`
	}
	if err := json.Unmarshal(repo.audits[0].Details, &details); err != nil || len(details.SetAside) != 1 || details.SetAside[0]["kind"] != "zdr" {
		t.Fatalf("the set aside mark must be in the audit log: %s (%v)", repo.audits[0].Details, err)
	}
}

func TestReconcileDefaultAccountLeavesCarriedAndAmbiguousAccounts(t *testing.T) {
	for name, facts := range map[string][]domain.AccountMergeFacts{
		"default still carried": {{ID: 8, Key: "mistral:default", Carried: true}, {ID: 9, Key: "mistral:key:a"}},
		"two identified":        {{ID: 8, Key: "mistral:default"}, {ID: 9, Key: "mistral:key:a"}, {ID: 10, Key: "mistral:key:b"}},
	} {
		repo := &mergeRepoStub{facts: facts}
		svc := &OrchestrationService{repo: repo}
		if err := svc.reconcileDefaultAccount(context.Background(), 1, "mistral", time.Now()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(repo.merged) != 0 || len(repo.audits) != 0 {
			t.Errorf("%s: nothing may move, got %+v %+v", name, repo.merged, repo.audits)
		}
	}
}

func TestSoleProviderAccountNeverGuessesBetweenTwo(t *testing.T) {
	one := &mergeRepoStub{facts: []domain.AccountMergeFacts{{ID: 47, Key: "openai:account:x"}}}
	if acc, ok := (&OrchestrationService{repo: one}).soleProviderAccount(context.Background(), 1, "openai"); !ok || acc.ID != 47 {
		t.Fatalf("one account: %+v %v", acc, ok)
	}
	two := &mergeRepoStub{facts: []domain.AccountMergeFacts{{ID: 47, Key: "openai:account:x"}, {ID: 48, Key: "openai:account:y"}}}
	if _, ok := (&OrchestrationService{repo: two}).soleProviderAccount(context.Background(), 1, "openai"); ok {
		t.Fatal("two accounts: a keyless report must not go to the first one")
	}
}

func TestInstallationProvidersNamesEveryProvider(t *testing.T) {
	got := installationProviders(InstallationItemInput{Accounts: []InstallationAccountInput{{Provider: "OpenAI"}, {Provider: "openai"}, {Provider: "xai"}}}, "codex")
	if len(got) != 2 || got[0] != "openai" || got[1] != "xai" {
		t.Fatalf("providers = %v", got)
	}
}
