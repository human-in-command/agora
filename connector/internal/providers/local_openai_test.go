package providers

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeHTTPResponse(status int, body string, headers map[string]string) *http.Response {
	h := make(http.Header)
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestLocalOpenAIPollStatusAndZeroInference(t *testing.T) {
	var statusHits atomic.Int32
	var inferenceHits atomic.Int32
	var gotAuth atomic.Value

	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/status" {
			inferenceHits.Add(1)
			return fakeHTTPResponse(http.StatusNotFound, "", nil), nil
		}
		if r.Method != http.MethodGet {
			return fakeHTTPResponse(http.StatusMethodNotAllowed, "", nil), nil
		}
		statusHits.Add(1)
		gotAuth.Store(r.Header.Get("Authorization"))
		return fakeHTTPResponse(http.StatusOK, `{
			"available": true,
			"status": "ready",
			"warm": false,
			"max_slots": 4,
			"used_slots": 1,
			"available_slots": 3,
			"models": [
				{
					"id": "coder-32b",
					"context_window": 65536,
					"tools": true,
					"streaming": true,
					"modalities": ["text"]
				},
				{
					"id": "vision-12b",
					"context_window": 32768,
					"tools": true,
					"streaming": true,
					"modalities": ["text", "image"]
				}
			]
		}`, map[string]string{"Content-Type": "application/json"}), nil
	})}

	tokenFile := filepath.Join(t.TempDir(), "local.token")
	if err := os.WriteFile(tokenFile, []byte("test-local-bearer-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rawConf := pyjson.O(
		"base_url", "http://127.0.0.1:8080",
		"token_file", tokenFile,
		"label", "Local Inference",
		"provider_id", "local-llm",
		"tools", []any{"opencode"},
		"cold_start_margin_s", 45,
	)
	p := newLocalOpenAI(rawConf)
	p.client = client

	accs, err := p.MachineAccounts()
	if err != nil {
		t.Fatalf("MachineAccounts: %v", err)
	}
	if len(accs) != 1 {
		t.Fatalf("got %d accounts, want 1", len(accs))
	}
	if statusHits.Load() != 1 || inferenceHits.Load() != 0 {
		t.Fatalf("statusHits=%d inferenceHits=%d, want 1 and 0", statusHits.Load(), inferenceHits.Load())
	}
	if gotAuth.Load() != "Bearer test-local-bearer-token" {
		t.Fatalf("Authorization header = %v, want Bearer test-local-bearer-token", gotAuth.Load())
	}

	acc := accs[0]
	// The provider of a local account is always "local"; the endpoint id
	// ("local-llm") stays in the identifier and in the model prefixes.
	if acc.Provider != "local" || acc.Type != "local" || acc.BillingTier != "local" || acc.Label != "Local Inference" {
		t.Fatalf("unexpected account fields: %+v", acc)
	}
	id := p.Identifier(acc)
	if !strings.HasPrefix(id, "local:local-llm:") || strings.Contains(id, "127.0.0.1") || strings.Contains(id, "test-local-bearer-token") {
		t.Fatalf("Identifier must be stable, IP-free, and secret-free: %q", id)
	}
	if acc.LocalStatus == nil {
		t.Fatal("LocalStatus must be populated")
	}
	if !acc.LocalStatus.Available || acc.LocalStatus.Status != "ready" {
		t.Fatalf("unexpected availability/status: %+v", acc.LocalStatus)
	}
	if acc.LocalStatus.Warm == nil || *acc.LocalStatus.Warm {
		t.Fatalf("expected warm=false, got %+v", acc.LocalStatus.Warm)
	}
	if acc.LocalStatus.MaxSlots == nil || *acc.LocalStatus.MaxSlots != 4 ||
		acc.LocalStatus.UsedSlots == nil || *acc.LocalStatus.UsedSlots != 1 ||
		acc.LocalStatus.AvailableSlots == nil || *acc.LocalStatus.AvailableSlots != 3 {
		t.Fatalf("unexpected slot counts: %+v", acc.LocalStatus)
	}
	if acc.ColdStartMargin != 45*time.Second {
		t.Fatalf("ColdStartMargin = %v, want 45s", acc.ColdStartMargin)
	}
	if len(acc.Models) != 2 {
		t.Fatalf("got %d models, want 2: %+v", len(acc.Models), acc.Models)
	}
	if acc.Models[0].ID != "local-llm/coder-32b" || acc.Models[0].Window != 65536 || !acc.Models[0].Default {
		t.Fatalf("unexpected first model: %+v", acc.Models[0])
	}
	if acc.Models[1].ID != "local-llm/vision-12b" || acc.Models[1].Window != 32768 || acc.Models[1].Default {
		t.Fatalf("unexpected second model: %+v", acc.Models[1])
	}
}

