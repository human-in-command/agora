package app

import (
	"testing"
)

func TestVerifyPersonalCode_GoAndPythonFormats(t *testing.T) {
	// Native Go scrypt format with NFC and whitespace normalization.
	hashed, err := hashPersonalCode("  caf\u00e9-pass-1234  ")
	if err != nil {
		t.Fatalf("hashPersonalCode: %v", err)
	}
	if !verifyPersonalCode("caf\u00e9-pass-1234", hashed) {
		t.Fatalf("expected NFC code to verify against Go hash")
	}
	if !verifyPersonalCode("cafe\u0301-pass-1234", hashed) {
		t.Fatalf("expected NFD equivalent code to verify against Go hash")
	}
	if verifyPersonalCode("wrong-pass-1234", hashed) {
		t.Fatalf("expected wrong code to fail verification")
	}

	// Real Python-generated scrypt payload (algo/hex/n=16384/r=8/p=1).
	pyStored := []byte(`{"algo":"scrypt","n":16384,"r":8,"p":1,"salt":"2b15f87bc76b6517818d66252db8f5a5","hash":"4b778d3af4bd7bd154ecc4288ee6d38d1ee6c0e67c1a546b2c778781f761fbdd"}`)
	if !verifyPersonalCode("caf\u00e9-secret-42", pyStored) {
		t.Fatalf("expected Python-migrated scrypt hash to verify with NFC code")
	}
	if !verifyPersonalCode("  cafe\u0301-secret-42  ", pyStored) {
		t.Fatalf("expected Python-migrated scrypt hash to verify with NFD + padded code")
	}
	if verifyPersonalCode("caf\u00e9-secret-99", pyStored) {
		t.Fatalf("expected wrong code to fail against Python-migrated hash")
	}

	// Reject malformed or unsafe parameters.
	badPayloads := [][]byte{
		[]byte(`{"algo":"scrypt","n":15,"r":8,"p":1,"salt":"00","hash":"00"}`),
		[]byte(`{"algo":"scrypt","n":16384,"r":8,"p":1,"salt":"not-hex","hash":"4b778d3af4bd7bd154ecc4288ee6d38d1ee6c0e67c1a546b2c778781f761fbdd"}`),
		[]byte(`{"algo":"pbkdf2","n":16384,"r":8,"p":1,"salt":"2b15f87bc76b6517818d66252db8f5a5","hash":"4b778d3af4bd7bd154ecc4288ee6d38d1ee6c0e67c1a546b2c778781f761fbdd"}`),
	}
	for i, raw := range badPayloads {
		if verifyPersonalCode("caf\u00e9-secret-42", raw) {
			t.Fatalf("case %d: expected malformed payload to be rejected", i)
		}
	}
}
