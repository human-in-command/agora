package domain

import (
	"strings"
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestNormalizeRemoteAndFallbackKey(t *testing.T) {
	t.Parallel()

	aliases := map[string]string{
		"forge.lan":       "forge.local",
		"git.example.org": "forge.lan",
	}

	cases := []struct {
		name   string
		remote string
		want   string
	}{
		{"ssh scp style", "git@forge.local:Org/Billing-Core.git", "forge.local/org/billing-core"},
		{"https with alias", "https://git.example.org:8443/Org/Repo.git", "forge.local/org/repo"},
		{"ssh url", "ssh://git@forge.lan:2222/team/app", "forge.local/team/app"},
		{"bare host path", "forge.local/org/app.git", "forge.local/org/app"},
		{"local path rejected", "/srv/repos/app", ""},
		{"empty", "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := NormalizeRemote(tc.remote, aliases); got != tc.want {
				t.Fatalf("NormalizeRemote(%q) = %q, want %q", tc.remote, got, tc.want)
			}
		})
	}

	if got := FallbackRepoKey("Workstation-1", "/srv/repos/app/"); got != "local:workstation-1:/srv/repos/app" {
		t.Fatalf("FallbackRepoKey = %q", got)
	}
	if got := NormalizeRepoSlug("org/My_Repo Name/"); got != "my-repo-name" {
		t.Fatalf("NormalizeRepoSlug = %q", got)
	}
}

func TestCheckSheetPreflight(t *testing.T) {
	t.Parallel()

	opts := PreflightOptions{
		OwnDisplayName:    "billing-core",
		OtherDisplayNames: []string{"treasury-ledger", "billing-core"},
		MachineNames:      []string{"workstation", "build-node-1"},
		ForgeHosts:        []string{"forge.local"},
		OtherKeys:         []string{"forge.local/org/treasury-ledger"},
	}

	clean := ShowableSheet{
		Title:            "Billing Core Service",
		Mission:          "Handle invoice generation and ledger settlement",
		Purpose:          "Authoritative billing engine running on the server.",
		WhatToAsk:        []string{"invoicing", "daily reconciliation at 14:30"},
		Responsibilities: "Generate invoices and reconcile ledger entries on the workstation.",
		OutOfScope:       []string{"payroll"},
	}
	if issues := CheckSheetPreflight(clean, opts); len(issues) != 0 {
		t.Fatalf("expected clean sheet, got issues: %+v", issues)
	}

	dirty := ShowableSheet{
		Title:            "Billing on Workstation",
		Mission:          "Contact ops@workstation or treasury-ledger for help",
		Purpose:          "Runs at 10.0.0.5:8081 and localhost with port 9090",
		WhatToAsk:        []string{"check /srv/repos/billing and ~/secrets and C:\\data\\keys"},
		Responsibilities: "Clone from https://forge.local/org/treasury-ledger or api.internal.org",
		OutOfScope:       []string{"build-node-1 deployments"},
	}
	issues := CheckSheetPreflight(dirty, opts)
	kinds := make(map[string]bool)
	for _, iss := range issues {
		kinds[iss.Kind] = true
	}
	for _, wantKind := range []string{
		"machine_name", "agent_handle", "other_repository",
		"ip_address", "port", "path", "forge_host", "repository_key", "domain",
	} {
		if !kinds[wantKind] {
			t.Fatalf("expected preflight issue kind %q, got kinds=%v (issues=%+v)", wantKind, kinds, issues)
		}
	}
}

