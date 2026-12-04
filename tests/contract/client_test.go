package contract_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var uniqueSeq atomic.Int64

func uniqueName(prefix string) string {
	n := uniqueSeq.Add(1)
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano()%1_000_000, n)
}

type contractClient struct {
	baseURL        string
	token          string
	operatorCookie string
	machine        string
	adminLogin     string
	http           *http.Client
}

func newContractClient(t *testing.T) *contractClient {
	t.Helper()
	baseURL := strings.TrimRight(os.Getenv("AGORA_CONTRACT_URL"), "/")
	if baseURL == "" {
		t.Skip("AGORA_CONTRACT_URL is not set; run ./run-against-python.sh or export target server env vars")
	}
	token := strings.TrimSpace(os.Getenv("AGORA_CONTRACT_TOKEN"))
	if token == "" {
		t.Fatalf("AGORA_CONTRACT_TOKEN must be set when AGORA_CONTRACT_URL is set")
	}
	opCookie := strings.TrimSpace(os.Getenv("AGORA_CONTRACT_OPERATOR_COOKIE"))
	machine := strings.TrimSpace(os.Getenv("AGORA_CONTRACT_MACHINE"))
	if machine == "" {
		machine = "contract-host"
	}
	adminLogin := strings.TrimSpace(os.Getenv("AGORA_CONTRACT_ADMIN_LOGIN"))
	if adminLogin == "" {
		adminLogin = "admin"
	}
	return &contractClient{
		baseURL:        baseURL,
		token:          token,
		operatorCookie: opCookie,
		machine:        machine,
		adminLogin:     adminLogin,
		http: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

type reqOpt func(*reqConfig)

type reqConfig struct {
	headers     map[string]string
	body        []byte
	contentType string
}

func authNone() reqOpt {
	return func(c *reqConfig) {}
}

func (c *contractClient) authMachine() reqOpt {
	return func(rc *reqConfig) {
		rc.headers["X-Agora-Token"] = c.token
	}
}

func (c *contractClient) authSession(sessionRef string) reqOpt {
	return func(rc *reqConfig) {
		rc.headers["X-Agora-Token"] = c.token
		rc.headers["X-Agora-Session"] = sessionRef
	}
}

func (c *contractClient) authOperator(t *testing.T) reqOpt {
	t.Helper()
	if c.operatorCookie == "" {
		t.Fatalf("AGORA_CONTRACT_OPERATOR_COOKIE is required for operator UI contract tests")
	}
	return func(rc *reqConfig) {
		rc.headers["Cookie"] = "agora_interface=" + c.operatorCookie
		rc.headers["X-Agora-Interface"] = "1"
	}
}

func authGateway(token string) reqOpt {
	return func(rc *reqConfig) {
		rc.headers["X-Agora-Passerelle"] = token
	}
}

func withHeader(k, v string) reqOpt {
	return func(rc *reqConfig) {
		rc.headers[k] = v
	}
}

func withJSON(t *testing.T, v any) reqOpt {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal request JSON: %v", err)
	}
	return func(rc *reqConfig) {
		rc.body = raw
		rc.contentType = "application/json"
	}
}

func withRawBody(contentType string, raw []byte) reqOpt {
	return func(rc *reqConfig) {
		rc.body = raw
		rc.contentType = contentType
	}
}

type contractResponse struct {
	Method  string
	Path    string
	Status  int
	Headers http.Header
	Body    []byte
}

func (c *contractClient) do(t *testing.T, method, path string, opts ...reqOpt) *contractResponse {
	t.Helper()
	rc := &reqConfig{
		headers: map[string]string{
			"Accept": "application/json",
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(rc)
		}
	}
	var bodyReader io.Reader
	if rc.body != nil {
		bodyReader = bytes.NewReader(rc.body)
	}
	req, err := http.NewRequest(method, c.baseURL+path, bodyReader)
	if err != nil {
		t.Fatalf("build request %s %s: %v", method, path, err)
	}
	for k, v := range rc.headers {
		req.Header.Set(k, v)
	}
	if rc.contentType != "" {
		req.Header.Set("Content-Type", rc.contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatalf("execute %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response %s %s: %v", method, path, err)
	}
	return &contractResponse{
		Method:  method,
		Path:    path,
		Status:  resp.StatusCode,
		Headers: resp.Header.Clone(),
		Body:    raw,
	}
}

func (r *contractResponse) RequireStatus(t *testing.T, want int) {
	t.Helper()
	if r.Status != want {
		t.Fatalf("%s %s: status = %d, want %d; body = %s", r.Method, r.Path, r.Status, want, string(r.Body))
	}
}

func (r *contractResponse) JSONMap(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(r.Body, &out); err != nil {
		t.Fatalf("%s %s (status %d): decode JSON object: %v; body = %s", r.Method, r.Path, r.Status, err, string(r.Body))
	}
	return out
}

// RequireErrorEnvelope verifies the canonical Agora error envelope:
// top-level {"error": "<code>", "why": "...", "what_to_do": "..."} with no "detail" wrapper.
func (r *contractResponse) RequireErrorEnvelope(t *testing.T, wantStatus int, wantError string) map[string]any {
	t.Helper()
	r.RequireStatus(t, wantStatus)
	m := r.JSONMap(t)
	if _, hasDetail := m["detail"]; hasDetail {
		t.Fatalf("%s %s: error body must not wrap under 'detail'; got %s", r.Method, r.Path, string(r.Body))
	}
	errCode, ok := m["error"].(string)
	if !ok || strings.TrimSpace(errCode) == "" {
		t.Fatalf("%s %s: missing non-empty 'error' field in %s", r.Method, r.Path, string(r.Body))
	}
	if wantError != "" && errCode != wantError {
		t.Fatalf("%s %s: error = %q, want %q; body = %s", r.Method, r.Path, errCode, wantError, string(r.Body))
	}
	why, ok := m["why"].(string)
	if !ok || strings.TrimSpace(why) == "" {
		t.Fatalf("%s %s: missing non-empty 'why' field in %s", r.Method, r.Path, string(r.Body))
	}
	whatToDo, ok := m["what_to_do"].(string)
	if !ok || strings.TrimSpace(whatToDo) == "" {
		t.Fatalf("%s %s: missing non-empty 'what_to_do' field in %s", r.Method, r.Path, string(r.Body))
	}
	return m
}

type testSession struct {
	ID        int64
	IDStr     string
	ShortCode string
	Address   string
	Name      string
}

func (s testSession) Ref() string {
	if s.ShortCode != "" {
		return s.Address + "#" + s.ShortCode
	}
	return s.Address
}

func (c *contractClient) declareSession(t *testing.T, agentType, name, repo, role string) testSession {
	t.Helper()
	resp := c.do(t, http.MethodPost, "/api/v3/sessions",
		c.authMachine(),
		withJSON(t, map[string]any{
			"agent_type":  agentType,
			"adapter":     agentType,
			"name":        name,
			"repo":        repo,
			"role":        role,
			"session_key": uniqueName("key"),
		}),
	)
	if resp.Status != http.StatusOK && resp.Status != http.StatusCreated {
		t.Fatalf("POST /api/v3/sessions: status = %d, want 200 or 201; body = %s", resp.Status, string(resp.Body))
	}
	m := resp.JSONMap(t)
	id := mustInt64(t, m, "session_id")
	shortCode, _ := m["code"].(string)
	address := ""
	actualName := name
	if ident, ok := m["identity"].(map[string]any); ok {
		if h, ok := ident["handle"].(string); ok {
			address = h
		}
		if n, ok := ident["name"].(string); ok && n != "" {
			actualName = n
		}
	}
	return testSession{
		ID:        id,
		IDStr:     fmt.Sprintf("%d", id),
		ShortCode: shortCode,
		Address:   address,
		Name:      actualName,
	}
}

func mustInt64(t *testing.T, m map[string]any, key string) int64 {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing integer field %q in %v", key, m)
	}
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("field %q is %T (%v), want JSON number", key, v, v)
	}
	return int64(f)
}

func mustString(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing string field %q in %v", key, m)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("field %q is %T (%v), want string", key, v, v)
	}
	return s
}

func mustSlice(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing array field %q in %v", key, m)
	}
	s, ok := v.([]any)
	if !ok {
		t.Fatalf("field %q is %T (%v), want array", key, v, v)
	}
	return s
}

func mustMap(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing object field %q in %v", key, m)
	}
	out, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("field %q is %T (%v), want JSON object", key, v, v)
	}
	return out
}
