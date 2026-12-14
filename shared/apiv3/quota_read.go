package apiv3

import "strings"

// QuotaReadCode is the canonical, structured reason code explaining why an
// account's quotas could not be read or are not measured by a connector.
type QuotaReadCode string

const (
	// QuotaReadUnmeasured indicates the provider adapter does not implement
	// quota reading (e.g. xAI, Mistral).
	QuotaReadUnmeasured QuotaReadCode = "unmeasured"
	// QuotaReadNoEndpoint indicates no quota endpoint or quota_url is configured.
	QuotaReadNoEndpoint QuotaReadCode = "no_endpoint"
	// QuotaReadNoRecentRateLimit indicates no recent session rate limit has been
	// reported yet (e.g. Codex before a turn emits account/rateLimits/updated).
	QuotaReadNoRecentRateLimit QuotaReadCode = "no_recent_rate_limit"
	// QuotaReadNoMachine indicates no enrolled machine reads this account.
	QuotaReadNoMachine QuotaReadCode = "no_machine"
	// QuotaReadRateLimited indicates quota reading is paused or rejected by HTTP 429.
	QuotaReadRateLimited QuotaReadCode = "rate_limited"
	// QuotaReadAuthFailed indicates missing, expired, or refused credentials.
	QuotaReadAuthFailed QuotaReadCode = "auth_failed"
	// QuotaReadReadFailed indicates a network, timeout, 5xx, 402, or parse failure.
	QuotaReadReadFailed QuotaReadCode = "read_failed"
)

// NormalizeQuotaReadCode returns the canonical QuotaReadCode for raw when it
// matches a known slug (trimmed, case-insensitive), or "" otherwise.
func NormalizeQuotaReadCode(raw string) QuotaReadCode {
	switch QuotaReadCode(strings.ToLower(strings.TrimSpace(raw))) {
	case QuotaReadUnmeasured:
		return QuotaReadUnmeasured
	case QuotaReadNoEndpoint:
		return QuotaReadNoEndpoint
	case QuotaReadNoRecentRateLimit:
		return QuotaReadNoRecentRateLimit
	case QuotaReadNoMachine:
		return QuotaReadNoMachine
	case QuotaReadRateLimited:
		return QuotaReadRateLimited
	case QuotaReadAuthFailed:
		return QuotaReadAuthFailed
	case QuotaReadReadFailed:
		return QuotaReadReadFailed
	default:
		return ""
	}
}
