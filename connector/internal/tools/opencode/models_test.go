package opencode

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/pyjson"
)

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
	a := newTestAgent()
	a.Conf = pyjson.New()
	a.Candidates = func() []string { return []string{bin} }
	a.Journal = func(s string) { logs = append(logs, s) }
	a.WireAccountProvider("openrouter")
	a.readModels = func(bin, provider string) (string, error) {
		calls++
		if calls == 1 {
			// Truncated mid-JSON before the Free Models Router (GH #436).
			return verbose + "openrouter/openrouter/free\n{\n  \"id\": \"openrouter/free\"", nil
		}
		return verbose + routerVerbose, nil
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

func TestReadStdoutViaTempFile(t *testing.T) {
	t.Run("reads full listing via regular file and removes it", func(t *testing.T) {
		tmpDir := t.TempDir()
		var createdPath string
		out, err := readStdoutViaTempFile(tmpDir, func(stdout *os.File) error {
			createdPath = stdout.Name()
			st, err := stdout.Stat()
			if err != nil {
				return err
			}
			if !st.Mode().IsRegular() {
				return fmt.Errorf("stdout is not a regular file: mode=%v", st.Mode())
			}
			// Emit a listing larger than typical OS pipe buffers (64 KiB) ending
			// with the Free Models Router so full temporary-file capture is covered.
			var b strings.Builder
			for i := 0; i < 600; i++ {
				fmt.Fprintf(&b, "openrouter/paid/model-%03d\n{\n  \"id\": \"paid/model-%03d\",\n  \"name\": \"Paid Model %03d\",\n  \"cost\": {\"input\": 0.5, \"output\": 1.5},\n  \"limit\": {\"context\": 128000},\n  \"capabilities\": {\"toolcall\": true}\n}\n", i, i, i)
			}
			b.WriteString(verbose)
			b.WriteString(routerVerbose)
			_, err = stdout.WriteString(b.String())
			return err
		})
		if err != nil {
			t.Fatalf("readStdoutViaTempFile: %v", err)
		}
		if filepath.Dir(createdPath) != tmpDir {
			t.Fatalf("temp file created in %q, want %q", filepath.Dir(createdPath), tmpDir)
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

	t.Run("removes temporary file on command error", func(t *testing.T) {
		tmpDir := t.TempDir()
		wantErr := errors.New("exit status 2")
		_, err := readStdoutViaTempFile(tmpDir, func(stdout *os.File) error {
			_, _ = stdout.WriteString("openrouter/partial/model:free\n{\n")
			return wantErr
		})
		if !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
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
