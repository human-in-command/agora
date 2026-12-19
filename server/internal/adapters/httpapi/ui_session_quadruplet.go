package httpapi

import (
	"strings"

	"odea/server/internal/domain"
)

// launchOfferAccountJSON is one linked tool account on a launch offer.
// models is always [] (never null).
type launchOfferAccountJSON struct {
	IsDefault     bool     `json:"is_default"`
	Label         string   `json:"label"`
	Models        []string `json:"models"`
	Provider      string   `json:"provider"`
	ToolAccountID int64    `json:"tool_account_id"`
}

// buildLaunchOfferAccounts projects an installation's linked accounts (with
// their per-account model lists) for the UI launch and handoff pickers.
func buildLaunchOfferAccounts(inst domain.Installation) []launchOfferAccountJSON {
	if len(inst.Accounts) == 0 {
		return nil
	}
	out := make([]launchOfferAccountJSON, 0, len(inst.Accounts))
	for _, ia := range inst.Accounts {
		models := domain.ExtractDeclaredModelIDsFromArray(ia.Models)
		if models == nil {
			models = []string{}
		}
		out = append(out, launchOfferAccountJSON{
			IsDefault:     ia.IsDefault,
			Label:         ia.Label,
			Models:        models,
			Provider:      ia.Provider,
			ToolAccountID: ia.ToolAccountID,
		})
	}
	return out
}

// applySessionRuntimeToIdent copies session code, role, model, and subscription
// fields from a sessionRuntimeRow onto an agentIdentityRow when sid is present.
func applySessionRuntimeToIdent(ident *agentIdentityRow, sid *int64, sessMap map[int64]sessionRuntimeRow) {
	if ident == nil || sid == nil {
		return
	}
	ident.SessionID = sid
	si, ok := sessMap[*sid]
	if !ok {
		return
	}
	if si.code != "" {
		c := si.code
		ident.SessionCode = &c
	}
	if si.role != "" {
		r := si.role
		ident.SessionRole = &r
	}
	ident.Model = si.model
	ident.ToolAccountID = si.toolAccountID
	ident.AccountProvider = si.provider
	ident.AccountLabel = si.accountLabel
}

// copyLaunchAccountMeta copies provider and account_label from an action's
// parameters to the top-level launch response when present.
func copyLaunchAccountMeta(out *launchResultJSON, actObj *actionJSON) {
	if out == nil || actObj == nil {
		return
	}
	params, ok := decodeJSONObjectMap(actObj.Parameters)
	if !ok {
		return
	}
	if p := rawMapString(params, "provider"); strings.TrimSpace(p) != "" {
		provider := strings.TrimSpace(p)
		out.Provider = &provider
	}
	if l := rawMapString(params, "account_label"); strings.TrimSpace(l) != "" {
		label := strings.TrimSpace(l)
		out.AccountLabel = &label
	}
}
