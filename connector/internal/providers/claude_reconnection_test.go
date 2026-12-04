package providers

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// An account whose CLI must run `claude login` again says so in plain words
// in its condition (capabilities) and in its read error.
func TestAnthropicReadableReconnection(t *testing.T) {
	d := t.TempDir()
	ident := filepath.Join(d, ".credentials.json")
	if err := os.WriteFile(ident, []byte(`{"claudeAiOauth":{"accessToken":"x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	statut := filepath.Join(d, "daemon-auth-status.json")
	if err := os.WriteFile(statut, []byte(`{"status":"auth_required","since":1000}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := contract.LocalAccount{Provider: "anthropic", Conf: map[string]any{"identifiants": ident}}
	a := &Anthropic{}

	// Credentials written after `since`: stale status, no alert.
	if r := a.ReadQuotasCondition(c); r != "" {
		t.Fatalf("statut périmé pris pour une alerte : %q", r)
	}
	// Credentials older than the daemon's finding: sign in again.
	oldest := time.UnixMilli(500)
	if err := os.Chtimes(ident, oldest, oldest); err != nil {
		t.Fatal(err)
	}
	if r := a.ReadQuotasCondition(c); r != "reconnection needed (claude login)" {
		t.Fatalf("condition : %q", r)
	}
	_, err := a.ReadQuotas(c)
	if e, ok := err.(*contract.Failure); !ok || e.Reason != "reconnection needed (claude login)" {
		t.Fatalf("lecture : %v", err)
	}
}
