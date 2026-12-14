package httpapi

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"

	"agora/server/internal/domain"
)

const legacyCLIMaxBufferBytes = 8 << 20

// IsLegacyAgoraConnector reports whether the HTTP request comes from a
// pre-0.4.0 connector binary (whose User-Agent always starts with
// "agora-connecteur/"). Odea 0.4.0+ connectors send "odea-connector/".
func IsLegacyAgoraConnector(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.HasPrefix(r.Header.Get("User-Agent"), "agora-connecteur/")
}

// legacyCLIMiddleware adapts `odea <verb>` CLI invocations back to
// `agora <verb>` in server-generated JSON and plain-text responses for
// workstations still running a pre-0.4.0 connector during machine-by-machine
// cutover. Modern connectors and browsers bypass buffering completely.
func legacyCLIMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsLegacyAgoraConnector(r) ||
			strings.HasPrefix(r.URL.Path, "/api/v3/onboarding/") ||
			strings.HasPrefix(r.URL.Path, "/v2/onboarding/") {
			next.ServeHTTP(w, r)
			return
		}
		buf := &legacyCLIResponseWriter{
			dst:    w,
			header: make(http.Header),
		}
		next.ServeHTTP(buf, r)
		buf.flush()
	})
}

type legacyCLIResponseWriter struct {
	dst         http.ResponseWriter
	header      http.Header
	status      int
	passthrough bool
	buf         bytes.Buffer
}

func (w *legacyCLIResponseWriter) Header() http.Header {
	if w.passthrough {
		return w.dst.Header()
	}
	return w.header
}

func (w *legacyCLIResponseWriter) WriteHeader(code int) {
	if w.passthrough {
		w.dst.WriteHeader(code)
		return
	}
	if w.status == 0 {
		w.status = code
	}
	ct := strings.ToLower(w.header.Get("Content-Type"))
	if ct != "" && !strings.HasPrefix(ct, "application/json") && !strings.HasPrefix(ct, "text/plain") {
		w.switchToPassthrough()
	}
}

func (w *legacyCLIResponseWriter) Write(p []byte) (int, error) {
	if w.passthrough {
		return w.dst.Write(p)
	}
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
		if w.passthrough {
			return w.dst.Write(p)
		}
	}
	if w.buf.Len()+len(p) > legacyCLIMaxBufferBytes {
		w.switchToPassthrough()
		return w.dst.Write(p)
	}
	return w.buf.Write(p)
}

func (w *legacyCLIResponseWriter) switchToPassthrough() {
	if w.passthrough {
		return
	}
	w.passthrough = true
	copyHeaders(w.dst.Header(), w.header)
	code := w.status
	if code == 0 {
		code = http.StatusOK
	}
	w.dst.WriteHeader(code)
	if w.buf.Len() > 0 {
		_, _ = w.dst.Write(w.buf.Bytes())
		w.buf.Reset()
	}
}

func (w *legacyCLIResponseWriter) flush() {
	if w.passthrough {
		return
	}
	body := w.buf.Bytes()
	ct := strings.ToLower(w.header.Get("Content-Type"))
	switch {
	case strings.HasPrefix(ct, "application/json"):
		if adapted, changed := domain.AdaptLegacyCLIJSON(body); changed {
			body = adapted
		}
	case strings.HasPrefix(ct, "text/plain"):
		if adapted := domain.AdaptLegacyCLIText(string(body)); adapted != string(body) {
			body = []byte(adapted)
		}
	}
	copyHeaders(w.dst.Header(), w.header)
	if w.dst.Header().Get("Content-Length") != "" {
		w.dst.Header().Set("Content-Length", strconv.Itoa(len(body)))
	}
	code := w.status
	if code == 0 {
		code = http.StatusOK
	}
	w.dst.WriteHeader(code)
	if len(body) > 0 {
		_, _ = w.dst.Write(body)
	}
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		dst[k] = append([]string(nil), vals...)
	}
}

// Unwrap allows http.ResponseController (e.g. SetWriteDeadline on long-poll)
// to reach the underlying http.ResponseWriter.
func (w *legacyCLIResponseWriter) Unwrap() http.ResponseWriter {
	return w.dst
}
