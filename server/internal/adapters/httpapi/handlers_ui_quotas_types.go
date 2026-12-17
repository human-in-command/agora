package httpapi

import (
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Typed JSON contracts of GET /api/v3/ui/quotas, GET /api/v3/ui/quotas/forecast
// and the tool-account action endpoints. Structs mirror the exact keys and
// nullability of the previous untyped literals; nullable fields use pointers
// without omitempty, and list fields are non-nil so they serialize as [].

// uiQuotaUsageSummary is the "usage_24h" bucket of an account.
type uiQuotaUsageSummary struct {
	Tokens     int64 `json:"tokens"`
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Requests   int64 `json:"requests"`
	Sessions   int64 `json:"sessions"`
}

// uiQuotaUsage7d is the "usage_7d" bucket, with its trailing daily totals.
type uiQuotaUsage7d struct {
	Tokens     int64   `json:"tokens"`
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	CacheRead  int64   `json:"cache_read"`
	CacheWrite int64   `json:"cache_write"`
	Requests   int64   `json:"requests"`
	Sessions   int64   `json:"sessions"`
	Daily      []int64 `json:"daily"`
}

// uiQuotaReadable is the structured "quota_readable" verdict of an account.
type uiQuotaReadable struct {
	State  string  `json:"state"`
	Code   *string `json:"code"`
	Reason *string `json:"reason"`
}

// uiQuotaMachineItem is one declared machine of an account's capabilities.
type uiQuotaMachineItem struct {
	Machine   string  `json:"machine"`
	Tools     any     `json:"tools"`
	SeenAt    any     `json:"seen_at"`
	Error     any     `json:"error"`
	ErrorCode *string `json:"error_code"`
	State     string  `json:"state"`
	Attached  bool    `json:"attached"`
}

// uiQuotaWindowItem is one quota window row of an account.
type uiQuotaWindowItem struct {
	Scope       string   `json:"scope"`
	Window      string   `json:"window"`
	Utilization *float64 `json:"utilization"`
	Unit        string   `json:"unit"`
	Official    bool     `json:"official"`
	ResetsAt    *string  `json:"resets_at"`
	MeasuredAt  string   `json:"measured_at"`
	Source      string   `json:"source"`
	Reliability string   `json:"reliability"`
	Machine     string   `json:"machine"`
}

// uiQuotaAccountItem is one account entry of GET /api/v3/ui/quotas.
type uiQuotaAccountItem struct {
	ID                    int64                `json:"id"`
	Provider              string               `json:"provider"`
	ProviderLabel         string               `json:"provider_label"`
	Label                 string               `json:"label"`
	Type                  string               `json:"type"`
	BillingTier           string               `json:"billing_tier"`
	DetectedBillingTier   string               `json:"detected_billing_tier"`
	BillingTierOverride   *string              `json:"billing_tier_override"`
	EffectiveBillingTier  string               `json:"effective_billing_tier"`
	BillingTierOverrideAt *string              `json:"billing_tier_override_at"`
	PreferredTool         *string              `json:"preferred_tool"`
	Key                   string               `json:"key"`
	Plan                  any                  `json:"plan"`
	ManualOnly            bool                 `json:"manual_only"`
	Suspended             bool                 `json:"suspended"`
	AutoPick              bool                 `json:"auto_pick"`
	Machines              []uiQuotaMachineItem `json:"machines"`
	Quotas                []uiQuotaWindowItem  `json:"quotas"`
	Windows               []uiQuotaWindowItem  `json:"windows"`
	ZDR                   string               `json:"zdr"`
	Supervised            bool                 `json:"supervised"`
	QuotaReadable         uiQuotaReadable      `json:"quota_readable"`
	RetryAt               *string              `json:"retry_at"`
	RetryAttempt          int                  `json:"retry_attempt"`
	RetryReason           *string              `json:"retry_reason"`
	Usage24h              uiQuotaUsageSummary  `json:"usage_24h"`
	Usage7d               uiQuotaUsage7d       `json:"usage_7d"`
}

// uiQuotasResponse is the top-level GET /api/v3/ui/quotas payload.
type uiQuotasResponse struct {
	Now          string               `json:"now"`
	ToolAccounts []uiQuotaAccountItem `json:"tool_accounts"`
}

// uiQuotasDegradedResponse is the payload served without a database: the three
// list aliases stay empty arrays and scopes stays an empty list.
type uiQuotasDegradedResponse struct {
	Now          string               `json:"now"`
	Accounts     []uiQuotaAccountItem `json:"accounts"`
	ToolAccounts []uiQuotaAccountItem `json:"tool_accounts"`
	Items        []uiQuotaAccountItem `json:"items"`
	Scopes       []any                `json:"scopes"`
}

// uiQuotaForecast is the typed forecast object (null when history is too short).
type uiQuotaForecast struct {
	Verdict      string   `json:"verdict"`
	FullAt       *string  `json:"full_at"`
	FullEarliest *string  `json:"full_earliest"`
	FullLatest   *string  `json:"full_latest"`
	RecentPace   float64  `json:"recent_pace"`
	UsualPace    float64  `json:"usual_pace"`
	Points       [][4]any `json:"points"`
}

// uiQuotasForecastItem is one window series of GET /api/v3/ui/quotas/forecast.
type uiQuotasForecastItem struct {
	ToolAccountID int64            `json:"tool_account_id"`
	Scope         string           `json:"scope"`
	Window        string           `json:"window"`
	StartsAt      *string          `json:"starts_at"`
	Readings      [][2]any         `json:"readings"`
	Gaps          [][2]int64       `json:"gaps"`
	Forecast      *uiQuotaForecast `json:"forecast"`
}

// uiQuotasForecastResponse is the top-level forecast payload.
type uiQuotasForecastResponse struct {
	Now    string                 `json:"now"`
	Quotas []uiQuotasForecastItem `json:"quotas"`
}

// uiAttachToolAccountResponse is the attach response.
type uiAttachToolAccountResponse struct {
	OK            bool   `json:"ok"`
	Attached      bool   `json:"attached"`
	Machine       string `json:"machine"`
	ToolAccountID int64  `json:"tool_account_id"`
	AccountID     int64  `json:"account_id"`
	AttachedTo    int64  `json:"attached_to"`
}

// uiDetachToolAccountResponse is the detach response.
type uiDetachToolAccountResponse struct {
	OK        bool   `json:"ok"`
	AccountID int64  `json:"account_id"`
	Machine   string `json:"machine"`
	Detached  bool   `json:"detached"`
}

// uiSetManualOnlyResponse is the manual-only response.
type uiSetManualOnlyResponse struct {
	AccountID  int64 `json:"account_id"`
	ManualOnly bool  `json:"manual_only"`
}

// uiSetAutoPickResponse is the auto-pick response.
type uiSetAutoPickResponse struct {
	AccountID int64 `json:"account_id"`
	AutoPick  bool  `json:"auto_pick"`
}

// uiSetPreferredToolResponse is the preferred-tool response.
type uiSetPreferredToolResponse struct {
	AccountID     int64   `json:"account_id"`
	PreferredTool *string `json:"preferred_tool"`
}

// uiSetBillingTierResponse is the billing-tier response.
type uiSetBillingTierResponse struct {
	AccountID             int64   `json:"account_id"`
	BillingTier           string  `json:"billing_tier"`
	DetectedBillingTier   string  `json:"detected_billing_tier"`
	BillingTierOverride   *string `json:"billing_tier_override"`
	EffectiveBillingTier  string  `json:"effective_billing_tier"`
	BillingTierOverrideAt *string `json:"billing_tier_override_at"`
}

// uiSetSuspendedResponse is the suspend/resume response.
type uiSetSuspendedResponse struct {
	AccountID int64  `json:"account_id"`
	Provider  string `json:"provider"`
	Suspended bool   `json:"suspended"`
}

// enrichQuotaAccountEntry attaches active failure->retry_at backoff fields and
// trailing 24h / 7d real consumption summaries onto a quotas account entry.
func enrichQuotaAccountEntry(
	entry *uiQuotaAccountItem,
	accountID int64,
	provider string,
	capsRaw []byte,
	usageSummary ports.OwnerAccountUsageSummary,
	now time.Time,
) {
	if active := domain.ActiveAccountBackoff(capsRaw, now); active != nil {
		retryAt := active.Until.UTC().Format(time.RFC3339Nano)
		entry.RetryAt = &retryAt
		entry.RetryAttempt = active.N
		entry.RetryReason = usageStrPtr(active.Reason)
	} else {
		entry.RetryAt = nil
		entry.RetryAttempt = 0
		entry.RetryReason = nil
	}

	var sum ports.AccountUsageSummary
	if s, ok := usageSummary.ByAccount[accountID]; ok {
		sum = s
	} else if s, ok := usageSummary.ByProvider[strings.ToLower(strings.TrimSpace(provider))]; ok {
		sum = s
	}

	entry.Usage24h = uiQuotaUsageSummary{
		Tokens:     sum.Last24h.Tokens,
		Input:      sum.Last24h.Input,
		Output:     sum.Last24h.Output,
		CacheRead:  sum.Last24h.CacheRead,
		CacheWrite: sum.Last24h.CacheWrite,
		Requests:   sum.Last24h.Requests,
		Sessions:   sum.Last24h.Sessions,
	}
	daily := make([]int64, 7)
	copy(daily, sum.Daily7d[:])
	entry.Usage7d = uiQuotaUsage7d{
		Tokens:     sum.Last7d.Tokens,
		Input:      sum.Last7d.Input,
		Output:     sum.Last7d.Output,
		CacheRead:  sum.Last7d.CacheRead,
		CacheWrite: sum.Last7d.CacheWrite,
		Requests:   sum.Last7d.Requests,
		Sessions:   sum.Last7d.Sessions,
		Daily:      daily,
	}
}

// uiQuotaHistoryPoint is one measurement of GET /api/v3/ui/quotas/history.
// utilization renders null when the row carried none; resets_at keeps the
// any-typed formatTimePtr result (null when the row had no reset).
type uiQuotaHistoryPoint struct {
	AccountID     int64    `json:"account_id"`
	ToolAccountID int64    `json:"tool_account_id"`
	Scope         string   `json:"scope"`
	Window        string   `json:"window"`
	Utilization   *float64 `json:"utilization"`
	ResetsAt      any      `json:"resets_at"`
	MeasuredAt    string   `json:"measured_at"`
}

// uiQuotaHistoryResponse is the top-level GET /api/v3/ui/quotas/history payload.
// measurements is [] when empty, never null.
type uiQuotaHistoryResponse struct {
	Now          string                `json:"now"`
	SinceMin     int                   `json:"since_min"`
	Measurements []uiQuotaHistoryPoint `json:"measurements"`
}
