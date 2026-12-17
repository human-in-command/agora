package httpapi

import (
	"encoding/json"
	"testing"
)

// The auth-factors answer keeps the exact JSON of the former maps: the
// no-database item is {"kind":"code"} alone; a code factor has neither
// label nor synced; a passkey always has both (label "" when the stored label
// is null); last_used_at is present and null when never used.
func TestAuthFactorsJSONContract(t *testing.T) {
	raw, err := json.Marshal(uiAuthFactorFallback{Kind: "code"})
	if err != nil {
		t.Fatalf("marshal fallback: %v", err)
	}
	if string(raw) != `{"kind":"code"}` {
		t.Fatalf("fallback must be exactly {\"kind\":\"code\"}, got %s", raw)
	}

	code := uiAuthFactor{ID: 7, Kind: "code", CreatedAt: "2026-12-17T10:00:00Z"}
	raw, err = json.Marshal(code)
	if err != nil {
		t.Fatalf("marshal code factor: %v", err)
	}
	want := `{"id":7,"kind":"code","created_at":"2026-12-17T10:00:00Z","last_used_at":null}`
	if string(raw) != want {
		t.Fatalf("code factor JSON changed:\n got %s\nwant %s", raw, want)
	}

	lbl, sn := "", false
	used := "2026-12-17T11:00:00Z"
	pk := uiAuthFactor{ID: 9, Kind: "passkey", Label: &lbl, Synced: &sn,
		CreatedAt: "2026-12-17T10:00:00Z", LastUsedAt: &used}
	raw, err = json.Marshal(pk)
	if err != nil {
		t.Fatalf("marshal passkey: %v", err)
	}
	want = `{"id":9,"kind":"passkey","label":"","synced":false,"created_at":"2026-12-17T10:00:00Z","last_used_at":"2026-12-17T11:00:00Z"}`
	if string(raw) != want {
		t.Fatalf("passkey JSON changed:\n got %s\nwant %s", raw, want)
	}

	resp := uiAuthFactorsResponse{Items: []any{code, pk}, PasskeysAvailable: true, Domain: "odea.example"}
	raw, err = json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal answer: %v", err)
	}
	want = `{"items":[` + `{"id":7,"kind":"code","created_at":"2026-12-17T10:00:00Z","last_used_at":null}` + `,` +
		`{"id":9,"kind":"passkey","label":"","synced":false,"created_at":"2026-12-17T10:00:00Z","last_used_at":"2026-12-17T11:00:00Z"}` +
		`],"passkeys_available":true,"domain":"odea.example"}`
	if string(raw) != want {
		t.Fatalf("answer JSON changed:\n got %s\nwant %s", raw, want)
	}
}

// backed_up must be read as a boolean: anything else is false, never an error.
func TestPasskeyBackedUpNonBooleanIsFalse(t *testing.T) {
	if passkeyBackedUp([]byte(`{"backed_up":true}`)) != true {
		t.Fatal("backed_up true must give true")
	}
	for _, raw := range []string{`{"backed_up":"yes"}`, `{"backed_up":1}`, `{}`, `not json`, ``} {
		if passkeyBackedUp([]byte(raw)) {
			t.Fatalf("backed_up %q must give false", raw)
		}
	}
}