func TestLocalOpenAIEnvVarAndTransient503Backoff(t *testing.T) {
	t.Setenv("TEST_LOCAL_OPENAI_TOKEN", "env-token-xyz")

	var hits atomic.Int32
	var respCode atomic.Int32
	respCode.Store(http.StatusServiceUnavailable)
	var retryAfter atomic.Value
	retryAfter.Store("12")

	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer env-token-xyz" {
			return fakeHTTPResponse(http.StatusUnauthorized, "", nil), nil
		}
		hdrs := map[string]string{}
		if ra, _ := retryAfter.Load().(string); ra != "" {
			hdrs["Retry-After"] = ra
		}
		code := int(respCode.Load())
		body := ""
		if code == http.StatusOK {
			body = `{"available":true,"status":"ready","warm":true,"max_slots":2,"used_slots":0,"models":[{"id":"m1","context_window":16384,"tools":true,"streaming":true,"modalities":["text"]}]}`
		}
		return fakeHTTPResponse(code, body, hdrs), nil
	})}

	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	ep := LocalEndpointConfig{
		BaseURL:    "http://127.0.0.1:8081",
		StatusURL:  "http://127.0.0.1:8081/custom/status",
		EnvVar:     "TEST_LOCAL_OPENAI_TOKEN",
		Label:      "Local Server",
		ProviderID: "local",
		Tools:      []string{"opencode"},
	}
	p := NewLocalOpenAI([]LocalEndpointConfig{ep}, client)
	p.now = func() time.Time { return now }

	// First poll gets 503 with Retry-After: 12 -> short backoff of 12s.
	_, err := p.PollEndpoint(ep)
	var fail *contract.Failure
	if !errors.As(err, &fail) || fail.Reason != Reason503 || fail.RetryAfter != 12*time.Second {
		t.Fatalf("expected 503 with RetryAfter=12s, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1", hits.Load())
	}

	// Second poll 5s later is held by short backoff (zero HTTP hit).
	now = now.Add(5 * time.Second)
	_, err = p.PollEndpoint(ep)
	if !errors.As(err, &fail) || fail.Reason != Reason503 || fail.RetryAfter != 7*time.Second {
		t.Fatalf("expected held backoff of 7s, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("server must not be hit during backoff; hits = %d", hits.Load())
	}

	// MachineAccounts reports the endpoint as offline while backed off.
	accs, err := p.MachineAccounts()
	if err != nil || len(accs) != 1 || accs[0].LocalStatus == nil || accs[0].LocalStatus.Status != "offline" || accs[0].LocalStatus.Available {
		t.Fatalf("expected offline account during backoff, got (%+v, %v)", accs, err)
	}

	// After 12s, 502 without Retry-After uses exponential short backoff (10s for 2nd consecutive failure).
	now = now.Add(8 * time.Second)
	respCode.Store(http.StatusBadGateway)
	retryAfter.Store("")
	_, err = p.PollEndpoint(ep)
	if !errors.As(err, &fail) || fail.Reason != Reason502 || fail.RetryAfter != 10*time.Second {
		t.Fatalf("expected 502 with 10s short backoff, got %v", err)
	}

	// After backoff elapses and server returns 200 (warm=true), recovery succeeds and available_slots is derived.
	now = now.Add(11 * time.Second)
	respCode.Store(http.StatusOK)
	st, err := p.PollEndpoint(ep)
	if err != nil {
		t.Fatalf("expected recovery after 502 backoff, got %v", err)
	}
	if !st.Available || st.Status != "ready" || st.AvailableSlots == nil || *st.AvailableSlots != 2 {
		t.Fatalf("unexpected recovered status: %+v", st)
	}
	if ColdStartMargin(st.Warm, 0) != 0 {
		t.Fatal("warm=true must produce 0 cold-start margin")
	}
}

