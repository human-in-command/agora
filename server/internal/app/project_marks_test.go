package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
)

type markedOrchRepo struct {
	*lot1aOrchRepo
	projects []domain.ProjectIndexRepo
}

func (r *markedOrchRepo) LoadMarkedProjects(_ context.Context, _ int64) (*domain.ProjectIndex, error) {
	return domain.NewProjectIndex(r.projects, nil, nil, []domain.ProjectIndexPresence{
		{RepositoryID: 1, MachineID: 10, Path: "/home/dev/client-site"},
		{RepositoryID: 2, MachineID: 10, Path: "/home/dev/home-site"},
		{RepositoryID: 3, MachineID: 10, Path: "/home/dev/plain-site"},
	}), nil
}

func (r *markedOrchRepo) LoadSessionProjectInput(_ context.Context, sessionID int64) (domain.SessionProjectInput, error) {
	return domain.SessionProjectInput{CWD: "/home/dev/client-site", MachineID: 10}, nil
}

func TestLaunchesAndHandoffsFollowDataMarks(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	const repos = `"repositories":[
		{"name":"client-folder","path":"/home/dev/client-site"},
		{"name":"home-site","path":"/home/dev/home-site"},
		{"name":"plain-site","path":"/home/dev/plain-site"}]`
	base := &lot1aOrchRepo{
		installations: []domain.Installation{
			{ID: 1, MachineID: 10, MachineName: "devbox", Tool: "claude-code", Capabilities: []byte(`{` + repos + `,"models":[
				{"id":"claude-sonnet-5-5"},{"id":"claude-opus-5-5"}]}`)},
			{ID: 2, MachineID: 10, MachineName: "devbox", Tool: "cursor-agent", Capabilities: []byte(`{` + repos + `,"models":[
				{"id":"auto","label":"Auto","default":true},
				{"id":"claude-sonnet-5-5-medium","label":"Sonnet"},
				{"id":"claude-opus-5-5-high","label":"Opus"},
				{"id":"claude-fable-5-2-high","label":"Fable (NO ZDR)"}]}`)},
		},
		choices: []domain.InventoryChoice{
			{MachineID: 10, Kind: "repository", Key: "/home/dev/client-site", State: "confirmed"},
			{MachineID: 10, Kind: "repository", Key: "/home/dev/home-site", State: "confirmed"},
			{MachineID: 10, Kind: "repository", Key: "/home/dev/plain-site", State: "confirmed"},
		},
		toolAccounts: []domain.ToolAccount{
			{ID: 1, OwnerUserID: 1, Provider: "anthropic"},
			{ID: 2, OwnerUserID: 1, Provider: "cursor", ZDR: domain.ZDRMarkYes, Supervised: true},
		},
	}
	repo := &markedOrchRepo{lot1aOrchRepo: base, projects: []domain.ProjectIndexRepo{
		{ID: 1, CanonicalKey: "k1", DisplayName: "Client site", ClientZDR: true},
		{ID: 2, CanonicalKey: "k2", DisplayName: "home-site", NoSupervised: true},
		{ID: 3, CanonicalKey: "k3", DisplayName: "plain-site", ContextTags: []string{"personal"}},
	}}
	machines := &lot1aMachineRepo{machines: map[string]domain.Machine{"devbox": {ID: 10, OwnerUserID: 1, Name: "devbox"}}}
	sessions := &lot1aSessionRepo{sessions: map[int64]domain.SessionDetail{
		501: {
			Session:   domain.Session{ID: 501, AgentID: 11, Code: "s501x", Adapter: "claude-code", CWD: "/home/dev/client-site", LastSeenAt: now},
			AgentName: "dev", AgentType: "claude-code", Repo: "client-folder", MachineID: 10, MachineName: "devbox", OwnerUserID: 1,
		},
	}}
	svc := NewOrchestrationService(stubTxManager{}, repo, machines, sessions, nil, &recordingEventBus{}, &stubClock{now: now})
	op := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}
	launch := func(in LaunchSessionInput) (LaunchSessionResult, error) {
		in.Machine, in.Role = "devbox", "worker"
		return svc.LaunchSession(ctx, op, in)
	}

	// Client project: the folder is known by its declared path, whatever its name.
	for _, in := range []LaunchSessionInput{
		{Repo: "client-folder", Tool: "claude-code"},
		{Repo: "client-folder", Model: "claude-opus-5-5-high", Tool: "claude-code"},
		{CWD: "/home/dev/client-site/sub", Tool: "claude-code"},
		{Repo: "client-folder", Tool: "cursor-agent", Model: "claude-fable-5-2-high"},
		{Repo: "client-folder", Tool: "cursor-agent", Model: "auto"},
	} {
		_, err := launch(in)
		assertRefusal(t, err, 409, domain.CodeClientZDRRequired)
	}
	for name, tc := range map[string]struct {
		in    LaunchSessionInput
		model string
	}{
		"nothing asked": {LaunchSessionInput{Repo: "client-folder"}, "claude-sonnet-5-5-medium"},
		"a level":       {LaunchSessionInput{Repo: "client-folder", Level: "expert"}, "claude-opus-5-5-high"},
		"the tool":      {LaunchSessionInput{Repo: "client-folder", Tool: "cursor-agent"}, "claude-sonnet-5-5-medium"},
		"a model":       {LaunchSessionInput{Repo: "client-folder", Model: "claude-sonnet-5-5"}, "claude-sonnet-5-5-medium"},
	} {
		res, err := launch(tc.in)
		if err != nil || res.ChosenTool != "cursor-agent" || res.ChosenModel != tc.model || res.LevelFallback != nil {
			t.Fatalf("%s: res=%+v err=%v, want cursor-agent %s", name, res, err, tc.model)
		}
	}

	// A project closed to supervised subscriptions; its tags play no part.
	_, err := launch(LaunchSessionInput{Repo: "home-site", Tool: "cursor-agent"})
	assertRefusal(t, err, 409, domain.CodeSupervisedRefused)
	res, err := launch(LaunchSessionInput{Repo: "plain-site", Tool: "cursor-agent"})
	if err != nil || res.Warning != "" {
		t.Fatalf("plain-site: warning=%q err=%v", res.Warning, err)
	}
	if res, err = launch(LaunchSessionInput{Repo: "home-site", Tool: "claude-code"}); err != nil || res.Warning != "" {
		t.Fatalf("home-site on claude-code: warning=%q err=%v", res.Warning, err)
	}

	// Agora picks the least full subscription, a supervised one included, but not for a
	// launch tied to no project; naming it is enough.
	almostFull, low := 95.0, 10.0
	base.quotas = []domain.QuotaWindow{
		{ToolAccountID: 1, WindowName: "week", Utilization: &almostFull, MeasuredAt: now},
		{ToolAccountID: 2, WindowName: "month", Utilization: &low, MeasuredAt: now},
	}
	for name, tc := range map[string]struct {
		in   LaunchSessionInput
		tool string
	}{
		"known project":     {LaunchSessionInput{Repo: "plain-site"}, "cursor-agent"},
		"closed project":    {LaunchSessionInput{Repo: "home-site"}, "claude-code"},
		"no project":        {LaunchSessionInput{}, "claude-code"},
		"no project, named": {LaunchSessionInput{Tool: "cursor-agent"}, "cursor-agent"},
	} {
		if res, err := launch(tc.in); err != nil || res.ChosenTool != tc.tool {
			t.Fatalf("%s: tool=%q err=%v, want %s", name, res.ChosenTool, err, tc.tool)
		}
	}
	base.quotas = nil

	// Handoff of a session running on a subscription the project refuses.
	_, err = svc.RequestHandoff(ctx, op, 501, RequestHandoffInput{Tool: "claude-code", Reason: "relay"})
	assertRefusal(t, err, 409, domain.CodeClientZDRRequired)
	handoff, err := svc.RequestHandoff(ctx, op, 501, RequestHandoffInput{Tool: "cursor-agent", Reason: "relay"})
	if err != nil {
		t.Fatalf("handoff to cursor-agent: %v", err)
	}
	var params map[string]any
	if err := json.Unmarshal(handoff.Parameters, &params); err != nil || params["model"] != "claude-sonnet-5-5-medium" {
		t.Fatalf("handoff parameters = %v (err=%v), want a ZDR model named", params, err)
	}

	// Out of credit: the work waits, nothing else is picked.
	full := 100.0
	base.quotas = []domain.QuotaWindow{{ToolAccountID: 2, WindowName: "month", Utilization: &full, MeasuredAt: now}}
	_, err = launch(LaunchSessionInput{Repo: "client-folder", Level: "standard"})
	assertRefusal(t, err, 409, domain.CodeClientZDRRequired)
	if !strings.Contains(err.Error(), "credit") {
		t.Fatalf("refusal %q does not say why", err.Error())
	}

	// The same project without its mark: nothing is refused any more.
	repo.projects[0].ClientZDR = false
	if _, err := launch(LaunchSessionInput{Repo: "client-folder", Tool: "claude-code"}); err != nil {
		t.Fatalf("unmarked project: %v", err)
	}
}
