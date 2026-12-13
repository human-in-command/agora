package opencode

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/pyjson"
)

const testModelsHelperEnv = "AGORA_TEST_OPENCODE_MODELS_HELPER"

func TestMain(m *testing.M) {
	if mode := os.Getenv(testModelsHelperEnv); mode != "" {
		runModelsHelper(mode)
		return
	}
	os.Exit(m.Run())
}

func runModelsHelper(mode string) {
	if len(os.Args) != 4 || os.Args[1] != "models" || os.Args[2] != "openrouter" || os.Args[3] != "--verbose" {
		fmt.Fprintf(os.Stderr, "unexpected args: %q\n", os.Args)
		os.Exit(3)
	}
	st, err := os.Stdout.Stat()
	if err != nil {
		fmt.Fprintf(os.Stderr, "stat stdout: %v\n", err)
		os.Exit(4)
	}
	if !st.Mode().IsRegular() {
		fmt.Fprintf(os.Stderr, "stdout is not a regular file: mode=%v\n", st.Mode())
		os.Exit(5)
	}
	if mode == "fail" {
		_, _ = fmt.Fprint(os.Stdout, "openrouter/partial/model:free\n{\n")
		os.Exit(2)
	}
	// Emit a listing larger than typical OS pipe buffers (64 KiB) ending with
	// the Free Models Router so the test verifies full temporary-file capture.
	var b strings.Builder
	for i := 0; i < 600; i++ {
		fmt.Fprintf(&b, "openrouter/paid/model-%03d\n{\n  \"id\": \"paid/model-%03d\",\n  \"name\": \"Paid Model %03d\",\n  \"cost\": {\"input\": 0.5, \"output\": 1.5},\n  \"limit\": {\"context\": 128000},\n  \"capabilities\": {\"toolcall\": true}\n}\n", i, i, i)
	}
	b.WriteString(verbose)
	b.WriteString(routerVerbose)
	if _, err := fmt.Fprint(os.Stdout, b.String()); err != nil {
		fmt.Fprintf(os.Stderr, "write stdout: %v\n", err)
		os.Exit(6)
	}
	os.Exit(0)
}

func TestVerboseModelsRejectsTruncatedOutput(t *testing.T) {
	cases := map[string]string{
		"truncated mid-JSON of trailing paid model":  verbose + "openrouter/openai/gpt-5\n{\n  \"id\": \"openai/gpt-5\",\n  \"name\": \"GPT-5",
		"truncated mid-JSON of trailing free router": verbose + "openrouter/openrouter/free\n{\n  \"id\": \"openrouter/free\",\n  \"name\": \"Free Models Router\",\n  \"cost\": {\"input\": 0",
		"truncated right after model header":         verbose + "openrouter/openrouter/free\n",
		"truncated mid-provider line":                verbose + "openrou",
		"malformed trailing JSON block":              verbose + "openrouter/openrouter/free\n{\n  \"id\": \"openrouter/free\",\n}\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			l, err := VerboseModels(raw)
			if err == nil {
				t.Fatalf("expected error on truncated output, got models=%+v", l)
			}
			if len(l) != 0 {
				t.Fatalf("expected no models on error, got %+v", l)
			}
		})
	}

	if l, err := VerboseModels(""); err != nil || len(l) != 0 {
		t.Fatalf("empty output = (%+v, %v), want (nil, nil)", l, err)
	}
}

func TestCatalogModelsRefusesTruncatedOutputAndRetries(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}

	calls := 0
	var logs []string
	a := &Agent{
		conf:       pyjson.New(),
		candidates: func() []string { return []string{bin} },
		Journal:    func(s string) { logs = append(logs, s) },
		readModels: func(bin, provider string) (string, error) {
			calls++
			if calls == 1 {
				// Truncated mid-JSON before the Free Models Router (GH #436).
				return verbose + "openrouter/openrouter/free\n{\n  \"id\": \"openrouter/free\"", nil
			}
			return verbose + routerVerbose, nil
		},
	}

	if got := a.CatalogModels(); len(got) != 0 {
		t.Fatalf("truncated read must not be cached: got %+v", got)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if len(logs) == 0 || !strings.Contains(logs[len(logs)-1], "truncated output") {
		t.Fatalf("expected journal entry about truncated output, got %q", logs)
	}

	// Simulate the usual retry interval (5 min, well below the 6 h freshness):
	// because nothing was cached, CatalogModels retries and picks up the full list.
	a.mmu.Lock()
	a.modelsTriedAt = time.Now().Add(-modelsRetry - time.Second)
	a.mmu.Unlock()

	got := a.CatalogModels()
	if calls != 2 {
		t.Fatalf("calls after retry interval = %d, want 2", calls)
	}
	foundRouter := false
	for _, m := range got {
		if m.ID == FreeRouter {
			foundRouter = true
			break
		}
	}
	if !foundRouter {
		t.Fatalf("expected %s after retry, got %+v", FreeRouter, got)
	}
}

func TestReadCLIModelsThroughTempFile(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("reads full listing via regular file and removes it", func(t *testing.T) {
		t.Setenv(testModelsHelperEnv, "ok")
		tmpDir := t.TempDir()
		out, err := readCLIModelsIn(self, "openrouter", tmpDir)
		if err != nil {
			t.Fatalf("readCLIModelsIn: %v", err)
		}
		if len(out) < 64*1024 {
			t.Fatalf("output too short: %d bytes", len(out))
		}
		l, err := VerboseModels(out)
		if err != nil {
			t.Fatalf("VerboseModels: %v", err)
		}
		foundRouter := false
		for _, m := range l {
			if m.ID == FreeRouter {
				foundRouter = true
				break
			}
		}
		if !foundRouter {
			t.Fatalf("expected %s in parsed catalog, got %+v", FreeRouter, l)
		}
		entries, err := os.ReadDir(tmpDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("temporary file left behind: %v", entries)
		}
	})

	t.Run("removes temporary file on non-zero exit", func(t *testing.T) {
		t.Setenv(testModelsHelperEnv, "fail")
		tmpDir := t.TempDir()
		_, err := readCLIModelsIn(self, "openrouter", tmpDir)
		if err == nil {
			t.Fatal("expected error on non-zero exit")
		}
		if got := exitCode(err); got != "code 2" {
			t.Fatalf("exitCode = %q, want %q", got, "code 2")
		}
		entries, err := os.ReadDir(tmpDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("temporary file left behind after failure: %v", entries)
		}
	})
}