func TestColdStartMarginAndStartupDeadline(t *testing.T) {
	warmTrue := true
	warmFalse := false

	if got := ColdStartMargin(nil, 0); got != 0 {
		t.Fatalf("warm=nil margin = %v, want 0", got)
	}
	if got := ColdStartMargin(&warmTrue, 30*time.Second); got != 0 {
		t.Fatalf("warm=true margin = %v, want 0", got)
	}
	if got := ColdStartMargin(&warmFalse, 0); got != DefaultColdStartMargin {
		t.Fatalf("warm=false default margin = %v, want %v", got, DefaultColdStartMargin)
	}
	if got := ColdStartMargin(&warmFalse, 90*time.Second); got != 90*time.Second {
		t.Fatalf("warm=false custom margin = %v, want 90s", got)
	}
	if got := StartupDeadline(30*time.Second, &warmFalse, 45*time.Second); got != 75*time.Second {
		t.Fatalf("StartupDeadline = %v, want 75s", got)
	}
}

func TestParseLocalStatusOptionalAvailableAndStringModels(t *testing.T) {
	// 1. Omitted "available" with status "ready" and bare string models.
	st, err := ParseLocalStatus([]byte(`{
		"status": "ready",
		"warm": true,
		"max_slots": 4,
		"available_slots": 3,
		"models": ["coder-32b", {"id": "vision-12b", "context_window": 32768, "tools": true}]
	}`))
	if err != nil {
		t.Fatalf("ParseLocalStatus(ready, omitted available): %v", err)
	}
	if !st.Available || st.Status != "ready" {
		t.Fatalf("omitted available with status=ready must infer available=true, got %+v", st)
	}
	if len(st.Models) != 2 || st.Models[0].ID != "coder-32b" || st.Models[1].ID != "vision-12b" || st.Models[1].ContextWindow != 32768 {
		t.Fatalf("unexpected mixed models: %+v", st.Models)
	}
	cat := LocalCatalogModels("local", st.Models)
	if len(cat) != 2 || cat[0].ID != "local/coder-32b" || cat[1].ID != "local/vision-12b" {
		t.Fatalf("unexpected catalog from mixed models: %+v", cat)
	}

	// 2. Omitted "available" with status "busy" infers available=true; "offline" infers available=false.
	stBusy, err := ParseLocalStatus([]byte(`{"status": "busy", "models": ["m1"]}`))
	if err != nil || !stBusy.Available || stBusy.Status != "busy" {
		t.Fatalf("omitted available with status=busy: got (%+v, %v)", stBusy, err)
	}
	stOff, err := ParseLocalStatus([]byte(`{"status": "offline"}`))
	if err != nil || stOff.Available || stOff.Status != "offline" {
		t.Fatalf("omitted available with status=offline: got (%+v, %v)", stOff, err)
	}

	// 3. Explicit "available": false is respected even when status is "ready".
	stExplicitFalse, err := ParseLocalStatus([]byte(`{
		"available": false,
		"status": "ready",
		"models": ["coder-32b"]
	}`))
	if err != nil {
		t.Fatalf("ParseLocalStatus(explicit available=false): %v", err)
	}
	if stExplicitFalse.Available {
		t.Fatalf("explicit available=false must remain false, got %+v", stExplicitFalse)
	}
}
