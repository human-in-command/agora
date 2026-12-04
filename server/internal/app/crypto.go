// Package app implements Agora application use cases (commands and queries).
// It depends only on domain, ports, and shared wire constants.
package app

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"golang.org/x/crypto/scrypt"
	"golang.org/x/text/unicode/norm"
)

const (
	scryptN      = 32768
	scryptR      = 8
	scryptP      = 1
	scryptKeyLen = 32
)

type storedCodeHash struct {
	Alg  string `json:"alg,omitempty"`
	Algo string `json:"algo,omitempty"`
	N    int    `json:"n,omitempty"`
	R    int    `json:"r,omitempty"`
	P    int    `json:"p,omitempty"`
	Salt string `json:"salt"`
	Hash string `json:"hash"`
}

func normalizePersonalCode(code string) string {
	return norm.NFC.String(strings.TrimSpace(code))
}

// SHA256Hex returns the lowercase hex-encoded SHA-256 digest of value.
func SHA256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random bytes: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func randomFromAlphabet(alphabet string, length int) (string, error) {
	max := big.NewInt(int64(len(alphabet)))
	out := make([]byte, length)
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("generate random code: %w", err)
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out), nil
}

func hashPersonalCode(code string) ([]byte, error) {
	normalized := normalizePersonalCode(code)
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}
	dk, err := scrypt.Key([]byte(normalized), salt, scryptN, scryptR, scryptP, scryptKeyLen)
	if err != nil {
		return nil, fmt.Errorf("derive scrypt key: %w", err)
	}
	payload := storedCodeHash{
		Alg:  "scrypt",
		Salt: base64.StdEncoding.EncodeToString(salt),
		Hash: base64.StdEncoding.EncodeToString(dk),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal code hash: %w", err)
	}
	return raw, nil
}

func verifyPersonalCode(code string, stored []byte) bool {
	var payload storedCodeHash
	if err := json.Unmarshal(stored, &payload); err != nil {
		return false
	}

	normalized := normalizePersonalCode(code)

	switch {
	case payload.Alg == "scrypt":
		salt, err := base64.StdEncoding.DecodeString(payload.Salt)
		if err != nil {
			return false
		}
		expected, err := base64.StdEncoding.DecodeString(payload.Hash)
		if err != nil || len(expected) == 0 {
			return false
		}
		dk, err := scrypt.Key([]byte(normalized), salt, scryptN, scryptR, scryptP, len(expected))
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(dk, expected) == 1

	case payload.Algo == "scrypt":
		// Legacy Python scrypt format: hex-encoded salt/hash with explicit n, r, p.
		n, r, p := payload.N, payload.R, payload.P
		if n < 1024 || n > 1<<20 || (n&(n-1)) != 0 || r < 1 || r > 64 || p < 1 || p > 16 {
			return false
		}
		salt, err := hex.DecodeString(payload.Salt)
		if err != nil || len(salt) == 0 {
			return false
		}
		expected, err := hex.DecodeString(payload.Hash)
		if err != nil || len(expected) < 16 || len(expected) > 128 {
			return false
		}
		dk, err := scrypt.Key([]byte(normalized), salt, n, r, p, len(expected))
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(dk, expected) == 1

	default:
		return false
	}
}

// HashPersonalCode hashes a human personal code using the canonical scrypt JSON format.
func HashPersonalCode(code string) ([]byte, error) {
	return hashPersonalCode(code)
}
