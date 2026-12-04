package providers

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/zcodevault"
)

// The quota API response as measured: one limit per window (unit 3 / number
// 5 = 5 h, unit 6 = week), the offer in `level`.
const zaiResponse = `{"code":200,"success":true,"data":{"level":"max","limits":[
 {"type":"TOKENS_LIMIT","unit":3,"number":5,"usage":1000,"currentValue":250,"nextResetTime":1792500000000},
 {"type":"TOKENS_LIMIT","unit":6,"number":1,"usage":4000,"currentValue":1000,"nextResetTime":1792900000000},
 {"type":"TIME_LIMIT","unit":5,"number":1,"usage":10,"currentValue":1}]}}`

// The API response becomes the snapshot ZaiWindows reads.
func TestZaiSnapshot(t *testing.T) {
	snap := ZaiSnapshot(200, []byte(zaiResponse))
	fen, fiab := ZaiWindows(snap)
	if len(fen) != 2 || fen[0].Window != "5h" || fen[0].Utilization != 25 || fen[1].Window != "semaine" ||
		fen[1].Utilization != 25 || fiab != "" {
		t.Fatalf("fenêtres : %+v (fiabilité %q)", fen, fiab)
	}
	// the deadline, in milliseconds at Z.ai, goes out as an ISO UTC instant
	if fen[0].ResetAt != "2026-10-20T12:40:00.000000Z" {
		t.Fatalf("remise : %q", fen[0].ResetAt)
	}
	silent := ZaiSnapshot(401, []byte(`{"code":401,"msg":"token expired"}`))
	if f, _ := ZaiWindows(silent); len(f) != 0 {
		t.Fatalf("une erreur ne rend aucune fenêtre : %+v", f)
	}
	if r := ZaiNoWindowReason(silent); r != "Z.ai: no measurement (API quota : HTTP 401 (token expired))" {
		t.Fatalf("raison : %q", r)
	}
	if r := ZaiNoWindowReason(ZaiSnapshot(502, []byte("<html>"))); !strings.Contains(r, "HTTP 502") {
		t.Fatalf("corps illisible : %q", r)
	}
}

// An OAuth vault (0.17.0, no plan key any more) gives a DISTINCT failure —
// "no plan key" — and not "plan key unreadable".
func TestZaiQuotaWithoutPlanKeySaysAbsent(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	vault := filepath.Join(t.TempDir(), "credentials.json")
	b, _ := json.Marshal(map[string]string{
		"oauth:zai:access_token": zcodevault.EncryptVault("jeton-factice", "secret-de-test")})
	if err := os.WriteFile(vault, b, 0o600); err != nil {
		t.Fatal(err)
	}
	z := &Zai{zcodeCredentials: vault}
	_, err := z.ReadQuotas(contract.LocalAccount{})
	var e *contract.Failure
	if !errors.As(err, &e) || !strings.Contains(e.Reason, "no Z.ai plan key in vault") {
		t.Fatalf("raison attendue « aucune clé de plan », %v", err)
	}

	// a vault whose key exists but cannot be decrypted: the other reason
	b, _ = json.Marshal(map[string]string{
		"account-provider:coding-plan:account:zai-individual-coding-plan:account:abc:api-key": "enc:v1:aa.bb.cc"})
	os.WriteFile(vault, b, 0o600)
	_, err = z.ReadQuotas(contract.LocalAccount{})
	if !errors.As(err, &e) || !strings.Contains(e.Reason, "unreadable plan key") ||
		strings.Contains(e.Reason, "no Z.ai plan key") {
		t.Fatalf("raison attendue « clé du plan illisible », %v", err)
	}
}

// In OAuth, the stable account identifier comes from the providerId of the
// identity key — a NAME of the vault, never a value.
func TestZaiOAuthIdentifier(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	vault := filepath.Join(t.TempDir(), "credentials.json")
	b, _ := json.Marshal(map[string]string{
		"oauth:zai:access_token": zcodevault.EncryptVault("jeton", "secret-de-test"),
		"account-provider:account:zai-individual-coding-plan:identity": zcodevault.EncryptVault("identite", "secret-de-test")})
	if err := os.WriteFile(vault, b, 0o600); err != nil {
		t.Fatal(err)
	}
	z := &Zai{zcodeCredentials: vault}
	accounts, err := z.MachineAccounts()
	if err != nil || len(accounts) != 1 {
		t.Fatalf("compte : %v %v", accounts, err)
	}
	if id := z.Identifier(accounts[0]); id != "zai:zai-individual-coding-plan" {
		t.Fatalf("identifiant OAuth : %q", id)
	}
	// two identities: no identifier (the same rule as in the old form)
	b, _ = json.Marshal(map[string]string{
		"account-provider:account:zai-individual-coding-plan:identity": zcodevault.EncryptVault("a", "secret-de-test"),
		"account-provider:account:zai-team-coding-plan:identity":       zcodevault.EncryptVault("b", "secret-de-test")})
	os.WriteFile(vault, b, 0o600)
	if id := z.Identifier(contract.LocalAccount{Conf: map[string]any{"identifiants_zcode": vault}}); id != "" {
		t.Fatalf("deux identités : identifiant attendu vide, %q", id)
	}
}
