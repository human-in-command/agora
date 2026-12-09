package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

// GH #110: the Machines view reads the machines alone, by kind; the internal
// entries stay in the database and in the unfiltered administration list.
func TestMachinesViewLeavesOutInternalEntries(t *testing.T) {
	h := setupW3Harness(t)
	if _, err := h.pool.Exec(context.Background(), `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, retired_at) VALUES
			($1, 'web-entry', 'application', FALSE, TRUE, NULL),
			($1, 'guest-entry', 'application', FALSE, FALSE, NULL),
			($1, 'old-entry', 'application', FALSE, FALSE, now()),
			($1, 'old-box', 'machine', FALSE, FALSE, now()),
			($1, 'admin-token', 'machine', TRUE, FALSE, NULL)
	`, h.ownerUserID); err != nil {
		t.Fatal(err)
	}
	internal := []string{"admin-token", "guest-entry", "old-entry", "web-entry"}

	names := func(path, field string) []string {
		t.Helper()
		resp, raw := rtJSON(t, h.srv, http.MethodGet, path, nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		var out struct {
			Machines []map[string]any `json:"machines"`
			Operator map[string]any   `json:"operator"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range out.Machines {
			got = append(got, m[field].(string))
		}
		slices.Sort(got)
		if field == "name" && out.Operator == nil {
			t.Errorf("%s: the administration token is no longer served", path)
		}
		return got
	}

	if got := names("/api/v3/machines", "machine"); !slices.Equal(got, []string{"workstation"}) {
		t.Errorf("directory: %v, want the only machine", got)
	}
	if got := names("/api/v3/admin/machines?kind=machine", "name"); !slices.Equal(got, []string{"workstation"}) {
		t.Errorf("active machines: %v, want the only machine", got)
	}
	if got := names("/api/v3/admin/machines?kind=machine&retired=true", "name"); !slices.Equal(got, []string{"old-box", "workstation"}) {
		t.Errorf("with the removed ones: %v, want the two machines", got)
	}
	all := names("/api/v3/admin/machines?retired=true", "name")
	for _, name := range internal[1:] { // the administration token has its own field
		if !slices.Contains(all, name) {
			t.Errorf("unfiltered administration list lost %q: %v", name, all)
		}
	}
	if resp, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/admin/machines?kind=other", nil, h.opHeaders); resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Errorf("unknown kind: status=%d body=%s", resp.StatusCode, raw)
	}
}