func TestRankWhoHandles(t *testing.T) {
	t.Parallel()

	billingID := int64(1)
	treasuryID := int64(2)
	archiveID := int64(3)

	entries := []RepoSearchEntry{
		{
			RepositoryID:  billingID,
			DisplayName:   "billing-core",
			Title:         "Billing Core",
			Mission:       "Invoice generation and settlement",
			WhatToAsk:     []string{"invoicing", "billing"},
			OutOfScope:    []string{"wire transfers"},
			Status:        "active",
			ActivityScore: 20,
			References: []ReferenceEntry{
				{Topic: "wire transfers", TargetRepositoryID: &treasuryID, Note: "treasury handles wires"},
			},
		},
		{
			RepositoryID:  treasuryID,
			DisplayName:   "treasury",
			Title:         "Treasury Engine",
			Mission:       "Bank accounts and cash management",
			Status:        "active",
			ActivityScore: 5,
		},
		{
			RepositoryID:  archiveID,
			DisplayName:   "legacy-billing",
			Title:         "Legacy Billing",
			Mission:       "Old invoicing system",
			Status:        "archived",
			ActivityScore: 100,
		},
	}

	// Direct handle beats archived (ignored).
	res := RankWhoHandles(entries, "invoicing")
	if len(res.Results) != 1 || res.Results[0].RepositoryID != billingID || res.Results[0].MatchKind != "handles" {
		t.Fatalf("unexpected who-handles(invoicing): %+v", res)
	}

	// Referred beats out_of_scope.
	resWire := RankWhoHandles(entries, "wire transfers")
	if len(resWire.Results) != 2 {
		t.Fatalf("expected 2 results for wire transfers, got %+v", resWire.Results)
	}
	if resWire.Results[0].RepositoryID != treasuryID || resWire.Results[0].MatchKind != "referred" {
		t.Fatalf("expected treasury referred first, got %+v", resWire.Results[0])
	}
	if resWire.Results[1].RepositoryID != billingID || resWire.Results[1].MatchKind != "out_of_scope" {
		t.Fatalf("expected billing out_of_scope second, got %+v", resWire.Results[1])
	}

	// Urbanisation hint when no match.
	resHint := RankWhoHandles(entries, "8081")
	if len(resHint.Results) != 0 || resHint.Hint == nil {
		t.Fatalf("expected urbanisation hint for port query, got %+v", resHint)
	}

	// ActivityBoost is bounded 0..6.
	if ActivityBoost(0) != 0 || ActivityBoost(10000) != 6 {
		t.Fatalf("unexpected ActivityBoost bounds: 0->%d, 10000->%d", ActivityBoost(0), ActivityBoost(10000))
	}
}

func TestComputeZDRRequired(t *testing.T) {
	t.Parallel()

	// No active presences -> safe default true.
	if !ComputeZDRRequired(nil, nil) {
		t.Fatalf("expected ZDR true when no presences exist")
	}

	p1 := RepositoryPresence{MachineID: 10, Path: "/srv/repos/open-lib/"}
	p2 := RepositoryPresence{MachineID: 11, Path: "/srv/repos/private-copy"}
	archivedAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	pArchived := RepositoryPresence{MachineID: 12, Path: "/srv/repos/old", ArchivedAt: &archivedAt}

	choices := map[int64]map[string]string{
		10: {"/srv/repos/open-lib": "excluded"},
	}

	// All active presences excluded -> false.
	if ComputeZDRRequired([]RepositoryPresence{p1, pArchived}, choices) {
		t.Fatalf("expected ZDR false when all active presences are excluded")
	}

	// One active presence not excluded -> true.
	if !ComputeZDRRequired([]RepositoryPresence{p1, p2}, choices) {
		t.Fatalf("expected ZDR true when any active presence is not excluded")
	}
}

