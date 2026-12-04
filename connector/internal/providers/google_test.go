package providers

import (
	"os"
	"path/filepath"
	"testing"

	"agora/connector/internal/pyjson"
)

func TestGoogleMachineAccountsWithJetskiState(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin", "agy")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("placeholder\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installation_id"), []byte("656cdafc-7e44-408f-99a0-dc1239333f6c\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	g := &Google{conf: pyjson.O(), home: home, fetchUsage: agyUsage}
	if accounts, err := g.MachineAccounts(); err != nil || len(accounts) != 0 {
		t.Fatalf("expected 0 accounts without state file, got %+v err=%v", accounts, err)
	}

	// Modern agy builds store state in jetski_state.pbtxt without antigravity-oauth-token.
	if err := os.WriteFile(filepath.Join(dir, "jetski_state.pbtxt"), []byte("state"), 0o600); err != nil {
		t.Fatal(err)
	}
	accounts, err := g.MachineAccounts()
	if err != nil || len(accounts) != 1 {
		t.Fatalf("expected 1 account with jetski_state.pbtxt, got %+v err=%v", accounts, err)
	}
	if got := g.Identifier(accounts[0]); got != "google:antigravity:656cdafc-7e44-408f-99a0-dc1239333f6c" {
		t.Fatalf("unexpected identifier: %q", got)
	}
}

func TestAgyQuotas(t *testing.T) {
	output := "Gemini Models\tWeekly Limit Remaining\t96%\t2026-11-28T12:28:18Z\n" +
		"Gemini Models\tFive Hour Limit Remaining\t71.5%\t2026-11-21T17:28:18Z\n" +
		"Claude and GPT models\tWeekly Limit Remaining\t100%\t1970-01-01T00:00:00Z\n" +
		"Claude and GPT models\tFive Hour Limit Remaining\t90%\t2026-11-28T19:01:47Z\n"
	q, err := AgyQuotas(output)
	if err != nil || len(q.Windows) != 4 {
		t.Fatalf("%+v %v", q, err)
	}
	if f := q.Windows[0]; f.Scope != "gemini" || f.Window != "semaine" || f.Utilization != 4 || f.ResetAt != "2026-11-28T12:28:18Z" {
		t.Fatalf("gemini week: %+v", f)
	}
	if f := q.Windows[1]; f.Scope != "gemini" || f.Window != "5h" || f.Utilization != 28.5 {
		t.Fatalf("gemini 5h: %+v", f)
	}
	if f := q.Windows[2]; f.Scope != "claude-gpt" || f.Window != "semaine" || f.Utilization != 0 || f.ResetAt != "" {
		t.Fatalf("claude-gpt week (epoch sentinel must clear ResetAt): %+v", f)
	}
	if f := q.Windows[3]; f.Scope != "claude-gpt" || f.Window != "5h" || f.Utilization != 10 || f.ResetAt != "2026-11-28T19:01:47Z" {
		t.Fatalf("claude-gpt 5h: %+v", f)
	}
	if _, err := AgyQuotas("Fetching…\n"); err == nil {
		t.Fatal("empty output accepted")
	}
}
