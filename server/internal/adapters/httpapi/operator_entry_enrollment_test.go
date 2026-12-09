package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"testing"
)

// An administration entry is not a machine: no enrollment.
func TestAdministrationEntryIsNotAMachine(t *testing.T) {
	env := newWave4CEnv(t)
	ctx := context.Background()
	const name = "admin-entry"
	var opID, plainID int64
	if err := env.pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator) VALUES ($1, $2, 'machine', TRUE) RETURNING id
	`, env.ownerID, name).Scan(&opID); err != nil {
		t.Fatal(err)
	}
	if err := env.pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'plain', 'machine') RETURNING id
	`, env.ownerID).Scan(&plainID); err != nil {
		t.Fatal(err)
	}
	tokens := func(want int) {
		t.Helper()
		var n int
		if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM machine_tokens WHERE machine_id = $1 AND revoked_at IS NULL`, opID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("administration entry has %d active token(s), want %d", n, want)
		}
	}
	code := func(plain string, machineID *int64) {
		t.Helper()
		sum := sha256.Sum256([]byte(plain))
		if _, err := env.pool.Exec(ctx, `
			INSERT INTO installation_codes (owner_user_id, code_hash, machine_id, created_by, expires_at)
			VALUES ($1, $2, $3, 'test', now() + interval '10 minutes')
		`, env.ownerID, hex.EncodeToString(sum[:]), machineID); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(what, path string, body map[string]any) {
		t.Helper()
		if resp, out := env.rawRequest(http.MethodPost, path, body); resp.StatusCode != http.StatusConflict {
			t.Errorf("%s: status=%d body=%v, want 409", what, resp.StatusCode, out)
		}
	}
	request := func() map[string]any {
		t.Helper()
		return env.client.mustJSON(http.MethodPost, "/api/v3/enroll", nil, map[string]any{
			"machine": name, "account": "owner", "kind": "machine",
		}, http.StatusCreated)
	}
	approve := func(what string) {
		t.Helper()
		path := "/api/v3/admin/enrollments/" + request()["user_code"].(string) + "/approve"
		if status, out := env.client.doJSON(http.MethodPost, path, env.opHeaders, map[string]any{"replace": true}); status != http.StatusConflict {
			t.Errorf("%s: status=%d body=%v, want 409", what, status, out)
		}
	}

	code("K7QM2XPA", nil)
	refused("verify an installation code", "/api/v3/enroll/installation/verify", map[string]any{"code": "K7QM-2XPA", "machine": name})
	refused("exchange an installation code", "/api/v3/enroll/installation", map[string]any{"code": "K7QM-2XPA", "machine": name})
	code("K7QM2XPB", &opID)
	refused("verify a linked code", "/api/v3/enroll/installation/verify", map[string]any{"code": "K7QM-2XPB"})
	refused("exchange a linked code", "/api/v3/enroll/installation", map[string]any{"code": "K7QM-2XPB"})
	if status, out := env.client.doJSON(http.MethodPost, "/api/v3/ui/installations", env.opHeaders, map[string]any{"machine": name}); status != http.StatusConflict {
		t.Errorf("create a linked code: status=%d body=%v, want 409", status, out)
	}
	approve("approve a request")
	enr := request()
	if _, err := env.pool.Exec(ctx, `
		UPDATE enrollments SET state = 'approved', decided_at = now(), decided_by = 'owner', replace_active = TRUE WHERE user_code = $1
	`, enr["user_code"]); err != nil {
		t.Fatal(err)
	}
	refused("exchange an approved request", "/api/v3/enroll/token", map[string]any{"device_code": enr["device_code"]})
	if status, out := env.client.doJSON(http.MethodPost, pathMerge(plainID), env.opHeaders, map[string]any{"into_id": opID}); status != http.StatusConflict {
		t.Errorf("merge into the entry: status=%d body=%v, want 409", status, out)
	}
	tokens(0)

	if _, err := env.pool.Exec(ctx, `INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via) VALUES ($1, repeat('a', 64), now(), 'bootstrap')`, opID); err != nil {
		t.Fatal(err)
	}
	approve("approve with replace")
	tokens(1)

	// A retired entry stays locked: no way back through an enrollment.
	if _, err := env.pool.Exec(ctx, `
		UPDATE machine_tokens SET revoked_at = now(), revoked_reason = 'test' WHERE machine_id = $1
	`, opID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE machines SET retired_at = now() WHERE id = $1`, opID); err != nil {
		t.Fatal(err)
	}
	refused("retired: exchange an installation code", "/api/v3/enroll/installation", map[string]any{"code": "K7QM-2XPA", "machine": name})
	refused("retired: exchange a linked code", "/api/v3/enroll/installation", map[string]any{"code": "K7QM-2XPB"})
	approve("retired: approve a request")
	enr = request()
	if _, err := env.pool.Exec(ctx, `
		UPDATE enrollments SET state = 'approved', decided_at = now(), decided_by = 'owner', replace_active = TRUE WHERE user_code = $1
	`, enr["user_code"]); err != nil {
		t.Fatal(err)
	}
	refused("retired: exchange an approved request", "/api/v3/enroll/token", map[string]any{"device_code": enr["device_code"]})
	if status, out := env.client.doJSON(http.MethodPost, "/api/v3/ui/installations", env.opHeaders, map[string]any{"machine": name}); status != http.StatusNotFound {
		t.Errorf("retired: create a linked code: status=%d body=%v, want 404", status, out)
	}
	if status, out := env.client.doJSON(http.MethodPost, pathMerge(plainID), env.opHeaders, map[string]any{"into_id": opID}); status != http.StatusNotFound {
		t.Errorf("retired: merge into the entry: status=%d body=%v, want 404", status, out)
	}
	tokens(0)
	var retired bool
	if err := env.pool.QueryRow(ctx, `SELECT retired_at IS NOT NULL FROM machines WHERE id = $1`, opID).Scan(&retired); err != nil || !retired {
		t.Errorf("the administration entry came back (%v)", err)
	}

	// Any other name still enrolls.
	if resp, out := env.rawRequest(http.MethodPost, "/api/v3/enroll/installation", map[string]any{"code": "K7QM-2XPA", "machine": "plain"}); resp.StatusCode != http.StatusOK {
		t.Errorf("ordinary enrollment: status=%d body=%v", resp.StatusCode, out)
	}
}

func pathMerge(id int64) string {
	return "/api/v3/admin/machines/" + strconv.FormatInt(id, 10) + "/merge"
}
