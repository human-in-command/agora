package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"agora/server/internal/domain"
)

// IsLegacyAgoraConnector reports whether the HTTP request comes from a
// pre-0.4.0 connector binary (whose User-Agent always starts with
// "agora-connecteur/"). Odea 0.4.0+ connectors send "odea-connector/".
func IsLegacyAgoraConnector(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.HasPrefix(r.Header.Get("User-Agent"), "agora-connecteur/")
}

// legacyCLIMiddleware marks responses for pre-0.4.0 connectors so WriteJSON
// adapts `odea <verb>` CLI invocations back to `agora <verb>` in server-generated
// JSON fields without buffering binary downloads or streams. Modern connectors
// and browsers bypass the wrapper completely.
func legacyCLIMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsLegacyAgoraConnector(r) ||
			strings.HasPrefix(r.URL.Path, "/api/v3/onboarding/") ||
			strings.HasPrefix(r.URL.Path, "/v2/onboarding/") {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(&legacyCLIWriter{ResponseWriter: w}, r)
	})
}

type legacyCLIWriter struct {
	http.ResponseWriter
}

// Unwrap allows http.ResponseController and middleware inspection to reach the
// underlying http.ResponseWriter.
func (w *legacyCLIWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func isLegacyCLIWriter(w http.ResponseWriter) bool {
	for w != nil {
		if _, ok := w.(*legacyCLIWriter); ok {
			return true
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		w = u.Unwrap()
	}
	return false
}

func adaptLegacyJSONPayload(payload any) any {
	raw, err := json.Marshal(payload)
	if err != nil {
		return payload
	}
	if adapted, changed := domain.AdaptLegacyCLIJSON(raw); changed {
		return json.RawMessage(adapted)
	}
	return payload
}
