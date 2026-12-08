package app

import (
	"testing"
	"time"

	"agora/server/internal/domain"
)

func TestPermissionWithdrawalState(t *testing.T) {
	cases := map[string]string{
		"":                   "cancelled",
		"withdrawn":          "cancelled",
		"Cancelled":          "cancelled",
		"expired":            "expired",
		" EXPIRED ":          "expired",
		"answered_elsewhere": "answered_elsewhere",
	}
	for in, want := range cases {
		got, ok := permissionWithdrawalState(in)
		if !ok || got != want {
			t.Errorf("reason %q: got (%q,%v), want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"bogus", "allowed", "denied", "answered-elsewhere"} {
		if _, ok := permissionWithdrawalState(bad); ok {
			t.Errorf("reason %q must be refused", bad)
		}
	}
}

func TestPermissionWaitCapIsTwentyFiveSeconds(t *testing.T) {
	if permissionWaitMax != 25*time.Second {
		t.Fatalf("permissionWaitMax = %s, want 25s", permissionWaitMax)
	}
}

func TestPermissionWaitThresholdDefaultAndOverride(t *testing.T) {
	s := &OrchestrationService{}
	if got := s.permissionWaitThresholdValue(); got != domain.PermissionWaitDefaultThreshold {
		t.Fatalf("default threshold = %s", got)
	}
	s.SetPermissionWaitThreshold(0)
	if got := s.permissionWaitThresholdValue(); got != 0 {
		t.Fatalf("zero threshold must be honoured, got %s", got)
	}
}

func TestApplyDeliverySecret(t *testing.T) {
	ring, err := domain.NewEphemeralSecretKeyRing("test-key")
	if err != nil {
		t.Fatal(err)
	}
	env, err := domain.SealSecret(ring, secretAAD(42), []byte("tok-123"))
	if err != nil {
		t.Fatal(err)
	}
	note := "ci token"
	s := &OrchestrationService{}
	s.SetSecretKeys(ring)

	it := domain.DeliveryItem{ThreadID: 42, AuthorName: "alice", Content: "[Secret entrusted]",
		Secret: &domain.DeliverySecret{SecretID: 1, Note: &note, HasPlaintext: true, Envelope: env}}
	s.applyDeliverySecret(&it)
	if it.Secret != nil {
		t.Fatal("the sealed payload must never leave the application layer")
	}
	if want := domain.SecretDeliveredBody("alice", &note, "tok-123"); it.Content != want {
		t.Fatalf("content = %q, want %q", it.Content, want)
	}

	erased := domain.DeliveryItem{ThreadID: 42, Content: "[Secret entrusted]", Secret: &domain.DeliverySecret{SecretID: 1}}
	s.applyDeliverySecret(&erased)
	if erased.Content != "[Secret entrusted]"+domain.SecretErasedSuffix {
		t.Fatalf("erased content = %q", erased.Content)
	}

	// A wrong thread (AAD mismatch) must keep the masked text.
	wrong := domain.DeliveryItem{ThreadID: 7, Content: "[Secret entrusted]",
		Secret: &domain.DeliverySecret{SecretID: 1, HasPlaintext: true, Envelope: env}}
	s.applyDeliverySecret(&wrong)
	if wrong.Content != "[Secret entrusted]" {
		t.Fatalf("AAD mismatch must not reveal anything: %q", wrong.Content)
	}

	plain := domain.DeliveryItem{ThreadID: 1, Content: "hello"}
	s.applyDeliverySecret(&plain)
	if plain.Content != "hello" {
		t.Fatal("non-secret messages must stay untouched")
	}
}
