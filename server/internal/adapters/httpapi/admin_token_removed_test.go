package httpapi_test

import (
	"context"
	"io/fs"
	"net/http"
	"testing"

	"agora/server/db/migrations"
	"agora/server/internal/app"
)

// No machine token administers the platform: an administration entry gives no right, its
// token is refused once the migration ran, and the administrator does everything from the
// interface.
func TestAdminTokenIsRemoved(t *testing.T) {
	env := newWave4CEnv(t)
	ctx := context.Background()
	const raw = "agora2-legacy-admin-token"
	var entryID int64
	if err := env.pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator) VALUES ($1, 'admin-entry', 'machine', TRUE) RETURNING id
	`, env.ownerID).Scan(&entryID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_via) VALUES ($1, $2, 'bootstrap')
	`, entryID, app.SHA256Hex(raw)); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"X-Agora-Token": raw}
	enr := env.client.mustJSON(http.MethodPost, "/api/v3/enroll", nil, map[string]any{
		"machine": "laptop", "account": "owner", "kind": "machine",
	}, http.StatusCreated)
	approve := "/api/v3/admin/enrollments/" + enr["user_code"].(string) + "/approve"

	// Without the migration: an ordinary machine token.
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, approve},
		{http.MethodGet, "/api/v3/admin/machines"},
		{http.MethodGet, "/api/v3/admin/overview"},
		{http.MethodGet, "/api/v3/ui/me"},
		{http.MethodPost, "/api/v3/ui/installations"},
	} {
		if status, out := env.client.doJSON(c.method, c.path, headers, map[string]any{}); status != http.StatusForbidden {
			t.Errorf("%s %s: status=%d body=%v, want 403", c.method, c.path, status, out)
		}
	}

	body, err := fs.ReadFile(migrations.FS, "000031_remove_admin_token.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(ctx, string(body)); err != nil {
		t.Fatal(err)
	}

	// After it: refused everywhere, the rotation included, which accepts a token that has
	// just been replaced.
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, approve},
		{http.MethodGet, "/api/v3/admin/machines"},
		{http.MethodGet, "/api/v3/machines"},
		{http.MethodPost, "/api/v3/connector/rotation"},
		{http.MethodPost, "/api/v3/connector/revoke"},
		{http.MethodPost, "/api/v3/sessions"},
	} {
		if status, out := env.client.doJSON(c.method, c.path, headers, map[string]any{}); status != http.StatusUnauthorized {
			t.Errorf("revoked, %s %s: status=%d body=%v, want 401", c.method, c.path, status, out)
		}
	}
	var active int
	if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM machine_tokens WHERE machine_id = $1 AND revoked_at IS NULL`, entryID).Scan(&active); err != nil || active != 0 {
		t.Errorf("the entry has %d active token(s), want none (%v)", active, err)
	}

	// The administrator, from the interface.
	for _, path := range []string{"/api/v3/admin/machines", "/api/v3/admin/overview", "/api/v3/ui/me"} {
		env.client.mustJSON(http.MethodGet, path, env.opHeaders, nil, http.StatusOK)
	}
	env.client.mustJSON(http.MethodPost, approve, env.opHeaders, map[string]any{}, http.StatusOK)
	tok := env.client.mustJSON(http.MethodPost, "/api/v3/enroll/token", nil, map[string]any{
		"device_code": enr["device_code"],
	}, http.StatusOK)
	env.client.mustJSON(http.MethodGet, "/api/v3/machines", map[string]string{"X-Agora-Token": tok["token"].(string)}, nil, http.StatusOK)
}
