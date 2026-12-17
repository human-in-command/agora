package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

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

	accRows, err := rt.deps.DB.Query(r.Context(), `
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
	`, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list tool accounts: %w", err))
		return
	}
	defer accRows.Close()

	accMap := make(map[int64]*uiQuotaAccountItem)
	accCaps := make(map[int64]map[string]any)
	accCapsRaw := make(map[int64][]byte)
	accProvider := make(map[int64]string)
	order := make([]int64, 0)
	for accRows.Next() {
		var (
			id                                                               int64
			provider, label, typ, billingTier, billingTierOverride, pref, ky string
			billingTierOverrideAt                                            *time.Time
			capsRaw                                                          []byte
			manualOnly, suspended                                            bool
			autoPickState                                                    string
		)
		if err := accRows.Scan(&id, &provider, &label, &typ, &billingTier, &billingTierOverride, &billingTierOverrideAt, &pref, &ky, &capsRaw, &manualOnly, &suspended, &autoPickState); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan tool account: %w", err))
			return
		}
		var caps map[string]any
		if len(capsRaw) > 0 {
			_ = json.Unmarshal(capsRaw, &caps)
		}
		accCaps[id] = caps
		accCapsRaw[id] = capsRaw
		accProvider[id] = provider
		provLabel := providerDisplayLabel(provider)
		if pl, _ := caps["provider_label"].(string); strings.TrimSpace(pl) != "" {
			provLabel = pl
		} else if pl, _ := caps["provider_libelle"].(string); strings.TrimSpace(pl) != "" {
			provLabel = pl
		}
		var planVal any
		if p, _ := caps["plan"].(string); strings.TrimSpace(p) != "" {
			planVal = p
		}
		detectedTier := domain.NormalizeBillingTier(domain.BillingTier(billingTier), typ)
		effectiveTier := domain.EffectiveBillingTier(detectedTier, domain.BillingTier(billingTierOverride))
		autoPick := domain.EffectiveAutoPick(autoPickState, effectiveTier)
		entry := &uiQuotaAccountItem{
			ID:                    id,
			Provider:              provider,
			ProviderLabel:         provLabel,
			Label:                 label,
			Type:                  typ,
			BillingTier:           string(effectiveTier),
			DetectedBillingTier:   string(detectedTier),
			BillingTierOverride:   usageStrPtr(billingTierOverride),
			EffectiveBillingTier:  string(effectiveTier),
			BillingTierOverrideAt: usageTimeStrPtr(billingTierOverrideAt),
			PreferredTool:         usageStrPtr(pref),
			Key:                   ky,
			Plan:                  planVal,
			ManualOnly:            manualOnly,
			Suspended:             suspended,
			AutoPick:              autoPick,
			Machines:              extractAccountMachinesJSON(caps),
			Quotas:                make([]uiQuotaWindowItem, 0),
			Windows:               make([]uiQuotaWindowItem, 0),
		}
		accMap[id] = entry
		order = append(order, id)
	}
	if err := accRows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate tool accounts: %w", err))
		return
	}

	scopesSet := make(map[string]struct{})
	qRows, err := rt.deps.DB.Query(r.Context(), `
		SELECT q.tool_account_id, q.scope, q.window_name, q.utilization,
		       q.resets_at, q.measured_at, q.source, q.reliability, q.machine
		FROM quotas q
		JOIN tool_accounts ta ON ta.id = q.tool_account_id
		WHERE ta.owner_user_id = $1
		ORDER BY q.tool_account_id ASC, q.scope ASC, q.window_name ASC
	`, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list quotas: %w", err))
		return
	}
	defer qRows.Close()

	type quotaDedupEntry struct {
		measuredAt time.Time
		util       float64
		hasUtil    bool
		payload    uiQuotaWindowItem
	}
	dedupByAcc := make(map[int64]map[string]quotaDedupEntry)
	dedupOrder := make(map[int64][]string)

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
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan quota: %w", err))
			return
		}
		// A window whose reset has already elapsed carries no current signal:
		// no post-reset measurement has replaced the row yet, so serving it
		// would pin a stale 100% alert on the UI (same rule as the domain's
		// credit switch, see domain/credit_switch.go singleAccountHasRoomForCause).
		if resetsAt != nil && !resetsAt.After(now) {
			continue
		}
		normScope := strings.ToLower(strings.TrimSpace(scope))
		if normScope != "" {
			scopesSet[normScope] = struct{}{}
		}
		normWin := normalizeQuotaWindow(windowName)
		normRel := normalizeReliability(rel)
		if _, ok := accMap[accID]; !ok {
			continue
		}
		dedupKey := normScope + "\x00" + normWin
		byKey := dedupByAcc[accID]
		if byKey == nil {
			byKey = make(map[string]quotaDedupEntry)
			dedupByAcc[accID] = byKey
		}
		var uVal float64
		hasUtil := util != nil
		if hasUtil {
			uVal = *util
		}
		candidate := quotaDedupEntry{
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
		if prev, exists := byKey[dedupKey]; !exists {
			byKey[dedupKey] = candidate
			dedupOrder[accID] = append(dedupOrder[accID], dedupKey)
		} else if candidate.measuredAt.After(prev.measuredAt) ||
			(candidate.measuredAt.Equal(prev.measuredAt) && candidate.hasUtil && (!prev.hasUtil || candidate.util > prev.util)) {
			byKey[dedupKey] = candidate
		}
	}
	if err := qRows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate quotas: %w", err))
		return
	}

	var usageSummary ports.OwnerAccountUsageSummary
	if rt.deps.Sessions != nil {
		usageSummary = rt.deps.Sessions.GetOwnerAccountUsageSummary(r.Context(), actor.UserID, now)
	}
	accountMarksMap, _ := rt.loadAccountMarks(r.Context(), actor.UserID, false)

	for _, id := range order {
		entry := accMap[id]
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
		entry.QuotaReadable = buildQuotaReadableJSON(anyToRawMap(accCaps[id]), latestMeasured, now)
		marks := accountMarksMap[id]
		entry.ZDR = marks.ZDR.Wire()
		entry.Supervised = marks.Supervised
		enrichQuotaAccountEntry(entry, id, accProvider[id], accCapsRaw[id], usageSummary, now)
		accounts = append(accounts, *entry)
	}
	_ = scopesSet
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