func TestDetectEditAlertAndExposureAuditAndGuards(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	prevHuman := &RepositorySheetVersion{
		RepositoryID: 1,
		Version:      1,
		Title:        "Old",
		Mission:      "Old mission",
		AuthorKind:   "human",
		AuthorLabel:  "owner@agora",
		CreatedAt:    now.Add(-2 * time.Hour),
	}
	nextAgent := RepositorySheetVersion{
		RepositoryID: 1,
		Version:      2,
		Title:        "New",
		Mission:      "Old mission",
		AuthorKind:   "agent",
		AuthorLabel:  "dev@host",
		CreatedAt:    now,
	}
	alert := DetectEditAlert(prevHuman, nextAgent, now)
	if alert == nil || alert.Kind != "human_version_modified" {
		t.Fatalf("expected human_version_modified alert, got %+v", alert)
	}

	exp := &ServiceExposure{Public: true, AuthRequired: false, BindScope: "public"}
	audit := AuditServiceExposure(exp, "link", "partner")
	if audit == nil || !audit.DangerousGap {
		t.Fatalf("expected dangerous_gap=true, got %+v", audit)
	}

	// Collector-only and human-only guards.
	if ref := CheckCollectorOnly(Actor{Kind: ActorSession}); ref == nil || ref.Code != apiv3.CodeCollectorOnly {
		t.Fatalf("expected collector_only refusal for session, got %+v", ref)
	}
	if ref := CheckCollectorOnly(Actor{Kind: ActorMachine}); ref != nil {
		t.Fatalf("expected collector allowed for machine, got %+v", ref)
	}
	if ref := CheckHumanOperatorOnly(Actor{Kind: ActorSession, UserID: 1}, apiv3.CodeHumanOnly, "no", "ui"); ref == nil || ref.Status != 403 {
		t.Fatalf("expected 403 for session on human-only action, got %+v", ref)
	}
	if ref := CheckHumanOperatorOnly(Actor{Kind: ActorMachine, UserID: 1}, apiv3.CodeHumanOnly, "no", "ui"); ref == nil || ref.Status != 403 {
		t.Fatalf("expected 403 for machine on human-only action, got %+v", ref)
	}
	if ref := CheckHumanOperatorOnly(Actor{Kind: ActorOperator, UserID: 1}, apiv3.CodeHumanOnly, "no", "ui"); ref != nil {
		t.Fatalf("expected operator allowed on human-only action, got %+v", ref)
	}
}

func TestEndOfSessionDecideGuards(t *testing.T) {
	t.Parallel()

	active := &EndOfSessionRepoView{ID: 7, DisplayName: " tools/agora ", Status: "active", CurrentVersion: 3}
	base := EndOfSessionInput{MergedOnMain: true, Repo: active, MainBranch: "main", CommandAccess: true}
	with := func(f func(*EndOfSessionInput)) EndOfSessionInput {
		in := base
		f(&in)
		return in
	}
	cases := []struct {
		name   string
		in     EndOfSessionInput
		reason string
	}{
		{"already asked wins", with(func(i *EndOfSessionInput) { i.AlreadyAsked = true; i.IsLiaison = true }), "already_asked"},
		{"liaison", with(func(i *EndOfSessionInput) { i.IsLiaison = true }), "liaison"},
		{"not merged", with(func(i *EndOfSessionInput) { i.MergedOnMain = false }), "not_merged"},
		{"untracked", with(func(i *EndOfSessionInput) { i.Repo = nil }), "no_repository"},
		{"archived", with(func(i *EndOfSessionInput) {
			i.Repo = &EndOfSessionRepoView{ID: 1, DisplayName: "x", Status: "archived"}
		}), "archived"},
		{"already updated", with(func(i *EndOfSessionInput) { i.AlreadyUpdatedInSession = true }), "already_updated"},
	}
	for _, tc := range cases {
		got := EndOfSessionDecide(tc.in)
		if got.Ask || got.Reason != tc.reason {
			t.Errorf("%s: got ask=%v reason=%q, want ask=false reason=%q", tc.name, got.Ask, got.Reason, tc.reason)
		}
	}
}

