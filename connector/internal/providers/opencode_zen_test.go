package providers

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

func TestOpenCodeZenDetectionFromAuthAndConfig(t *testing.T) {
	t.Run("not detected when no config or auth exists", func(t *testing.T) {
		home := t.TempDir()
		p := &OpenCodeZen{home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil {
			t.Fatalf("MachineAccounts: %v", err)
		}
		if len(accs) != 0 {
			t.Fatalf("expected 0 accounts, got %+v", accs)
		}
	})

	t.Run("detected from auth.json without leaking token", func(t *testing.T) {
		home := t.TempDir()
		authPath := filepath.Join(home, ".local", "share", "opencode", "auth.json")
		if err := os.MkdirAll(filepath.Dir(authPath), 0o700); err != nil {
			t.Fatal(err)
		}
		secret := "zen-secret-token-value-12345"
		if err := os.WriteFile(authPath, []byte(`{"opencode":{"type":"api","key":"`+secret+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		p := &OpenCodeZen{home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		acc := accs[0]
		if acc.Provider != "opencode" || acc.Type != "subscription" || acc.BillingTier != "free" {
			t.Fatalf("unexpected account metadata: %+v", acc)
		}
		id := p.Identifier(acc)
		if !strings.HasPrefix(id, "opencode:zen:") || strings.Contains(id, secret) {
			t.Fatalf("identifier must be a stable digest without secret: %q", id)
		}
		if cond := p.ReadQuotasCondition(acc); cond == "" {
			t.Fatal("ReadQuotasCondition must explain that optional quota_url is not configured")
		}
	})

	t.Run("detected keyless from opencode.jsonc", func(t *testing.T) {
		home := t.TempDir()
		cfgPath := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
			t.Fatal(err)
		}
		cfg := `{
  // OpenCode Zen Free default
  "model": "opencode/zen-free"
}`
		if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		p := &OpenCodeZen{home: home, dataHome: filepath.Join(home, "xdg")}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		if got := p.Identifier(accs[0]); got != "opencode:zen:free" {
			t.Fatalf("Identifier = %q, want opencode:zen:free", got)
		}
	})

	t.Run("disabled in connector config suppresses detection", func(t *testing.T) {
		home := t.TempDir()
		p := &OpenCodeZen{
			conf:     pyjson.O("enabled", false),
			home:     home,
			dataHome: filepath.Join(home, "xdg"),
		}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 0 {
			t.Fatalf("disabled config must return no accounts, got (%+v, %v)", accs, err)
		}
	})
}

func TestOpenCodeZenOptionalQuotaAndBackoffDistinction(t *testing.T) {
	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	statusCode := http.StatusOK
	retryAfterHdr := ""
	respBody := `{"plan":"zen-free","daily":{"used":25,"limit":100}}`
	calls := 0

	home := t.TempDir()
	p := &OpenCodeZen{
		conf:     pyjson.O("enabled", true, "quota_url", "http://127.0.0.1:8080/quota"),
		home:     home,
		dataHome: filepath.Join(home, "xdg"),
		now:      func() time.Time { return now },
		fetch: func(_, _ string) (int, []byte, http.Header, error) {
			calls++
			h := make(http.Header)
			if retryAfterHdr != "" {
				h.Set("Retry-After", retryAfterHdr)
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

	// 1. Healthy quota read.
	q, err := p.ReadQuotas(acc)
	if err != nil {
		t.Fatalf("ReadQuotas: %v", err)
	}
	if len(q.Windows) != 1 || q.Windows[0].Window != "jour" || q.Windows[0].Utilization != 25 || q.Plan != "zen-free" {
		t.Fatalf("unexpected quotas: %+v", q)
	}

	// 2. Advance past cache TTL, simulate 503 with Retry-After: 10 (short backoff, NOT 429).
	now = now.Add(openCodeZenCacheTTL + time.Second)
	statusCode = http.StatusServiceUnavailable
	retryAfterHdr = "10"
	_, err = p.ReadQuotas(acc)
	var fail *contract.Failure
	if !errors.As(err, &fail) || fail.Reason != Reason503 || fail.RetryAfter != 10*time.Second {
		t.Fatalf("expected 503 failure with RetryAfter=10s, got %v", err)
	}
	if p.backoff.Waiting(now) != 0 {
		t.Fatal("503 must not trigger 429 daily/hourly backoff")
	}
	if p.transient.Waiting(now) != 10*time.Second {
		t.Fatalf("transient backoff = %v, want 10s", p.transient.Waiting(now))
	}

	// 3. After 10s, server recovers (200) -> cache refreshed.
	now = now.Add(11 * time.Second)
	statusCode = http.StatusOK
	retryAfterHdr = ""
	respBody = `{"windows":[{"window":"5h","utilization":40,"resets_at":"2026-12-13T19:00:00Z"}]}`
	q, err = p.ReadQuotas(acc)
	if err != nil || len(q.Windows) != 1 || q.Windows[0].Window != "5h" || q.Windows[0].Utilization != 40 {
		t.Fatalf("expected recovery after short 503 backoff, got (%+v, %v)", q, err)
	}

	// 4. Advance past cache TTL, simulate 429 -> triggers long 429 backoff (>= 10 min).
	now = now.Add(openCodeZenCacheTTL + time.Second)
	statusCode = http.StatusTooManyRequests
	_, err = p.ReadQuotas(acc)
	if !errors.As(err, &fail) || fail.Reason != Reason429 {
		t.Fatalf("expected 429 failure, got %v", err)
	}
	if p.backoff.Waiting(now) < 10*time.Minute {
		t.Fatalf("429 backoff = %v, want >= 10m", p.backoff.Waiting(now))
	}
	if p.transient.Waiting(now) != 0 {
		t.Fatal("429 must not trigger 502/503 transient backoff")
	}
	if calls != 4 {
		t.Fatalf("HTTP calls = %d, want 4", calls)
	}
}

func TestOpenCodeZenZeroConfigCLIAutoDetection(t *testing.T) {
	t.Run("detected without opencode.jsonc when CLI lists free models", func(t *testing.T) {
		home := t.TempDir()
		cliCalls := 0
		now := time.Date(2026, 12, 13, 17, 0, 0, 0, time.UTC)
		p := &OpenCodeZen{
			home:        home,
			dataHome:    filepath.Join(home, "xdg"),
			now:         func() time.Time { return now },
			cliCacheTTL: 5 * time.Minute,
			findBin: func(name string) string {
				if name == "opencode" {
					return "/usr/local/bin/opencode"
				}
				return ""
			},
			listCLIModels: func(bin string) (string, error) {
				cliCalls++
				if bin != "/usr/local/bin/opencode" {
					t.Errorf("unexpected bin %q", bin)
				}
				return "opencode/big-pickle\nopencode/deepseek-v4.1-flash-free\n", nil
			},
		}

		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		acc := accs[0]
		if acc.Provider != "opencode" || acc.Type != "subscription" || acc.BillingTier != "free" {
			t.Fatalf("unexpected account metadata: %+v", acc)
		}
		if len(acc.Tools) != 1 || acc.Tools[0] != "opencode" {
			t.Fatalf("unexpected tools: %+v", acc.Tools)
		}
		if got := p.Identifier(acc); got != "opencode:zen:free" {
			t.Fatalf("Identifier = %q, want opencode:zen:free", got)
		}
		if cliCalls != 1 {
			t.Fatalf("cliCalls = %d, want 1", cliCalls)
		}

		// Cached within TTL: second call does not re-run CLI.
		now = now.Add(2 * time.Minute)
		accs, err = p.MachineAccounts()
		if err != nil || len(accs) != 1 || cliCalls != 1 {
			t.Fatalf("expected cached detection (len=%d, err=%v, calls=%d)", len(accs), err, cliCalls)
		}

		// Expired past TTL: refreshes probe.
		now = now.Add(4 * time.Minute)
		accs, err = p.MachineAccounts()
		if err != nil || len(accs) != 1 || cliCalls != 2 {
			t.Fatalf("expected refreshed detection after TTL (len=%d, err=%v, calls=%d)", len(accs), err, cliCalls)
		}
	})

	t.Run("not detected when binary is missing", func(t *testing.T) {
		home := t.TempDir()
		cliCalls := 0
		p := &OpenCodeZen{
			home:     home,
			dataHome: filepath.Join(home, "xdg"),
			findBin:  func(string) string { return "" },
			listCLIModels: func(string) (string, error) {
				cliCalls++
				return "opencode/big-pickle\n", nil
			},
		}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 0 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 0 accounts", accs, err)
		}
		if cliCalls != 0 {
			t.Fatalf("listCLIModels must not run when binary is missing, got %d calls", cliCalls)
		}
	})

	t.Run("not detected when CLI fails or returns only non-free models", func(t *testing.T) {
		for name, out := range map[string]string{
			"empty":     "",
			"paid only": "opencode/claude-sonnet-4-5\nopencode/gpt-5\n",
		} {
			t.Run(name, func(t *testing.T) {
				home := t.TempDir()
				p := &OpenCodeZen{
					home:          home,
					dataHome:      filepath.Join(home, "xdg"),
					findBin:       func(string) string { return "/usr/local/bin/opencode" },
					listCLIModels: func(string) (string, error) { return out, nil },
				}
				accs, err := p.MachineAccounts()
				if err != nil || len(accs) != 0 {
					t.Fatalf("MachineAccounts = (%+v, %v), want 0 accounts", accs, err)
				}
			})
		}

		home := t.TempDir()
		p := &OpenCodeZen{
			home:          home,
			dataHome:      filepath.Join(home, "xdg"),
			findBin:       func(string) string { return "/usr/local/bin/opencode" },
			listCLIModels: func(string) (string, error) { return "", errors.New("exit status 1") },
		}
		if accs, err := p.MachineAccounts(); err != nil || len(accs) != 0 {
			t.Fatalf("CLI error must return 0 accounts cleanly, got (%+v, %v)", accs, err)
		}
	})

	t.Run("disabled config skips CLI probe", func(t *testing.T) {
		home := t.TempDir()
		probed := false
		p := &OpenCodeZen{
			conf:     pyjson.O("enabled", false),
			home:     home,
			dataHome: filepath.Join(home, "xdg"),
			findBin: func(string) string {
				probed = true
				return "/usr/local/bin/opencode"
			},
			listCLIModels: func(string) (string, error) {
				probed = true
				return "opencode/big-pickle\n", nil
			},
		}
		if accs, err := p.MachineAccounts(); err != nil || len(accs) != 0 {
			t.Fatalf("disabled config must return 0 accounts, got (%+v, %v)", accs, err)
		}
		if probed {
			t.Fatal("disabled config must not probe the CLI")
		}
	})

	t.Run("explicit config with quota_url does not require CLI probe", func(t *testing.T) {
		home := t.TempDir()
		probed := false
		p := &OpenCodeZen{
			conf:     pyjson.O("quota_url", "http://127.0.0.1:8080/quota"),
			home:     home,
			dataHome: filepath.Join(home, "xdg"),
			findBin: func(string) string {
				probed = true
				return ""
			},
			listCLIModels: func(string) (string, error) {
				probed = true
				return "", nil
			},
		}
		accs, err := p.MachineAccounts()
		if err != nil || len(accs) != 1 {
			t.Fatalf("MachineAccounts = (%+v, %v), want 1 account", accs, err)
		}
		if probed {
			t.Fatal("explicit config must not invoke CLI probe")
		}
		if got, _ := accs[0].Conf["quota_url"].(string); got != "http://127.0.0.1:8080/quota" {
			t.Fatalf("quota_url = %q, want preserved override", got)
		}
	})
}

func TestOpenCodeCLIHasFreeModels(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  string
		want bool
	}{
		{"big-pickle alone", "opencode/big-pickle\n", true},
		{"dash-free model", "opencode/deepseek-v4.1-flash-free\n", true},
		{"colon-free model", "opencode/some-model:free\n", true},
		{"mixed with paid and noise", "Warning: updating cache\nopencode/claude-sonnet-4-5\nopencode/mimo-v2.6-flash-free\n", true},
		{"paid models only", "opencode/claude-sonnet-4-5\nopencode/gpt-5\n", false},
		{"other provider free model", "openrouter/google/gemma:free\n", false},
		{"empty output", "   \n\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := OpenCodeCLIHasFreeModels(tc.out); got != tc.want {
				t.Fatalf("OpenCodeCLIHasFreeModels = %v, want %v", got, tc.want)
			}
		})
	}
}
