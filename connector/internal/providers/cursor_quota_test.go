package providers

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

const (
	fakeCursorToken   = "e30.eyJzdWIiOiJhdXRoMHx1c2VyLXRlc3QifQ.signature-secrete"
	fakeCursorSession = "auth0%7Cuser-test%3A%3A" + fakeCursorToken
)

func cursorJSON(t *testing.T, s string) any {
	t.Helper()
	v, err := pyjson.Load([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestCursorAuthPaths(t *testing.T) {
	tests := []struct {
		goos, home, xdg, appdata, expected string
	}{
		{"linux", "/home/clara", "", "", "/home/clara/.config/cursor/auth.json"},
		{"linux", "/home/clara", "/conf", "", "/conf/cursor/auth.json"},
		{"darwin", "/Users/clara", "/ignore", "", "/Users/clara/.cursor/auth.json"},
		{"windows", `C:\Users\clara`, "", "", `C:\Users\clara\AppData\Roaming\Cursor\auth.json`},
		{"windows", `C:\Users\clara`, "", `D:\Profils\Clara`, `D:\Profils\Clara\Cursor\auth.json`},
	}
	for _, tt := range tests {
		if got := cursorAuthPathFor(tt.goos, tt.home, tt.xdg, tt.appdata); got != tt.expected {
			t.Errorf("%s : %q, attendu %q", tt.goos, got, tt.expected)
		}
	}
}

func TestCursorTokenReadWithoutChangingFileOrLeaking(t *testing.T) {
	p := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(p, []byte(`{"accessToken":"`+fakeCursorToken+`"}`), 0o400); err != nil {
		t.Fatal(err)
	}
	j, err := cursorToken(p)
	if err != nil || j != fakeCursorToken {
		t.Fatal("jeton factice non lu", err)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o400 {
		t.Fatalf("droits modifiés : %v, %v", st, err)
	}
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{ "`+fakeCursorToken), 0o400); err != nil {
		t.Fatal(err)
	}
	_, err = cursorToken(p)
	if err == nil || strings.Contains(err.Error(), fakeCursorToken) {
		t.Fatalf("erreur divulgue le contenu : %v", err)
	}
}

const cursorEnterpriseResponse = `{
	"billingCycleStart":"2026-10-01T00:00:00.000Z",
	"billingCycleEnd":"2026-11-01T00:00:00.000Z",
	"membershipType":"enterprise",
	"limitType":"team",
	"isUnlimited":false,
	"individualUsage":{"overall":{
		"enabled":true,"used":21739,"limit":185000,"remaining":163261
	}},
	"teamUsage":{"onDemand":{"enabled":false,"used":0,"limit":null,"remaining":null}}
}`

func TestCursorEnterpriseQuotasMeasured(t *testing.T) {
	q, err := cursorQuotas(cursorJSON(t, cursorEnterpriseResponse), "Enterprise")
	if err != nil || len(q.Windows) != 1 {
		t.Fatal(q, err)
	}
	f := q.Windows[0]
	if f.Window != "cycle" || f.ResetAt != "2026-11-01T00:00:00.000Z" {
		t.Errorf("fenêtre %+v", f)
	}
	if f.Utilization < 11.7508 || f.Utilization > 11.7509 {
		t.Errorf("pourcentage %.10f", f.Utilization)
	}
	if q.Plan != "Enterprise" {
		t.Errorf("plan %q", q.Plan)
	}
}

// The plan carried the counters "64434/185000/120566".
func TestCursorPlanIsTheSubscription(t *testing.T) {
	for _, tt := range []struct{ subscription, body, expected string }{
		{"", cursorEnterpriseResponse, "enterprise"},
		{" Pro ", cursorEnterpriseResponse, "Pro"},
		{"", strings.Replace(cursorEnterpriseResponse, `"membershipType":"enterprise",`, "", 1), ""},
		{strings.Repeat("x", 41), `{"membershipType":"enterprise"}`, ""},
	} {
		if got := cursorPlan(tt.subscription, pyjson.Obj(cursorJSON(t, tt.body))); got != tt.expected {
			t.Errorf("abonnement %q : plan %q, attendu %q", tt.subscription, got, tt.expected)
		}
	}
}

func TestCursorQuotasNotMeasurable(t *testing.T) {
	tests := []string{
		`{}`,
		`{"isUnlimited":true}`,
		`{"billingCycleEnd":"2026-11-01T00:00:00Z","individualUsage":{"overall":{"enabled":false,"used":1,"limit":2,"remaining":1}}}`,
		`{"billingCycleEnd":"2026-11-01T00:00:00Z","individualUsage":{"overall":{"enabled":true,"used":1,"limit":0,"remaining":0}}}`,
		`{"billingCycleEnd":"pas-une-date","individualUsage":{"overall":{"enabled":true,"used":1,"limit":2,"remaining":1}}}`,
		`{"billingCycleEnd":"2026-11-01T00:00:00Z","individualUsage":{"overall":{"enabled":true,"used":"secret","limit":2,"remaining":1}}}`,
	}
	for _, body := range tests {
		if q, err := cursorQuotas(cursorJSON(t, body), "Enterprise"); q != nil || err == nil {
			t.Errorf("réponse acceptée : %s -> %+v, %v", body, q, err)
		}
	}
}

func TestCursorSessionNoLeakInErrors(t *testing.T) {
	if got, err := cursorSession(fakeCursorToken); err != nil || got != fakeCursorSession {
		t.Fatalf("session %q, %v", got, err)
	}
	bad := fakeCursorToken + ".cassé"
	if _, err := cursorSession(bad); err == nil || strings.Contains(err.Error(), bad) {
		t.Fatalf("erreur divulgue le jeton : %v", err)
	}
}

type roundTripCursor func(*http.Request) (*http.Response, error)

func (f roundTripCursor) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func cursorResponse(statut int, body, place string) *http.Response {
	h := http.Header{}
	if place != "" {
		h.Set("Location", place)
	}
	return &http.Response{
		StatusCode: statut, Header: h, Body: io.NopCloser(strings.NewReader(body)),
	}
}

func TestCursorUsageCallTokenOnlyInCookie(t *testing.T) {
	var seenCookie string
	client := cursorUsageClient()
	client.Transport = roundTripCursor(func(r *http.Request) (*http.Response, error) {
		seenCookie = r.Header.Get("Cookie")
		return cursorResponse(401, `{}`, ""), nil
	})
	_, err := callCursorUsage("https://cursor.com/api/usage-summary", fakeCursorSession, client)
	if seenCookie != "WorkosCursorSessionToken="+fakeCursorSession {
		t.Fatal("cookie absent")
	}
	if err == nil || strings.Contains(err.Error(), fakeCursorToken) {
		t.Fatalf("erreur divulgue le jeton : %v", err)
	}
}

func TestCursorUsageCallRefusesRedirectOutsideCursor(t *testing.T) {
	calls := 0
	client := cursorUsageClient()
	client.Transport = roundTripCursor(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls > 1 {
			t.Fatal("le jeton allait quitter cursor.com")
		}
		return cursorResponse(302, "", "https://example.net/voleur"), nil
	})
	_, err := callCursorUsage("https://cursor.com/api/usage-summary", fakeCursorToken, client)
	if err == nil || calls != 1 || strings.Contains(err.Error(), fakeCursorToken) {
		t.Fatalf("redirection : appels=%d err=%v", calls, err)
	}
}

func TestCursorUsageCallRefusesFirstDestinationOutsideCursor(t *testing.T) {
	calls := 0
	client := cursorUsageClient()
	client.Transport = roundTripCursor(func(r *http.Request) (*http.Response, error) {
		calls++
		return cursorResponse(200, `{}`, ""), nil
	})
	for _, address := range []string{
		"https://example.net/api/usage-summary",
		"http://cursor.com/api/usage-summary",
		"https://cursor.com:444/api/usage-summary",
	} {
		_, err := callCursorUsage(address, fakeCursorToken, client)
		if err == nil || strings.Contains(err.Error(), fakeCursorToken) {
			t.Fatalf("%s acceptée : %v", address, err)
		}
	}
	if calls != 0 {
		t.Fatalf("%d requêtes hors cursor.com", calls)
	}
}

func TestCursorQuotaCacheWithoutToken(t *testing.T) {
	calls := 0
	f := &Cursor{fetchUsage: func(contract.LocalAccount) (*contract.Quotas, error) {
		calls++
		return &contract.Quotas{Windows: []contract.Window{{Window: "cycle", Utilization: 12}}}, nil
	}}
	for i := 0; i < 2; i++ {
		if q, err := f.ReadQuotas(contract.LocalAccount{}); err != nil || len(q.Windows) != 1 {
			t.Fatal(q, err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d appels, attendu 1", calls)
	}
}

// The Cursor quota goes through the machine's transport (HTTP/2 health
// check), not through the default transport.
func TestCursorUsageClientTakesMachineTransport(t *testing.T) {
	if cursorUsageClient().Transport != api.Transport {
		t.Fatal("clientUsageCursor n'utilise pas api.Transport")
	}
}
