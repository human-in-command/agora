package httpapi_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/server/internal/adapters/httpapi"
)

func TestOnboardingVersionsAndDownloads(t *testing.T) {
	t.Parallel()

	t.Run("unconfigured binaries dir returns 404 no_version without auth", func(t *testing.T) {
		t.Parallel()
		handler := httpapi.NewRouter(httpapi.Dependencies{})

		req := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/onboarding/agora/versions", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal error: %v", err)
		}
		if body["error"] != "no_version" {
			t.Fatalf("error = %v, want no_version", body["error"])
		}
	})

	t.Run("invalid manifest returns 503 invalid_manifest", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "manifeste.json"), []byte(`{"format": 99}`), 0o600); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
		handler := httpapi.NewRouter(httpapi.Dependencies{BinariesDir: dir})

		req := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/onboarding/agora/versions", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503 (%s)", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal error: %v", err)
		}
		if body["error"] != "invalid_manifest" {
			t.Fatalf("error = %v, want invalid_manifest", body["error"])
		}
	})

	t.Run("serves published manifest, binary downloads, and installer scripts", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		version := "1.4.2"
		versionDir := filepath.Join(dir, version)
		if err := os.MkdirAll(versionDir, 0o755); err != nil {
			t.Fatalf("mkdir version dir: %v", err)
		}

		linuxBin := []byte("#!/bin/sh\necho agora-linux-amd64\n")
		linuxSum := sha256.Sum256(linuxBin)
		linuxHex := hex.EncodeToString(linuxSum[:])
		if err := os.WriteFile(filepath.Join(versionDir, "agora-linux-amd64"), linuxBin, 0o755); err != nil {
			t.Fatalf("write linux binary: %v", err)
		}

		winBin := []byte("MZ-agora-windows-amd64")
		winSum := sha256.Sum256(winBin)
		winHex := hex.EncodeToString(winSum[:])
		if err := os.WriteFile(filepath.Join(versionDir, "agora-windows-amd64.exe"), winBin, 0o644); err != nil {
			t.Fatalf("write windows binary: %v", err)
		}

		pubKeyBytes := make([]byte, 32)
		for i := range pubKeyBytes {
			pubKeyBytes[i] = byte(i + 1)
		}
		pubKeyB64 := base64.StdEncoding.EncodeToString(pubKeyBytes)

		manifest := map[string]any{
			"format":       1,
			"version":      version,
			"publie_le":    "2026-12-01T10:00:00Z",
			"cle":          "0123456789abcdef",
			"cle_publique": pubKeyB64,
			"machines":     []string{"workstation"},
			"cibles": map[string]any{
				"linux-amd64": map[string]any{
					"fichier":   "agora-linux-amd64",
					"sha256":    linuxHex,
					"taille":    len(linuxBin),
					"signature": "c2lnbmF0dXJl",
				},
				"windows-amd64": map[string]any{
					"fichier":   "agora-windows-amd64.exe",
					"sha256":    winHex,
					"taille":    len(winBin),
					"signature": "d2luc2ln",
				},
			},
		}
		rawManifest, err := json.Marshal(manifest)
		if err != nil {
			t.Fatalf("marshal manifest: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifeste.json"), rawManifest, 0o600); err != nil {
			t.Fatalf("write root manifest: %v", err)
		}
		if err := os.WriteFile(filepath.Join(versionDir, "manifeste.json"), rawManifest, 0o600); err != nil {
			t.Fatalf("write version manifest: %v", err)
		}

		handler := httpapi.NewRouter(httpapi.Dependencies{BinariesDir: dir})

		// 1. Public access without any token.
		req := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/onboarding/agora/versions", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET versions (unauth) status = %d, want 200 (%s)", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal versions response: %v", err)
		}
		if out["version"] != version {
			t.Fatalf("version = %v, want %s", out["version"], version)
		}
		if out["published_at"] != "2026-12-01T10:00:00Z" || out["key_id"] != "0123456789abcdef" || out["public_key"] != pubKeyB64 {
			t.Fatalf("unexpected manifest metadata: %+v", out)
		}
		targets, ok := out["targets"].(map[string]any)
		if !ok {
			t.Fatalf("missing targets map: %+v", out)
		}
		linuxTarget := targets["linux-amd64"].(map[string]any)
		wantURL := "https://agora.example.com/api/v3/onboarding/agora/1.4.2/linux-amd64"
		if linuxTarget["url"] != wantURL {
			t.Fatalf("linux url = %v, want %s", linuxTarget["url"], wantURL)
		}
		if linuxTarget["sha256"] != linuxHex {
			t.Fatalf("linux sha256 = %v, want %s", linuxTarget["sha256"], linuxHex)
		}

		// 2. Also succeeds when an X-Agora-Token header is attached (as `agora machines` does).
		reqAuth := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/onboarding/agora/versions", nil)
		reqAuth.Header.Set("X-Agora-Token", "some-machine-token")
		reqAuth.Header.Set("X-Agora-Session", "sess-code")
		recAuth := httptest.NewRecorder()
		handler.ServeHTTP(recAuth, reqAuth)
		if recAuth.Code != http.StatusOK {
			t.Fatalf("GET versions (with token headers) status = %d, want 200", recAuth.Code)
		}

		// 3. Binary download by {version}/{target}.
		binReq := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/onboarding/agora/1.4.2/linux-amd64", nil)
		binRec := httptest.NewRecorder()
		handler.ServeHTTP(binRec, binReq)
		if binRec.Code != http.StatusOK {
			t.Fatalf("GET binary status = %d, want 200 (%s)", binRec.Code, binRec.Body.String())
		}
		if binRec.Header().Get("X-Agora-Sha256") != linuxHex {
			t.Fatalf("X-Agora-Sha256 = %q, want %q", binRec.Header().Get("X-Agora-Sha256"), linuxHex)
		}
		if binRec.Body.String() != string(linuxBin) {
			t.Fatalf("binary body mismatch: got %q", binRec.Body.String())
		}

		// 4. Binary download via /downloads/{filename}.
		dlReq := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/onboarding/agora/downloads/agora-windows-amd64.exe", nil)
		dlRec := httptest.NewRecorder()
		handler.ServeHTTP(dlRec, dlReq)
		if dlRec.Code != http.StatusOK {
			t.Fatalf("GET downloads/{filename} status = %d, want 200 (%s)", dlRec.Code, dlRec.Body.String())
		}
		if dlRec.Header().Get("X-Agora-Sha256") != winHex || dlRec.Body.String() != string(winBin) {
			t.Fatalf("downloads/{filename} payload mismatch")
		}

		// 5. Unknown target returns 404 unknown_binary.
		badReq := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/onboarding/agora/1.4.2/freebsd-amd64", nil)
		badRec := httptest.NewRecorder()
		handler.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusNotFound {
			t.Fatalf("unknown target status = %d, want 404", badRec.Code)
		}

		// 6. Corrupted binary (size mismatch) returns 503 corrupt_binary.
		if err := os.WriteFile(filepath.Join(versionDir, "agora-linux-amd64"), []byte("truncated"), 0o755); err != nil {
			t.Fatalf("corrupt binary: %v", err)
		}
		corruptReq := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/onboarding/agora/1.4.2/linux-amd64", nil)
		corruptRec := httptest.NewRecorder()
		handler.ServeHTTP(corruptRec, corruptReq)
		if corruptRec.Code != http.StatusServiceUnavailable {
			t.Fatalf("corrupt binary status = %d, want 503", corruptRec.Code)
		}

		// 7. Installer scripts (unix and windows).
		unixReq := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/installer", nil)
		unixRec := httptest.NewRecorder()
		handler.ServeHTTP(unixRec, unixReq)
		if unixRec.Code != http.StatusOK || !strings.Contains(unixRec.Body.String(), linuxHex) {
			t.Fatalf("unix installer status=%d body=%s", unixRec.Code, unixRec.Body.String())
		}
		if unixRec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("installer Cache-Control = %q, want no-store", unixRec.Header().Get("Cache-Control"))
		}

		winReq := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/installer?os=windows", nil)
		winRec := httptest.NewRecorder()
		handler.ServeHTTP(winRec, winReq)
		if winRec.Code != http.StatusOK || !strings.Contains(winRec.Body.String(), winHex) {
			t.Fatalf("windows installer status=%d body=%s", winRec.Code, winRec.Body.String())
		}

		badOSReq := httptest.NewRequest(http.MethodGet, "https://agora.example.com/api/v3/installer?os=plan9", nil)
		badOSRec := httptest.NewRecorder()
		handler.ServeHTTP(badOSRec, badOSReq)
		if badOSRec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid os status = %d, want 422", badOSRec.Code)
		}
	})
}

