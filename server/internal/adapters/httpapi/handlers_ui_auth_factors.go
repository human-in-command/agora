package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// uiAuthFactor is one row of GET /api/v3/ui/auth-factors. label and synced
// appear only for passkeys (label is "" when the stored label is null);
// last_used_at is present and null when the factor was never used.
type uiAuthFactor struct {
	ID         int64   `json:"id"`
	Kind       string  `json:"kind"`
	Label      *string `json:"label,omitempty"`
	Synced     *bool   `json:"synced,omitempty"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
}

// uiAuthFactorFallback is the single item served when no database is
// configured: exactly {"kind":"code"}.
type uiAuthFactorFallback struct {
	Kind string `json:"kind"`
}

// uiAuthFactorsResponse is the top-level answer of GET /api/v3/ui/auth-factors.
type uiAuthFactorsResponse struct {
	Items             []any  `json:"items"`
	PasskeysAvailable bool   `json:"passkeys_available"`
	Domain            string `json:"domain"`
}

// passkeyData is the stored JSON of a passkey factor; only backed_up is read.
type passkeyData struct {
	BackedUp bool `json:"backed_up"`
}

// loadAuthFactors reads the caller's own auth factors, code factor first.
func (rt *Router) loadAuthFactors(ctx context.Context, userID int64) ([]uiAuthFactor, error) {
	rows, err := rt.deps.DB.Query(ctx, `
			SELECT id, kind, label, data, created_at, last_used_at
			FROM auth_factors
			WHERE user_id = $1
			ORDER BY (kind = 'code') DESC, created_at ASC, id ASC
		`, userID)
	if err != nil {
		return nil, fmt.Errorf("list auth factors: %w", err)
	}
	defer rows.Close()
	items := make([]uiAuthFactor, 0)
	for rows.Next() {
		var (
			id         int64
			kind       string
			label      *string
			rawData    []byte
			createdAt  time.Time
			lastUsedAt *time.Time
		)
		if err := rows.Scan(&id, &kind, &label, &rawData, &createdAt, &lastUsedAt); err != nil {
			return nil, fmt.Errorf("scan auth factor: %w", err)
		}
		items = append(items, authFactorItem(id, kind, label, rawData, createdAt, lastUsedAt))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate auth factors: %w", err)
	}
	return items, nil
}

// authFactorItem builds one factor entry; label and synced are set only for
// passkeys, and synced comes from the factor's backed_up flag.
func authFactorItem(id int64, kind string, label *string, rawData []byte, createdAt time.Time, lastUsedAt *time.Time) uiAuthFactor {
	item := uiAuthFactor{
		ID:        id,
		Kind:      kind,
		CreatedAt: createdAt.UTC().Format(time.RFC3339Nano),
	}
	if lastUsedAt != nil {
		s := lastUsedAt.UTC().Format(time.RFC3339Nano)
		item.LastUsedAt = &s
	}
	if kind == "passkey" {
		l := derefStrPtr(label)
		item.Label = &l
		s := passkeyBackedUp(rawData)
		item.Synced = &s
	}
	return item
}

// passkeyBackedUp reads the backed_up flag of a passkey's JSON data. A
// missing or non-boolean backed_up is false, never an error.
func passkeyBackedUp(rawData []byte) bool {
	if len(rawData) == 0 {
		return false
	}
	var p passkeyData
	if json.Unmarshal(rawData, &p) != nil {
		return false
	}
	return p.BackedUp
}

func (rt *Router) handleUIAuthFactors(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]any, 0)
	if rt.deps.DB != nil {
		factors, err := rt.loadAuthFactors(r.Context(), actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		for _, f := range factors {
			items = append(items, f)
		}
	} else {
		items = append(items, uiAuthFactorFallback{Kind: "code"})
	}
	w.Header().Set("Cache-Control", "no-store")
	passkeysAvail := rt.passkeysAvailable(r)
	domainVal := rt.effectivePasskeyRPID(r)
	if !passkeysAvail && strings.TrimSpace(rt.deps.PasskeyRPID) == "" {
		domainVal = ""
	}
	WriteJSON(w, http.StatusOK, uiAuthFactorsResponse{
		Items:             items,
		PasskeysAvailable: passkeysAvail,
		Domain:            domainVal,
	})
}
