package apiv3

import "testing"

func TestNormalizeQuotaReadCode(t *testing.T) {
	t.Parallel()

	valid := []QuotaReadCode{
		QuotaReadUnmeasured,
		QuotaReadNoEndpoint,
		QuotaReadNoRecentRateLimit,
		QuotaReadNoMachine,
		QuotaReadRateLimited,
		QuotaReadAuthFailed,
		QuotaReadReadFailed,
	}
	for _, want := range valid {
		if got := NormalizeQuotaReadCode(string(want)); got != want {
			t.Fatalf("NormalizeQuotaReadCode(%q) = %q, want %q", want, got, want)
		}
		if got := NormalizeQuotaReadCode("  " + string(want) + "\n"); got != want {
			t.Fatalf("NormalizeQuotaReadCode(padded %q) = %q, want %q", want, got, want)
		}
	}

	if got := NormalizeQuotaReadCode("AUTH_FAILED"); got != QuotaReadAuthFailed {
		t.Fatalf("NormalizeQuotaReadCode(uppercase) = %q, want %q", got, QuotaReadAuthFailed)
	}

	for _, invalid := range []string{"", "unknown", "429", "credentials refused (401)", "non"} {
		if got := NormalizeQuotaReadCode(invalid); got != "" {
			t.Fatalf("NormalizeQuotaReadCode(%q) = %q, want empty", invalid, got)
		}
	}
}
