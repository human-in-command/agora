package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
)

// levelChainRepo gives a session the launch it is said to have been given, and the
// model and effort it is said to run now.
type levelChainRepo struct {
	*lot1aOrchRepo
	spawn            *domain.Action
	model, reasoning string
}

func (r *levelChainRepo) GetSessionLastSpawnAction(context.Context, int64) (*domain.Action, error) {
	return r.spawn, nil
}

func (r *levelChainRepo) GetSessionHandoffMetadata(context.Context, int64) (string, string, *int64, error) {
	return r.model, r.reasoning, nil, nil
}

// launchedAs is the spawn action of a session launched with these parameters.
func launchedAs(t *testing.T, params map[string]any) *domain.Action {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return &domain.Action{Parameters: raw, Depth: 1}
}

// A relay keeps the level the session was launched at while it runs the model of that
// launch, from one relay to the next; it follows the model otherwise, and without a
// level; a level named for the handoff wins.
func TestHandoffKeepsTheLevelOfTheLaunch(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	googleID := int64(20)
	util := 10.0
	resets := now.Add(2 * time.Hour)
	repo := &levelChainRepo{lot1aOrchRepo: &lot1aOrchRepo{
		installations: []domain.Installation{{
			ID: 1, MachineID: 10, MachineName: "devbox", Tool: "gemini", ToolAccountID: &googleID,
			Capabilities: []byte(`{"state":"confirmed"}`),
		}},
		toolAccounts: []domain.ToolAccount{{ID: googleID, OwnerUserID: 1, Provider: "google", Label: "Google", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid}},
		quotas:       []domain.QuotaWindow{{ToolAccountID: googleID, WindowName: "5h", Scope: "gemini", Utilization: &util, MeasuredAt: now, ResetsAt: &resets}},
	}}
	machines := &lot1aMachineRepo{machines: map[string]domain.Machine{"devbox": {ID: 10, OwnerUserID: 1, Name: "devbox"}}}
	sess := domain.SessionDetail{
		Session:   domain.Session{ID: 501, AgentID: 11, Code: "s501q", Adapter: "gemini", LastSeenAt: now},
		AgentName: "dev", AgentType: "gemini", MachineID: 10, MachineName: "devbox", OwnerUserID: 1,
	}
	sessions := &lot1aSessionRepo{sessions: map[int64]domain.SessionDetail{501: sess}}
	svc := NewOrchestrationService(stubTxManager{}, repo, machines, sessions, nil, &recordingEventBus{}, &stubClock{now: now})
	prepare := func(in RequestHandoffInput) preparedHandoff {
		t.Helper()
		in.Reason = "relay"
		prep, err := svc.prepareHandoffLaunch(ctx, sess, in)
		if err != nil {
			t.Fatalf("prepareHandoffLaunch: %v", err)
		}
		return prep
	}
	rankOf := func(prep preparedHandoff) int { return domain.ModelRank("gemini", prep.Model) }

	// Launched at expert on a standard model: relayed twice at expert, the second time
	// from the launch the first relay wrote.
	repo.model = "gemini-4-hydrogen-medium"
	repo.spawn = launchedAs(t, map[string]any{"tool": "gemini", "model": repo.model, "level": "expert"})
	first := prepare(RequestHandoffInput{})
	if first.Level != "expert" || rankOf(first) != domain.ExpertRank {
		t.Fatalf("first relay: level %q, model %q (rank %d), want expert", first.Level, first.Model, rankOf(first))
	}
	next := map[string]any{"tool": first.Tool, "model": first.Model}
	applyHandoffOptionalParams(next, first, 0)
	repo.model, repo.reasoning, repo.spawn = first.Model, first.Reasoning, launchedAs(t, next)
	second := prepare(RequestHandoffInput{})
	if second.Level != "expert" || rankOf(second) != domain.ExpertRank {
		t.Fatalf("second relay: level %q, model %q (rank %d), want expert", second.Level, second.Model, rankOf(second))
	}

	// The model changed since the launch: the level follows the model, and the stale
	// level is not carried on.
	repo.model, repo.reasoning = "gemini-4-hydrogen-medium", ""
	changed := prepare(RequestHandoffInput{})
	if changed.Level != "" || rankOf(changed) != domain.StandardRank {
		t.Fatalf("model changed: level %q, model %q (rank %d), want no level and standard", changed.Level, changed.Model, rankOf(changed))
	}

	// A launch without a level follows the model.
	repo.spawn = launchedAs(t, map[string]any{"tool": "gemini", "model": "gemini-4-hydrogen-medium"})
	plain := prepare(RequestHandoffInput{})
	if plain.Level != "" || rankOf(plain) != domain.StandardRank {
		t.Fatalf("no level: level %q, model %q (rank %d), want no level and standard", plain.Level, plain.Model, rankOf(plain))
	}

	// A level named for the handoff wins; max is never taken back on its own.
	repo.spawn = launchedAs(t, map[string]any{"tool": "gemini", "model": "gemini-4-hydrogen-medium", "level": "expert"})
	named := prepare(RequestHandoffInput{Level: "basic"})
	if named.Level != "basic" || rankOf(named) != domain.BasicRank {
		t.Fatalf("named level: level %q, model %q (rank %d), want basic", named.Level, named.Model, rankOf(named))
	}
	repo.spawn = launchedAs(t, map[string]any{"tool": "gemini", "model": "gemini-4-hydrogen-medium", "level": "max"})
	capped := prepare(RequestHandoffInput{})
	if rankOf(capped) != domain.StandardRank || capped.Level != "" {
		t.Fatalf("a max launch level was taken back: model %q (rank %d), level %q recorded", capped.Model, rankOf(capped), capped.Level)
	}
	// Nor is it recorded for the wake-up of a sleeping session.
	if kept := svc.keptSetupHandoff(ctx, sess); kept.Level != "" {
		t.Fatalf("a max launch level was kept for the wake-up: %q", kept.Level)
	}

	// A launch that recorded no model cannot be told from a changed one: nothing is kept.
	repo.spawn = launchedAs(t, map[string]any{"tool": "gemini", "level": "expert"})
	if blind := prepare(RequestHandoffInput{}); blind.Level != "" || rankOf(blind) != domain.StandardRank {
		t.Fatalf("launch without a model: level %q, model %q (rank %d), want none and standard", blind.Level, blind.Model, rankOf(blind))
	}

	// The level kept is picked for a tool or an effort named alone, but recorded only when
	// no effort was asked: the model that effort gives may be of another level.
	repo.spawn = launchedAs(t, map[string]any{"tool": "gemini", "model": "gemini-4-hydrogen-medium", "level": "expert"})
	if byTool := prepare(RequestHandoffInput{Tool: "gemini"}); byTool.Level != "expert" || rankOf(byTool) != domain.ExpertRank {
		t.Fatalf("tool named: level %q, model %q (rank %d), want expert", byTool.Level, byTool.Model, rankOf(byTool))
	}
	if byEffort := prepare(RequestHandoffInput{Reasoning: "high"}); byEffort.Level != "" {
		t.Fatalf("effort named: level %q recorded, want none", byEffort.Level)
	}
	if kept := svc.keptSetupHandoff(ctx, sess); kept.Level != "expert" {
		t.Fatalf("wake-up keeps level %q, want expert", kept.Level)
	}
}
