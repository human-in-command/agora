package providers

import (
	"encoding/base64"
	"encoding/json"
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

// xaiTestJWT: a synthetic, unverified JWT carrying `claims` as payload.
func xaiTestJWT(claims string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".sig"
}

// assertXAIIdentifier: `got` is exactly `want` and carries none of `secrets`
// (tokens, keys, raw emails, the key a record is stored under).
func assertXAIIdentifier(t *testing.T, got, want string, secrets ...string) {
	t.Helper()
	if got != want {
		t.Fatalf("identifier: got %q, want %q", got, want)
	}
	for _, s := range secrets {
		if strings.Contains(got, s) {
			t.Fatalf("identifier %q leaks %q", got, s)
		}
	}
}

// The shape Grok Build 1.0.92 writes to `auth.json`: the login record sits
// under a dynamic `<oidc_issuer>::<uuid>` key. Every value below is synthetic.
func TestXAIAuthIdentifierRecordUnderDynamicKey(t *testing.T) {
	const (
		storeKey = "https://issuer.example::11111111-2222-4333-8444-555555555555"
		refresh  = "synthetic-refresh-token-7f3a9c"
		userID   = "2e7a5c9a-1111-4222-8333-444455556666"
		teamID   = "9b1d3f70-7777-4888-9999-aaaabbbbcccc"
		email    = "someone@example.com"
	)
	access := xaiTestJWT(`{"sub":"` + userID + `","exp":1799999999}`)
	record := `{"key":"` + access + `","refresh_token":"` + refresh + `","user_id":"` + userID +
		`","team_id":"` + teamID + `","email":"` + email + `","expires_at":1799999999}`

	// A login record yields the team and user identifier, nothing else.
	got := XAIAuthIdentifier([]byte(`{"` + storeKey + `":` + record + `}`))
	assertXAIIdentifier(t, got, "xai:account:"+teamID+":"+userID,
		refresh, access, email, "someone", "example.com", "issuer.example", storeKey)

	// Several records: the smallest key wins, whatever the order they were
	// written in, and a record without a stable identifier is skipped.
	onlyToken := `{"key":"synthetic-opaque-key","refresh_token":"synthetic-refresh-b"}`
	teamB := `{"key":"` + xaiTestJWT(`{"exp":1}`) + `","refresh_token":"synthetic-refresh-c","team_id":"Team_B"}`
	want := "xai:account:team_b"
	one := `{"https://issuer.example::00000000-0000-4000-8000-000000000001":` + onlyToken +
		`,"https://issuer.example::00000000-0000-4000-8000-000000000002":` + teamB + `}`
	two := `{"https://issuer.example::00000000-0000-4000-8000-000000000002":` + teamB +
		`,"https://issuer.example::00000000-0000-4000-8000-000000000001":` + onlyToken + `}`
	assertXAIIdentifier(t, XAIAuthIdentifier([]byte(one)), want, "synthetic-opaque-key", "synthetic-refresh")
	assertXAIIdentifier(t, XAIAuthIdentifier([]byte(two)), want, "synthetic-opaque-key", "synthetic-refresh")

	// A record reduced to its JWT: the subject of the JWT, as for a root
	// `access_token`.
	got = XAIAuthIdentifier([]byte(`{"https://issuer.example::00000000-0000-4000-8000-000000000003":
		{"key":"` + xaiTestJWT(`{"sub":"usr_abc123","team_id":"org_9"}`) + `"}}`))
	assertXAIIdentifier(t, got, "xai:account:org_9:usr_abc123")

	// A record reduced to a rotating key or token has no stable identifier:
	// refused, never digested as an API key.
	for _, opaque := range []string{`{"key":"xai-opaque-rotating-key"}`, `{"key":"` + xaiTestJWT(`{"exp":1}`) + `"}`,
		`{"refresh_token":"synthetic-refresh-only"}`} {
		if got := XAIAuthIdentifier([]byte(`{"https://issuer.example::00000000-0000-4000-8000-000000000004":` + opaque + `}`)); got != "" {
			t.Fatalf("rotating credential without stable ID must return empty, got %q (record %s)", got, opaque)
		}
	}

	// A record with an email only: the same digest as the root-level format, so
	// an account keeps its identifier across Grok Build versions.
	got = XAIAuthIdentifier([]byte(`{"https://issuer.example::00000000-0000-4000-8000-000000000005":
		{"key":"synthetic-key","refresh_token":"synthetic-refresh","email":"` + email + `"}}`))
	assertXAIIdentifier(t, got, XAIAuthIdentifier([]byte(`{"access_token":"tok","email":"`+email+`"}`)), email)

	// Records without a credential are never declared, and a record is never
	// completed with an identifier found outside it.
	for _, raw := range []string{
		`{"https://issuer.example::00000000-0000-4000-8000-000000000006":{"user_id":"u1","email":"` + email + `"}}`,
		`{"user_id":"u1","https://issuer.example::00000000-0000-4000-8000-000000000006":{"key":"synthetic-key"}}`,
	} {
		if got := XAIAuthIdentifier([]byte(raw)); got != "" {
			t.Fatalf("profile without its own credential must return empty, got %q for %s", got, raw)
		}
	}

	// The root keeps precedence, so the earlier formats keep their identifier.
	assertXAIIdentifier(t, XAIAuthIdentifier([]byte(`{"access_token":"secret-oauth","user_id":"root-user","`+storeKey+`":`+record+`}`)),
		"xai:account:root-user")

	// A value that is not an object under a dynamic key is ignored.
	assertXAIIdentifier(t, XAIAuthIdentifier([]byte(`{"https://issuer.example::a":"a string","https://issuer.example::b":{"access_token":"t","user_id":"u9"}}`)),
		"xai:account:u9")

	// The issuer key itself is never read as a field: a credential-less root
	// stays undeclared.
	if got := XAIAuthIdentifier([]byte(`{"` + storeKey + `":"a string"}`)); got != "" {
		t.Fatalf("non-object record must return empty, got %q", got)
	}
}

func TestXAIMachineAccountsWithRecordUnderDynamicKey(t *testing.T) {
	const (
		userID = "2e7a5c9a-1111-4222-8333-444455556666"
		teamID = "9b1d3f70-7777-4888-9999-aaaabbbbcccc"
	)
	secret := "synthetic-refresh-token-7f3a9c"
	auth := `{"https://issuer.example::11111111-2222-4333-8444-555555555555":{"key":"` +
		xaiTestJWT(`{"exp":1799999999}`) + `","refresh_token":"` + secret + `","user_id":"` + userID +
		`","team_id":"` + teamID + `","email":"someone@example.com"}}`
	want := "xai:account:" + teamID + ":" + userID

	// Default location: `~/.grok/auth.json`.
	dir := t.TempDir()
	grokDir := filepath.Join(dir, ".grok")
	if err := os.MkdirAll(grokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(grokDir, "auth.json"), []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}
	x := &XAI{conf: nil, home: dir, getenv: func(string) string { return "" }}
	accs, err := x.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("dynamic-key auth.json: accs=%+v err=%v", accs, err)
	}
	assertXAIIdentifier(t, x.Identifier(accs[0]), want, secret)

	// Nothing of the record leaves the package through the declared account.
	exported, err := json.Marshal(accs)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{secret, "example.com", "issuer.example", "11111111-2222"} {
		if strings.Contains(string(exported), leak) {
			t.Fatalf("declared account leaks %q: %s", leak, exported)
		}
	}

	// `$GROK_HOME` is honored, and a home without a login declares nothing.
	alt := t.TempDir()
	if err := os.WriteFile(filepath.Join(alt, "auth.json"), []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}
	xHome := &XAI{conf: nil, home: t.TempDir(), getenv: func(k string) string {
		if k == "GROK_HOME" {
			return alt
		}
		return ""
	}}
	accs, err = xHome.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("GROK_HOME auth.json: accs=%+v err=%v", accs, err)
	}
	assertXAIIdentifier(t, xHome.Identifier(accs[0]), want, secret)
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
