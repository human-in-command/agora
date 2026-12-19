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
			req := httptest.NewRequest(http.MethodGet, "https://odea.test"+p, nil)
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
			if !strings.Contains(body, "https://odea.test") {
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
			req := httptest.NewRequest(http.MethodHead, "https://odea.test"+p, nil)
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
			req := httptest.NewRequest(http.MethodGet, "https://odea.test"+p, nil)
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
		req := httptest.NewRequest(http.MethodGet, "https://odea.test/gateway/doc.md", nil)
		req.Header.Set("Accept", "text/html,*/*")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") {
			t.Fatalf("GET /gateway/doc.md Content-Type = %q, want text/markdown", rec.Header().Get("Content-Type"))
		}
	})
}

func TestGatewayDocUsesPublicURLWhenConfigured(t *testing.T) {
	get := func(publicURL string) string {
		router := httpapi.NewRouter(httpapi.Dependencies{PublicURL: publicURL})
		req := httptest.NewRequest(http.MethodGet, "/gateway/doc.md", nil)
		req.Host = "192.0.2.10:7820"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		return rec.Body.String()
	}

	if body := get("https://odea.example.com"); !strings.Contains(body, "https://odea.example.com/api/v3/gateway/activate") || strings.Contains(body, "192.0.2.10") {
		t.Fatalf("guide must use the public address everywhere, got:\n%s", body)
	}
	if body := get(""); !strings.Contains(body, "http://192.0.2.10:7820/api/v3/gateway/activate") {
		t.Fatalf("guide must use the request address without a public address, got:\n%s", body)
	}
}

func TestGatewayDocIgnoresForgedForwardingHeadersWithPublicURL(t *testing.T) {
	router := httpapi.NewRouter(httpapi.Dependencies{PublicURL: "https://odea.example.com"})
	for _, target := range []string{"/gateway/doc.md", "/gateway/doc"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = "forged.example.net:9"
		req.Header.Set("X-Forwarded-Proto", "http")
		req.Header.Set("X-Forwarded-Host", "forged.example.net")
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || strings.Contains(body, "forged.example.net") || !strings.Contains(body, "https://odea.example.com") {
			t.Fatalf("%s: status %d, forged address leaked or public address missing:\n%s", target, rec.Code, body)
		}
	}
}
