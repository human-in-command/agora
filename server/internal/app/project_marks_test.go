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
	projects    []domain.ProjectIndexRepo
	sessionCWDs map[int64]string
}

func (r *markedOrchRepo) LoadMarkedProjects(_ context.Context, _ int64) (*domain.ProjectIndex, error) {
	return domain.NewProjectIndex(r.projects, nil, nil, []domain.ProjectIndexPresence{
		{RepositoryID: 1, MachineID: 10, Path: "/home/dev/client-site"},
		{RepositoryID: 2, MachineID: 10, Path: "/home/dev/home-site"},
		{RepositoryID: 3, MachineID: 10, Path: "/home/dev/plain-site"},
	}), nil
}

func (r *markedOrchRepo) LoadSessionProjectInput(_ context.Context, sessionID int64) (domain.SessionProjectInput, error) {
	cwd := "/home/dev/client-site"
	if r.sessionCWDs != nil && r.sessionCWDs[sessionID] != "" {
		cwd = r.sessionCWDs[sessionID]
	}
	return domain.SessionProjectInput{CWD: cwd, MachineID: 10}, nil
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
		{ID: 3, CanonicalKey: "k3", DisplayName: "plain-site", Spaces: []string{"personal"}},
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

func TestMultiAccountLaunchesAndHandoffsFollowDataMarks(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	const repos = `"repositories":[
		{"name":"client-folder","path":"/home/dev/client-site"},
		{"name":"home-site","path":"/home/dev/home-site"}]`
	primaryID := int64(10)
	primaryUtil, secondaryUtil := 20.0, 5.0
	base := &lot1aOrchRepo{
		installations: []domain.Installation{
			{
				ID:            3,
				MachineID:     10,
				MachineName:   "devbox",
				Tool:          "opencode",
				ToolAccountID: &primaryID,
				Capabilities:  []byte(`{` + repos + `,"models":[{"id":"auto","label":"Auto","default":true},"opencode/muse-ember-1.1-free","` + domain.OpenRouterFreeRouter + `"]}`),
				Accounts: []domain.InstallationAccount{
					{InstallationID: 3, ToolAccountID: 10, Models: []byte(`["opencode/muse-ember-1.1-free"]`)},
					{InstallationID: 3, ToolAccountID: 11, Models: []byte(`["` + domain.OpenRouterFreeRouter + `"]`)},
				},
			},
		},
		choices: []domain.InventoryChoice{
			{MachineID: 10, Kind: "repository", Key: "/home/dev/client-site", State: "confirmed"},
			{MachineID: 10, Kind: "repository", Key: "/home/dev/home-site", State: "confirmed"},
			{MachineID: 10, Kind: domain.ChoiceKindRepositoryZDR, Key: "/home/dev/home-site", State: domain.ChoiceStateExcluded},
		},
		toolAccounts: []domain.ToolAccount{
			{ID: 10, OwnerUserID: 1, Provider: "opencode", ZDR: domain.ZDRMarkYes, Supervised: false},
			{ID: 11, OwnerUserID: 1, Provider: "openrouter", ZDR: domain.ZDRMarkNo, Supervised: true},
		},
		quotas: []domain.QuotaWindow{
			{ToolAccountID: 10, WindowName: "day", Utilization: &primaryUtil, MeasuredAt: now},
			{ToolAccountID: 11, WindowName: "day", Utilization: &secondaryUtil, MeasuredAt: now},
		},
	}
	repo := &markedOrchRepo{
		lot1aOrchRepo: base,
		projects: []domain.ProjectIndexRepo{
			{ID: 1, CanonicalKey: "k1", DisplayName: "Client site", ClientZDR: true},
			{ID: 2, CanonicalKey: "k2", DisplayName: "home-site", NoSupervised: true},
		},
		sessionCWDs: map[int64]string{
			501: "/home/dev/client-site",
			502: "/home/dev/home-site",
		},
	}
	machines := &lot1aMachineRepo{machines: map[string]domain.Machine{"devbox": {ID: 10, OwnerUserID: 1, Name: "devbox"}}}
	sessions := &lot1aSessionRepo{sessions: map[int64]domain.SessionDetail{
		501: {
			Session:   domain.Session{ID: 501, AgentID: 11, Code: "s501m", Adapter: "opencode", CWD: "/home/dev/client-site", LastSeenAt: now},
			AgentName: "dev", AgentType: "opencode", Repo: "client-folder", MachineID: 10, MachineName: "devbox", OwnerUserID: 1,
		},
		502: {
			Session:   domain.Session{ID: 502, AgentID: 12, Code: "s502m", Adapter: "opencode", CWD: "/home/dev/home-site", LastSeenAt: now},
			AgentName: "dev", AgentType: "opencode", Repo: "home-site", MachineID: 10, MachineName: "devbox", OwnerUserID: 1,
		},
	}}
	svc := NewOrchestrationService(stubTxManager{}, repo, machines, sessions, nil, &recordingEventBus{}, &stubClock{now: now})
	op := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}
	launch := func(in LaunchSessionInput) (LaunchSessionResult, error) {
		in.Machine, in.Role = "devbox", "worker"
		return svc.LaunchSession(ctx, op, in)
	}

	// ClientZDR: secondary non-ZDR account model and tool-own-pick are refused;
	// automatic and named-tool selection pick the ZDR primary account model.
	for _, in := range []LaunchSessionInput{
		{Repo: "client-folder", Tool: "opencode", Model: domain.OpenRouterFreeRouter},
		{Repo: "client-folder", Model: domain.OpenRouterFreeRouter},
		{Repo: "client-folder", Tool: "opencode", Model: "auto"},
	} {
		_, err := launch(in)
		assertRefusal(t, err, 409, domain.CodeClientZDRRequired)
	}
	for name, in := range map[string]LaunchSessionInput{
		"automatic standard": {Repo: "client-folder", Level: "standard"},
		"named tool":         {Repo: "client-folder", Tool: "opencode"},
	} {
		res, err := launch(in)
		if err != nil || res.ChosenTool != "opencode" || res.ChosenModel != "opencode/muse-ember-1.1-free" {
			t.Fatalf("ClientZDR %s: res=%+v err=%v, want opencode opencode/muse-ember-1.1-free", name, res, err)
		}
	}

	// NoSupervised: secondary supervised account model is refused; automatic and
	// named-tool selection never pick OpenRouterFreeRouter despite its lower utilization.
	for _, in := range []LaunchSessionInput{
		{Repo: "home-site", Tool: "opencode", Model: domain.OpenRouterFreeRouter},
		{Repo: "home-site", Model: domain.OpenRouterFreeRouter},
	} {
		_, err := launch(in)
		assertRefusal(t, err, 409, domain.CodeSupervisedRefused)
	}
	for name, in := range map[string]LaunchSessionInput{
		"automatic standard": {Repo: "home-site", Level: "standard"},
		"named tool":         {Repo: "home-site", Tool: "opencode"},
	} {
		res, err := launch(in)
		if err != nil || res.ChosenTool != "opencode" || res.ChosenModel != "opencode/muse-ember-1.1-free" {
			t.Fatalf("NoSupervised %s: res=%+v err=%v, want opencode opencode/muse-ember-1.1-free", name, res, err)
		}
	}

	// Handoffs: explicit secondary account model is refused; automatic/named-tool
	// handoff resolves to the compliant primary account model.
	_, err := svc.RequestHandoff(ctx, op, 501, RequestHandoffInput{Tool: "opencode", Model: domain.OpenRouterFreeRouter, Reason: "relay"})
	assertRefusal(t, err, 409, domain.CodeClientZDRRequired)
	handoff, err := svc.RequestHandoff(ctx, op, 501, RequestHandoffInput{Tool: "opencode", Reason: "relay"})
	if err != nil {
		t.Fatalf("ClientZDR handoff to opencode: %v", err)
	}
	var params map[string]any
	if err := json.Unmarshal(handoff.Parameters, &params); err != nil || params["model"] != "opencode/muse-ember-1.1-free" {
		t.Fatalf("ClientZDR handoff parameters = %v (err=%v), want opencode/muse-ember-1.1-free", params, err)
	}

	_, err = svc.RequestHandoff(ctx, op, 502, RequestHandoffInput{Tool: "opencode", Model: domain.OpenRouterFreeRouter, Reason: "relay"})
	assertRefusal(t, err, 409, domain.CodeSupervisedRefused)
	_, err = svc.RequestHandoff(ctx, op, 502, RequestHandoffInput{Tool: "opencode", Model: "auto", Reason: "relay"})
	assertRefusal(t, err, 409, domain.CodeSupervisedRefused)
	handoff, err = svc.RequestHandoff(ctx, op, 502, RequestHandoffInput{Tool: "opencode", Level: "standard", Reason: "relay"})
	if err != nil {
		t.Fatalf("NoSupervised handoff to opencode: %v", err)
	}
	params = nil
	if err := json.Unmarshal(handoff.Parameters, &params); err != nil || params["model"] != "opencode/muse-ember-1.1-free" {
		t.Fatalf("NoSupervised handoff parameters = %v (err=%v), want opencode/muse-ember-1.1-free", params, err)
	}
}
