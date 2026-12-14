package httpapi

import (
	"testing"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func TestLevelsPanelToJSONExposesCascadeAndBackoffMetadata(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	retryAt := now.Add(14 * time.Minute)
	filling := 31.0
	pace := 0.56

	view := app.LevelsPanelView{
		EvaluatedAt: now,
		Levels: []app.LevelsPanelLevel{
			{
				Rank:   domain.StandardRank,
				Reason: "best_quota",
				Candidates: []app.LevelsPanelCandidate{
					{
						LevelCandidate: domain.LevelCandidate{
							Tool:     "opencode",
							ModelID:  "opencode/free-fast",
							Provider: "opencode",
							Selected: false,
							Eligible: false,
							Reason:   "quota_paused",
						},
						BillingTier:  domain.BillingTierFree,
						RetryAt:      &retryAt,
						RetryAttempt: 2,
						RetryReason:  "HTTP 503",
					},
					{
						LevelCandidate: domain.LevelCandidate{
							Tool:       "gemini",
							ModelID:    "gemini-4-neon-medium",
							Provider:   "google",
							Selected:   true,
							Eligible:   true,
							Saturated:  false,
							Overridden: true,
							Reason:     "best_quota",
							Filling:    &filling,
							Pace:       &pace,
						},
						Effort:      "medium",
						BillingTier: domain.BillingTierPaid,
					},
				},
			},
		},
		Accounts: []app.LevelsPanelAccount{
			{
				ID:           1,
				Provider:     "opencode",
				Label:        "OpenCode Zen",
				State:        "active",
				BillingTier:  domain.BillingTierFree,
				RetryAt:      &retryAt,
				RetryAttempt: 2,
				RetryReason:  "HTTP 503",
			},
		},
	}

	raw := levelsPanelToJSON(view, func(*int64) bool { return true })
	levels := raw["levels"].([]map[string]any)
	cands := levels[0]["candidates"].([]map[string]any)
	if len(cands) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(cands))
	}
	if cands[0]["billing_tier"] != "free" || cands[0]["eligible"] != false || cands[0]["retry_at"] == nil || cands[0]["retry_attempt"] != 2 || cands[0]["retry_reason"] != "HTTP 503" {
		t.Fatalf("unexpected paused candidate: %+v", cands[0])
	}
	if cands[1]["billing_tier"] != "paid" || cands[1]["selected"] != true || cands[1]["eligible"] != true || cands[1]["overridden"] != true {
		t.Fatalf("unexpected selected candidate: %+v", cands[1])
	}
	accs := raw["accounts"].([]map[string]any)
	if accs[0]["retry_at"] == nil || accs[0]["retry_attempt"] != 2 || accs[0]["retry_reason"] != "HTTP 503" {
		t.Fatalf("unexpected account retry metadata: %+v", accs[0])
	}
}
