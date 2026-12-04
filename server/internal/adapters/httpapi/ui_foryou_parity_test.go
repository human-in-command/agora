package httpapi

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type forYouFixedClock struct {
	now time.Time
}

func (c forYouFixedClock) Now() time.Time { return c.now }

func TestBuildUIForYouJSONPendingRequestParity(t *testing.T) {
	now := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	rt := &Router{
		deps: Dependencies{
			Clock: forYouFixedClock{now: now},
		},
	}

	code := "ab12"
	role := "architect"
	repo := "agora"
	rec := 1
	eta := 30
	startedAt := now.Add(-10 * time.Minute)
	receivedAt := now.Add(-20 * time.Minute)

	data := ports.UIForYouData{
		PendingRequests: []ports.UIPendingRequest{
			{
				MessageID:         101,
				ThreadID:          42,
				ThreadSubject:     "Release check",
				AuthorHandle:      "claude@workstation",
				AuthorSessionCode: &code,
				AuthorSessionRole: &role,
				AuthorRepo:        &repo,
				Content:           "",
				Summary:           "Choose deployment window",
				Options:           []byte(`["Now","Tonight"]`),
				Recommended:       &rec,
				CreatedAt:         now.Add(-25 * time.Minute),
				ReceivedAt:        &receivedAt,
			},
			{
				MessageID:     102,
				ThreadID:      42,
				ThreadSubject: "Release check",
				AuthorHandle:  "gemini@workstation",
				Content:       "Confirm schema migration",
				CreatedAt:     now.Add(-20 * time.Minute),
				StartedAt:     &startedAt,
				ETAMinutes:    &eta,
			},
		},
		PendingEnrollments: []domain.Enrollment{
			{
				UserCode:    "ABCD-1234",
				MachineName: "laptop-1",
				Kind:        "machine",
				State:       "pending",
				RequestedIP: "192.168.1.40",
				RequestedAt: now.Add(-2 * time.Minute),
				ExpiresAt:   now.Add(10 * time.Minute),
			},
		},
		ProjectAlerts: []ports.UIProjectAlert{
			{
				ID:             7,
				RepositoryID:   9,
				RepositoryKey:  "org/repo",
				RepositoryName: "Core Service",
				Kind:           "sheet_edit",
				ActorLabel:     "agent@box",
				Reason:         "Updated constraints",
				CreatedAt:      now.Add(-5 * time.Minute),
			},
		},
	}

	out := rt.buildUIForYouJSON(context.Background(), domain.Actor{UserID: 1, Kind: "interface"}, data)

	if got := out["badge"]; got != 4 {
		t.Fatalf("badge = %v, want 4", got)
	}

	qs, ok := out["questions"].([]map[string]any)
	if !ok || len(qs) != 2 {
		t.Fatalf("questions len = %d, want 2", len(qs))
	}

	// First question: summary fallback, session metadata, overdue (25 min >= 15 min).
	if qs[0]["content"] != "Choose deployment window" {
		t.Fatalf("q0 content = %v, want summary fallback", qs[0]["content"])
	}
	if qs[0]["author_session_code"] == nil || *qs[0]["author_session_code"].(*string) != "ab12" {
		t.Fatalf("q0 author_session_code = %v, want ab12", qs[0]["author_session_code"])
	}
	if qs[0]["author_session_role"] == nil || *qs[0]["author_session_role"].(*string) != "architect" {
		t.Fatalf("q0 author_session_role = %v, want architect", qs[0]["author_session_role"])
	}
	if qs[0]["author_repo"] == nil || *qs[0]["author_repo"].(*string) != "agora" {
		t.Fatalf("q0 author_repo = %v, want agora", qs[0]["author_repo"])
	}
	if qs[0]["late"] == nil {
		t.Fatalf("q0 late = nil, want overdue message")
	}

	// Second question: started with 30 min ETA and waited 20 min -> not late.
	if qs[1]["late"] != nil {
		t.Fatalf("q1 late = %v, want nil (within ETA)", qs[1]["late"])
	}

	// Enrollment carries requested_ip for the alert banner.
	enrs := out["enrollments"].([]map[string]any)
	if len(enrs) != 1 || enrs[0]["requested_ip"] != "192.168.1.40" {
		t.Fatalf("enrollment requested_ip = %v, want 192.168.1.40", enrs[0]["requested_ip"])
	}

	// Project alert carries display_name for the UI card header.
	alerts := out["project_alerts"].([]map[string]any)
	if len(alerts) != 1 || alerts[0]["display_name"] != "Core Service" {
		t.Fatalf("project alert display_name = %v, want Core Service", alerts[0]["display_name"])
	}

	// Ensure payload marshals cleanly to JSON.
	if _, err := json.Marshal(out); err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
}

func TestQuotaNormalizationHelpers(t *testing.T) {
	cases := map[string]string{
		"semaine": "week",
		"SEMAINE": "week",
		"jour":    "day",
		"mois":    "month",
		"5h":      "5h",
		"week":    "week",
	}
	for in, want := range cases {
		if got := normalizeQuotaWindow(in); got != want {
			t.Fatalf("normalizeQuotaWindow(%q) = %q, want %q", in, got, want)
		}
	}

	if got := providerDisplayLabel("anthropic"); got != "Claude" {
		t.Fatalf("providerDisplayLabel(anthropic) = %q, want Claude", got)
	}
	if got := providerDisplayLabel("zai"); got != "Z.AI" {
		t.Fatalf("providerDisplayLabel(zai) = %q, want Z.AI", got)
	}
}
