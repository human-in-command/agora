package httpapi

import (
	"bufio"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// compressGet asks a real server, with the header left to the test: the recorder of
// httptest would hide a header sent too early.
func compressGet(t *testing.T, h http.Handler, method, path string, header map[string]string) (*http.Response, string) {
	t.Helper()
	srv := httptest.NewServer(compressMiddleware(h))
	defer srv.Close()
	req, err := http.NewRequest(method, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Transport: &http.Transport{DisableCompression: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body io.Reader = resp.Body
	if resp.Header.Get("Content-Encoding") == "gzip" {
		if body, err = gzip.NewReader(resp.Body); err != nil {
			t.Fatal(err)
		}
	}
	b, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read the body: %v", err)
	}
	return resp, string(b)
}

var gzipOK = map[string]string{"Accept-Encoding": "gzip, deflate, br"}

// chunks writes the body in pieces, as handlers do, with the given headers.
func chunks(body string, size, status int, header ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		if status != 0 {
			w.WriteHeader(status)
		}
		for rest := body; rest != ""; {
			n := min(size, len(rest))
			_, _ = io.WriteString(w, rest[:n])
			rest = rest[n:]
		}
	})
}

func TestCompressMiddlewareWhatIsCompressed(t *testing.T) {
	big := strings.Repeat("odea ", 4000)
	const ui = "/api/v3/ui/usage"
	js := []string{"Content-Type", "application/json", "Content-Length", strconv.Itoa(len(big))}
	cases := []struct {
		name, path string
		accept     string
		body       string
		status     int
		header     []string
		gz         bool
	}{
		{"interface JSON", ui, "gzip", big, 200, js, true},
		{"no explicit status", ui, "gzip", big, 0, js, true},
		{"an error is compressed too", ui, "gzip", big, 500, js, true},
		{"no type, left to net/http", "/", "gzip", "<!DOCTYPE html>" + big, 0, nil, false},
		{"any encoding", ui, "*", big, 200, js, true},
		{"gzip not accepted", ui, "br", big, 200, js, false},
		{"gzip refused by its weight", ui, "gzip;q=0, *", big, 200, js, false},
		{"gzip refused, spaced", ui, "br, gzip; q=0.0", big, 200, js, false},
		{"gzip with a low weight", ui, "gzip;q=0.1", big, 200, js, true},
		{"short", ui, "gzip", "{}", 200, []string{"Content-Type", "application/json"}, false},
		{"empty", ui, "gzip", "", 200, []string{"Content-Type", "application/json"}, false},
		{"secret", ui, "gzip", big, 200, append([]string{"Cache-Control", "private, no-store"}, js...), false},
		{"image", "/static/icons/a.png", "gzip", big, 200, []string{"Content-Type", "image/png"}, false},
		{"already encoded", ui, "gzip", big, 200, []string{"Content-Type", "text/css", "Content-Encoding", "br"}, false},
		{"download", ui, "gzip", big, 200, []string{"Content-Type", "text/plain", "Content-Disposition", "attachment"}, false},
		{"agents' API", "/api/v3/threads", "gzip", big, 200, js, false},
		{"sign-in", "/api/v3/ui/session", "gzip", big, 200, js, false},
	}
	for _, c := range cases {
		for _, size := range []int{7, 1024, 1 << 20} {
			resp, body := compressGet(t, chunks(c.body, size, c.status, c.header...), http.MethodGet, c.path, map[string]string{"Accept-Encoding": c.accept})
			want := c.status
			if want == 0 {
				want = 200
			}
			if resp.StatusCode != want {
				t.Errorf("%s: status %d, want %d", c.name, resp.StatusCode, want)
			}
			if body != c.body {
				t.Errorf("%s (pieces of %d): body of %d bytes, want %d", c.name, size, len(body), len(c.body))
			}
			if got := resp.Header.Get("Content-Encoding") == "gzip"; got != c.gz {
				t.Errorf("%s (pieces of %d): compressed = %v, want %v", c.name, size, got, c.gz)
			}
			if n := resp.Header.Get("Content-Length"); c.gz && n == strconv.Itoa(len(c.body)) {
				t.Errorf("%s: the length of the plain body is still announced", c.name)
			}
		}
	}
}

func TestCompressMiddlewareStaticFiles(t *testing.T) {
	dir := t.TempDir()
	script := strings.Repeat("const odea = 1;\n", 500)
	if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	files := http.StripPrefix("/static/", http.FileServer(http.Dir(dir)))
	const path = "/static/app.js"

	resp, body := compressGet(t, files, http.MethodGet, path, gzipOK)
	if resp.Header.Get("Content-Encoding") != "gzip" || body != script || resp.Header.Get("Vary") != "Accept-Encoding" {
		t.Fatalf("script: headers %v, body of %d bytes", resp.Header, len(body))
	}
	since := map[string]string{"Accept-Encoding": "gzip", "If-Modified-Since": resp.Header.Get("Last-Modified")}
	if resp, body = compressGet(t, files, http.MethodGet, path, since); resp.StatusCode != http.StatusNotModified || body != "" || resp.Header.Get("Content-Encoding") != "" {
		t.Errorf("revalidation: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, body = compressGet(t, files, http.MethodGet, path, map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-4"}); resp.StatusCode != http.StatusPartialContent || body != "const" {
		t.Errorf("range: %d %q", resp.StatusCode, body)
	}
	if resp, _ = compressGet(t, files, http.MethodHead, path, gzipOK); resp.StatusCode != 200 || resp.ContentLength != int64(len(script)) {
		t.Errorf("HEAD: %d, length %d", resp.StatusCode, resp.ContentLength)
	}
	if resp, body = compressGet(t, files, http.MethodGet, path, nil); resp.Header.Get("Vary") != "Accept-Encoding" || body != script {
		t.Errorf("without gzip: headers %v, body of %d bytes", resp.Header, len(body))
	}
}

func TestCompressMiddlewareWeakensTheETag(t *testing.T) {
	resp, _ := compressGet(t, chunks(strings.Repeat("a", 5000), 100, 200, "Content-Type", "text/css", "ETag", `"abc"`), http.MethodGet, "/", gzipOK)
	if got := resp.Header.Get("ETag"); got != `W/"abc"` {
		t.Errorf("ETag = %s", got)
	}
}

// Each event must arrive while the handler is still running.
func TestCompressMiddlewareKeepsEventsLive(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(compressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		if err := rc.SetWriteDeadline(time.Time{}); err != nil {
			t.Errorf("write deadline: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: one\n")
		if err := rc.Flush(); err != nil {
			t.Errorf("flush: %v", err)
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})))
	defer srv.Close()
	defer close(release)
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v3/ui/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "data: one\n" || resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("event = %q, %v, headers %v", line, err, resp.Header)
	}
}

func TestCompressMiddlewareLeavesAPanicToTheRecovery(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{")
		panic("boom")
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v3/ui/usage", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	func() {
		defer func() { _ = recover() }()
		compressMiddleware(h).ServeHTTP(rec, req)
	}()
	if rec.Body.Len() != 0 {
		t.Errorf("the held bytes left before the recovery: %q", rec.Body)
	}
}
