package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agora/server/internal/adapters/httpapi"
)

func TestGatewayDocRoutesPublic(t *testing.T) {
	router := httpapi.NewRouter(httpapi.Dependencies{})

	requiredSnippets := []string{
		"/api/v3/gateway/activate",
		"/api/v3/gateway/me",
		"/api/v3/gateway/thread",
		"/api/v3/gateway/wait",
		"/api/v3/gateway/messages",
		"/api/v3/gateway/ask",
		"/api/v3/gateway/documents",
		"X-Agora-Passerelle",
		"author_handle",
		"gateway_permission_denied",
		"read_write",
		"read_only",
		"write_only",
		"read_ask",
		"8,760",
		"wait_s",
		"more_remaining",
		"history_scope",
		"read_up_to",
		"code_used",
		"token_revoked",
		"expired_token",
	}

	paths := []string{
		"/gateway/doc",
		"/gateway/doc.md",
		"/passerelle/doc",
		"/passerelle/doc.md",
	}

	for _, p := range paths {
		t.Run("GET_"+p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "https://agora.test"+p, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", p, rec.Code)
			}
			ct := rec.Header().Get("Content-Type")
			if !strings.HasPrefix(ct, "text/markdown") {
				t.Fatalf("GET %s Content-Type = %q, want text/markdown", p, ct)
			}
			body := rec.Body.String()
			if !strings.Contains(body, "https://agora.test") {
				t.Fatalf("GET %s missing interpolated base URL", p)
			}
			for _, needle := range requiredSnippets {
				if !strings.Contains(body, needle) {
					t.Fatalf("GET %s missing %q", p, needle)
				}
			}
			if strings.Contains(body, "/api/passerelle/") {
				t.Fatalf("GET %s unexpectedly contains legacy /api/passerelle/ path", p)
			}
		})

		t.Run("HEAD_"+p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodHead, "https://agora.test"+p, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("HEAD %s status = %d, want 200", p, rec.Code)
			}
			if rec.Body.Len() != 0 {
				t.Fatalf("HEAD %s returned non-empty body (%d bytes)", p, rec.Body.Len())
			}
		})
	}

	t.Run("HTMLNegotiation", func(t *testing.T) {
		for _, p := range []string{"/gateway/doc", "/passerelle/doc"} {
			req := httptest.NewRequest(http.MethodGet, "https://agora.test"+p, nil)
			req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s (HTML) status = %d, want 200", p, rec.Code)
			}
			ct := rec.Header().Get("Content-Type")
			if !strings.HasPrefix(ct, "text/html") {
				t.Fatalf("GET %s (HTML) Content-Type = %q, want text/html", p, ct)
			}
			body := rec.Body.String()
			if !strings.Contains(body, "/api/v3/gateway/activate") || !strings.Contains(body, "X-Agora-Passerelle") {
				t.Fatalf("GET %s (HTML) missing expected API documentation", p)
			}
			if strings.Contains(body, "/api/passerelle/") {
				t.Fatalf("GET %s (HTML) unexpectedly contains /api/passerelle/", p)
			}
		}

		// .md routes always serve Markdown even when Accept includes text/html.
		req := httptest.NewRequest(http.MethodGet, "https://agora.test/gateway/doc.md", nil)
		req.Header.Set("Accept", "text/html,*/*")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") {
			t.Fatalf("GET /gateway/doc.md Content-Type = %q, want text/markdown", rec.Header().Get("Content-Type"))
		}
	})
}
