// Writing: Dumps follows `json.dumps(..., ensure_ascii=False, indent=…)`
// byte for byte.
package pyjson

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Dumps: `json.dumps(v, ensure_ascii=False, indent=indent)`; indent < 0: no
// indentation (the Python's separators `, ` and `: `).
func Dumps(v any, indent int) string {
	var b strings.Builder
	write(&b, v, indent, 0)
	return b.String()
}

func write(b *strings.Builder, v any, indent, level int) {
	sep := ", "
	nl := func(n int) {
		if indent >= 0 {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat(" ", indent*n))
		}
	}
	if indent >= 0 {
		sep = ","
	}
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		WriteString(b, x)
	case json.Number:
		s := number(x)
		switch s {
		case "inf":
			s = "Infinity"
		case "-inf":
			s = "-Infinity"
		case "nan":
			s = "NaN"
		}
		b.WriteString(s)
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case int:
		b.WriteString(strconv.Itoa(x))
	case float64:
		b.WriteString(Float(x))
	case []string:
		l := make([]any, len(x))
		for i, s := range x {
			l[i] = s
		}
		write(b, l, indent, level)
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteString(sep)
			}
			nl(level + 1)
			write(b, e, indent, level+1)
		}
		nl(level)
		b.WriteByte(']')
	case *Object:
		if x == nil {
			b.WriteString("null")
			return
		}
		if x.Len() == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteString(sep)
			}
			nl(level + 1)
			WriteString(b, k)
			b.WriteString(": ")
			write(b, x.values[k], indent, level+1)
		}
		nl(level)
		b.WriteByte('}')
	case map[string]any:
		write(b, sorted(x), indent, level)
	case []map[string]any:
		l := make([]any, len(x))
		for i, m := range x {
			l[i] = m
		}
		write(b, l, indent, level)
	default:
		raw, err := json.Marshal(x)
		if err != nil {
			b.WriteString("null")
			return
		}
		w, err := Load(raw)
		if err != nil {
			b.WriteString("null")
			return
		}
		write(b, w, indent, level)
	}
}

// WriteString: a JSON string as `json.dumps(ensure_ascii=False)`: only `"`, `\`
// and controls < 0x20 are escaped.
func WriteString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// Thousands: the Python's `f"{n:,}"` for an integer.
func Thousands(v any) string {
	s := Str(v)
	if _, ok := Int(v); !ok {
		if n, ok := v.(json.Number); !ok || !IsInt(n) {
			// a float: `f"{x:,}"` keeps the decimal part
			if f, ok := Number(v); ok {
				ent, dec, _ := strings.Cut(Float(f), ".")
				return milliers(ent) + "." + dec
			}
			return s
		}
	}
	return milliers(s)
}

func milliers(s string) string {
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return sign + b.String()
}

// DumpsAscii: the Python's `json.dumps(v)`, `ensure_ascii` by default: like
// Dumps(v, -1), then every character outside printable ASCII (and DEL) as
// lowercase `\uXXXX`, a surrogate pair beyond the basic plane. Dumps'
// escapes are already ASCII: nothing else changes.
func DumpsAscii(v any) string {
	s := Dumps(v, -1)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x7f:
			b.WriteRune(r)
		case r > 0xffff:
			r -= 0x10000
			fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}
