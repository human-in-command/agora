package providers

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/pyjson"
	"agora/shared/apiv3"
)

const requestyTestSecret = "requesty-secret-token-value-12345"

func writeRequestyHomeFile(t *testing.T, home, rel, content string) string {
	t.Helper()
	p := filepath.Join(home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRequestyDetection(t *testing.T) {
	t.Run("not detected when nothing is configured", func(t *testing.T) {
		p := &Requesty{home: t.TempDir(), dataHome: filepath.Join(t.TempDir(), "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil {
			t.Fatalf("MachineAccounts: %v", err)
		}
		if len(accs) != 0 {
			t.Fatalf("expected 0 accounts, got %+v", accs)
		}
	})

	t.Run("detected from auth.json without leaking the token", func(t *testing.T) {
		home := t.TempDir()
		writeRequestyHomeFile(t, home, filepath.Join(".local", "share", "opencode", "auth.json"),
			`{"requesty":{"type":"api","key":"`+requestyTestSecret+`"}}`)
		p := &Requesty{home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		acc := accs[0]
		if acc.Provider != "requesty" || acc.Type != "subscription" || acc.BillingTier != "free" {
			t.Fatalf("unexpected account metadata: %+v", acc)
		}
		if len(acc.Tools) != 1 || acc.Tools[0] != "opencode" {
			t.Fatalf("unexpected tools: %+v", acc.Tools)
		}
		id := p.Identifier(acc)
		if !strings.HasPrefix(id, "requesty:key:") || strings.Contains(id, requestyTestSecret) {
			t.Fatalf("identifier must be a stable digest without secret: %q", id)
		}
		if cond := p.ReadQuotasCondition(acc); cond == "" {
			t.Fatal("ReadQuotasCondition must explain that optional quota_url is not configured")
		}
		if p.ReadQuotasConditionCode(acc) != apiv3.QuotaReadNoEndpoint {
			t.Fatal("ReadQuotasConditionCode must be no_endpoint without quota_url")
		}
	})

	t.Run("detected from the key file OpenCode config names", func(t *testing.T) {
		home := t.TempDir()
		keyPath := writeRequestyHomeFile(t, home, filepath.Join("secrets", "requesty.key"), requestyTestSecret+"\n")
		cfg := `{
  // Requesty (Free)
  "provider": {"requesty": {"options": {"apiKey": "{file:` + keyPath + `}"}, "whitelist": ["google/gemma-4-31b-it"]}}
}`
		writeRequestyHomeFile(t, home, filepath.Join(".config", "opencode", "opencode.jsonc"), cfg)
		p := &Requesty{home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		id := p.Identifier(accs[0])
		if !strings.HasPrefix(id, "requesty:key:") || strings.Contains(id, requestyTestSecret) {
			t.Fatalf("identifier = %q, want a digest of the file key", id)
		}
	})

	t.Run("detected keyless from opencode.jsonc provider.requesty whitelist", func(t *testing.T) {
		home := t.TempDir()
		cfg := `{
  "provider": {"requesty": {"whitelist": ["nvidia/nemotron-3-ultra-550b-a55b"]}}
}`
		writeRequestyHomeFile(t, home, filepath.Join(".config", "opencode", "opencode.jsonc"), cfg)
		p := &Requesty{home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		if got := p.Identifier(accs[0]); got != "requesty:free" {
			t.Fatalf("Identifier = %q, want requesty:free", got)
		}
	})

	t.Run("disabled in connector config suppresses detection", func(t *testing.T) {
		home := t.TempDir()
		writeRequestyHomeFile(t, home, filepath.Join(".local", "share", "opencode", "auth.json"),
			`{"requesty":{"type":"api","key":"`+requestyTestSecret+`"}}`)
		p := &Requesty{conf: pyjson.O("enabled", false), home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 0 {
			t.Fatalf("disabled config must return no accounts, got (%+v, %v)", accs, err)
		}
	})
}

func TestRequestyCLIAutoDetection(t *testing.T) {
	now := time.Date(2026, 12, 13, 17, 0, 0, 0, time.UTC)
	calls := 0
	p := &Requesty{
		home:        t.TempDir(),
		dataHome:    filepath.Join(t.TempDir(), "xdg"),
		now:         func() time.Time { return now },
		cliCacheTTL: 5 * time.Minute,
		findBin: func(name string) string {
			if name == "opencode" {
				return "/usr/local/bin/opencode"
			}
			return ""
		},
		listCLIModels: func(bin string) (string, error) {
			calls++
			return "requesty/google/gemma-4-31b-it\nrequesty/openai/gpt-5\n", nil
		},
	}
	accs, err := p.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
	}
	if got := p.Identifier(accs[0]); got != "requesty:free" {
		t.Fatalf("Identifier = %q, want requesty:free", got)
	}
	// Cached within TTL: a second inventory does not re-run the CLI.
	now = now.Add(2 * time.Minute)
	if accs, err = p.MachineAccounts(); err != nil || len(accs) != 1 || calls != 1 {
		t.Fatalf("expected cached detection (len=%d, err=%v, calls=%d)", len(accs), err, calls)
	}

	nonWhitelisted := &Requesty{
		home:     t.TempDir(),
		dataHome: filepath.Join(t.TempDir(), "xdg"),
		findBin:  func(string) string { return "/usr/local/bin/opencode" },
		listCLIModels: func(string) (string, error) {
			return "requesty/openai/gpt-5\nrequesty/nvidia/nemotron-3-ultra-550b-a55b:free\n", nil
		},
	}
	if accs, err := nonWhitelisted.MachineAccounts(); err != nil || len(accs) != 0 {
		t.Fatalf("non-whitelisted CLI catalogue must return 0 accounts, got (%+v, %v)", accs, err)
	}
}

func TestRequestyOptionalQuotaAndBackoffDistinction(t *testing.T) {
	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	statusCode := http.StatusOK
	respBody := `{"plan":"requesty-free","daily":{"used":25,"limit":100}}`
	p := &Requesty{
		conf:     pyjson.O("enabled", true, "quota_url", "http://127.0.0.1:8080/quota"),
		home:     t.TempDir(),
		dataHome: filepath.Join(t.TempDir(), "xdg"),
		now:      func() time.Time { return now },
		fetch: func(_, _ string) (int, []byte, http.Header, error) {
			h := make(http.Header)
			if statusCode == http.StatusServiceUnavailable {
				h.Set("Retry-After", "10")
			}
			return statusCode, []byte(respBody), h, nil
		},
	}
	accs, err := p.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("MachineAccounts = (%+v, %v)", accs, err)
	}
	acc := accs[0]
	if cond := p.ReadQuotasCondition(acc); cond != "" {
		t.Fatalf("expected empty ReadQuotasCondition when quota_url is set, got %q", cond)
	}
	q, err := p.ReadQuotas(acc)
	if err != nil {
		t.Fatalf("ReadQuotas: %v", err)
	}
	if len(q.Windows) != 1 || q.Windows[0].Window != "jour" || q.Windows[0].Utilization != 25 || q.Plan != "requesty-free" {
		t.Fatalf("unexpected quotas: %+v", q)
	}

	// A transient 503 keeps the short backoff apart from the 429 pause.
	now = now.Add(requestyCacheTTL + time.Second)
	statusCode = http.StatusServiceUnavailable
	if _, err := p.ReadQuotas(acc); err == nil {
		t.Fatal("503 must fail")
	}
	if p.backoff.Waiting(now) != 0 {
		t.Fatal("503 must not trigger the 429 backoff")
	}
	if p.transient.Waiting(now) != 10*time.Second {
		t.Fatalf("transient backoff = %v, want 10s", p.transient.Waiting(now))
	}

	// A 429 after the transient pause triggers the long backoff.
	now = now.Add(11 * time.Second)
	statusCode = http.StatusTooManyRequests
	if _, err := p.ReadQuotas(acc); err == nil {
		t.Fatal("429 must fail")
	}
	if p.backoff.Waiting(now) < 10*time.Minute {
		t.Fatalf("429 backoff = %v, want >= 10m", p.backoff.Waiting(now))
	}
	if p.transient.Waiting(now) != 0 {
		t.Fatal("429 must not trigger the transient backoff")
	}
}

func TestRequestyPureHelpers(t *testing.T) {
	if got := RequestyKeyFile(`{
  // a comment
  "provider": {"requesty": {"options": {"apiKey": "{file:~/secrets/requesty.key}"}}}
}`); got != "~/secrets/requesty.key" {
		t.Fatalf("RequestyKeyFile = %q", got)
	}
	if RequestyKeyFile(`{"provider": {"requesty": {"options": {"apiKey": "sk-inline"}}}}`) != "" {
		t.Fatal("an inline key is not a file")
	}
	if RequestyKeyFile(`{"provider": {"kilo": {"options": {"apiKey": "{file:~/x}"}}}}`) != "" {
		t.Fatal("another provider's key file is not Requesty's")
	}

	if !OpenCodeConfigHasRequesty(`{"provider": {"requesty": {}}}`) {
		t.Fatal("provider.requesty must be seen")
	}
	if !OpenCodeConfigHasRequesty(`{"model": "requesty/google/gemma-4-31b-it"}`) {
		t.Fatal("a requesty/ default model must be seen")
	}
	if OpenCodeConfigHasRequesty(`{"model": "opencode/big-pickle"}`) {
		t.Fatal("another provider's model must not be seen as Requesty")
	}

	// The whitelist parser: the machine's own list, normalized.
	cfg := `{
  // Requesty (Free)
  "provider": {"requesty": {"whitelist": ["Google/Gemma-4-31B-IT", "requesty/nvidia/nemotron-3-ultra-550b-a55b", "google/gemma-4-31b-it", "", "bad entry", "weird{brace"]}}
}`
	want := []string{"google/gemma-4-31b-it", "nvidia/nemotron-3-ultra-550b-a55b"}
	got := RequestyWhitelist(cfg)
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("RequestyWhitelist = %v, want %v", got, want)
	}
	if wl := RequestyWhitelist(`{"provider": {"kilo": {"whitelist": ["x/y"]}}}`); len(wl) != 0 {
		t.Fatalf("another provider's whitelist must not be Requesty's: %v", wl)
	}

	for _, tc := range []struct {
		name      string
		out       string
		whitelist []string
		want      bool
	}{
		{"default whitelist model", "requesty/google/gemma-4-31b-it\n", nil, true},
		{"machine whitelist model", "requesty/acme/custom-model\n", []string{"acme/custom-model"}, true},
		{"default model outside machine whitelist", "requesty/google/gemma-4-31b-it\n", []string{"acme/custom-model"}, false},
		{"non-whitelisted only", "requesty/openai/gpt-5\n", nil, false},
		{"`:free` form is not whitelisted", "requesty/nvidia/nemotron-3-ultra-550b-a55b:free\n", nil, false},
		{"another provider's whitelisted model", "kilo/google/gemma-4-31b-it\n", nil, false},
		{"verbose noise", "Warning: updating cache\nrequesty/nvidia/nemotron-3.5-lightning-30b-a3b\n{\n", nil, true},
		{"empty", "", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RequestyCLIHasWhitelistedModels(tc.out, tc.whitelist); got != tc.want {
				t.Fatalf("RequestyCLIHasWhitelistedModels = %v, want %v", got, tc.want)
			}
		})
	}

	if !RequestyAuthHas([]byte(`{"requesty":{"type":"api","key":"x"}}`)) {
		t.Fatal("auth.json requesty entry must be seen")
	}
	if RequestyAuthHas([]byte(`{"requesty":null}`)) {
		t.Fatal("a null requesty entry must not count")
	}
	if got := ParseRequestyAuth([]byte(`{"requesty":{"key":"` + requestyTestSecret + `"}}`)); got != requestyTestSecret {
		t.Fatalf("ParseRequestyAuth = %q", got)
	}
	if got := ParseRequestyAuth([]byte(`not json`)); got != "" {
		t.Fatalf("ParseRequestyAuth on malformed input = %q", got)
	}
}
