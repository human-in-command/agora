package providers

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

func TestXAIAuthIdentifier(t *testing.T) {
	// Explicit team + user ID with active OAuth token.
	got := XAIAuthIdentifier([]byte(`{"access_token":"secret-tok-123","team_id":"Team_1","user_id":"User-42"}`))
	if got != "xai:account:team_1:user-42" {
		t.Fatalf("team+user: got %q", got)
	}
	if strings.Contains(got, "secret-tok") {
		t.Fatal("token leaked into identifier")
	}

	// JWT access_token with sub claim when user_id is absent.
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256"}`))
	pay := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"usr_abc123","team_id":"org_9"}`))
	jwt := hdr + "." + pay + ".sig"
	got = XAIAuthIdentifier([]byte(`{"access_token":"` + jwt + `"}`))
	if got != "xai:account:org_9:usr_abc123" {
		t.Fatalf("jwt sub: got %q", got)
	}

	// Email only: hashed, raw email never exposed.
	got = XAIAuthIdentifier([]byte(`{"access_token":"tok","email":"User@Example.COM"}`))
	if !strings.HasPrefix(got, "xai:user:") || strings.Contains(strings.ToLower(got), "example.com") {
		t.Fatalf("email digest: got %q", got)
	}
	gotSame := XAIAuthIdentifier([]byte(`{"access_token":"other-tok","email":"user@example.com"}`))
	if got != gotSame {
		t.Fatalf("email digest must stay stable across token refreshes: %q != %q", got, gotSame)
	}

	// Static API key in auth.json: hashed, never raw key nor prefix.
	secretKey := "xai-very-secret-api-key-value"
	got = XAIAuthIdentifier([]byte(`{"api_key":"` + secretKey + `"}`))
	if !strings.HasPrefix(got, "xai:key:") || strings.Contains(got, "very-secret") || strings.Contains(got, "xai-very") {
		t.Fatalf("api_key digest: got %q", got)
	}

	// Token alone without stable ID or email or API key: refused (not declared).
	if got := XAIAuthIdentifier([]byte(`{"access_token":"opaque-rotating-token"}`)); got != "" {
		t.Fatalf("opaque token without stable ID must return empty, got %q", got)
	}

	// Profile without any credential: refused.
	if got := XAIAuthIdentifier([]byte(`{"user_id":"u1","email":"a@b.c"}`)); got != "" {
		t.Fatalf("no credential must return empty, got %q", got)
	}
}

func TestXAIMachineAccountsAndNoSecrets(t *testing.T) {
	dir := t.TempDir()
	noEnv := func(string) string { return "" }

	// Nothing present: no account declared.
	x := &XAI{conf: nil, home: dir, getenv: noEnv}
	accs, err := x.MachineAccounts()
	if err != nil || len(accs) != 0 {
		t.Fatalf("empty machine: accs=%+v err=%v", accs, err)
	}

	// Auth file under ~/.grok/auth.json.
	grokDir := filepath.Join(dir, ".grok")
	if err := os.MkdirAll(grokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(grokDir, "auth.json"),
		[]byte(`{"access_token":"secret-oauth","user_id":"acct_99"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	accs, err = x.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("auth.json: accs=%+v err=%v", accs, err)
	}
	if accs[0].Provider != "xai" || len(accs[0].Tools) != 1 || accs[0].Tools[0] != "grok" {
		t.Fatalf("unexpected account: %+v", accs[0])
	}
	if id := x.Identifier(accs[0]); id != "xai:account:acct_99" {
		t.Fatalf("unexpected identifier: %q", id)
	}
	// Must not implement ReadsQuotas (quota unknown).
	if _, ok := any(x).(contract.ReadsQuotas); ok {
		t.Fatal("xai should not declare ReadsQuotas until a quota endpoint is measured")
	}

	// Environment key fallback when auth.json is absent: digest only, never the key.
	dir2 := t.TempDir()
	secret := "xai-env-secret-987654321"
	xEnv := &XAI{conf: nil, home: dir2, getenv: func(k string) string {
		if k == "XAI_API_KEY" {
			return secret
		}
		return ""
	}}
	accs, err = xEnv.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("env key: accs=%+v err=%v", accs, err)
	}
	id := xEnv.Identifier(accs[0])
	if !strings.HasPrefix(id, "xai:key:") || strings.Contains(id, secret) || strings.Contains(id, "xai-env") {
		t.Fatalf("env key leaked into identifier: %q", id)
	}

	// Configured key file.
	keyFile := filepath.Join(dir2, "xai.key")
	if err := os.WriteFile(keyFile, []byte("  "+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	xFile := &XAI{conf: pyjson.O("cle_fichier", keyFile), home: dir2, getenv: noEnv}
	accs, err = xFile.MachineAccounts()
	if err != nil || len(accs) != 1 || xFile.Identifier(accs[0]) != id {
		t.Fatalf("key file mismatch: accs=%+v err=%v want=%q", accs, err, id)
	}
}
