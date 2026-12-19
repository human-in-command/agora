package httpapi

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// toolAccountWeightResponse is the updated launch weight of an account's provider.
type toolAccountWeightResponse struct {
	AccountID int64               `json:"account_id"`
	Provider  string              `json:"provider"`
	Weight    domain.LaunchWeight `json:"weight"`
}

// handleUISetToolAccountWeight sets how often the owner wants a subscription picked
// against their others (domain/launch_share.go). It holds for the account's provider.
func (rt *Router) handleUISetToolAccountWeight(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	accountID, err := parsePositiveID(r.PathValue("account_id"), "account_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Weight string `json:"weight"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	weight, refusal := domain.ParseLaunchWeight(body.Weight)
	if refusal != nil {
		WriteError(w, r, rt.deps.Logger, refusal)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var provider string
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO launch_weights (owner_user_id, provider, weight, decided_at)
		SELECT owner_user_id, lower(provider), $3, $4
		FROM tool_accounts
		WHERE id = $1 AND owner_user_id = $2
		ON CONFLICT (owner_user_id, provider)
		DO UPDATE SET weight = EXCLUDED.weight, decided_at = EXCLUDED.decided_at
		RETURNING provider
	`, accountID, actor.UserID, string(weight), rt.deps.Clock.Now().UTC()).Scan(&provider)
	if errors.Is(err, pgx.ErrNoRows) {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id."))
		return
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("set launch weight: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, toolAccountWeightResponse{AccountID: accountID, Provider: provider, Weight: weight})
}
