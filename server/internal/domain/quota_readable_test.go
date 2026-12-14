package domain

import (
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestEvaluateQuotaReadable(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	fresh := now.Add(-5 * time.Minute)

	t.Run("xai unmeasured stays no even with fresh observed 429 window", func(t *testing.T) {
		t.Parallel()
		caps := map[string]any{
			"present":       map[string]any{},
			"missing":       map[string]any{"agora/account.quota.read": "adapter xai does not implement lire_quotas() : no quota endpoint measured for xAI subscriptions"},
			"missing_codes": map[string]any{"agora/account.quota.read": "unmeasured"},
		}
		got := EvaluateQuotaReadable(caps, &fresh, now)
		if got.State != "no" || got.Code != apiv3.QuotaReadUnmeasured {
			t.Fatalf("got %+v, want state=no code=unmeasured", got)
		}
		if got.Reason == "" {
			t.Fatal("expected non-empty reason")
		}
	})

	t.Run("missing without missing_codes defaults to unmeasured", func(t *testing.T) {
		t.Parallel()
		caps := map[string]any{
			"missing": map[string]any{"agora/account.quota.read": "not supported"},
		}
		got := EvaluateQuotaReadable(caps, &fresh, now)
		if got.State != "no" || got.Code != apiv3.QuotaReadUnmeasured || got.Reason != "not supported" {
			t.Fatalf("got %+v, want state=no code=unmeasured reason='not supported'", got)
		}
	})

	t.Run("codex no_recent_rate_limit", func(t *testing.T) {
		t.Parallel()
		caps := map[string]any{
			"missing":       map[string]any{"agora/account.quota.read": "no recent Codex session rate limit reported"},
			"missing_codes": map[string]any{"agora/account.quota.read": "no_recent_rate_limit"},
		}
		got := EvaluateQuotaReadable(caps, nil, now)
		if got.State != "no" || got.Code != apiv3.QuotaReadNoRecentRateLimit {
			t.Fatalf("got %+v, want state=no code=no_recent_rate_limit", got)
		}
	})

	t.Run("opencode zen no_endpoint", func(t *testing.T) {
		t.Parallel()
		caps := map[string]any{
			"missing_codes": map[string]any{"agora/account.quota.read": "no_endpoint"},
		}
		got := EvaluateQuotaReadable(caps, nil, now)
		if got.State != "no" || got.Code != apiv3.QuotaReadNoEndpoint {
			t.Fatalf("got %+v, want state=no code=no_endpoint", got)
		}
	})

	t.Run("present returns yes", func(t *testing.T) {
		t.Parallel()
		caps := map[string]any{
			"present": map[string]any{"agora/account.quota.read": map[string]any{"via": "api"}},
		}
		got := EvaluateQuotaReadable(caps, nil, now)
		if got.State != "yes" || got.Code != "" || got.Reason != "" {
			t.Fatalf("got %+v, want state=yes", got)
		}
	})

	t.Run("no caps but measured returns yes", func(t *testing.T) {
		t.Parallel()
		got := EvaluateQuotaReadable(nil, &fresh, now)
		if got.State != "yes" || got.Code != "" || got.Reason != "" {
			t.Fatalf("got %+v, want state=yes", got)
		}
	})

	t.Run("no caps and no measurements returns no_machine", func(t *testing.T) {
		t.Parallel()
		got := EvaluateQuotaReadable(nil, nil, now)
		if got.State != "no" || got.Code != apiv3.QuotaReadNoMachine || got.Reason != "no machine reads this account" {
			t.Fatalf("got %+v, want state=no code=no_machine", got)
		}
	})
}

func TestExtractMachineErrorCode(t *testing.T) {
	t.Parallel()

	caps := map[string]any{
		"missing_codes": map[string]any{"agora/account.quota.read": "unmeasured"},
	}

	if got := ExtractMachineErrorCode(map[string]any{"error_code": "rate_limited", "error": "429"}, caps); got != apiv3.QuotaReadRateLimited {
		t.Fatalf("explicit error_code: got %q, want rate_limited", got)
	}
	if got := ExtractMachineErrorCode(map[string]any{"error": "adapter xai does not implement"}, caps); got != apiv3.QuotaReadUnmeasured {
		t.Fatalf("fallback to missing_codes: got %q, want unmeasured", got)
	}
	if got := ExtractMachineErrorCode(map[string]any{"error_code": "invalid_slug"}, nil); got != "" {
		t.Fatalf("invalid slug: got %q, want empty", got)
	}
	if got := ExtractMachineErrorCode(map[string]any{}, caps); got != "" {
		t.Fatalf("no error: got %q, want empty", got)
	}
}
