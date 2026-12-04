package installation

// The installation code as it arrives: pasted from the interface, it can
// drag a leftover of the terminal (in a beta test: `YMF8-KRET~`, the end of
// a bracketed paste, `ESC[201~`). The client cleans what surrounds the code,
// and refuses what remains malformed while naming the character — rather
// than sending the server a code it can only call "unknown".

import (
	"fmt"
	"strings"
	"unicode"
)

// CodeAlphabet: the alphabet of installation codes (`ALPHABET` of the
// server, domain/installation.py): unambiguous digits and capitals.
const CodeAlphabet = "23456789ABCDEFGHJKMNPQRSTVWXYZ"

// CodeLength: 8 characters, shown as `K7QM-2XPA`.
const CodeLength = 8

// CleanCode: the code as shown (`K7QM-2XPA`), or an error "code mal formé
// : …". Removes the terminal's paste sequences and everything that is
// neither letter nor digit at both ends; inside, dash, spaces and case are
// indifferent.
func CleanCode(raw string) (string, error) {
	s := strings.NewReplacer("\x1b[200~", "", "\x1b[201~", "").Replace(raw)
	s = strings.TrimFunc(s, func(r rune) bool { return r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r)) })
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if r == '-' || unicode.IsSpace(r) {
			continue
		}
		if !strings.ContainsRune(CodeAlphabet, r) {
			return "", fmt.Errorf("malformed code: character %q (valid characters: %s, e.g. K7QM-2XPA)", string(r), "digits 2-9 and uppercase letters without O, I, L or U")
		}
		b.WriteRune(r)
	}
	code := b.String()
	switch {
	case code == "":
		return "", fmt.Errorf("malformed code: empty (expected 8 characters, e.g. K7QM-2XPA)")
	case len(code) != CodeLength:
		return "", fmt.Errorf("malformed code: %d characters instead of %d (e.g. K7QM-2XPA)", len(code), CodeLength)
	}
	return code[:4] + "-" + code[4:], nil
}
