package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func writeTestReleaseManifest(t *testing.T, dir, version string, machines []string) {
	t.Helper()
	bin := []byte("#!/bin/sh\necho agora\n")
	sum := sha256.Sum256(bin)
	pubKey := make([]byte, 32)
	for i := range pubKey {
		pubKey[i] = byte(i + 1)
	}
	manifest := map[string]any{
		"format":       1,
		"version":      version,
		"published_at": "2026-12-07T12:00:00Z",
		"key_id":       "0123456789abcdef",
		"public_key":   base64.StdEncoding.EncodeToString(pubKey),
		"targets": map[string]any{
			"linux-amd64": map[string]any{
				"file":      "agora-linux-amd64",
				"sha256":    hex.EncodeToString(sum[:]),
				"size":      len(bin),
				"signature": "c2lnbmF0dXJl",
			},
		},
	}
	if len(machines) > 0 {
		manifest["machines"] = machines
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifeste.json"), raw, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

func TestServedVersionForMachine(t *testing.T) {
	t.Parallel()

	t.Run("manifest version takes precedence over server version", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestReleaseManifest(t, dir, "0.2.2", nil)

		rt := &Router{deps: Dependencies{BinariesDir: dir, Version: "0.2.1"}}
		if got := rt.servedVersionForMachine("workstation"); got != "0.2.2" {
			t.Fatalf("servedVersionForMachine = %q, want %q", got, "0.2.2")
		}
	})

	t.Run("canary manifest restricts served version to listed machines", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTestReleaseManifest(t, dir, "0.2.3", []string{"canary-host"})

		rt := &Router{deps: Dependencies{BinariesDir: dir, Version: "0.2.1"}}
		if got := rt.servedVersionForMachine("canary-host"); got != "0.2.3" {
			t.Fatalf("canary host: got %q, want %q", got, "0.2.3")
		}
		if got := rt.servedVersionForMachine("other-host"); got != "" {
			t.Fatalf("non-canary host: got %q, want empty", got)
		}
	})

	t.Run("falls back to injected server version when no manifest exists", func(t *testing.T) {
		t.Parallel()
		rt := &Router{deps: Dependencies{BinariesDir: t.TempDir(), Version: "0.2.1"}}
		if got := rt.servedVersionForMachine("workstation"); got != "0.2.1" {
			t.Fatalf("fallback version: got %q, want %q", got, "0.2.1")
		}
	})

	t.Run("does not advertise dev or empty server version without manifest", func(t *testing.T) {
		t.Parallel()
		for _, ver := range []string{"", "dev", "  "} {
			rt := &Router{deps: Dependencies{Version: ver}}
			if got := rt.servedVersionForMachine("workstation"); got != "" {
				t.Fatalf("version %q: got %q, want empty", ver, got)
			}
		}
	})
}
