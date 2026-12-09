package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

// Machine actions and settings name the machine by its id.
func TestMachineActionsAndSettingsById(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	var otherUser, mine, theirs, target int64
	if err := h.pool.QueryRow(ctx, `INSERT INTO users (login, email, display_name) VALUES ('other-owner', 'other@example.test', 'Other') RETURNING id`).Scan(&otherUser); err != nil {
		t.Fatal(err)
	}
	insert := func(owner int64, name string, id *int64) {
		t.Helper()
		if err := h.pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, $2, 'machine') RETURNING id`, owner, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	insert(h.ownerUserID, "twin", &mine)
	insert(otherUser, "twin", &theirs)
	insert(h.ownerUserID, "target", &target)
	active := func(id int64) bool {
		t.Helper()
		var ok bool
		if err := h.pool.QueryRow(ctx, `SELECT retired_at IS NULL FROM machines WHERE id = $1`, id).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	post := func(id any, action string, body map[string]any) int {
		t.Helper()
		resp, _ := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/admin/machines/%v/%s", id, action), body, h.opHeaders)
		return resp.StatusCode
	}

	for _, action := range []string{"revoke", "withdraw", "merge"} {
		body := map[string]any{"reason": "test", "into_id": target}
		if action != "merge" {
			delete(body, "into_id")
		}
		if got := post(theirs, action, body); got != http.StatusNotFound {
			t.Errorf("%s, other owner: status=%d, want 404", action, got)
		}
		if got := post("twin", action, body); got < 400 || got >= 500 {
			t.Errorf("%s by name: status=%d, want a refusal", action, got)
		}
	}
	if got := post(target, "merge", map[string]any{"into_id": theirs}); got != http.StatusNotFound {
		t.Errorf("merge, other owner: status=%d, want 404", got)
	}
	for path, body := range map[string]map[string]any{
		"/api/v3/ui/machines/choices":          {"kind": "trusted_root", "key": "/srv/work", "state": "confirmed"},
		"/api/v3/ui/machines/projects/dismiss": {"key": "/srv/work/repo"},
	} {
		setting := func(field string, value any) int {
			t.Helper()
			full := map[string]any{field: value}
			for k, v := range body {
				full[k] = v
			}
			resp, _ := rtJSON(t, h.srv, http.MethodPost, path, full, h.opHeaders)
			return resp.StatusCode
		}
		if got := setting("machine_id", theirs); got != http.StatusNotFound {
			t.Errorf("%s, other owner: status=%d, want 404", path, got)
		}
		if got := setting("machine", "twin"); got < 400 || got >= 500 {
			t.Errorf("%s by name: status=%d, want a refusal", path, got)
		}
		var rows int
		if err := h.pool.QueryRow(ctx, `
			SELECT (SELECT COUNT(*) FROM inventory_choices WHERE machine_id = ANY($1::bigint[]))
			     + (SELECT COUNT(*) FROM ignored_repositories WHERE machine_id = ANY($1::bigint[]))
		`, []int64{mine, theirs}).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 0 {
			t.Errorf("%s: unexpected row", path)
		}
	}
	if resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/machines/choices", map[string]any{
		"machine_id": target, "kind": "trusted_root", "key": "/srv/work", "state": "confirmed",
	}, h.opHeaders); resp.StatusCode != http.StatusOK {
		t.Errorf("setting on my machine: status=%d body=%s", resp.StatusCode, raw)
	}
	if !active(mine) || !active(theirs) || !active(target) {
		t.Fatal("unexpected machine state")
	}
	if got := post(mine, "withdraw", map[string]any{"reason": "test"}); got != http.StatusOK {
		t.Fatalf("withdraw of my machine: status=%d", got)
	}
	if active(mine) || !active(theirs) {
		t.Error("the withdrawal did not reach the machine it named")
	}
}
