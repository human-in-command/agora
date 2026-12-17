package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// quotaAccountScan is one scanned row of the tool_accounts query of handleUIQuotas.
type quotaAccountScan struct {
	id                                                               int64
	provider, label, typ, billingTier, billingTierOverride, pref, ky string
	billingTierOverrideAt                                            *time.Time
	capsRaw                                                          []byte
	manualOnly, suspended                                            bool
	autoPickState                                                    string
}

// quotaDedupEntry is the best deduplicated reading of one (account, scope, window).
type quotaDedupEntry struct {
	measuredAt time.Time
	util       float64
	hasUtil    bool
	payload    uiQuotaWindowItem
}

// quotaCaps is the raw capabilities JSONB of an account, parsed.
type quotaCaps = map[string]any

// quotaAccount bundles one scanned account row with everything derived from
// it, so the loaders pass one value per account instead of parallel maps.
type quotaAccount struct {
	entry    *uiQuotaAccountItem
	caps     quotaCaps
	capsRaw  []byte
	provider string
}

// quotaAccountCaps parses the raw capabilities JSONB of an account row.
func quotaAccountCaps(capsRaw []byte) quotaCaps {
	var caps quotaCaps
	if len(capsRaw) > 0 {
		_ = json.Unmarshal(capsRaw, &caps)
	}
	return caps
}

// newQuotaAccountEntry builds the response entry of one scanned account row.
func newQuotaAccountEntry(s quotaAccountScan, caps quotaCaps) *uiQuotaAccountItem {
	provLabel := providerDisplayLabel(s.provider)
	if pl, _ := caps["provider_label"].(string); strings.TrimSpace(pl) != "" {
		provLabel = pl
	} else if pl, _ := caps["provider_libelle"].(string); strings.TrimSpace(pl) != "" {
		provLabel = pl
	}
	var planVal any
	if p, _ := caps["plan"].(string); strings.TrimSpace(p) != "" {
		planVal = p
	}
	detectedTier := domain.NormalizeBillingTier(domain.BillingTier(s.billingTier), s.typ)
	effectiveTier := domain.EffectiveBillingTier(detectedTier, domain.BillingTier(s.billingTierOverride))
	return &uiQuotaAccountItem{
		ID:                    s.id,
		Provider:              s.provider,
		ProviderLabel:         provLabel,
		Label:                 s.label,
		Type:                  s.typ,
		BillingTier:           string(effectiveTier),
		DetectedBillingTier:   string(detectedTier),
		BillingTierOverride:   usageStrPtr(s.billingTierOverride),
		EffectiveBillingTier:  string(effectiveTier),
		BillingTierOverrideAt: usageTimeStrPtr(s.billingTierOverrideAt),
		PreferredTool:         usageStrPtr(s.pref),
		Key:                   s.ky,
		Plan:                  planVal,
		ManualOnly:            s.manualOnly,
		Suspended:             s.suspended,
		AutoPick:              domain.EffectiveAutoPick(s.autoPickState, effectiveTier),
		Machines:              extractAccountMachinesJSON(caps),
		Quotas:                make([]uiQuotaWindowItem, 0),
		Windows:               make([]uiQuotaWindowItem, 0),
	}
}

