package domain

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Encrypted secrets: key ring, AEAD sealing and record metadata.

// SecretEnvelope holds an AES-256-GCM encrypted payload and its key identifier.
type SecretEnvelope struct {
	Ciphertext []byte
	Nonce      []byte
	KeyID      string
}

// SecretRecord holds durable metadata for an entrusted secret.
type SecretRecord struct {
	ID             int64
	MessageID      int64
	ThreadID       int64
	Note           *string
	EntrustedBy    int64
	EntrustedAt    time.Time
	ExpiresAt      time.Time
	RecipientCount int
	ReceivedCount  int
	ErasedAt       *time.Time
	ErasedReason   *string
	ForHuman       bool
	AuthorAgent    *int64
	AuthorSession  *int64
	ConsumedAt     *time.Time
	ConsumedBy     *int64
	DestroyedAt    *time.Time
	DestroyedBy    *int64
}

// HumanSecretMeta holds non-sensitive metadata for an Agent-to-Human secret.
type HumanSecretMeta struct {
	ID           int64
	ThreadID     int64
	Label        string
	AuthorHandle string
	AuthorRole   *string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	Status       string
	ConsumedAt   *time.Time
	DestroyedAt  *time.Time
}

// HumanSecretStatus computes the lifecycle status of an Agent-to-Human secret.
func HumanSecretStatus(consumedAt, destroyedAt, erasedAt *time.Time, erasedReason *string, expiresAt, now time.Time) string {
	if destroyedAt != nil {
		return "destroyed"
	}
	if consumedAt != nil {
		return "consumed"
	}
	if !expiresAt.After(now) {
		return "expired"
	}
	if erasedAt != nil {
		if erasedReason != nil && *erasedReason == "timeout" {
			return "expired"
		}
		if erasedReason != nil && *erasedReason == "delivered" {
			return "consumed"
		}
		return "destroyed"
	}
	return "available"
}

// SecretKeyRing manages rotatable 256-bit AEAD keys for encrypting secrets at rest.
type SecretKeyRing struct {
	ActiveKeyID string
	Keys        map[string][]byte
}

// NewSecretKeyRing builds a SecretKeyRing from an active key ID and raw 32-byte key.
func NewSecretKeyRing(keyID string, key []byte) (SecretKeyRing, error) {
	keyID = strings.TrimSpace(keyID)
	if len(keyID) == 0 || len(keyID) > 64 {
		return SecretKeyRing{}, fmt.Errorf("secret key id must be 1..64 characters: %w", ErrInvalidInput)
	}
	if len(key) != SecretKeySizeBytes {
		return SecretKeyRing{}, fmt.Errorf("secret key must be %d bytes, got %d: %w", SecretKeySizeBytes, len(key), ErrInvalidInput)
	}
	cp := make([]byte, SecretKeySizeBytes)
	copy(cp, key)
	return SecretKeyRing{
		ActiveKeyID: keyID,
		Keys: map[string][]byte{
			keyID: cp,
		},
	}, nil
}

// NewSecretKeyRingFromHex parses a hex-encoded 32-byte key into a SecretKeyRing.
func NewSecretKeyRingFromHex(keyID, hexKey string) (SecretKeyRing, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil {
		return SecretKeyRing{}, fmt.Errorf("decode hex secret key: %w", ErrInvalidInput)
	}
	return NewSecretKeyRing(keyID, raw)
}

// NewEphemeralSecretKeyRing generates a fresh random 256-bit key ring.
func NewEphemeralSecretKeyRing(keyID string) (SecretKeyRing, error) {
	if strings.TrimSpace(keyID) == "" {
		keyID = "ephemeral-v1"
	}
	key := make([]byte, SecretKeySizeBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return SecretKeyRing{}, fmt.Errorf("generate ephemeral secret key: %w", err)
	}
	return NewSecretKeyRing(keyID, key)
}

// AddKey registers an additional key for decryption (supporting key rotation)
// and optionally promotes it as the active encryption key.
func (r *SecretKeyRing) AddKey(keyID string, key []byte, makeActive bool) error {
	keyID = strings.TrimSpace(keyID)
	if len(keyID) == 0 || len(keyID) > 64 {
		return fmt.Errorf("secret key id must be 1..64 characters: %w", ErrInvalidInput)
	}
	if len(key) != SecretKeySizeBytes {
		return fmt.Errorf("secret key must be %d bytes, got %d: %w", SecretKeySizeBytes, len(key), ErrInvalidInput)
	}
	if r.Keys == nil {
		r.Keys = make(map[string][]byte)
	}
	cp := make([]byte, SecretKeySizeBytes)
	copy(cp, key)
	r.Keys[keyID] = cp
	if makeActive || r.ActiveKeyID == "" {
		r.ActiveKeyID = keyID
	}
	return nil
}

// SealSecret encrypts plaintext with AES-256-GCM using the ring's active key
// and binds the ciphertext to the provided additional authenticated data (aad).
func SealSecret(ring SecretKeyRing, aad, plaintext []byte) (SecretEnvelope, error) {
	if len(plaintext) == 0 {
		return SecretEnvelope{}, InvalidInput(
			apiv3.CodeEmptySecret,
			"Secret payload cannot be empty.",
			"Provide a non-empty secret value.",
			apiv3.FieldProblem{Name: "secret", Problem: "must not be empty"},
		)
	}
	key, ok := ring.Keys[ring.ActiveKeyID]
	if !ok || len(key) != SecretKeySizeBytes {
		return SecretEnvelope{}, fmt.Errorf("active secret key %q is unavailable", ring.ActiveKeyID)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("init aes-gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return SecretEnvelope{}, fmt.Errorf("generate gcm nonce: %w", err)
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, aad)
	return SecretEnvelope{
		Ciphertext: ciphertext,
		Nonce:      nonce,
		KeyID:      ring.ActiveKeyID,
	}, nil
}

// OpenSecret decrypts and authenticates an AES-256-GCM SecretEnvelope using the
// key identified by env.KeyID and the expected aad.
func OpenSecret(ring SecretKeyRing, aad []byte, env SecretEnvelope) ([]byte, error) {
	key, ok := ring.Keys[env.KeyID]
	if !ok || len(key) != SecretKeySizeBytes {
		return nil, fmt.Errorf("unknown secret key id %q", env.KeyID)
	}
	if len(env.Nonce) != SecretNonceSizeBytes {
		return nil, errors.New("invalid secret nonce length")
	}
	if len(env.Ciphertext) < 16 {
		return nil, errors.New("invalid secret ciphertext length")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init aes-gcm: %w", err)
	}
	plain, err := gcm.Open(nil, env.Nonce, env.Ciphertext, aad)
	if err != nil {
		return nil, fmt.Errorf("decrypt secret envelope: %w", err)
	}
	return plain, nil
}
