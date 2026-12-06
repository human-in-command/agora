package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestSecretKeyRingAEADRoundTripAndRotation(t *testing.T) {
	t.Parallel()

	keyV1 := bytes.Repeat([]byte{0x11}, SecretKeySizeBytes)
	keyV2 := bytes.Repeat([]byte{0x22}, SecretKeySizeBytes)

	ring, err := NewSecretKeyRing("k-2026-01", keyV1)
	if err != nil {
		t.Fatalf("NewSecretKeyRing: %v", err)
	}

	aad := []byte("thread:42")
	plaintext := []byte("super-secret-api-token-value")

	envV1, err := SealSecret(ring, aad, plaintext)
	if err != nil {
		t.Fatalf("SealSecret v1: %v", err)
	}
	if envV1.KeyID != "k-2026-01" {
		t.Fatalf("KeyID = %q, want k-2026-01", envV1.KeyID)
	}
	if len(envV1.Nonce) != SecretNonceSizeBytes {
		t.Fatalf("nonce length = %d, want %d", len(envV1.Nonce), SecretNonceSizeBytes)
	}
	if bytes.Contains(envV1.Ciphertext, plaintext) {
		t.Fatal("ciphertext must not contain plaintext bytes")
	}

	// Rotate to v2 while retaining v1 for decryption.
	if err := ring.AddKey("k-2026-02", keyV2, true); err != nil {
		t.Fatalf("AddKey v2: %v", err)
	}
	if ring.ActiveKeyID != "k-2026-02" {
		t.Fatalf("ActiveKeyID = %q, want k-2026-02", ring.ActiveKeyID)
	}

	// Old envelope still decrypts after rotation.
	gotV1, err := OpenSecret(ring, aad, envV1)
	if err != nil {
		t.Fatalf("OpenSecret v1 after rotation: %v", err)
	}
	if !bytes.Equal(gotV1, plaintext) {
		t.Fatalf("decrypted v1 = %q, want %q", gotV1, plaintext)
	}

	// New encryptions use v2.
	envV2, err := SealSecret(ring, aad, plaintext)
	if err != nil {
		t.Fatalf("SealSecret v2: %v", err)
	}
	if envV2.KeyID != "k-2026-02" {
		t.Fatalf("envV2.KeyID = %q, want k-2026-02", envV2.KeyID)
	}
	gotV2, err := OpenSecret(ring, aad, envV2)
	if err != nil {
		t.Fatalf("OpenSecret v2: %v", err)
	}
	if !bytes.Equal(gotV2, plaintext) {
		t.Fatalf("decrypted v2 = %q, want %q", gotV2, plaintext)
	}

	// Wrong AAD fails authentication.
	if _, err := OpenSecret(ring, []byte("thread:99"), envV2); err == nil {
		t.Fatal("expected authentication error for mismatched AAD")
	}

	// Tampered ciphertext fails authentication.
	tampered := envV2
	tampered.Ciphertext = append([]byte(nil), envV2.Ciphertext...)
	tampered.Ciphertext[0] ^= 0xff
	if _, err := OpenSecret(ring, aad, tampered); err == nil {
		t.Fatal("expected authentication error for tampered ciphertext")
	}
}

