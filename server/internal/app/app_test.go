package app

import (
	"testing"

	"agora/server/internal/domain"
)

func TestPersonalCodeHashing(t *testing.T) {
	t.Parallel()

	stored, err := hashPersonalCode("super-secret-pass-2026")
	if err != nil {
		t.Fatalf("hashPersonalCode: %v", err)
	}
	if !verifyPersonalCode("super-secret-pass-2026", stored) {
		t.Fatal("expected matching personal code to verify")
	}
	if verifyPersonalCode("wrong-pass-2026", stored) {
		t.Fatal("expected mismatched personal code to fail verification")
	}
	if verifyPersonalCode("super-secret-pass-2026", []byte(`{"alg":"unknown"}`)) {
		t.Fatal("expected unknown algorithm to fail verification")
	}
}

func TestSHA256AndCodes(t *testing.T) {
	t.Parallel()

	h := SHA256Hex("hello")
	if len(h) != 64 {
		t.Fatalf("SHA256Hex len = %d, want 64", len(h))
	}
	code, err := randomFromAlphabet(userCodeAlphabet, 6)
	if err != nil {
		t.Fatalf("randomFromAlphabet: %v", err)
	}
	if len(code) != 6 {
		t.Fatalf("code len = %d, want 6", len(code))
	}
	if got := domain.NormalizeUserCode("ab-c 123"); got != "ABC123" {
		t.Fatalf("NormalizeUserCode = %q, want ABC123", got)
	}
}
