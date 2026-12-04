package connector

// Every body the connector builds, held against the server's rules (v3fake):
// a key or value of the old dialect fails. The responses are written in the
// old dialect and served translated, so a key read under its old name shows.

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/v3fake"
)

func accepted(t *testing.T, method, path string, body any) any {
	t.Helper()
	e, err := v3fake.Back(method, path, body)
	if err != nil {
		t.Errorf("%v", err)
		return nil
	}
	return e.Body
}

func TestBuiltBodiesFollowServerContract(t *testing.T) {
	m := &Metrics{Model: s("m"), ContextUsed: i(1), ContextMax: i(2), InTurn: b(true), MeasuredAt: s("x"),
		Reasoning: s("max"), Nature: s(contract.NatureCumulative), State: s(contract.FailureState), Reason: s("r")}
	p, a := ToOrderedDeclaration(map[string]contract.State{
		"agora/session.busy.read": contract.Yes{Via: "x", Reliability: contract.Observed, Detail: "d"}})
	item := &Item{SessionID: int64(1), Tool: "claude-code", Version: "1", Present: p, Missing: a, Metrics: m}
	back := pyjson.Obj(accepted(t, "PUT", "/api/v3/connector/sessions/metrics",
		pyjson.O("sessions", []any{item.View()})))
	sent := pyjson.Obj(pyjson.Obj(pyjson.List(back.Get("sessions"))[0]).Get("mesures"))
	if sent.Get("etat") != "echec" || sent.Get("nature") != "cumul" {
		t.Errorf("measurement values: %s", pyjson.Dumps(sent, -1))
	}

	activity := &SessionActivity{SessionID: int64(1), WithActivity: true,
		Activity: contract.Activity{State: contract.ActivityWaiting, Detail: "d", Since: "x",
			PermissionTool: "Bash", PermissionDescription: "ls"},
		Tokens: &contract.Tokens{Input: 1, WithRequests: true}}
	accepted(t, "PUT", "/api/v3/connector/activity", pyjson.O("sessions", []any{activity.View()}))

	reader := &fakeReader{}
	c := &Connector{QuotasS: 600, Providers: []contract.Provider{reader}}
	items, _, _ := c.itemsAndKeys(true, false)
	accepted(t, "PUT", "/api/v3/connector/tool-accounts", pyjson.O("tool_accounts", []any{items[0]}))

	launched := launchedData(&contract.LaunchedSession{Job: "j", Name: "n", Via: "v", SessionKey: "k", PID: 2, URL: "u"})
	tree := treeView(&contract.Tree{Path: "/a", Parent: "/", WithToApprove: true,
		Entries: []contract.DirEntry{{Name: "n", Path: "/a/n", Repository: true, WithToApprove: true}}})
	for _, data := range []*pyjson.Object{launched, tree} {
		res := result("done", nil)
		res.Set("data", data)
		accepted(t, "POST", "/api/v3/connector/actions/7/result", res)
	}
}

// inMemory answers the calls of a connector without a server.
type inMemory func(*http.Request) (*http.Response, error)

func (f inMemory) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCallsFollowServerContract(t *testing.T) {
	sent := make(chan any, 4)
	// a scheme can only be registered once on a transport: a fresh one.
	before := api.Transport
	api.Transport = &http.Transport{}
	defer func() { api.Transport = before }()
	api.Transport.RegisterProtocol("memory", inMemory(func(r *http.Request) (*http.Response, error) {
		var body any
		_ = json.NewDecoder(r.Body).Decode(&body)
		sent <- accepted(t, r.Method, r.URL.RequestURI(), body)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	}))
	c := &Connector{Journal: func(string) {}, token: "t", URL: "memory://agora.invalid"}
	if err := c.reportReconnection("f1", pyjson.O("step", "failed", "message", "m")); err != nil {
		t.Fatal(err)
	}
	c.ReportOutOfCredit("anthropic", "semaine", time.Now(), "d")
	var bodies []map[string]any
	for len(bodies) < 2 {
		select {
		case b := <-sent:
			m, _ := b.(map[string]any)
			bodies = append(bodies, m)
		case <-time.After(5 * time.Second):
			t.Fatalf("calls: %v", bodies)
		}
	}
	if bodies[0]["etape"] != "echoue" || bodies[1]["fenetre"] != "semaine" {
		t.Errorf("translated back: %v", bodies)
	}
}

func TestPermissionFollowsServerContract(t *testing.T) {
	var calls []string
	var declared map[string]any
	p := &Permissions{
		Identifier: func(int, bool) (int64, string, error) { return 3, "claude-code", nil },
		Call: func(method, path string, body any, _ time.Duration) (any, error) {
			e, err := v3fake.Back(method, path, body)
			if err != nil {
				t.Errorf("%v", err)
				return nil, err
			}
			calls = append(calls, method+" "+e.Path)
			if method == "PUT" {
				declared, _ = e.Body.(map[string]any)
				return nil, nil
			}
			return e.Response(map[string]any{"etat": "autorisee", "decision": "autoriser", "motif": "m",
				"entree_sha256": "h"}), nil
		},
	}
	shim, other := net.Pipe()
	defer shim.Close()
	defer other.Close()
	out := p.handle(map[string]any{"signal": map[string]any{"request_id": "d1", "tool_name": "Bash",
		"options": []any{"autoriser", "refuser"}, "expires_on": time.Now().Add(time.Minute).Format(time.RFC3339Nano)}},
		10, true, shim)
	if got := pyjson.Dumps(out, -1); !strings.Contains(got,
		`"decision": "allow", "reason": "m", "input_sha256": "h", "state": "allowed"`) {
		t.Errorf("local reply: %s", got)
	}
	if declared["type"] != "outil" || declared["outil"] != "Bash" {
		t.Errorf("declared: %v", declared)
	}
	if got := strings.Join(calls, " | "); !strings.HasPrefix(got,
		"PUT /v2/poste/permissions | GET /v2/poste/permissions/d1/reponse?attendre=") {
		t.Errorf("calls: %s", got)
	}
}
