package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// failoverClientProjectRepo is the repository of a failover whose session works in a
// project marked as done for a client under zero data retention.
type failoverClientProjectRepo struct{ *failoverStubWorkerRepo }

func (r *failoverClientProjectRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return domain.NewProjectIndex(
		[]domain.ProjectIndexRepo{{ID: 1, CanonicalKey: "client/site", DisplayName: "Client site", ClientZDR: true}},
		nil, nil,
		[]domain.ProjectIndexPresence{{RepositoryID: 1, MachineID: 5, Path: "/srv/repo"}},
	), nil
}

func (r *failoverClientProjectRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{CWD: "/srv/repo", MachineID: 5}, nil
}

// An emergency switch names the model of the successor under the exact ID its tool
// declares, as a launch does: the host connector refuses any other. The grid names
// glm-5.3 outright, so only the catalog of the tool says how the machine spells it.
func TestCreditFailoverUsesDeclaredModelIDs(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	const prefixed = "account:zai-individual-coding-plan/GLM-5.3"

	for _, tc := range []struct {
		name string
		// tool and caps: what the installation that replaces zcode in the scenario declares.
		tool, caps string
		// neighbor: gemini stays installed next to it, declaring no model.
		neighbor bool
		// client: the session works in a client project under zero data retention.
		client  bool
		prepare func(*failoverStubWorkerRepo)
		// wantTool and wantModel: the successor. An empty tool: no switch, the threads are told.
		wantTool, wantModel string
		wantAlerts          int
	}{
		{
			name:      "declared under an account prefix, in another case",
			tool:      "zcode",
			caps:      `{"state":"confirmed","models":[{"id":"` + prefixed + `"}]}`,
			wantTool:  "zcode",
			wantModel: prefixed,
		},
		{
			name:      "declared in another case only",
			tool:      "zcode",
			caps:      `{"state":"confirmed","models":["GLM-5.3"]}`,
			wantTool:  "zcode",
			wantModel: "GLM-5.3",
		},
		{
			name:       "a model of the grid the catalog does not declare",
			tool:       "zcode",
			caps:       `{"state":"confirmed","models":["account:zai-individual-coding-plan/GLM-5.3-Flash"]}`,
			wantAlerts: 2,
		},
		{
			name:      "a tool that declares no model, next to one that does",
			tool:      "zcode",
			caps:      `{"state":"confirmed","models":["GLM-5.3"]}`,
			neighbor:  true,
			wantTool:  "zcode",
			wantModel: "GLM-5.3",
		},
		{
			name:      "the IDs of the grid when no tool declares a model",
			tool:      "zcode",
			caps:      `{"state":"confirmed"}`,
			wantTool:  "zcode",
			wantModel: "glm-5.3",
		},
		{
			name: "a folder that requires zero data retention: a tool that does not guarantee it",
			tool: "codex",
			caps: `{"state":"confirmed","models":["gpt-6.1-terra"]}`,
			prepare: func(r *failoverStubWorkerRepo) {
				// With credit to spare: only what the folder requires keeps the tool out.
				room := 5.0
				r.accounts[1] = append(r.accounts[1], domain.ToolAccount{ID: 4, OwnerUserID: 1, Provider: "openai", Type: "subscription", Key: "o1"})
				r.quotas[1] = append(r.quotas[1], domain.QuotaWindow{ToolAccountID: 4, WindowName: "5h", Utilization: &room, MeasuredAt: now})
			},
			wantAlerts: 2,
		},
		{
			name:      "a client project under zero data retention",
			tool:      "zcode",
			caps:      `{"state":"confirmed","models":[{"id":"` + prefixed + `"}]}`,
			client:    true,
			wantTool:  "zcode",
			wantModel: prefixed,
		},
		{
			name:       "a client project under zero data retention: a model declared as not ZDR",
			tool:       "zcode",
			caps:       `{"state":"confirmed","models":[{"id":"` + prefixed + `","label":"GLM-5.3 (no ZDR)"}]}`,
			client:     true,
			wantAlerts: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, eph := failoverScenario(now)
			repo.creditSess[1][0].Model = "claude-haiku-5-5" // standard (at high effort), the level of glm-5.3
			repo.creditSess[1][0].Reasoning = "high"
			neighbor, installed := repo.installations[1][0], repo.installations[1][1]
			installed.Tool, installed.Capabilities = tc.tool, json.RawMessage(tc.caps)
			repo.installations[1] = []domain.Installation{installed}
			if tc.neighbor {
				repo.installations[1] = append([]domain.Installation{neighbor}, installed)
			}
			if tc.prepare != nil {
				tc.prepare(repo)
			}
			var worker ports.WorkerRepository = repo
			if tc.client {
				for i := range repo.accounts[1] {
					if repo.accounts[1][i].ID == 3 {
						repo.accounts[1][i].ZDR = domain.ZDRMarkYes // the subscription a client project accepts
					}
				}
				worker = &failoverClientProjectRepo{repo}
			}
			svc := NewWorkerService(failoverStubTx{}, worker, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
			if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
				t.Fatalf("RunCreditFailoverTick: %v", err)
			}
			var params map[string]any
			if len(repo.actions) > 0 {
				if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
					t.Fatalf("unmarshal spawn params: %v", err)
				}
			}
			gotTool, _ := params["tool"].(string)
			gotModel, _ := params["model"].(string)
			if gotTool != tc.wantTool || gotModel != tc.wantModel || len(repo.handoffs) != len(repo.actions) {
				t.Errorf("successor %q/%q with %d actions and %d handoffs, want %q/%q",
					gotTool, gotModel, len(repo.actions), len(repo.handoffs), tc.wantTool, tc.wantModel)
			}
			if repo.sysMsgs != tc.wantAlerts {
				t.Errorf("alerts = %d, want %d", repo.sysMsgs, tc.wantAlerts)
			}
		})
	}
}

