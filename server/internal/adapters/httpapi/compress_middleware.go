package httpapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// compressMinBytes: below this size gzip gains nothing, the response leaves as it is.
const compressMinBytes = 1024

// compressibleTypes are the media types that gzip makes lighter. Images, fonts, archives
// and event streams are not listed and leave untouched.
var compressibleTypes = map[string]bool{
	"application/javascript":    true,
	"application/json":          true,
	"application/manifest+json": true,
	"image/svg+xml":             true,
	"text/css":                  true,
	"text/html":                 true,
	"text/javascript":           true,
	"text/plain":                true,
}

var gzipWriters = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return w
}}

// compressMiddleware gzips the pages, scripts, styles and interface JSON for a client that
// accepts it. A response that carries a secret (no-store), a partial content or an encoding
// of its own is never touched.
func compressMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !compressibleRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		if !acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		cw := &compressWriter{ResponseWriter: w}
		next.ServeHTTP(cw, r)
		// Not deferred: after a panic, what was not sent yet is dropped and the
		// recovery middleware answers on the bare writer.
		cw.finish()
	})
}

// compressibleRequest keeps the pages, the static files and the interface API, without the
// sign-in routes. The agents' API keeps its exact bytes.
func compressibleRequest(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get("Range") != "" || r.Header.Get("Upgrade") != "" {
		return false
	}
	p := r.URL.Path
	if p == "/api/v3/ui/login" || p == "/api/v3/ui/session" {
		return false
	}
	return !strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/api/v3/ui/")
}

// acceptsGzip reads an Accept-Encoding header: gzip, or "*" when gzip is not named, with a
// weight above zero.
func acceptsGzip(header string) bool {
	star := false
	for _, part := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(part, ";")
		accepted := true
		if k, v, ok := strings.Cut(params, "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
			q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			accepted = err == nil && q > 0
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "gzip":
			return accepted
		case "*":
			star = accepted
		}
	}
	return star
}

// compressWriter holds the status and the first bytes until it knows whether to compress;
// the header leaves only then, with the right Content-Encoding and Content-Length.
type compressWriter struct {
	http.ResponseWriter
	status  int
	held    []byte
	decided bool
	out     io.Writer    // where the bytes go once decided
	gz      *gzip.Writer // nil once decided: the response leaves as it is
}

func (c *compressWriter) WriteHeader(code int) {
	if c.decided || (code >= 100 && code < 200) {
		c.ResponseWriter.WriteHeader(code)
		return
	}
	if c.status != 0 {
		return // a second call, ignored as net/http does
	}
	c.status = code
	if !c.compressible() {
		_ = c.decide(false) // nothing is held yet, so nothing can fail
	}
}

func (c *compressWriter) Write(p []byte) (int, error) {
	if !c.decided && c.status == 0 {
		c.WriteHeader(http.StatusOK)
	}
	if !c.decided {
		c.held = append(c.held, p...)
		if len(c.held) < compressMinBytes {
			return len(p), nil
		}
		return len(p), c.decide(true)
	}
	return c.out.Write(p)
}

// compressible says whether the status and headers set by the handler allow compressing. A
// response without a type is left to net/http, which finds it from the plain bytes.
func (c *compressWriter) compressible() bool {
	h := c.Header()
	mediaType, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	return c.status != http.StatusNoContent && c.status != http.StatusNotModified && c.status != http.StatusPartialContent &&
		compressibleTypes[strings.ToLower(strings.TrimSpace(mediaType))] &&
		h.Get("Content-Encoding") == "" && h.Get("Content-Disposition") == "" &&
		!strings.Contains(strings.ToLower(h.Get("Cache-Control")), "no-store")
}

// decide sends the header, compressed or not, then what was held.
func (c *compressWriter) decide(compress bool) error {
	c.decided = true
	c.out = c.ResponseWriter
	if compress {
		h := c.Header()
		h.Set("Content-Encoding", "gzip")
		h.Del("Content-Length")
		h.Del("Accept-Ranges")
		if tag := h.Get("ETag"); tag != "" && !strings.HasPrefix(tag, "W/") {
			h.Set("ETag", "W/"+tag) // the bytes differ from the plain response
		}
		c.gz = gzipWriters.Get().(*gzip.Writer)
		c.gz.Reset(c.ResponseWriter)
		c.out = c.gz
	}
	c.ResponseWriter.WriteHeader(c.status)
	held := c.held
	c.held = nil
	if len(held) == 0 {
		return nil
	}
	_, err := c.out.Write(held)
	return err
}

// Flush sends at once what the handler wrote: a response flushed while still held is live,
// so it leaves uncompressed.
func (c *compressWriter) Flush() {
	if !c.decided {
		if c.status == 0 {
			c.status = http.StatusOK
		}
		_ = c.decide(false)
	}
	if c.gz != nil {
		_ = c.gz.Flush()
	}
	_ = http.NewResponseController(c.ResponseWriter).Flush()
}

// Unwrap gives http.ResponseController the deadlines of the connection.
func (c *compressWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// finish sends a response still held, which is short, or ends the compressed one.
func (c *compressWriter) finish() {
	if !c.decided && c.status != 0 {
		_ = c.decide(false)
	}
	if c.gz != nil {
		c.out = c.ResponseWriter
		_ = c.gz.Close()
		gzipWriters.Put(c.gz)
		c.gz = nil
	}
}
