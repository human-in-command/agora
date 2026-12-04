package grammar

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"unicode"
	"unicode/utf8"

	"agora/connector/internal/pyjson"
)

// pyRepr returns Python's `repr(s)` for a string: the usage messages quote
// it (`(got 'abc')`), the same bytes are needed.
func pyRepr(s string) string {
	quote := byte('\'')
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			// A Python string is already decoded: this case only comes from
			// a non-UTF-8 argv (Python would have it in surrogateescape:
			// \udcXX).
			fmt.Fprintf(&b, "\\udc%02x", s[i])
			i++
			continue
		}
		i += n
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == rune(quote):
			b.WriteByte('\\')
			b.WriteByte(quote)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case pyPrintable(r):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, "\\x%02x", r)
		case r < 0x10000:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			fmt.Fprintf(&b, "\\U%08x", r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// pyPrintable follows `str.isprintable()`: no control, no separator other
// than the ASCII space, no format, no unassigned, no private.
func pyPrintable(r rune) bool {
	if r == ' ' {
		return true
	}
	if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Cs, unicode.Co, unicode.Zl, unicode.Zp, unicode.Zs) {
		return false
	}
	return unicode.IsGraphic(r) || unicode.IsPrint(r)
}

// pyInt follows Python's `int(text)` in base 10: surrounding blanks,
// sign, underscores between digits. ASCII digits only (Python also accepts
// decimal digits of other scripts: an accepted deviation). Returns an int64,
// or a json.Number if the value overflows (Python has no limit).
func pyInt(text string) (any, bool) {
	t := strings.TrimFunc(text, pyjson.PySpace)
	sign := ""
	if t != "" && (t[0] == '+' || t[0] == '-') {
		if t[0] == '-' {
			sign = "-"
		}
		t = t[1:]
	}
	if t == "" {
		return nil, false
	}
	var digits strings.Builder
	previous := byte('_')
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c >= '0' && c <= '9':
			digits.WriteByte(c)
		case c == '_' && previous != '_' && i < len(t)-1:
		default:
			return nil, false
		}
		previous = c
	}
	var n big.Int
	if _, ok := n.SetString(sign+digits.String(), 10); !ok {
		return nil, false
	}
	if n.IsInt64() {
		return n.Int64(), true
	}
	return json.Number(n.String()), true
}

func stripPy(s string) string { return strings.TrimFunc(s, pyjson.PySpace) }

// negative: a negative number is a positional, not an option.
func negative(t string) bool {
	if len(t) < 2 || t[0] != '-' {
		return false
	}
	for _, r := range t[1:] {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// isNegative says whether an integer returned by pyInt is < 0.
func isNegative(v any) bool {
	switch x := v.(type) {
	case int64:
		return x < 0
	case json.Number:
		return strings.HasPrefix(string(x), "-")
	}
	return false
}

// pyLen is Python's `len(s)`: code points.
func pyLen(s string) int { return utf8.RuneCountInString(s) }

// pyPrefix is Python's `s[:n]`, in code points.
func pyPrefix(s string, n int) string {
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}
