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

const kiloTestSecret = "kilo-secret-token-value-12345"

func writeKiloHomeFile(t *testing.T, home, rel, content string) string {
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

func TestKiloDetection(t *testing.T) {
	t.Run("not detected when nothing is configured", func(t *testing.T) {
		p := &Kilo{home: t.TempDir(), dataHome: filepath.Join(t.TempDir(), "xdg")}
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
		writeKiloHomeFile(t, home, filepath.Join(".local", "share", "opencode", "auth.json"),
			`{"kilo":{"type":"api","key":"`+kiloTestSecret+`"}}`)
		p := &Kilo{home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		acc := accs[0]
		if acc.Provider != "kilo" || acc.Type != "subscription" || acc.BillingTier != "free" {
			t.Fatalf("unexpected account metadata: %+v", acc)
		}
		if len(acc.Tools) != 1 || acc.Tools[0] != "opencode" {
			t.Fatalf("unexpected tools: %+v", acc.Tools)
		}
		id := p.Identifier(acc)
		if !strings.HasPrefix(id, "kilo:key:") || strings.Contains(id, kiloTestSecret) {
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
		keyPath := writeKiloHomeFile(t, home, filepath.Join("secrets", "kilo.key"), kiloTestSecret+"\n")
		cfg := `{
  // Kilo Gateway (Free)
  "provider": {"kilo": {"options": {"apiKey": "{file:` + keyPath + `}"}}}
}`
		writeKiloHomeFile(t, home, filepath.Join(".config", "opencode", "opencode.jsonc"), cfg)
		p := &Kilo{home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		id := p.Identifier(accs[0])
		if !strings.HasPrefix(id, "kilo:key:") || strings.Contains(id, kiloTestSecret) {
			t.Fatalf("identifier = %q, want a digest of the file key", id)
		}
	})

	t.Run("detected keyless from opencode.jsonc provider.kilo", func(t *testing.T) {
		home := t.TempDir()
		cfg := `{
  "provider": {"kilo": {"models": {"z-ai/glm-5.3:free": {}}}}
}`
		writeKiloHomeFile(t, home, filepath.Join(".config", "opencode", "opencode.jsonc"), cfg)
		p := &Kilo{home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		if got := p.Identifier(accs[0]); got != "kilo:free" {
			t.Fatalf("Identifier = %q, want kilo:free", got)
		}
	})

	t.Run("disabled in connector config suppresses detection", func(t *testing.T) {
		home := t.TempDir()
		writeKiloHomeFile(t, home, filepath.Join(".local", "share", "opencode", "auth.json"),
			`{"kilo":{"type":"api","key":"`+kiloTestSecret+`"}}`)
		p := &Kilo{conf: pyjson.O("enabled", false), home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 0 {
			t.Fatalf("disabled config must return no accounts, got (%+v, %v)", accs, err)
		}
	})
}

func TestKiloCLIAutoDetection(t *testing.T) {
	now := time.Date(2026, 12, 13, 17, 0, 0, 0, time.UTC)
	calls := 0
	p := &Kilo{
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
			return "kilo/z-ai/glm-5.3\nkilo/z-ai/glm-5.3:free\n", nil
		},
	}
	accs, err := p.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
	}
	if got := p.Identifier(accs[0]); got != "kilo:free" {
		t.Fatalf("Identifier = %q, want kilo:free", got)
	}
	// Cached within TTL: a second inventory does not re-run the CLI.
	now = now.Add(2 * time.Minute)
	if accs, err = p.MachineAccounts(); err != nil || len(accs) != 1 || calls != 1 {
		t.Fatalf("expected cached detection (len=%d, err=%v, calls=%d)", len(accs), err, calls)
	}

	paidOnly := &Kilo{
		home:     t.TempDir(),
		dataHome: filepath.Join(t.TempDir(), "xdg"),
		findBin:  func(string) string { return "/usr/local/bin/opencode" },
		listCLIModels: func(string) (string, error) {
			return "kilo/openai/gpt-5\nkilo/z-ai/glm-5.3\n", nil
		},
	}
	if accs, err := paidOnly.MachineAccounts(); err != nil || len(accs) != 0 {
		t.Fatalf("paid-only CLI catalogue must return 0 accounts, got (%+v, %v)", accs, err)
	}
}

func TestKiloOptionalQuotaAndBackoffDistinction(t *testing.T) {
	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	statusCode := http.StatusOK
	respBody := `{"plan":"kilo-free","daily":{"used":25,"limit":100}}`
	p := &Kilo{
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
	if len(q.Windows) != 1 || q.Windows[0].Window != "jour" || q.Windows[0].Utilization != 25 || q.Plan != "kilo-free" {
		t.Fatalf("unexpected quotas: %+v", q)
	}

	// A transient 503 keeps the short backoff apart from the 429 pause.
	now = now.Add(kiloCacheTTL + time.Second)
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

func TestKiloPureHelpers(t *testing.T) {
	if got := KiloKeyFile(`{
  // a comment
  "provider": {"kilo": {"options": {"apiKey": "{file:~/secrets/kilo.key}"}}}
}`); got != "~/secrets/kilo.key" {
		t.Fatalf("KiloKeyFile = %q", got)
	}
	if KiloKeyFile(`{"provider": {"kilo": {"options": {"apiKey": "sk-inline"}}}}`) != "" {
		t.Fatal("an inline key is not a file")
	}
	if KiloKeyFile(`{"provider": {"openrouter": {"options": {"apiKey": "{file:~/x}"}}}}`) != "" {
		t.Fatal("another provider's key file is not Kilo's")
	}

	if !OpenCodeConfigHasKilo(`{"provider": {"kilo": {}}}`) {
		t.Fatal("provider.kilo must be seen")
	}
	if !OpenCodeConfigHasKilo(`{"model": "kilo/z-ai/glm-5.3:free"}`) {
		t.Fatal("a kilo/ default model must be seen")
	}
	if OpenCodeConfigHasKilo(`{"model": "opencode/big-pickle"}`) {
		t.Fatal("another provider's model must not be seen as Kilo")
	}

	for _, tc := range []struct {
		name string
		out  string
		want bool
	}{
		{"colon-free model", "kilo/z-ai/glm-5.3:free\n", true},
		{"free auto-router", "kilo/kilo-auto/free\n", true},
		{"paid only", "kilo/openai/gpt-5\nkilo/z-ai/glm-5.3\n", false},
		{"paid auto-router", "kilo/kilo-auto/frontier\n", false},
		{"another provider's free model", "openrouter/google/gemma:free\n", false},
		{"verbose noise", "Warning: updating cache\nkilo/nvidia/nemotron-3-ultra-550b-a55b:free\n{\n", true},
		{"empty", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := KiloCLIHasFreeModels(tc.out); got != tc.want {
				t.Fatalf("KiloCLIHasFreeModels = %v, want %v", got, tc.want)
			}
		})
	}

	if !KiloAuthHas([]byte(`{"kilo":{"type":"api","key":"x"}}`)) {
		t.Fatal("auth.json kilo entry must be seen")
	}
	if KiloAuthHas([]byte(`{"kilo":null}`)) {
		t.Fatal("a null kilo entry must not count")
	}
	if got := ParseKiloAuth([]byte(`{"kilo":{"key":"` + kiloTestSecret + `"}}`)); got != kiloTestSecret {
		t.Fatalf("ParseKiloAuth = %q", got)
	}
	if got := ParseKiloAuth([]byte(`not json`)); got != "" {
		t.Fatalf("ParseKiloAuth on malformed input = %q", got)
	}
}