// loadQuotaAccounts reads the owner's tool accounts, in provider/label/id order.
func (rt *Router) loadQuotaAccounts(ctx context.Context, userID int64) ([]quotaAccount, error) {
	accRows, err := rt.deps.DB.Query(ctx, `
		SELECT ta.id, ta.provider, ta.label, ta.type, ta.billing_tier, COALESCE(ta.billing_tier_override, ''), ta.billing_tier_override_at,
		       COALESCE(ta.preferred_tool, ''), ta.key, ta.capabilities,
		       COALESCE(tac.state = 'confirmed', FALSE) AS manual_only,
		       COALESCE(tas.state = 'confirmed', FALSE) AS suspended,
		       COALESCE(taap.state, '') AS auto_pick_state
		FROM tool_accounts ta
		LEFT JOIN tool_account_choices tac
		       ON tac.tool_account_id = ta.id AND tac.kind = 'manual_only'
		LEFT JOIN tool_account_choices tas
		       ON tas.tool_account_id = ta.id AND tas.kind = 'suspended'
		LEFT JOIN tool_account_choices taap
		       ON taap.tool_account_id = ta.id AND taap.kind = 'auto_pick'
		WHERE ta.owner_user_id = $1
		ORDER BY ta.provider ASC, ta.label ASC, ta.id ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list tool accounts: %w", err)
	}
	defer accRows.Close()

	accounts := make([]quotaAccount, 0)
	for accRows.Next() {
		var s quotaAccountScan
		if err := accRows.Scan(&s.id, &s.provider, &s.label, &s.typ, &s.billingTier, &s.billingTierOverride, &s.billingTierOverrideAt, &s.pref, &s.ky, &s.capsRaw, &s.manualOnly, &s.suspended, &s.autoPickState); err != nil {
			return nil, fmt.Errorf("scan tool account: %w", err)
		}
		caps := quotaAccountCaps(s.capsRaw)
		accounts = append(accounts, quotaAccount{
			entry:    newQuotaAccountEntry(s, caps),
			caps:     caps,
			capsRaw:  s.capsRaw,
			provider: s.provider,
		})
	}
	if err := accRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate tool accounts: %w", err)
	}
	return accounts, nil
}

// quotaWindowCandidate builds the dedup candidate of one scanned quota row.
func quotaWindowCandidate(scope, windowName, source, rel string, util *float64, resetsAt *time.Time, measuredAt time.Time, machine *string) (string, quotaDedupEntry) {
	normScope := strings.ToLower(strings.TrimSpace(scope))
	normWin := normalizeQuotaWindow(windowName)
	normRel := normalizeReliability(rel)
	var uVal float64
	hasUtil := util != nil
	if hasUtil {
		uVal = *util
	}
	return normScope + "\x00" + normWin, quotaDedupEntry{
		measuredAt: measuredAt.UTC(),
		util:       uVal,
		hasUtil:    hasUtil,
		payload: uiQuotaWindowItem{
			Scope:       normScope,
			Window:      normWin,
			Utilization: util,
			Unit:        quotaUnit(normWin),
			Official:    normRel == "official",
			ResetsAt:    usageTimeStrPtr(resetsAt),
			MeasuredAt:  measuredAt.UTC().Format(time.RFC3339Nano),
			Source:      source,
			Reliability: normRel,
			Machine:     derefStrPtr(machine),
		},
	}
}

// betterQuotaWindow reports whether candidate replaces prev in the dedup.
func betterQuotaWindow(candidate, prev quotaDedupEntry) bool {
	return candidate.measuredAt.After(prev.measuredAt) ||
		(candidate.measuredAt.Equal(prev.measuredAt) && candidate.hasUtil && (!prev.hasUtil || candidate.util > prev.util))
}

// loadQuotaWindows reads the owner's quota rows and dedups them per
// (account, scope, window), keeping the best reading.
func (rt *Router) loadQuotaWindows(ctx context.Context, userID int64, now time.Time, known map[int64]struct{}) (map[int64]map[string]quotaDedupEntry, map[int64][]string, error) {
	qRows, err := rt.deps.DB.Query(ctx, `
		SELECT q.tool_account_id, q.scope, q.window_name, q.utilization,
		       q.resets_at, q.measured_at, q.source, q.reliability, q.machine
		FROM quotas q
		JOIN tool_accounts ta ON ta.id = q.tool_account_id
		WHERE ta.owner_user_id = $1
		ORDER BY q.tool_account_id ASC, q.scope ASC, q.window_name ASC
	`, userID)
	if err != nil {
		return nil, nil, fmt.Errorf("list quotas: %w", err)
	}
	defer qRows.Close()

	dedupByAcc := make(map[int64]map[string]quotaDedupEntry)
	dedupOrder := make(map[int64][]string)
	scopesSet := make(map[string]struct{})
	for qRows.Next() {
		var (
			accID                          int64
			scope, windowName, source, rel string
			util                           *float64
			resetsAt                       *time.Time
			measuredAt                     time.Time
			machine                        *string
		)
		if err := qRows.Scan(&accID, &scope, &windowName, &util, &resetsAt, &measuredAt, &source, &rel, &machine); err != nil {
			return nil, nil, fmt.Errorf("scan quota: %w", err)
		}
		// A window whose reset has already elapsed carries no current signal:
		// no post-reset measurement has replaced the row yet, so serving it
		// would pin a stale 100% alert on the UI (same rule as the domain's
		// credit switch, see domain/credit_switch.go singleAccountHasRoomForCause).
		if resetsAt != nil && !resetsAt.After(now) {
			continue
		}
		if normScope := strings.ToLower(strings.TrimSpace(scope)); normScope != "" {
			scopesSet[normScope] = struct{}{}
		}
		if _, ok := known[accID]; !ok {
			continue
		}
		dedupKey, candidate := quotaWindowCandidate(scope, windowName, source, rel, util, resetsAt, measuredAt, machine)
		byKey := dedupByAcc[accID]
		if byKey == nil {
			byKey = make(map[string]quotaDedupEntry)
			dedupByAcc[accID] = byKey
		}
		if prev, exists := byKey[dedupKey]; !exists {
			byKey[dedupKey] = candidate
			dedupOrder[accID] = append(dedupOrder[accID], dedupKey)
		} else if betterQuotaWindow(candidate, prev) {
			byKey[dedupKey] = candidate
		}
	}
	if err := qRows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate quotas: %w", err)
	}
	_ = scopesSet
	return dedupByAcc, dedupOrder, nil
}

// assembleQuotaAccounts fills windows, readability, marks and usage of each
// account entry, in the original account order.
func (rt *Router) assembleQuotaAccounts(ctx context.Context, userID int64, now time.Time,
	accountsIn []quotaAccount,
	dedupByAcc map[int64]map[string]quotaDedupEntry, dedupOrder map[int64][]string,
	usageSummary ports.OwnerAccountUsageSummary,
) []uiQuotaAccountItem {
	accountMarksMap, _ := rt.loadAccountMarks(ctx, userID, false)
	accounts := make([]uiQuotaAccountItem, 0, len(accountsIn))
	for _, acc := range accountsIn {
		id := acc.entry.ID
		entry := acc.entry
		wins := make([]uiQuotaWindowItem, 0, len(dedupOrder[id]))
		var latestMeasured *time.Time
		for _, k := range dedupOrder[id] {
			item := dedupByAcc[id][k]
			wins = append(wins, item.payload)
			if latestMeasured == nil || item.measuredAt.After(*latestMeasured) {
				t := item.measuredAt
				latestMeasured = &t
			}
		}
		entry.Quotas = wins
		entry.Windows = wins
		entry.QuotaReadable = buildQuotaReadableJSON(anyToRawMap(acc.caps), latestMeasured, now)
		marks := accountMarksMap[id]
		entry.ZDR = marks.ZDR.Wire()
		entry.Supervised = marks.Supervised
		enrichQuotaAccountEntry(entry, id, acc.provider, acc.capsRaw, usageSummary, now)
		accounts = append(accounts, *entry)
	}
	return accounts
}

func (rt *Router) handleUIQuotas(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	accounts := make([]uiQuotaAccountItem, 0)
	if rt.deps.DB == nil {
		WriteJSON(w, http.StatusOK, uiQuotasDegradedResponse{
			Now:          now.Format(time.RFC3339Nano),
			Accounts:     accounts,
			ToolAccounts: accounts,
			Items:        accounts,
			Scopes:       []any{},
		})
		return
	}

	accountsIn, err := rt.loadQuotaAccounts(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	known := make(map[int64]struct{}, len(accountsIn))
	for _, acc := range accountsIn {
		known[acc.entry.ID] = struct{}{}
	}
	dedupByAcc, dedupOrder, err := rt.loadQuotaWindows(r.Context(), actor.UserID, now, known)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var usageSummary ports.OwnerAccountUsageSummary
	if rt.deps.Sessions != nil {
		usageSummary = rt.deps.Sessions.GetOwnerAccountUsageSummary(r.Context(), actor.UserID, now)
	}
	accounts = rt.assembleQuotaAccounts(r.Context(), actor.UserID, now, accountsIn, dedupByAcc, dedupOrder, usageSummary)
	WriteJSON(w, http.StatusOK, uiQuotasResponse{
		Now:          now.Format(time.RFC3339Nano),
		ToolAccounts: accounts,
	})
}

func (rt *Router) handleUIQuotasHistory(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sinceMin := queryInt(r, "since", 120)
	if sinceMin < 1 {
		sinceMin = 120
	}
	if sinceMin > 7*24*60 {
		sinceMin = 7 * 24 * 60
	}
	now := rt.deps.Clock.Now().UTC()
	since := now.Add(-time.Duration(sinceMin) * time.Minute)
	points := make([]uiQuotaHistoryPoint, 0)

	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT tool_account_id, scope, window_name, utilization, resets_at, measured_at
			FROM (
				SELECT id, tool_account_id, scope, window_name, utilization, resets_at, measured_at
				FROM quota_history
				WHERE owner_user_id = $1 AND measured_at >= $2
				ORDER BY measured_at DESC, id DESC
				LIMIT 20000
			) recent
			ORDER BY measured_at ASC, id ASC
		`, actor.UserID, since)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("query quota history: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				accID             int64
				scope, windowName string
				util              *float64
				resetsAt          *time.Time
				measuredAt        time.Time
			)
			if err := rows.Scan(&accID, &scope, &windowName, &util, &resetsAt, &measuredAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan quota history: %w", err))
				return
			}
			points = append(points, uiQuotaHistoryPoint{
				AccountID:     accID,
				ToolAccountID: accID,
				Scope:         scope,
				Window:        normalizeQuotaWindow(windowName),
				Utilization:   util,
				ResetsAt:      formatTimePtr(resetsAt),
				MeasuredAt:    measuredAt.UTC().Format(time.RFC3339Nano),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate quota history: %w", err))
			return
		}
	}

	WriteJSON(w, http.StatusOK, uiQuotaHistoryResponse{
		Now:          now.Format(time.RFC3339Nano),
		SinceMin:     sinceMin,
		Measurements: points,
	})
}