func TestContentValidatorsAndNormalizers(t *testing.T) {
	t.Parallel()

	title, ref := ValidateDocumentTitle("  Architecture   Spec  ")
	if ref != nil || title != "Architecture Spec" {
		t.Fatalf("ValidateDocumentTitle = (%q, %v), want ('Architecture Spec', nil)", title, ref)
	}
	if _, ref := ValidateDocumentTitle("   "); ref == nil {
		t.Fatal("expected refusal for blank title")
	}

	if bt, ref := NormalizeBlockType("texte"); ref != nil || bt != "text" {
		t.Fatalf("NormalizeBlockType(texte) = (%q, %v), want (text, nil)", bt, ref)
	}
	if bt, ref := NormalizeBlockType("piece"); ref != nil || bt != "attachment" {
		t.Fatalf("NormalizeBlockType(piece) = (%q, %v), want (attachment, nil)", bt, ref)
	}
	if _, ref := NormalizeBlockType("unknown"); ref == nil {
		t.Fatal("expected refusal for unknown block type")
	}

	if ct := NormalizeAttachmentContentType("image/png; charset=binary"); ct != "image/png" {
		t.Fatalf("NormalizeAttachmentContentType = %q, want image/png", ct)
	}
	if ct := NormalizeAttachmentContentType("application/x-custom"); ct != "application/octet-stream" {
		t.Fatalf("NormalizeAttachmentContentType fallback = %q, want application/octet-stream", ct)
	}

	if code := NormalizeGatewayCode(" abcd-ef12 "); code != "ABCDEF12" {
		t.Fatalf("NormalizeGatewayCode = %q, want ABCDEF12", code)
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	gw := GatewayRecord{ExpiresAt: now.Add(time.Hour)}
	if st := gw.State(now); st != "to_activate" {
		t.Fatalf("gateway state = %q, want to_activate", st)
	}
	act := now.Add(-time.Minute)
	gw.ActivatedAt = &act
	if st := gw.State(now); st != "active" {
		t.Fatalf("gateway state = %q, want active", st)
	}
	if st := gw.State(now.Add(2 * time.Hour)); st != "expired" {
		t.Fatalf("gateway state = %q, want expired", st)
	}
}

func TestDefaultDeckChoicesAndLegacyUnmarshal(t *testing.T) {
	t.Parallel()

	defaults := DefaultDeckChoices()
	want := []DeckChoice{
		{Key: "kept", Label: "Garder", Resume: false},
		{Key: "to_redo", Label: "Reprendre", Resume: true},
		{Key: "discarded", Label: "Écarter", Resume: false},
	}
	if len(defaults) != len(want) {
		t.Fatalf("DefaultDeckChoices len = %d, want %d", len(defaults), len(want))
	}
	for i := range want {
		if defaults[i] != want[i] {
			t.Fatalf("DefaultDeckChoices[%d] = %+v, want %+v", i, defaults[i], want[i])
		}
	}

	rawLegacy := `[{"cle":"retenu","libelle":"Garder","reprise":false},{"cle":"a_refaire","libelle":"Reprendre","reprise":true},{"cle":"ecarte","libelle":"Écarter","reprise":false}]`
	var parsed []DeckChoice
	if err := json.Unmarshal([]byte(rawLegacy), &parsed); err != nil {
		t.Fatalf("unmarshal legacy choices: %v", err)
	}
	for i := range want {
		if parsed[i] != want[i] {
			t.Fatalf("legacy parsed[%d] = %+v, want %+v", i, parsed[i], want[i])
		}
	}
}

func TestValidateSectionContent(t *testing.T) {
	t.Parallel()

	valid := []string{
		"## Contexte\n\nAvant de trancher.",
		"Overview",
		"Title\n" + strings.Repeat("a", SectionDescriptionMaxLen),
		"## Plan\n\nCompare A | B inline without a table separator.",
	}
	for _, raw := range valid {
		if _, ref := ValidateSectionContent(raw); ref != nil {
			t.Fatalf("ValidateSectionContent(%q) refused unexpectedly: %v", raw, ref)
		}
	}

	for _, empty := range []string{"", "   \n  ", "###   \nBody"} {
		_, ref := ValidateSectionContent(empty)
		if ref == nil || ref.Status != 422 || ref.Code != apiv3.CodeInvalidField {
			t.Fatalf("ValidateSectionContent(%q) = %+v, want 422 invalid_field", empty, ref)
		}
	}

	tooLong := []string{
		"Title\n" + strings.Repeat("d", SectionDescriptionMaxLen+1),
		"## " + strings.Repeat("t", 200) + "\n\n" + strings.Repeat("d", 400),
		"## Metrics\n\n| Name | Value |\n| --- | --- |\n| CPU | 10% |",
		"## Metrics\n| A | B |\n|:---|---:|\n| 1 | 2 |",
	}
	for _, raw := range tooLong {
		_, ref := ValidateSectionContent(raw)
		if ref == nil || ref.Status != 422 || ref.Code != apiv3.CodeSectionTooLong {
			t.Fatalf("ValidateSectionContent(%q) = %+v, want 422 section_too_long", raw, ref)
		}
		if !strings.Contains(ref.Why, "400 characters, no tables") {
			t.Fatalf("ValidateSectionContent(%q) why = %q, expected guidance message", raw, ref.Why)
		}
	}
}
