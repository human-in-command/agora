package installation

import (
	"strings"
	"testing"
)

// The pasted code is cleaned on the client side; what remains malformed is
// refused while naming the character.
func TestCleanCode(t *testing.T) {
	good := map[string]string{
		"YMF8-KRET":          "YMF8-KRET",
		"YMF8-KRET~":         "YMF8-KRET", // beta test: leftover of the paste
		"ymf8-kret":          "YMF8-KRET",
		"  YMF8 KRET \n":     "YMF8-KRET",
		"YMF8KRET":           "YMF8-KRET",
		"YMF8-KRET\x1b[201~": "YMF8-KRET", // end of the bracketed paste
		"\x1b[200~YMF8-KRET": "YMF8-KRET",
		"'YMF8-KRET'":        "YMF8-KRET",
		"YMF8-KRET.":         "YMF8-KRET",
	}
	for raw, expected := range good {
		got, err := CleanCode(raw)
		if err != nil || got != expected {
			t.Errorf("NettoyerCode(%q) = %q, %v ; attendu %q", raw, got, err, expected)
		}
	}
	bad := map[string]string{
		"YMF8-K~RET": `"~"`,
		"YMF0-KRET":  `"0"`, // 0 is not in the alphabet (nor O)
		"YMF8-KRE":   "7 characters",
		"YMF8-KRETT": "9 characters",
		"":           "empty",
	}
	for raw, pattern := range bad {
		_, err := CleanCode(raw)
		if err == nil || !strings.Contains(err.Error(), "malformed code") || !strings.Contains(err.Error(), pattern) {
			t.Errorf("NettoyerCode(%q) : %v ; attendu « code mal formé » et %q", raw, err, pattern)
		}
	}
}
