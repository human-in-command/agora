package domain

import (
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
