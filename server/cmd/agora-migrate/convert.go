package main

import (
	"encoding/json"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"
	"time"
)

// stripNUL removes NUL bytes which PostgreSQL TEXT and JSONB columns reject.
func stripNUL(s string) string {
	if !strings.ContainsRune(s, 0) {
		return s
	}
	return strings.ReplaceAll(s, "\x00", "")
}

func asString(v any) (string, bool) {
	if v == nil {
		return "", false
	}
	switch x := v.(type) {
	case string:
		return stripNUL(x), true
	case []byte:
		return stripNUL(string(x)), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	default:
		return stripNUL(fmt.Sprint(x)), true
	}
}

func asNullableString(v any) any {
	s, ok := asString(v)
	if !ok {
		return nil
	}
	return s
}

func asNonNullString(v any, fallback string) string {
	s, ok := asString(v)
	if !ok {
		return fallback
	}
	return s
}

func asInt64(v any) (int64, bool, error) {
	if v == nil {
		return 0, false, nil
	}
	switch x := v.(type) {
	case int64:
		return x, true, nil
	case int:
		return int64(x), true, nil
	case int32:
		return int64(x), true, nil
	case float64:
		return int64(x), true, nil
	case bool:
		if x {
			return 1, true, nil
		}
		return 0, true, nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false, nil
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, false, fmt.Errorf("parse int64 %q: %w", s, err)
		}
		return n, true, nil
	case []byte:
		return asInt64(string(x))
	default:
		return 0, false, fmt.Errorf("unsupported int64 type %T", v)
	}
}

func asInt32(v any) (int32, bool, error) {
	n, ok, err := asInt64(v)
	if err != nil || !ok {
		return 0, ok, err
	}
	if n < math.MinInt32 || n > math.MaxInt32 {
		return 0, false, fmt.Errorf("int32 overflow: %d", n)
	}
	return int32(n), true, nil
}

func asFloat64(v any) (float64, bool, error) {
	if v == nil {
		return 0, false, nil
	}
	switch x := v.(type) {
	case float64:
		return x, true, nil
	case int64:
		return float64(x), true, nil
	case int:
		return float64(x), true, nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false, fmt.Errorf("parse float64 %q: %w", s, err)
		}
		return f, true, nil
	case []byte:
		return asFloat64(string(x))
	default:
		return 0, false, fmt.Errorf("unsupported float64 type %T", v)
	}
}

func parseBool(v any) (bool, bool, error) {
	if v == nil {
		return false, false, nil
	}
	switch x := v.(type) {
	case bool:
		return x, true, nil
	case int64:
		return x != 0, true, nil
	case int:
		return x != 0, true, nil
	case float64:
		return x != 0, true, nil
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		if s == "" {
			return false, false, nil
		}
		switch s {
		case "1", "true", "t", "yes", "y", "on":
			return true, true, nil
		case "0", "false", "f", "no", "n", "off":
			return false, true, nil
		default:
			return false, false, fmt.Errorf("parse bool %q", x)
		}
	case []byte:
		return parseBool(string(x))
	default:
		return false, false, fmt.Errorf("unsupported bool type %T", v)
	}
}

var timestampLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05.999999999-07:00",
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04Z07:00",
	"2006-01-02 15:04Z07:00",
	"2006-01-02T15:04",
	"2006-01-02 15:04",
	"2006-01-02",
}

func parseTimestamp(v any) (time.Time, bool, error) {
	if v == nil {
		return time.Time{}, false, nil
	}
	switch x := v.(type) {
	case time.Time:
		return x.UTC(), true, nil
	case int64:
		return unixToTime(float64(x)), true, nil
	case float64:
		return unixToTime(x), true, nil
	case []byte:
		return parseTimestamp(string(x))
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return time.Time{}, false, nil
		}
		for _, layout := range timestampLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC(), true, nil
			}
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return unixToTime(f), true, nil
		}
		return time.Time{}, false, fmt.Errorf("parse timestamp %q", s)
	default:
		return time.Time{}, false, fmt.Errorf("unsupported timestamp type %T", v)
	}
}

func unixToTime(v float64) time.Time {
	// Treat values >= 1e12 as milliseconds since epoch.
	if math.Abs(v) >= 1e12 {
		sec := int64(v / 1000)
		nsec := int64(math.Round((v - float64(sec)*1000) * 1e6))
		return time.Unix(sec, nsec).UTC()
	}
	sec := int64(v)
	nsec := int64(math.Round((v - float64(sec)) * 1e9))
	return time.Unix(sec, nsec).UTC()
}

// parseJSONB converts a SQLite JSON TEXT value for a PostgreSQL JSONB column.
// If fallback is non-empty (NOT NULL JSONB columns), empty or invalid values
// fall back to fallback (e.g. "{}" or "[]").
func parseJSONB(v any, fallback string) any {
	if v == nil {
		if fallback != "" {
			return fallback
		}
		return nil
	}
	s, ok := asString(v)
	if !ok {
		if fallback != "" {
			return fallback
		}
		return nil
	}
	s = strings.TrimSpace(s)
	if s == "" {
		if fallback != "" {
			return fallback
		}
		return nil
	}
	if !json.Valid([]byte(s)) {
		if fallback != "" {
			return fallback
		}
		return nil
	}
	return s
}

func mapEnum(v any, mapping map[string]string, fallback string) any {
	s, ok := asString(v)
	if !ok || s == "" {
		if fallback != "" {
			return fallback
		}
		return nil
	}
	if mapped, found := mapping[s]; found {
		return mapped
	}
	return s
}

func normalizeEmail(raw any, login string) string {
	s, ok := asString(raw)
	if ok {
		s = strings.ToLower(strings.TrimSpace(s))
		if len(s) >= 3 && len(s) <= 254 && strings.IndexByte(s, '@') > 0 {
			return s
		}
	}
	l := strings.ToLower(strings.TrimSpace(login))
	if l == "" {
		l = "user"
	}
	return l + "@local.agora"
}

func formatAttachmentObjectKey(threadID, attID int64, name string) string {
	ext := strings.ToLower(path.Ext(name))
	if len(ext) > 12 || strings.ContainsAny(ext, "/\\ \x00") {
		ext = ""
	}
	return fmt.Sprintf("threads/%d/migrated-%d%s", threadID, attID, ext)
}
