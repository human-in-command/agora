package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Sealing of the cloisonned /admin console overview, without a database: the
// endpoint must answer 403 not_platform_admin to every authenticated
// non-admin, and only the platform administrator principals (admin operator
// session or administration token machine) may read the overview shape.

func adminConsoleRouter() *Router {
	return &Router{deps: Dependencies{
		Version: "test-admin-console",
		Commit:  "testcommit",
		Clock:   ports.RealClock{},
	}}
}

func callAdminOverview(rt *Router, actor *domain.Actor) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(http.MethodGet, "/api/v3/admin/overview", nil)
	if actor != nil {
		req = req.WithContext(context.WithValue(req.Context(), actorContextKey{}, *actor))
	}
	rec := httptest.NewRecorder()
	rt.handleAdminConsoleOverview(rec, req)
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec, body
}

func TestAdminConsoleOverviewRejectsEveryNonAdmin(t *testing.T) {
	rt := adminConsoleRouter()

	cases := []struct {
		name  string
		actor *domain.Actor
		want  int
		code  string
	}{
		{"anonymous", nil, http.StatusUnauthorized, "missing_token"},
		{"agent session", &domain.Actor{Kind: domain.ActorSession, AgentID: 9}, http.StatusForbidden, "not_operator"},
		{"plain machine", &domain.Actor{Kind: domain.ActorMachine, MachineID: 4, UserID: 7}, http.StatusForbidden, "not_operator"},
		{"operator session without platform_admin", &domain.Actor{
			Kind: domain.ActorOperator, UserID: 7, UserLogin: "owner",
		}, http.StatusForbidden, "not_platform_admin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, body := callAdminOverview(rt, tc.actor)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.want, rec.Body.String())
			}
			if got, _ := body["error"].(string); got != tc.code {
				t.Fatalf("error = %q, want %q", got, tc.code)
			}
		})
	}
}

func TestAdminConsoleOverviewAnswersPlatformAdmins(t *testing.T) {
	rt := adminConsoleRouter()
	admins := []struct {
		name  string
		actor domain.Actor
	}{
		{"platform admin operator session", domain.Actor{
			Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner", PlatformAdmin: true,
		}},
		{"administration token machine", domain.Actor{
			Kind: domain.ActorMachine, MachineID: 2, UserID: 1, MachineIsOperator: true,
		}},
	}
	for _, tc := range admins {
		t.Run(tc.name, func(t *testing.T) {
			rec, body := callAdminOverview(rt, &tc.actor)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			system, ok := body["system"].(map[string]any)
			if !ok {
				t.Fatalf("missing system object: %v", body)
			}
			for _, key := range []string{"version", "commit", "db_ok",
				"active_sessions", "active_machines", "pending_enrollments"} {
				if _, ok := system[key]; !ok {
					t.Errorf("system missing key %q: %v", key, system)
				}
			}
			for _, key := range []string{"users", "organizations", "machines"} {
				if _, ok := body[key].([]any); !ok {
					t.Errorf("missing %q array: %v", key, body)
				}
			}
		})
	}
}
