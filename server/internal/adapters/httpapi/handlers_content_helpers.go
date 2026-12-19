package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func formatTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func emptyToNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func queryBool(r *http.Request, key string) bool {
	v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get(key)))
	return v == "1" || v == "true" || v == "yes"
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

// timeTextOrNil is the typed twin of formatTimePtr: the RFC 3339 text, or nil.
func timeTextOrNil(t *time.Time) *string {
	if t == nil {
		return nil
	}
	return ptrOf(t.UTC().Format(time.RFC3339Nano))
}

// textOrNil is the typed twin of emptyToNil: the text, or nil when it is empty.
func textOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
