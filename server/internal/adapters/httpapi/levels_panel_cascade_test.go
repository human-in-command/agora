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
	cands := raw.Levels[0].Candidates
	if len(cands) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(cands))
	}
	if cands[0].BillingTier != "free" || cands[0].Eligible != false || cands[0].RetryAt == nil || cands[0].RetryAttempt != 2 || cands[0].RetryReason != "HTTP 503" {
		t.Fatalf("unexpected paused candidate: %+v", cands[0])
	}
	if cands[1].BillingTier != "paid" || cands[1].Selected != true || cands[1].Eligible != true || cands[1].Overridden != true {
		t.Fatalf("unexpected selected candidate: %+v", cands[1])
	}
	accs := raw.Accounts
	if accs[0].RetryAt == nil || accs[0].RetryAttempt != 2 || accs[0].RetryReason != "HTTP 503" {
		t.Fatalf("unexpected account retry metadata: %+v", accs[0])
	}
}
