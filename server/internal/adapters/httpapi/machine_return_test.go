package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type returnEnv struct {
	*wave4cEnv
	t *testing.T
}

func (e returnEnv) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e returnEnv) scalar(dst any, sql string, args ...any) {
	e.t.Helper()
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(dst); err != nil {
		e.t.Fatal(err)
	}
}

func (e returnEnv) machine(name string) (id int64) {
	e.t.Helper()
	e.scalar(&id, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, $2, 'machine') RETURNING id`, e.ownerID, name)
	return id
}

func (e returnEnv) withdraw(id int64) {
	e.t.Helper()
	e.client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/admin/machines/%d/withdraw", id), e.opHeaders,
		map[string]any{"reason": "test"}, http.StatusOK)
}

func (e returnEnv) retired(id int64) (out bool) {
	e.t.Helper()
	e.scalar(&out, `SELECT retired_at IS NOT NULL FROM machines WHERE id = $1`, id)
	return out
}

// code makes an installation code as the interface does; machine "" for none.
func (e returnEnv) code(machine string) string {
	e.t.Helper()
	body := map[string]any{}
	if machine != "" {
		body["machine"] = machine
	}
	return e.client.mustJSON(http.MethodPost, "/api/v3/ui/installations", e.opHeaders, body, http.StatusCreated)["code"].(string)
}

func (e returnEnv) enroll(code, machine string) (int, map[string]any) {
	e.t.Helper()
	resp, out := e.rawRequest(http.MethodPost, "/api/v3/enroll/installation", map[string]any{"code": code, "machine": machine})
	return resp.StatusCode, out
}

// A code made after the retirement brings the machine back, once, with a new token
// and what it had.
func TestRetiredMachineComesBack(t *testing.T) {
	e := returnEnv{newWave4CEnv(t), t}
	var id int64
	e.scalar(&id, `SELECT id FROM machines WHERE owner_user_id = $1 AND name = 'workstation'`, e.ownerID)
	e.exec(`INSERT INTO inventory_choices (machine_id, kind, key, state, decided_at, decided_by)
		VALUES ($1, 'root', '/srv/work', 'confirmed', now(), 'owner')`, id)
	e.withdraw(id)
	if status, _ := e.client.doJSON(http.MethodPost, "/api/v3/sessions", e.machHeaders, map[string]any{
		"name": "starter", "agent_type": "claude-code", "repo": "demo",
	}); status != http.StatusUnauthorized {
		t.Fatalf("retired machine: status=%d, want 401", status)
	}

	code := e.code("workstation")
	if resp, out := e.rawRequest(http.MethodPost, "/api/v3/enroll/installation/verify", map[string]any{"code": code}); resp.StatusCode != http.StatusOK || out["state"] != "linked" {
		t.Fatalf("verify: status=%d state=%v", resp.StatusCode, out["state"])
	}
	status, out := e.enroll(code, "")
	if status != http.StatusOK || out["machine"] != "workstation" {
		t.Fatalf("return: status=%d error=%v", status, out["error"])
	}
	if e.retired(id) {
		t.Fatal("the machine is still retired")
	}
	var active, machines, choices int
	e.scalar(&active, `SELECT COUNT(*) FROM machine_tokens WHERE machine_id = $1 AND revoked_at IS NULL`, id)
	e.scalar(&machines, `SELECT COUNT(*) FROM machines WHERE owner_user_id = $1 AND name = 'workstation'`, e.ownerID)
	e.scalar(&choices, `SELECT COUNT(*) FROM inventory_choices WHERE machine_id = $1`, id)
	if active != 1 || machines != 1 || choices != 1 {
		t.Fatalf("tokens=%d machines=%d choices=%d, want 1 of each", active, machines, choices)
	}
	declare := map[string]any{"name": "starter", "agent_type": "claude-code", "repo": "demo"}
	if status, _ := e.client.doJSON(http.MethodPost, "/api/v3/sessions", e.machHeaders, declare); status != http.StatusUnauthorized {
		t.Errorf("former token: status=%d, want 401", status)
	}
	if status, _ := e.client.doJSON(http.MethodPost, "/api/v3/sessions", map[string]string{"X-Agora-Token": out["token"].(string)}, declare); status != http.StatusOK {
		t.Errorf("new token: status=%d, want 200", status)
	}
	if status, _ := e.enroll(code, ""); status != http.StatusConflict {
		t.Errorf("same code again: status=%d, want 409", status)
	}
}

// Only a fresh code bound to the machine brings it back.
func TestRetiredMachineRefusals(t *testing.T) {
	e := returnEnv{newWave4CEnv(t), t}
	id := e.machine("box")
	old := e.code("box")
	e.withdraw(id)
	if status, _ := e.enroll(old, ""); status != http.StatusGone {
		t.Errorf("former code: status=%d, want 410", status)
	}
	// The date alone refuses it too.
	e.exec(`UPDATE installation_codes SET expires_at = now() + interval '5 minutes', created_at = now() - interval '5 minutes' WHERE machine_id = $1`, id)
	for _, path := range []string{"/api/v3/enroll/installation/verify", "/api/v3/enroll/installation"} {
		if resp, out := e.rawRequest(http.MethodPost, path, map[string]any{"code": old}); resp.StatusCode != http.StatusConflict || out["error"] != "machine_retired" {
			t.Errorf("%s, former code: status=%d error=%v", path, resp.StatusCode, out["error"])
		}
	}
	if status, out := e.enroll(e.code(""), "box"); status != http.StatusConflict || out["error"] != "machine_retired" {
		t.Errorf("unbound code: status=%d error=%v", status, out["error"])
	}
	expired := e.code("box")
	e.exec(`UPDATE installation_codes SET expires_at = now() - interval '1 second' WHERE machine_id = $1`, id)
	if status, _ := e.enroll(expired, ""); status != http.StatusGone {
		t.Errorf("expired code: status=%d, want 410", status)
	}
	if !e.retired(id) {
		t.Fatal("a refused code brought the machine back")
	}

	// Two codes: the return ends the other one, and brings back no other machine.
	other := e.machine("other")
	e.withdraw(other)
	first, second := e.code("box"), e.code("box")
	if status, out := e.enroll(first, ""); status != http.StatusOK {
		t.Fatalf("return: status=%d error=%v", status, out["error"])
	}
	if status, _ := e.enroll(second, ""); status != http.StatusGone {
		t.Errorf("second code: status=%d, want 410", status)
	}
	if !e.retired(other) {
		t.Error("another machine came back")
	}
}

// Another account neither brings the machine back nor learns that it exists.
func TestRetiredMachineOfAnotherAccount(t *testing.T) {
	e := returnEnv{newWave4CEnv(t), t}
	var user, theirs int64
	e.scalar(&user, `INSERT INTO users (login, email, display_name) VALUES ('other-owner', 'other@example.test', 'Other') RETURNING id`)
	e.scalar(&theirs, `INSERT INTO machines (owner_user_id, name, kind, retired_at) VALUES ($1, 'theirs', 'machine', now()) RETURNING id`, user)
	if status, _ := e.client.doJSON(http.MethodPost, "/api/v3/ui/installations", e.opHeaders, map[string]any{"machine": "theirs"}); status != http.StatusNotFound {
		t.Errorf("code: status=%d, want 404", status)
	}
	verify := func(code, name string) any {
		t.Helper()
		_, out := e.rawRequest(http.MethodPost, "/api/v3/enroll/installation/verify", map[string]any{"code": code, "machine": name})
		return out["state"]
	}
	code := e.code("")
	if got := verify(code, "theirs"); got != "free" {
		t.Errorf("their machine: state=%v, want free", got)
	}
	e.withdraw(e.machine("box"))
	if got := verify(code, "box"); got != "retired" {
		t.Errorf("my machine: state=%v, want retired", got)
	}
	sum := sha256.Sum256([]byte("K7QM2XPA"))
	e.exec(`INSERT INTO installation_codes (owner_user_id, code_hash, created_by, expires_at)
		VALUES ($1, $2, 'test', now() + interval '10 minutes')`, user, hex.EncodeToString(sum[:]))
	if got := verify("K7QM-2XPA", "box"); got != "free" {
		t.Errorf("my machine, their code: state=%v, want free", got)
	}
	if !e.retired(theirs) {
		t.Error("their machine came back")
	}
}

// A machine merged into another does not come back, and the refusal names the other.
func TestMergedMachineStaysRetired(t *testing.T) {
	e := returnEnv{newWave4CEnv(t), t}
	src, dst := e.machine("box"), e.machine("desk")
	old := e.code("box")
	e.client.mustJSON(http.MethodPost, pathMerge(src), e.opHeaders, map[string]any{"into_id": dst}, http.StatusOK)
	status, out := e.client.doJSON(http.MethodPost, "/api/v3/ui/installations", e.opHeaders, map[string]any{"machine": "box"})
	if why, _ := out["why"].(string); status != http.StatusConflict || !strings.Contains(why, `"desk"`) {
		t.Errorf("code: status=%d why=%q", status, why)
	}
	if status, _ := e.enroll(old, ""); status != http.StatusGone {
		t.Errorf("former code: status=%d, want 410", status)
	}
	if _, out := e.rawRequest(http.MethodPost, "/api/v3/enroll/installation/verify", map[string]any{"code": e.code(""), "machine": "box"}); out["state"] != "retired" || out["merged_into"] != "desk" {
		t.Errorf("name check: state=%v merged_into=%v", out["state"], out["merged_into"])
	}
	enr := e.request("box")
	if status, _ := e.client.doJSON(http.MethodPost, "/api/v3/admin/enrollments/"+enr["user_code"].(string)+"/approve", e.opHeaders, map[string]any{}); status != http.StatusConflict {
		t.Errorf("approval: status=%d, want 409", status)
	}
	if !e.retired(src) {
		t.Error("the merged machine came back")
	}
}

func (e returnEnv) request(machine string) map[string]any {
	e.t.Helper()
	return e.client.mustJSON(http.MethodPost, "/api/v3/enroll", nil, map[string]any{
		"machine": machine, "account": "owner", "kind": "machine",
	}, http.StatusCreated)
}

// The same rules on both enrollment paths.
func TestEnrollmentFollowsReturnRules(t *testing.T) {
	e := returnEnv{newWave4CEnv(t), t}
	id := e.machine("box")
	approved := func() string {
		t.Helper()
		enr := e.request("box")
		e.client.mustJSON(http.MethodPost, "/api/v3/admin/enrollments/"+enr["user_code"].(string)+"/approve", e.opHeaders, map[string]any{}, http.StatusOK)
		return enr["device_code"].(string)
	}
	exchange := func(deviceCode string) int {
		t.Helper()
		resp, _ := e.rawRequest(http.MethodPost, "/api/v3/enroll/token", map[string]any{"device_code": deviceCode})
		return resp.StatusCode
	}
	old := approved()
	e.withdraw(id)
	if got := exchange(old); got == http.StatusOK {
		t.Error("an approval older than the retirement was accepted")
	}
	// The date alone refuses it too.
	e.exec(`UPDATE enrollments SET state = 'approved', expires_at = now() + interval '5 minutes', decided_at = now() - interval '5 minutes' WHERE machine_name = 'box'`)
	if got := exchange(old); got != http.StatusConflict {
		t.Errorf("older approval: status=%d, want 409", got)
	}
	if !e.retired(id) {
		t.Fatal("the machine came back")
	}
	e.exec(`UPDATE enrollments SET state = 'expired' WHERE machine_name = 'box'`)
	if got := exchange(approved()); got != http.StatusOK {
		t.Errorf("fresh approval: status=%d, want 200", got)
	}
	if e.retired(id) {
		t.Error("the machine did not come back")
	}
}

// An order left waiting does not run when the machine comes back.
func TestReturnLeavesPendingOrders(t *testing.T) {
	e := returnEnv{newWave4CEnv(t), t}
	id := e.machine("box")
	order := func(state string) (out int64) {
		t.Helper()
		e.scalar(&out, `
			WITH i AS (INSERT INTO installations (machine_id, tool) VALUES ($1, 'claude-code')
			           ON CONFLICT DO NOTHING RETURNING id),
			     j AS (SELECT id FROM i UNION ALL SELECT id FROM installations WHERE machine_id = $1 LIMIT 1)
			INSERT INTO actions (type, target_installation_id, requester_kind, requester_handle, depth, state)
			SELECT 'agora/host.session.spawn', id, 'human', 'owner', 1, $2 FROM j RETURNING id
		`, id, state)
		return out
	}
	state := func(action int64) (out string) {
		t.Helper()
		e.scalar(&out, `SELECT state FROM actions WHERE id = $1`, action)
		return out
	}
	done, before := order("done"), order("requested")
	e.withdraw(id)
	if got := state(before); got != "cancelled" {
		t.Errorf("order at the retirement: %s", got)
	}
	between := order("requested")
	if status, out := e.enroll(e.code("box"), ""); status != http.StatusOK {
		t.Fatalf("return: status=%d error=%v", status, out["error"])
	}
	if got := state(between); got != "cancelled" {
		t.Errorf("order at the return: %s", got)
	}
	if got := state(done); got != "done" {
		t.Errorf("finished order: %s", got)
	}
}