type failoverMarkedProjectRepo struct {
	*failoverStubWorkerRepo
	project domain.ProjectIndexRepo
}

func (r *failoverMarkedProjectRepo) LoadMarkedProjects(context.Context, int64) (*domain.ProjectIndex, error) {
	return domain.NewProjectIndex(
		[]domain.ProjectIndexRepo{r.project},
		nil, nil,
		[]domain.ProjectIndexPresence{{RepositoryID: r.project.ID, MachineID: 5, Path: "/srv/repo"}},
	), nil
}

func (r *failoverMarkedProjectRepo) LoadSessionProjectInput(context.Context, int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{CWD: "/srv/repo", MachineID: 5}, nil
}

func (r *failoverMarkedProjectRepo) ListInventoryChoicesByMachine(context.Context, int64) ([]domain.InventoryChoice, error) {
	return []domain.InventoryChoice{
		{
			MachineID: 5,
			Kind:      domain.ChoiceKindRepository,
			Key:       "/srv/repo",
			State:     domain.ChoiceStateConfirmed,
		},
		{
			MachineID: 5,
			Kind:      domain.ChoiceKindRepositoryZDR,
			Key:       "/srv/repo",
			State:     domain.ChoiceStateExcluded,
		},
	}, nil
}

func TestCreditFailoverMultiAccountRespectsProjectMarks(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	primaryID := int64(10)

	for _, tc := range []struct {
		name       string
		project    domain.ProjectIndexRepo
		wantTool   string
		wantModel  string
		wantAlerts int
	}{
		{
			name:      "unmarked project switches to secondary account OpenRouterFreeRouter",
			project:   domain.ProjectIndexRepo{ID: 3, CanonicalKey: "plain/site", DisplayName: "Plain site"},
			wantTool:  "opencode",
			wantModel: domain.OpenRouterFreeRouter,
		},
		{
			name:       "ClientZDR rejects non-ZDR secondary account on ZDR-primary installation",
			project:    domain.ProjectIndexRepo{ID: 1, CanonicalKey: "client/site", DisplayName: "Client site", ClientZDR: true},
			wantAlerts: 2,
		},
		{
			name:       "NoSupervised rejects supervised secondary account on unsupervised-primary installation",
			project:    domain.ProjectIndexRepo{ID: 2, CanonicalKey: "home/site", DisplayName: "Home site", NoSupervised: true},
			wantAlerts: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, eph := failoverScenario(now)
			repo.creditSess[1][0].Model = "claude-haiku-5-5"
			repo.creditSess[1][0].Reasoning = "high"
			full, room := 100.0, 5.0
			repo.accounts[1] = []domain.ToolAccount{
				{ID: 1, OwnerUserID: 1, Provider: "anthropic", Type: "subscription", Key: "a1", ZDR: domain.ZDRMarkYes},
				{ID: 10, OwnerUserID: 1, Provider: "opencode", Type: "subscription", Key: "oc1", ZDR: domain.ZDRMarkYes, Supervised: false},
				{ID: 11, OwnerUserID: 1, Provider: "openrouter", Type: "subscription", Key: "or1", ZDR: domain.ZDRMarkNo, Supervised: true},
			}
			repo.quotas[1] = []domain.QuotaWindow{
				{ToolAccountID: 1, WindowName: "5h", Utilization: &full, MeasuredAt: now},
				{ToolAccountID: 10, WindowName: "5h", Utilization: &full, MeasuredAt: now},
				{ToolAccountID: 11, WindowName: "5h", Utilization: &room, MeasuredAt: now},
			}
			repo.installations[1] = []domain.Installation{{
				ID:            11,
				MachineID:     5,
				Tool:          "opencode",
				ToolAccountID: &primaryID,
				Capabilities:  json.RawMessage(`{"state":"confirmed","repositories":[{"name":"repo","path":"/srv/repo"}],"models":["opencode/muse-ember-1.1-free","` + domain.OpenRouterFreeRouter + `"]}`),
				Accounts: []domain.InstallationAccount{
					{InstallationID: 11, ToolAccountID: 10, Models: []byte(`["opencode/muse-ember-1.1-free"]`)},
					{InstallationID: 11, ToolAccountID: 11, Models: []byte(`["` + domain.OpenRouterFreeRouter + `"]`)},
				},
			}}
			worker := &failoverMarkedProjectRepo{failoverStubWorkerRepo: repo, project: tc.project}
			svc := NewWorkerService(failoverStubTx{}, worker, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
			if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
				t.Fatalf("RunCreditFailoverTick: %v", err)
			}
			var params map[string]any
			if len(repo.actions) > 0 {
				if err := json.Unmarshal(repo.actions[0].Parameters, &params); err != nil {
					t.Fatalf("unmarshal spawn params: %v", err)
				}
			}
			gotTool, _ := params["tool"].(string)
			gotModel, _ := params["model"].(string)
			if gotTool != tc.wantTool || gotModel != tc.wantModel || len(repo.handoffs) != len(repo.actions) {
				t.Fatalf("successor %q/%q with %d actions and %d handoffs, want %q/%q",
					gotTool, gotModel, len(repo.actions), len(repo.handoffs), tc.wantTool, tc.wantModel)
			}
			if repo.sysMsgs != tc.wantAlerts {
				t.Fatalf("alerts = %d, want %d", repo.sysMsgs, tc.wantAlerts)
			}
		})
	}
}
