// Python semantics: the isinstance tests (Obj, List, Int, Number), the
// truth of a value (Truthy, like `bool(v)`), equality (Equal), and the
// str()/repr() renderings.
package pyjson

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Obj: the value if it is an object, otherwise nil.
func Obj(v any) *Object { o, _ := v.(*Object); return o }

// List: the value if it is a list, otherwise nil.
func List(v any) []any { l, _ := v.([]any); return l }

// Int: the value if it is a JSON integer (isinstance(v, int) without
// bool).
func Int(v any) (int64, bool) {
	switch x := v.(type) {
	case json.Number:
		if IsInt(x) {
			n, err := strconv.ParseInt(string(x), 10, 64)
			return n, err == nil
		}
	case int64:
		return x, true
	case int:
		return int64(x), true
	}
	return 0, false
}

// IntValue: like Int, narrowed to platform int with explicit bounds checking.
func IntValue(v any) (int, bool) {
	switch x := v.(type) {
	case json.Number:
		if IsInt(x) {
			n, err := strconv.Atoi(string(x))
			return n, err == nil
		}
	case int64:
		if x < math.MinInt || x > math.MaxInt {
			return 0, false
		}
		return int(x), true
	case int:
		return x, true
	}
	return 0, false
}

// IsInt: a JSON number without decimal part or exponent (Python int).
func IsInt(n json.Number) bool { return !strings.ContainsAny(string(n), ".eE") }

// Number: the numeric value (Python int or float, not bool).
func Number(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// Or: the Python's `a or b`.
func Or(a, b any) any {
	if Truthy(a) {
		return a
	}
	return b
}

// Truthy: the Python's `bool(v)`.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case int64:
		return x != 0
	case int:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	case *Object:
		return x.Len() > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// Equal: the Python's `a == b`, on simple JSON values (numbers compared by
// value, 1 == 1.0; True == 1 too, as in Python).
func Equal(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if sa, ok := a.(string); ok {
		sb, ok := b.(string)
		return ok && sa == sb
	}
	if _, ok := b.(string); ok {
		return false
	}
	na, oka := numberOrBool(a)
	nb, okb := numberOrBool(b)
	if oka && okb {
		return na.Cmp(nb) == 0
	}
	return Dumps(a, -1) == Dumps(b, -1)
}

func numberOrBool(v any) (*big.Float, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return big.NewFloat(1), true
		}
		return big.NewFloat(0), true
	case json.Number:
		f, _, err := big.ParseFloat(string(x), 10, 200, big.ToNearestEven)
		return f, err == nil
	case int64:
		return new(big.Float).SetInt64(x), true
	case int:
		return new(big.Float).SetInt64(int64(x)), true
	case float64:
		return big.NewFloat(x), true
	}
	return nil, false
}

// Str: the Python's `str(v)` (a text as is; None, True; numbers; lists and
// objects by repr).
func Str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return Repr(v)
}

// Repr: the Python's `repr(v)`.
func Repr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		return ReprString(x)
	case json.Number:
		return number(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case float64:
		return Float(x)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = Repr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []string:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = ReprString(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *Object:
		if x == nil {
			return "None"
		}
		parts := make([]string, 0, x.Len())
		for _, k := range x.keys {
			parts = append(parts, ReprString(k)+": "+Repr(x.values[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case map[string]any:
		return Repr(sorted(x))
	}
	return fmt.Sprint(v)
}

func sorted(m map[string]any) *Object {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	o := New()
	for _, k := range keys {
		o.Set(k, m[k])
	}
	return o
}

// number: a json.Number as Python reads then renders it (exact int, or float
// by repr).
func number(n json.Number) string {
	if IsInt(n) {
		var b big.Int
		if _, ok := b.SetString(string(n), 10); ok {
			return b.String()
		}
		return string(n)
	}
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil {
		if math.IsInf(f, 0) {
			if f > 0 {
				return "inf"
			}
			return "-inf"
		}
		return string(n)
	}
	return Float(f)
}

// Float: the Python's `repr(float)` (the shortest that reads back;
// scientific notation outside 1e-4 ≤ |x| < 1e16).
func Float(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case f == 0:
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	e := strconv.FormatFloat(f, 'e', -1, 64)
	i := strings.IndexByte(e, 'e')
	exp, _ := strconv.Atoi(e[i+1:])
	if exp >= -4 && exp < 16 {
		s := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.ContainsAny(s, ".") {
			s += ".0"
		}
		return s
	}
	return e
}

// ReprString: the Python's `repr(str)`.
func ReprString(s string) string {
	quote := byte('\'')
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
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
		case printable(r):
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

func printable(r rune) bool {
	if r == ' ' {
		return true
	}
	if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Cs, unicode.Co, unicode.Zl, unicode.Zp, unicode.Zs) {
		return false
	}
	return unicode.IsGraphic(r) || unicode.IsPrint(r)
}

// PySpace: a blank in the Python sense (`str.isspace`), plus the ASCII
// file/group/record/unit separators (0x1c-0x1f, which Python also counts as
// blanks) — a shared utility (there were 4 identical copies: tools/claude,
// gestes, tools/zcode, grammaire).
func PySpace(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) }