func TestEndOfSessionDecideAskFields(t *testing.T) {
	t.Parallel()

	repo := &EndOfSessionRepoView{ID: 7, DisplayName: " tools/agora ", CurrentVersion: 3}
	got := EndOfSessionDecide(EndOfSessionInput{MergedOnMain: true, Repo: repo, CommandAccess: true})
	if !got.Ask || got.RepositoryID != 7 || got.DisplayName != "tools/agora" || got.CurrentVersion != 3 {
		t.Fatalf("unexpected decision: %+v", got)
	}
	if got.Edit != "agora projects edit tools/agora ..." || got.Verify != "agora projects verify tools/agora" {
		t.Fatalf("unexpected command hints: %+v", got)
	}
	if got.Question == "" || !containsAll(got.Question, "`main`", "agora projects verify tools/agora") {
		t.Fatalf("question missing branch or verify hint: %q", got.Question)
	}

	api := EndOfSessionDecide(EndOfSessionInput{MergedOnMain: true, Repo: repo, MainBranch: "trunk", CommandAccess: false})
	if api.Verify != "POST /api/v3/projects/7/verify" || !containsAll(api.Question, "`trunk`", "PUT /api/v3/projects/7/sheet") {
		t.Fatalf("API variant mismatch: %+v", api)
	}

	fresh := EndOfSessionDecide(EndOfSessionInput{MergedOnMain: true, Repo: &EndOfSessionRepoView{ID: 9, DisplayName: "new", CurrentVersion: 0}, CommandAccess: true})
	if !fresh.Ask || fresh.Describe == "" || !containsAll(fresh.Question, "no directory sheet yet", "agora projects describe new") {
		t.Fatalf("no-sheet decision mismatch: %+v", fresh)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func TestIsRepositoryIgnored(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		keys []string
		root string
		cwd  string
		repo string
		want bool
	}{
		{"path key matches root", []string{"/srv/repos/app"}, "/srv/repos/app", "", "", true},
		{"path key matches worktree below", []string{"/srv/repos/app/"}, "", "/srv/repos/app/.worktrees/x", "", true},
		{"path key is not a prefix of a sibling", []string{"/srv/repos/app"}, "/srv/repos/app-two", "", "", false},
		{"bare name matches repo slug", []string{"Agora"}, "", "", "agora", true},
		{"bare name matches cwd basename", []string{"agora"}, "", "/home/u/agora", "other", true},
		{"none is never a name", []string{"none"}, "", "", "none", false},
		{"no keys", nil, "/a", "/a", "a", false},
	}
	for _, tc := range cases {
		if got := IsRepositoryIgnored(tc.keys, tc.root, tc.cwd, tc.repo); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestIsDisputeOverdueSevenDays(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	if IsDisputeOverdue("disputed", at(7*24*time.Hour), now) != true {
		t.Error("exactly 7 days must be overdue")
	}
	if IsDisputeOverdue("disputed", at(7*24*time.Hour-time.Second), now) {
		t.Error("just under 7 days must not be overdue")
	}
	if IsDisputeOverdue("to_review", at(30*24*time.Hour), now) || IsDisputeOverdue("disputed", nil, now) {
		t.Error("only a disputed mark with a timestamp can be overdue")
	}
}

func TestComputeSheetDiffIncludesReferences(t *testing.T) {
	t.Parallel()

	before := &RepositorySheetVersion{Title: "t", References: []ReferenceEntry{{Topic: "billing", TargetDisplayName: "core/billing", Note: "owner"}}}
	same := &RepositorySheetVersion{Title: "t", References: []ReferenceEntry{{Topic: "billing", TargetDisplayName: "core/billing", Note: "owner"}}}
	if d := ComputeSheetDiff(before, same); len(d) != 0 {
		t.Fatalf("identical references must not diff: %+v", d)
	}
	changed := &RepositorySheetVersion{Title: "t", References: []ReferenceEntry{{Topic: "billing", TargetDisplayName: "core/billing", Note: "moved"}}}
	d := ComputeSheetDiff(before, changed)
	if len(d) != 1 || d[0].Field != "references" {
		t.Fatalf("expected a single references diff, got %+v", d)
	}
	// A reference added by an agent is enough to raise a review alert for a human-written sheet.
	prev := RepositorySheetVersion{RepositoryID: 1, Version: 1, AuthorKind: "human", AuthorLabel: "owner", Title: "t"}
	next := RepositorySheetVersion{RepositoryID: 1, Version: 2, AuthorKind: "agent", AuthorLabel: "bot@box", Title: "t",
		References: []ReferenceEntry{{Topic: "x", TargetDisplayName: "y"}}}
	if a := DetectEditAlert(&prev, next, time.Now()); a == nil || a.Kind != "human_version_modified" {
		t.Fatalf("reference-only edit should alert, got %+v", a)
	}
}

func TestIsMachineOnlineWindows(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	ago := func(s int) *time.Time { v := now.Add(-time.Duration(s) * time.Second); return &v }
	cases := []struct {
		name string
		l    MachineLiveness
		want bool
	}{
		{"nothing known", MachineLiveness{}, false},
		{"fresh connector", MachineLiveness{ConnectorSeenAt: ago(60)}, true},
		{"stale connector", MachineLiveness{ConnectorSeenAt: ago(120)}, false},
		{"session within its longer window", MachineLiveness{ConnectorSeenAt: ago(600), SessionSeenAt: ago(150)}, true},
		{"stale session", MachineLiveness{SessionSeenAt: ago(181)}, false},
	}
	for _, tc := range cases {
		if got := IsMachineOnline(tc.l, now, MachineConnectorWindow, MachineSessionWindow); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestProjectExternalServiceStripsInternalFields(t *testing.T) {
	t.Parallel()

	pub := time.Now()
	in := PublishedService{
		ID: 3, OwnerUserID: 9, RepositoryID: 5, RepositoryDisplayName: "internal/name",
		PublicName: "Billing API", Description: "d", AudienceKind: "team", AudienceTarget: "core", State: "published",
		Exposure: &ServiceExposure{}, ExposureAudit: &ServiceExposureAudit{}, CreatedBy: "me", PublishedAt: &pub, PublishedBy: "me",
	}
	out := ProjectExternalService(in)
	if !out.External || out.RepositoryID != 0 || out.RepositoryDisplayName != "" || out.Exposure != nil || out.ExposureAudit != nil ||
		out.OwnerUserID != 0 || out.CreatedBy != "" || out.PublishedBy != "" {
		t.Fatalf("internal fields leaked: %+v", out)
	}
	if out.ID != 3 || out.PublicName != "Billing API" || out.AudienceTarget != "core" || out.PublishedAt == nil {
		t.Fatalf("catalog fields lost: %+v", out)
	}
}

func TestThreadContextTags(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   [][]string
		want []string
	}{
		{"no project", nil, []string{}},
		{"one work project", [][]string{{"work"}}, []string{"work"}},
		{"one personal project", [][]string{{"personal"}}, []string{"personal"}},
		{"two personal projects", [][]string{{"personal"}, {"personal"}}, []string{"personal"}},
		{"work and personal projects", [][]string{{"work"}, {"personal"}}, []string{"personal", "work"}},
		{"dual-tagged project", [][]string{{"personal", "work"}}, []string{"personal", "work"}},
		{"dual-tagged plus single-tagged project", [][]string{{"personal", "work"}, {"work"}}, []string{"personal", "work"}},
		{"one untagged project", [][]string{{}}, []string{}},
		{"two untagged projects", [][]string{{}, {}}, []string{}},
		{"tagged plus untagged project keeps classified tag", [][]string{{"personal"}, {}}, []string{"personal"}},
		{"unknown tag is ignored without erasing valid tag", [][]string{{"work"}, {"hobby"}}, []string{"work"}},
		{"only unknown tag yields empty", [][]string{{"hobby"}}, []string{}},
		{"case and spaces", [][]string{{" Work "}}, []string{"work"}},
	}
	for _, tc := range cases {
		got := ThreadContextTags(tc.in)
		if got == nil || strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: ThreadContextTags(%v) = %#v, want %#v", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestMergeContextTags(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		target, source []string
		want           []string
	}{
		{"both empty", nil, nil, []string{}},
		{"target empty inherits source", nil, []string{"personal"}, []string{"personal"}},
		{"source empty keeps target", []string{"work"}, nil, []string{"work"}},
		{"same tag deduplicated", []string{"work"}, []string{"work"}, []string{"work"}},
		{"disjoint tags form dual context", []string{"work"}, []string{"personal"}, []string{"personal", "work"}},
		{"dual plus single stays dual", []string{"personal", "work"}, []string{"personal"}, []string{"personal", "work"}},
	}
	for _, tc := range cases {
		got := MergeContextTags(tc.target, tc.source)
		if got == nil || strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: MergeContextTags(%v, %v) = %#v, want %#v", tc.name, tc.target, tc.source, got, tc.want)
		}
	}
}

func TestForeignSessionContextTags(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   [][]string
		want []string
	}{
		{"no affiliation", nil, []string{}},
		{"single personal thread", [][]string{{"personal"}}, []string{"personal"}},
		{"two work threads", [][]string{{"work"}, {"work"}}, []string{"work"}},
		{"personal thread and work thread", [][]string{{"personal"}, {"work"}}, []string{"personal", "work"}},
		{"personal thread and untagged thread stays visible", [][]string{{"personal"}, {}}, []string{}},
		{"unknown tag counts as untagged", [][]string{{"personal"}, {"other"}}, []string{}},
		{"case, spaces and dedup", [][]string{{" Work ", "work"}}, []string{"work"}},
	}
	for _, tc := range cases {
		got := ForeignSessionContextTags(tc.in)
		if got == nil || strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: ForeignSessionContextTags(%v) = %#v, want %#v", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestBuildPreflightOptionsExcludesMergedProjects(t *testing.T) {
	t.Parallel()

	survivingID := int64(1)
	absorbedID := int64(2)
	otherID := int64(4)

	surviving := Repository{ID: survivingID, DisplayName: "legacy-clone", CanonicalKey: "forge.local/org/legacy-clone"}
	absorbed := Repository{ID: absorbedID, DisplayName: "ProductName", CanonicalKey: "forge.local/org/productname", MergedIntoID: &survivingID}
	transitive := Repository{ID: 3, DisplayName: "product-beta", CanonicalKey: "forge.local/org/product-beta", MergedIntoID: &absorbedID}
	other := Repository{ID: otherID, DisplayName: "billing-service", CanonicalKey: "forge.local/org/billing-service"}
	otherAbsorbed := Repository{ID: 5, DisplayName: "billing-old", CanonicalKey: "forge.local/org/billing-old", MergedIntoID: &otherID}

	opts := BuildPreflightOptions(
		surviving,
		[]Repository{surviving, absorbed, transitive, other, otherAbsorbed},
		map[int64][]string{
			survivingID: {"forge.local/org/productname"},
			otherID:     {"forge.local/org/billing-alias"},
		},
		[]ForgeAlias{{AliasHost: "git.local", CanonicalHost: "forge.local"}},
		[]string{"workstation"},
	)

	// Naming the absorbed project (or a transitively absorbed one) in the surviving sheet's title is allowed.
	clean := ShowableSheet{
		Title:   "ProductName",
		Mission: "Successor to product-beta for team coordination",
	}
	if issues := CheckSheetPreflight(clean, opts); len(issues) != 0 {
		t.Fatalf("expected absorbed project names to pass preflight, got: %+v", issues)
	}

	// Unrelated repositories (and repositories merged into unrelated ones) still trigger other_repository.
	for _, forbidden := range []string{"billing-service", "billing-old"} {
		issues := CheckSheetPreflight(ShowableSheet{Title: "ProductName", Mission: "Calls " + forbidden}, opts)
		found := false
		for _, iss := range issues {
			if iss.Kind == "other_repository" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected other_repository issue for %q, got %+v", forbidden, issues)
		}
	}

	// Forge host of the merged repository is still protected.
	issues := CheckSheetPreflight(ShowableSheet{Title: "ProductName", Mission: "Hosted on forge.local"}, opts)
	foundHost := false
	for _, iss := range issues {
		if iss.Kind == "forge_host" {
			foundHost = true
			break
		}
	}
	if !foundHost {
		t.Fatalf("expected forge_host issue, got %+v", issues)
	}
}

func TestCheckNewDisplayName(t *testing.T) {
	for name, ok := range map[string]bool{
		"tools/alpha":              true,
		"42-alpha":                 true,
		strings.Repeat("é", 200):   true,
		strings.Repeat("é", 201):   false,
		"":                         false,
		"42":                       false,
		"tools/alpha\nsecond line": false,
	} {
		if got := CheckNewDisplayName(name) == nil; got != ok {
			t.Errorf("CheckNewDisplayName(%q): accepted=%v, want %v", name, got, ok)
		}
	}
}

func TestNextDisplayNameCandidatesForRemoteChange(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		oldDisplayName  string
		oldCanonicalKey string
		newCanonicalKey string
		want            []string
	}{
		{
			name:            "short name follows new remote",
			oldDisplayName:  "old-name",
			oldCanonicalKey: "forge.local/org/old-name",
			newCanonicalKey: "github.com/acme/product-name",
			want:            []string{"product-name", "acme/product-name", "github.com/acme/product-name"},
		},
		{
			name:            "owner/repo style follows new remote",
			oldDisplayName:  "org/old-name",
			oldCanonicalKey: "forge.local/org/old-name",
			newCanonicalKey: "github.com/acme/product-name",
			want:            []string{"acme/product-name", "product-name", "github.com/acme/product-name"},
		},
		{
			name:            "full key style follows new remote",
			oldDisplayName:  "forge.local/org/old-name",
			oldCanonicalKey: "forge.local/org/old-name",
			newCanonicalKey: "github.com/acme/product-name",
			want:            []string{"github.com/acme/product-name", "acme/product-name", "product-name"},
		},
		{
			name:            "disambiguated numeric suffix still follows new remote",
			oldDisplayName:  "old-name-2",
			oldCanonicalKey: "forge.local/org/old-name",
			newCanonicalKey: "github.com/acme/product-name",
			want:            []string{"product-name", "acme/product-name", "github.com/acme/product-name"},
		},
		{
			name:            "local key upgraded to remote follows new remote",
			oldDisplayName:  "old-name",
			oldCanonicalKey: "local:workstation:/srv/repos/old-name",
			newCanonicalKey: "github.com/acme/product-name",
			want:            []string{"product-name", "acme/product-name", "github.com/acme/product-name"},
		},
		{
			name:            "custom display name is preserved",
			oldDisplayName:  "My Custom Portal",
			oldCanonicalKey: "forge.local/org/old-name",
			newCanonicalKey: "github.com/acme/product-name",
			want:            nil,
		},
		{
			name:            "unchanged derived short name returns nil",
			oldDisplayName:  "agora",
			oldCanonicalKey: "forge.local/org/agora",
			newCanonicalKey: "github.com/acme/agora",
			want:            nil,
		},
		{
			name:            "local target key does not rename",
			oldDisplayName:  "old-name",
			oldCanonicalKey: "forge.local/org/old-name",
			newCanonicalKey: "local:box:/srv/repos/other",
			want:            nil,
		},
	}
	for _, tc := range cases {
		got := NextDisplayNameCandidatesForRemoteChange(tc.oldDisplayName, tc.oldCanonicalKey, tc.newCanonicalKey)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%s: got %#v, want %#v", tc.name, got, tc.want)
		}
	}
}

func TestRestoreReleasedCanonicalKeyAndDisplayName(t *testing.T) {
	t.Parallel()

	key, released := RestoreReleasedCanonicalKey(42, "merged:42:forge.local/org/product", []string{"forge.local/org/product"})
	if !released || key != "forge.local/org/product" {
		t.Fatalf("expected released key restored, got key=%q released=%v", key, released)
	}

	// Truncated key recovers the full original key from transferredAliases[0].
	longOrig := "forge.local/org/" + strings.Repeat("a", 500)
	truncated := "merged:42:" + longOrig[:502]
	key, released = RestoreReleasedCanonicalKey(42, truncated, []string{longOrig})
	if !released || key != longOrig {
		t.Fatalf("expected truncated key recovered from transferredAliases, got len=%d released=%v", len(key), released)
	}

	// Unreleased key or mismatched ID prefix stays untouched.
	if k, r := RestoreReleasedCanonicalKey(42, "forge.local/org/product", nil); r || k != "forge.local/org/product" {
		t.Fatalf("unreleased key must not change: k=%q r=%v", k, r)
	}
	if k, r := RestoreReleasedCanonicalKey(42, "merged:99:forge.local/org/product", nil); r || k != "merged:99:forge.local/org/product" {
		t.Fatalf("mismatched id prefix must not change: k=%q r=%v", k, r)
	}

	name, released := RestoreReleasedDisplayName(42, "ProductName (merged #42)")
	if !released || name != "ProductName" {
		t.Fatalf("expected released display name restored, got name=%q released=%v", name, released)
	}
	if n, r := RestoreReleasedDisplayName(42, "ProductName"); r || n != "ProductName" {
		t.Fatalf("unreleased display name must not change: n=%q r=%v", n, r)
	}
	if n, r := RestoreReleasedDisplayName(42, "ProductName (merged #99)"); r || n != "ProductName (merged #99)" {
		t.Fatalf("mismatched id suffix must not change: n=%q r=%v", n, r)
	}
}

func TestParseContextMode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"", ContextModeAll, true},
		{"all", ContextModeAll, true},
		{" Work ", ContextModeWork, true},
		{"personal", ContextModePersonal, true},
		{"both", "", false},
		{"pro", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseContextMode(tc.raw)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseContextMode(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestContextVisible(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		tags []string
		mode string
		want bool
	}{
		{"no filter shows a personal item", []string{"personal"}, ContextModeAll, true},
		{"untagged item under work", nil, ContextModeWork, true},
		{"unknown tags count as untagged", []string{"hobby"}, ContextModePersonal, true},
		{"work item under work", []string{"work"}, ContextModeWork, true},
		{"personal item under work", []string{"personal"}, ContextModeWork, false},
		{"work item under personal", []string{"work"}, ContextModePersonal, false},
		{"dual item under personal", []string{"personal", "work"}, ContextModePersonal, true},
		{"dual item under work", []string{"work", "personal"}, ContextModeWork, true},
	}
	for _, tc := range cases {
		if got := ContextVisible(tc.tags, tc.mode); got != tc.want {
			t.Errorf("%s: ContextVisible(%v, %q) = %v, want %v", tc.name, tc.tags, tc.mode, got, tc.want)
		}
	}
}

func TestTeamContextVisible(t *testing.T) {
	work, personal, both, none := []string{"work"}, []string{"personal"}, []string{"personal", "work"}, []string{}
	cases := []struct {
		name           string
		threads, avail [][]string
		mode           string
		want           bool
	}{
		{"no filter", [][]string{personal}, nil, ContextModeAll, true},
		{"empty team stays everywhere", nil, nil, ContextModeWork, true},
		{"one visible thread among hidden ones", [][]string{personal, work}, nil, ContextModeWork, true},
		{"every thread hidden, no availability", [][]string{personal, personal}, nil, ContextModeWork, false},
		{"every thread hidden, a visible availability", [][]string{personal}, [][]string{work}, ContextModeWork, true},
		{"only availabilities, all hidden", nil, [][]string{personal}, ContextModeWork, false},
		{"an untagged thread is visible", [][]string{personal, none}, nil, ContextModeWork, true},
		{"a dual-tagged availability is visible", [][]string{personal}, [][]string{both}, ContextModeWork, true},
		{"personal mode, work-only team", [][]string{work}, [][]string{work}, ContextModePersonal, false},
	}
	for _, c := range cases {
		if got := TeamContextVisible(c.threads, c.avail, c.mode); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
