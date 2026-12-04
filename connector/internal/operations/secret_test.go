package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

func TestSecretEntrustDefaultTTL(t *testing.T) {
	const secretValue = "sk-live-never-echo-me-12345"
	var gotMethod, gotPath string
	var gotBody *pyjson.Object
	g := testOps(t, func(method, path string, body any) (any, error) {
		gotMethod = method
		gotPath = path
		gotBody, _ = body.(*pyjson.Object)
		return pyjson.O(
			"id", int64(42),
			"thread_id", int64(35),
			"label", "Staging API key",
			"for_human", true,
			"ttl_minutes", int64(15),
			"message_id", int64(900),
		), nil
	})
	val := secretValue
	out, err := Table["secret"](g, A{"thread": int64(35), "label": "Staging API key"}, &val)
	if err != nil {
		t.Fatalf("secret operation failed: %v", err)
	}
	want := `ok secret #42 "Staging API key" entrusted for human · thread 35 · expires in 15 min`
	if out.Text != want {
		t.Fatalf("output text = %q, want %q", out.Text, want)
	}
	if strings.Contains(out.Text, secretValue) {
		t.Fatal("output text must never echo the secret value")
	}
	if gotMethod != "POST" || gotPath != "/api/v3/threads/35/secrets" {
		t.Fatalf("unexpected request: %s %s", gotMethod, gotPath)
	}
	if gotBody == nil {
		t.Fatal("expected non-nil request body")
	}
	if gotBody.Get("label") != "Staging API key" || gotBody.Get("value") != secretValue || gotBody.Get("for_human") != true || gotBody.Get("ttl_minutes") != int64(15) {
		t.Fatalf("unexpected request body: %v", gotBody)
	}
}

func TestSecretEntrustCustomTTL(t *testing.T) {
	const secretValue = "temp-db-pass-9876"
	var gotBody *pyjson.Object
	g := testOps(t, func(method, path string, body any) (any, error) {
		gotBody, _ = body.(*pyjson.Object)
		return pyjson.O(
			"id", int64(77),
			"thread_id", int64(12),
			"label", "Temporary DB password",
			"for_human", true,
			"ttl_minutes", int64(30),
			"message_id", int64(901),
		), nil
	})
	val := secretValue
	out, err := Table["secret"](g, A{"thread": int64(12), "label": "Temporary DB password", "ttl": int64(30)}, &val)
	if err != nil {
		t.Fatalf("secret operation failed: %v", err)
	}
	want := `ok secret #77 "Temporary DB password" entrusted for human · thread 12 · expires in 30 min`
	if out.Text != want {
		t.Fatalf("output text = %q, want %q", out.Text, want)
	}
	if strings.Contains(out.Text, secretValue) {
		t.Fatal("output text must never echo the secret value")
	}
	if gotBody == nil || gotBody.Get("ttl_minutes") != int64(30) {
		t.Fatalf("ttl_minutes = %v, want 30", gotBody)
	}
}

func TestSecretEmptyValueRefused(t *testing.T) {
	called := false
	g := testOps(t, func(method, path string, body any) (any, error) {
		called = true
		return pyjson.O(), nil
	})
	empty := ""
	if _, err := Table["secret"](g, A{"thread": int64(12), "label": "API key"}, &empty); err == nil {
		t.Fatal("expected usage error for empty secret value")
	}
	if called {
		t.Fatal("expected 0 HTTP calls on empty value")
	}
}

func TestSecretGrammarAcceptsStdinAndFileOnly(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatalf("Embedded grammar: %v", err)
	}
	res, err := g.Parse([]string{"secret", "35", "--label", "API key", "--ttl", "20", "--file", "secret.txt"})
	if err != nil {
		t.Fatalf("Parse secret: %v", err)
	}
	if res.Command != "secret" || res.Args["thread"] != int64(35) || res.Args["label"] != "API key" || res.Args["ttl"] != int64(20) || res.Args["file"] != "secret.txt" {
		t.Fatalf("unexpected parsed args: %+v", res)
	}
	// Passing a secret value as an extra positional argument MUST be rejected.
	if _, err := g.Parse([]string{"secret", "35", "--label", "API key", "leaked-value"}); err == nil {
		t.Fatal("expected usage error when passing secret value as positional CLI argument")
	}
}
