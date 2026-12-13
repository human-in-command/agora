package connector

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/providers"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/claude"
	"agora/connector/internal/tools/opencode"
)

type stubMultiAccountTool struct {
	name      string
	parallel  bool
	catalogs  map[string][]contract.CatalogModel
	lastLaunch contract.Launch
}

func (s *stubMultiAccountTool) Name() string                                             { return s.name }
func (s *stubMultiAccountTool) ShortName() string                                        { return s.name }
func (s *stubMultiAccountTool) Label() string                                            { return s.name }
func (s *stubMultiAccountTool) DetectInstallation() (*contract.Installation, error)      { return nil, nil }
func (s *stubMultiAccountTool) LocalSession(contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return nil, &contract.No{Reason: "none"}
}
func (s *stubMultiAccountTool) Version(*contract.LocalSession) string        { return "1.2.0" }
func (s *stubMultiAccountTool) SupportsParallelAccounts() bool               { return s.parallel }
func (s *stubMultiAccountTool) CatalogModels() []contract.CatalogModel       { return s.catalogs["openrouter"] }
func (s *stubMultiAccountTool) CatalogModelsFor(p string) []contract.CatalogModel { return s.catalogs[p] }
func (s *stubMultiAccountTool) LaunchCondition(*contract.Installation) string { return "" }
func (s *stubMultiAccountTool) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	s.lastLaunch = l
	return &contract.LaunchedSession{Job: "job-1", Name: l.Name, Via: "stub", SessionKey: "job-1"}, nil
}

type staticAccountProvider struct {
	name string
	acc  contract.LocalAccount
	key  string
}

func (p staticAccountProvider) Name() string                                    { return p.name }
func (p staticAccountProvider) Label() string                                   { return p.name }
func (p staticAccountProvider) MachineAccounts() ([]contract.LocalAccount, error) { return []contract.LocalAccount{p.acc}, nil }
func (p staticAccountProvider) Identifier(contract.LocalAccount) string         { return p.key }

