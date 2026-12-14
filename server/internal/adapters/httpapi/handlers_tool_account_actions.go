package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) requireToolAccountUI(w http.ResponseWriter, r *http.Request) (domain.Actor, int64, bool) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, 0, false
	}
	accountID, err := parsePositiveID(r.PathValue("account_id"), "account_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, 0, false
	}
	return actor, accountID, true
}

func (rt *Router) ensureUIService(w http.ResponseWriter, r *http.Request) bool {
	if rt.deps.UI == nil {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusServiceUnavailable,
			codeServiceUnavailable,
			"UI service is unavailable.",
			"Retry when the database is available.",
		))
		return false
	}
	return true
}

func (rt *Router) handleUIAttachToolAccount(w http.ResponseWriter, r *http.Request) {
	actor, accountID, ok := rt.requireToolAccountUI(w, r)
	if !ok {
		return
	}
	var body struct {
		To            int64 `json:"to"`
		TargetID      int64 `json:"target_id"`
		ToolAccountID int64 `json:"tool_account_id"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	targetID := body.To
	if targetID <= 0 {
		targetID = body.TargetID
	}
	if targetID <= 0 {
		targetID = body.ToolAccountID
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.AttachToolAccount(r.Context(), actor, accountID, targetID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"attached":        true,
		"machine":         res.Machine,
		"tool_account_id": res.TargetAccountID,
		"account_id":      res.AccountID,
		"attached_to":     res.TargetAccountID,
	})
}

func (rt *Router) handleUIDetachToolAccount(w http.ResponseWriter, r *http.Request) {
	actor, accountID, ok := rt.requireToolAccountUI(w, r)
	if !ok {
		return
	}
	var body struct {
		Machine string `json:"machine"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	mach, err := rt.deps.UI.DetachToolAccount(r.Context(), actor, accountID, body.Machine)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"account_id": accountID,
		"machine":    mach,
		"detached":   true,
	})
}

func (rt *Router) handleUISetToolAccountManualOnly(w http.ResponseWriter, r *http.Request) {
	actor, accountID, ok := rt.requireToolAccountUI(w, r)
	if !ok {
		return
	}
	var body struct {
		ManualOnly *bool `json:"manual_only"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	manualOnly, err := rt.deps.UI.SetToolAccountManualOnly(r.Context(), actor, accountID, body.ManualOnly)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"account_id": accountID, "manual_only": manualOnly})
}

func (rt *Router) handleUISetToolAccountAutoPick(w http.ResponseWriter, r *http.Request) {
	actor, accountID, ok := rt.requireToolAccountUI(w, r)
	if !ok {
		return
	}
	var body struct {
		AutoPick *bool `json:"auto_pick"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	autoPick, err := rt.deps.UI.SetToolAccountAutoPick(r.Context(), actor, accountID, body.AutoPick)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"account_id": accountID, "auto_pick": autoPick})
}

func (rt *Router) handleUISetToolAccountPreferredTool(w http.ResponseWriter, r *http.Request) {
	actor, accountID, ok := rt.requireToolAccountUI(w, r)
	if !ok {
		return
	}
	var body struct {
		PreferredTool string `json:"preferred_tool"`
		Tool          string `json:"tool"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rawTool := strings.TrimSpace(body.PreferredTool)
	if rawTool == "" {
		rawTool = strings.TrimSpace(body.Tool)
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	normTool, err := rt.deps.UI.SetToolAccountPreferredTool(r.Context(), actor, accountID, rawTool)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"account_id":     accountID,
		"preferred_tool": nullableString(normTool),
	})
}

func (rt *Router) handleUISetToolAccountBillingTier(w http.ResponseWriter, r *http.Request) {
	actor, accountID, ok := rt.requireToolAccountUI(w, r)
	if !ok {
		return
	}
	var raw map[string]json.RawMessage
	if err := DecodeJSON(w, r, &raw, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rawVal, hasKey := raw["billing_tier_override"]
	if !hasKey {
		rawVal, hasKey = raw["billing_tier"]
	}
	if !hasKey {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"billing_tier_override is required.",
			"Send {\"billing_tier_override\": \"free\"}, {\"billing_tier_override\": \"paid\"}, or {\"billing_tier_override\": null}.",
		))
		return
	}
	var nextOverride domain.BillingTier
	if strings.TrimSpace(string(rawVal)) != "null" {
		var s string
		if err := json.Unmarshal(rawVal, &s); err != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"billing_tier_override must be \"free\", \"paid\", or null.",
				"Send {\"billing_tier_override\": \"free\"}, {\"billing_tier_override\": \"paid\"}, or {\"billing_tier_override\": null}.",
			))
			return
		}
		nextOverride = domain.BillingTier(strings.ToLower(strings.TrimSpace(s)))
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.SetToolAccountBillingTier(r.Context(), actor, accountID, nextOverride)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"account_id":               res.AccountID,
		"billing_tier":             string(res.EffectiveTier),
		"detected_billing_tier":    string(res.DetectedTier),
		"billing_tier_override":    nullableString(string(res.Override)),
		"effective_billing_tier":   string(res.EffectiveTier),
		"billing_tier_override_at": nullableTime(res.OverrideAt),
	})
}

// handleUISetToolAccountSuspended suspends or resumes the subscription of an account's
// provider. Suspension holds per provider (installations are linked to their provider's
// account without an account key), so the choice is written on every account of the
// owner for that provider. A suspended provider is never chosen, neither by arbitration
// nor by an explicit tool or model, and its open sessions move elsewhere as messages
// reach them. Suspending again a provider already suspended changes nothing: a
// suspension made before sessions were switched keeps leaving them alone. No end date.
func (rt *Router) handleUISetToolAccountSuspended(w http.ResponseWriter, r *http.Request) {
	actor, accountID, ok := rt.requireToolAccountUI(w, r)
	if !ok {
		return
	}
	var body struct {
		Suspended *bool `json:"suspended"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.SetToolAccountSuspended(r.Context(), actor, accountID, body.Suspended)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.wakeOwnerDeliveries(r.Context(), actor.UserID)
	WriteJSON(w, http.StatusOK, map[string]any{
		"account_id": res.AccountID,
		"provider":   res.Provider,
		"suspended":  res.Suspended,
	})
}