// A connector's self-update is the only interface that never breaks (ADR
// 0001): these addresses and field names are read by binaries already
// installed. Extend this test, never edit an existing line.
func TestSelfUpdateInterfaceNeverBreaks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	versionDir := filepath.Join(dir, "1.4.2")
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatalf("mkdir version dir: %v", err)
	}
	bin := []byte("agora-linux-amd64")
	sum := sha256.Sum256(bin)
	sha := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(versionDir, "agora-linux-amd64"), bin, 0o755); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	raw, err := json.Marshal(map[string]any{
		"format": 1, "version": "1.4.2", "published_at": "2026-12-01T10:00:00Z", "key_id": "0123456789abcdef",
		"machines": []string{"workstation"},
		"targets": map[string]any{"linux-amd64": map[string]any{
			"file": "agora-linux-amd64", "sha256": sha, "size": len(bin), "signature": "c2lnbmF0dXJl"}},
	})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	for _, d := range []string{dir, versionDir} {
		if err := os.WriteFile(filepath.Join(d, "manifest.json"), raw, 0o600); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
	}
	handler := httpapi.NewRouter(httpapi.Dependencies{BinariesDir: dir})
	get := func(url string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		return rec
	}

	for _, c := range []struct{ path, publishedAt, key, targets, size string }{
		{"/v2/onboarding/agora/versions", "publie_le", "cle", "cibles", "taille"},
		{"/api/v3/onboarding/agora/versions", "published_at", "key_id", "targets", "size"},
	} {
		rec := get("https://agora.example.com" + c.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200 (%s)", c.path, rec.Code, rec.Body.String())
		}
		var m map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if m["format"] != float64(1) || m["version"] != "1.4.2" || m[c.key] != "0123456789abcdef" ||
			m[c.publishedAt] != "2026-12-01T10:00:00Z" {
			t.Fatalf("%s: unexpected manifest %v", c.path, m)
		}
		// Published for some machines first: without a token, a connector reads
		// that the version is not for it yet, and not whose turn it is.
		if machines, _ := m["machines"].([]any); len(machines) != 1 || machines[0] != "other machines" {
			t.Fatalf("%s: machines = %v", c.path, m["machines"])
		}
		targets, _ := m[c.targets].(map[string]any)
		target, _ := targets["linux-amd64"].(map[string]any)
		if target["sha256"] != sha || target["signature"] != "c2lnbmF0dXJl" || target[c.size] != float64(len(bin)) {
			t.Fatalf("%s: unexpected target %v", c.path, target)
		}
		url, _ := target["url"].(string)
		if dl := get(url); dl.Code != http.StatusOK || dl.Body.String() != string(bin) {
			t.Fatalf("%s: download %q = %d", c.path, url, dl.Code)
		}
	}

	// Only the update of /v2 is served.
	for _, path := range []string{"/v2/poste/configuration", "/v2/poste/sessions", "/v2/onboarding", "/v2/health"} {
		if rec := get("https://agora.example.com" + path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}
