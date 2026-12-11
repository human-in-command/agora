package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// Where a machine's agents launch: on their own machine, and elsewhere once its owner
// allows it in the interface. A machine token alone launches nothing.
func TestMachineLaunchScope(t *testing.T) {
	h := setupLot1APGHarness(t) // "workstation", the first machine of its owner
	ctx := context.Background()
	laptop := enrollLaunchScopeMachine(t, h, "laptop")
	_, code := (&lot1aPGHarness{srv: h.srv, machHeaders: laptop}).declareSession(t, "claude-code", "roamer", "", "/srv/a", "")
	session := map[string]string{"X-Agora-Token": laptop["X-Agora-Token"], "X-Agora-Session": code}
	workID, workCode := h.declareSession(t, "claude-code", "worker", "", "/srv/a", "")

	var laptopID int64
	if err := h.pool.QueryRow(ctx, `SELECT id FROM machines WHERE name = 'laptop'`).Scan(&laptopID); err != nil {
		t.Fatal(err)
	}
	rows := func() (n int64) {
		t.Helper()
		if err := h.pool.QueryRow(ctx, `
			SELECT (SELECT COUNT(*) FROM messages) + (SELECT COUNT(*) FROM threads) + (SELECT COUNT(*) FROM actions)
			     + (SELECT COUNT(*) FROM handoffs) + (SELECT COUNT(*) FROM agents)
		`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	launch := map[string]any{"machine": "workstation", "tool": "claude-code", "level": "standard", "role": "x",
		"brief": "Do this.", "because": "test", "new_thread": map[string]any{"subject": "Work"}}
	relay := map[string]any{"reason": "relay", "handoff_note": "Do this."}
	handoff := fmt.Sprintf("/api/v3/sessions/%d/handoffs", workID)
	before := rows()
	for _, path := range []string{"/api/v3/sessions/launch", "/api/v3/sessions/spawn", "/api/v3/ui/sessions/launch"} {
		for _, token := range []map[string]string{h.machHeaders, laptop} {
			resp, raw := rtJSON(t, h.srv, http.MethodPost, path, launch, token)
			if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s, machine token alone: status=%d body=%s", path, resp.StatusCode, raw)
			}
		}
	}
	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/sessions/launch", launch, session)
	assertHTTPCode(t, resp, raw, http.StatusForbidden, domain.CodeLaunchElsewhere)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, handoff, relay, session)
	assertHTTPCode(t, resp, raw, http.StatusForbidden, domain.CodeLaunchElsewhere)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, handoff, relay, laptop)
	assertHTTPCode(t, resp, raw, http.StatusForbidden, apiv3.CodeForeignSession)
	if got := rows(); got != before {
		t.Fatalf("refused launches left %d rows", got-before)
	}

	// Only its owner, in the interface, changes the setting.
	scope := fmt.Sprintf("/api/v3/ui/machines/%d/launches-elsewhere", laptopID)
	open := map[string]any{"launches_elsewhere": true}
	for name, headers := range map[string]map[string]string{"its token": laptop, "its session": session,
		"another machine": h.machHeaders, "a session elsewhere": h.sessionHeaders(workCode)} {
		resp, raw := rtJSON(t, h.srv, http.MethodPut, scope, open, headers)
		if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("setting by %s: status=%d body=%s", name, resp.StatusCode, raw)
		}
	}
	var otherUser, theirs int64
	if err := h.pool.QueryRow(ctx, `INSERT INTO users (login, email, display_name) VALUES ('other-owner', 'other@example.test', 'Other') RETURNING id`).Scan(&otherUser); err != nil {
		t.Fatal(err)
	}
	if err := h.pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'theirs', 'machine') RETURNING id`, otherUser).Scan(&theirs); err != nil {
		t.Fatal(err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, fmt.Sprintf("/api/v3/ui/machines/%d/launches-elsewhere", theirs), open, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusNotFound, apiv3.CodeNotFound)
	resp, raw = rtJSON(t, h.srv, http.MethodPut, scope, map[string]any{}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusUnprocessableEntity, apiv3.CodeInvalidField)

	shown := func(headers map[string]string) any {
		t.Helper()
		_, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/machines", nil, headers)
		var out struct {
			Machines []map[string]any `json:"machines"`
		}
		_ = json.Unmarshal(raw, &out)
		for _, m := range out.Machines {
			if m["machine"] == "laptop" {
				return m["launches_elsewhere"]
			}
		}
		t.Fatalf("laptop not listed: %s", raw)
		return nil
	}
	if got := shown(h.opHeaders); got != false {
		t.Errorf("shown to its owner = %v, want false", got)
	}
	if got := shown(laptop); got != nil {
		t.Errorf("shown to a machine = %v, want nothing", got)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, scope, open, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")
	if got := shown(h.opHeaders); got != true {
		t.Errorf("shown once set = %v, want true", got)
	}

	// The session launches elsewhere from there on; the token alone still does not.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/sessions/launch", launch, session)
	var out struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &out)
	if out.Error == string(domain.CodeLaunchElsewhere) {
		t.Errorf("launch elsewhere once allowed: status=%d body=%s", resp.StatusCode, raw)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/sessions/launch", launch, laptop)
	assertHTTPCode(t, resp, raw, http.StatusForbidden, apiv3.CodeSessionRequired)
}

// enrollLaunchScopeMachine enrolls a machine of the harness owner and returns the headers
// of its token.
func enrollLaunchScopeMachine(t *testing.T, h *lot1aPGHarness, name string) map[string]string {
	t.Helper()
	var enrolled struct {
		UserCode   string `json:"user_code"`
		DeviceCode string `json:"device_code"`
	}
	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/enroll", map[string]any{"machine": name, "account": "owner", "kind": "machine"}, nil)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")
	_ = json.Unmarshal(raw, &enrolled)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/admin/enrollments/"+enrolled.UserCode+"/approve", map[string]any{}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")
	var out struct {
		Token string `json:"token"`
	}
	_, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/enroll/token", map[string]any{"device_code": enrolled.DeviceCode}, nil)
	_ = json.Unmarshal(raw, &out)
	if out.Token == "" {
		t.Fatalf("enroll %s: no token", name)
	}
	return map[string]string{"X-Agora-Token": out.Token}
}
