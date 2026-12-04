package shim

// The `shlex`-like tokenizer (extracted from bash.go, generic — neither Bash
// nor Agora — and already delimited by its own section comment).
// `AgoraInvocations` (invocations.go) uses it to cut a command line into
// words.

import (
	"errors"
	"strings"
)

// ErrShlex: unclosed quote or escape (`ValueError`).
var ErrShlex = errors.New("shlex")

const (
	punctuation = "();<>|&"
	blanks      = " \t\r\n"
	quotes      = `'"`
)

// Shlex follows `list(shlex.shlex(texte, posix=True,
// punctuation_chars=True))` with `whitespace_split = True` and `commenters =
// ""`.
func Shlex(text string) ([]string, error) {
	r := []rune(text)
	pos := 0
	var pushed []rune // _pushback_chars (a stack)
	read := func() (rune, bool) {
		if n := len(pushed); n > 0 {
			c := pushed[n-1]
			pushed = pushed[:n-1]
			return c, true
		}
		if pos >= len(r) {
			return 0, false
		}
		c := r[pos]
		pos++
		return c, true
	}
	inS := func(c rune, s string) bool { return strings.ContainsRune(s, c) }
	var tokens []string
	currentState := ' '
	done := false
	for !done {
		quoted := false
		escapedstate := 'a'
		var tok strings.Builder
		aTok := false // non-empty token (Python: `self.token` is true)
		emit := false
		for !emit {
			c, ok := read()
			switch {
			case currentState == 0: // end
				emit = true
			case currentState == ' ':
				switch {
				case !ok:
					currentState = 0
					emit = true
				case inS(c, blanks):
					if aTok || quoted {
						emit = true
					}
				case c == '\\':
					escapedstate = 'a'
					currentState = '\\'
				case inS(c, punctuation):
					tok.WriteRune(c)
					aTok = true
					currentState = 'c'
				case inS(c, quotes):
					currentState = c
				default: // word (whitespace_split: everything else)
					tok.WriteRune(c)
					aTok = true
					currentState = 'a'
				}
			case currentState == '\'' || currentState == '"':
				quoted = true
				switch {
				case !ok:
					return nil, ErrShlex
				case c == currentState:
					currentState = 'a'
				case c == '\\' && currentState == '"':
					escapedstate = currentState
					currentState = '\\'
				default:
					tok.WriteRune(c)
					aTok = true
				}
			case currentState == '\\':
				if !ok {
					return nil, ErrShlex
				}
				if (escapedstate == '\'' || escapedstate == '"') && c != currentState && c != escapedstate {
					tok.WriteRune(currentState)
				}
				tok.WriteRune(c)
				aTok = true
				currentState = escapedstate
			case currentState == 'a' || currentState == 'c':
				switch {
				case !ok:
					currentState = 0
					emit = true
				case inS(c, blanks):
					currentState = ' '
					if aTok || quoted {
						emit = true
					}
				case currentState == 'c':
					if inS(c, punctuation) {
						tok.WriteRune(c)
						aTok = true
					} else {
						pushed = append(pushed, c)
						currentState = ' '
						emit = true
					}
				case inS(c, quotes):
					currentState = c
				case c == '\\':
					escapedstate = 'a'
					currentState = '\\'
				case !inS(c, punctuation):
					tok.WriteRune(c)
					aTok = true
				default:
					pushed = append(pushed, c)
					currentState = ' '
					if aTok || quoted {
						emit = true
					}
				}
			}
		}
		res := tok.String()
		if !quoted && res == "" {
			done = true // None: end of iteration
			continue
		}
		tokens = append(tokens, res)
	}
	return tokens, nil
}