func TestToolSupportsParallelAccountsContract(t *testing.T) {
	m := machine.LocalePath()
	oc := opencode.New(m, nil, nil)
	cl := claude.New(m, nil, nil)
	if !contract.ToolSupportsParallelAccounts(oc) {
		t.Fatal("opencode must declare SupportsParallelAccounts() == true")
	}
	if contract.ToolSupportsParallelAccounts(cl) {
		t.Fatal("claude-code must declare SupportsParallelAccounts() == false in V1")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeclarationEmitsAccountsWithCatalogAndLocalMetadata(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/status" {
			return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{
				"available": true,
				"status": "ready",
				"warm": false,
				"max_slots": 2,
				"used_slots": 0,
				"available_slots": 2,
				"models": [
					{"id": "coder-32b", "context_window": 65536, "tools": true, "streaming": true, "modalities": ["text"]}
				]
			}`)),
		}, nil
	})}

	localProv := providers.NewLocalOpenAI([]providers.LocalEndpointConfig{{
		BaseURL:         "http://127.0.0.1:8080",
		StatusURL:       "http://127.0.0.1:8080/status",
		Label:           "Local GPU",
		ProviderID:      "local",
		Tools:           []string{"opencode"},
		ColdStartMargin: 45 * time.Second,
	}}, client)

	zenProv := staticAccountProvider{
		name: "opencode",
		key:  "opencode:zen:free",
		acc: contract.LocalAccount{
			Provider:    "opencode",
			Label:       "OpenCode Zen",
			Type:        "subscription",
			BillingTier: "free",
			Tools:       []string{"opencode"},
		},
	}
	orProv := staticAccountProvider{
		name: "openrouter",
		key:  "openrouter:key:deadbeef",
		acc: contract.LocalAccount{
			Provider:    "openrouter",
			Label:       "OpenRouter (OpenCode)",
			Type:        "subscription",
			BillingTier: "free",
			Tools:       []string{"opencode"},
		},
	}

	ocStub := &stubMultiAccountTool{
		name:     "opencode",
		parallel: true,
		catalogs: map[string][]contract.CatalogModel{
			"opencode":   {{ID: "opencode/zen-free", Window: 200000, Default: true}},
			"openrouter": {{ID: opencode.FreeRouter, Window: 200000, Default: true}},
		},
	}

	m := machine.LocalePath()
	c := &Connector{
		Conf:      pyjson.New(),
		Machine:   m,
		Tools:     []contract.Tool{ocStub},
		Providers: []contract.Provider{zenProv, orProv, localProv},
		Journal:   func(string) {},
		states:    map[string]string{"opencode": "confirme"},
		installations: map[string]*contract.Installation{
			"opencode": {Binary: "/stub/opencode", Version: "1.2.0"},
		},
		repos: map[string]repos{},
		rules: &contract.Rules{Roots: []string{t.TempDir()}},
	}

	body := c.DeclarationBody()
	insts := pyjson.List(body.Get("installations"))
	if len(insts) != 1 {
		t.Fatalf("got %d installations, want 1", len(insts))
	}
	ocEntry := pyjson.Obj(insts[0])
	accounts := pyjson.List(ocEntry.Get("accounts"))
	if len(accounts) != 3 {
		t.Fatalf("got %d accounts, want 3: %v", len(accounts), accounts)
	}

	byProv := map[string]*pyjson.Object{}
	for _, x := range accounts {
		o := pyjson.Obj(x)
		byProv[pyjson.Str(o.Get("provider"))] = o
	}

	zen := byProv["opencode"]
	if zen == nil || pyjson.Str(zen.Get("account_key")) != "opencode:zen:free" ||
		pyjson.Str(zen.Get("account_type")) != "subscription" || pyjson.Str(zen.Get("billing_tier")) != "free" {
		t.Fatalf("unexpected zen account entry: %v", zen)
	}
	if ids := modelIDs(pyjson.List(zen.Get("models"))); len(ids) != 1 || ids[0] != "opencode/zen-free" {
		t.Fatalf("unexpected zen models: %v", ids)
	}

	or := byProv["openrouter"]
	if or == nil || pyjson.Str(or.Get("billing_tier")) != "free" {
		t.Fatalf("unexpected openrouter account entry: %v", or)
	}
	if ids := modelIDs(pyjson.List(or.Get("models"))); len(ids) != 1 || ids[0] != opencode.FreeRouter {
		t.Fatalf("unexpected openrouter models: %v", ids)
	}

	loc := byProv["local"]
	if loc == nil || pyjson.Str(loc.Get("account_type")) != "local" || pyjson.Str(loc.Get("billing_tier")) != "local" {
		t.Fatalf("unexpected local account entry: %v", loc)
	}
	if !pyjson.Truthy(loc.Get("available")) || pyjson.Str(loc.Get("status")) != "ready" {
		t.Fatalf("expected available=true, status=ready on local entry: %v", loc)
	}
	if warm, ok := loc.Get("warm").(bool); !ok || warm {
		t.Fatalf("expected warm=false on local entry, got %v", loc.Get("warm"))
	}
	if maxS, ok := pyjson.Int(loc.Get("max_slots")); !ok || maxS != 2 {
		t.Fatalf("expected max_slots=2, got %v", loc.Get("max_slots"))
	}
	if availS, ok := pyjson.Int(loc.Get("available_slots")); !ok || availS != 2 {
		t.Fatalf("expected available_slots=2, got %v", loc.Get("available_slots"))
	}
	if ids := modelIDs(pyjson.List(loc.Get("models"))); len(ids) != 1 || ids[0] != "local/coder-32b" {
		t.Fatalf("unexpected local models: %v", ids)
	}
}

func TestLaunchActionForwardsProviderAccountAndColdStartMargin(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{
				"available": true,
				"status": "ready",
				"warm": false,
				"max_slots": 2,
				"used_slots": 0,
				"available_slots": 2,
				"models": [{"id": "coder-32b", "context_window": 65536, "tools": true, "streaming": true, "modalities": ["text"]}]
			}`)),
		}, nil
	})}

	localProv := providers.NewLocalOpenAI([]providers.LocalEndpointConfig{{
		BaseURL:         "http://127.0.0.1:8080",
		StatusURL:       "http://127.0.0.1:8080/status",
		Label:           "Local GPU",
		ProviderID:      "local",
		Tools:           []string{"opencode"},
		AccountKey:      "local:gpu0",
		ColdStartMargin: 45 * time.Second,
	}}, client)

	ocStub := &stubMultiAccountTool{
		name:     "opencode",
		parallel: true,
		catalogs: map[string][]contract.CatalogModel{
			"local": {{ID: "local/coder-32b", Window: 65536}},
		},
	}

	root := t.TempDir()
	repoDir := filepath.Join(root, "demo")
	m := machine.LocalePath()
	c := &Connector{
		Conf:      pyjson.New(),
		Machine:   m,
		Tools:     []contract.Tool{ocStub},
		Providers: []contract.Provider{localProv},
		Journal:   func(string) {},
		states:    map[string]string{"opencode": "confirme"},
		installations: map[string]*contract.Installation{
			"opencode": {Binary: "/stub/opencode", Version: "1.2.0"},
		},
		repos: map[string]repos{
			"opencode": {paths: map[string]string{"demo": repoDir}},
		},
		rules: &contract.Rules{Roots: []string{root}},
	}

	action := pyjson.O(
		"id", int64(77),
		"type", CapLaunch,
		"parameters", pyjson.O(
			"tool", "opencode",
			"repository", "demo",
			"name", "worker",
			"instruction", "hello",
			"model", "local/coder-32b",
			"provider", "local",
			"account_key", "local:gpu0",
			"account_type", "local",
		),
	)
	res, err := c.Run(action)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if pyjson.Str(res.Get("status")) != "done" {
		t.Fatalf("expected done, got %v", res)
	}
	got := ocStub.lastLaunch
	if got.Provider != "local" || got.AccountKey != "local:gpu0" || got.AccountType != "local" {
		t.Fatalf("launch account fields not forwarded: %+v", got)
	}
	if got.ColdStartMargin != 45*time.Second {
		t.Fatalf("ColdStartMargin = %v, want 45s", got.ColdStartMargin)
	}
}
