package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// The owner sets how often a subscription is picked; an agent never does.
func TestLaunchWeightIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	_, sessCode, _ := h.declareSession(t, "weight-agent")

	var ownerID, accountID int64
	if err := h.pool.QueryRow(ctx, `SELECT owner_user_id FROM machines ORDER BY id LIMIT 1`).Scan(&ownerID); err != nil {
		t.Fatalf("find the owner: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'google', 'Google', 'subscription', 'google:weight') RETURNING id`, ownerID).Scan(&accountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	path := fmt.Sprintf("/api/v3/ui/tool-accounts/%d/weight", accountID)
	for _, weight := range []string{"more", "less", "normal"} {
		resp, raw := rtJSON(t, h.srv, http.MethodPost, path, map[string]any{"weight": weight}, h.opHeaders)
		var out struct {
			AccountID int64  `json:"account_id"`
			Provider  string `json:"provider"`
			Weight    string `json:"weight"`
		}
		_ = json.Unmarshal(raw, &out)
		if resp.StatusCode != http.StatusOK || out.AccountID != accountID || out.Provider != "google" || out.Weight != weight {
			t.Fatalf("%s: status=%d body=%s", weight, resp.StatusCode, raw)
		}
	}
	for _, body := range []map[string]any{{}, {"weight": "twice"}} {
		if resp, raw := rtJSON(t, h.srv, http.MethodPost, path, body, h.opHeaders); resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("%v: status=%d body=%s, want 422", body, resp.StatusCode, raw)
		}
	}
	if resp, raw := rtJSON(t, h.srv, http.MethodPost, path, map[string]any{"weight": "more"}, h.sessionHeaders(sessCode)); resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("agent session: status=%d body=%s, want 4xx", resp.StatusCode, raw)
	}
	if resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/tool-accounts/999999/weight", map[string]any{"weight": "more"}, h.opHeaders); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown account: status=%d body=%s, want 404", resp.StatusCode, raw)
	}
}
