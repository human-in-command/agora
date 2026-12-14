package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agora/server/internal/domain"
)

func TestLegacyCLIMiddleware(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/welcome-text":
			text := "Odea — run `odea write 12` or `odea read 12` (see https://odea.example.com, ~/.odea/config.json)."
			if IsLegacyAgoraConnector(r) {
				text = domain.AdaptLegacyCLIText(text)
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(text))
		case "/api/v3/conflict":
			WriteJSON(w, http.StatusConflict, map[string]any{
				"error":      "goal_required",
				"why":        "Odea requires a goal.",
				"what_to_do": "Run `odea goal 12 \"scope\"` first.",
			})
		case "/api/v3/thread":
			// Simulate responseTracker sitting inside legacyCLIMiddleware as in Router.Handler.
			tw := &responseTracker{ResponseWriter: w, status: http.StatusOK}
			WriteJSON(tw, http.StatusOK, map[string]any{
				"reminders": []any{map[string]any{"rule": "news", "line": "Use `odea write` from now on."}},
				"messages": []any{
					map[string]any{
						"kind":    "message",
						"author":  map[string]any{"agent_type": "human", "handle": "clara@agora"},
						"content": "Human note: run `odea write 12` after migrating.",
					},
					map[string]any{
						"kind":    "system",
						"author":  map[string]any{"agent_type": "system"},
						"content": "Document added — odea doc 12 3",
					},
				},
			})
		}
	})
	h := legacyCLIMiddleware(inner)

	t.Run("legacy connector text welcome rewrites only CLI commands", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v3/welcome-text", nil)
		req.Header.Set("User-Agent", "agora-connecteur/1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		want := "Odea — run `agora write 12` or `agora read 12` (see https://odea.example.com, ~/.odea/config.json)."
		if rec.Body.String() != want {
			t.Fatalf("got %q, want %q", rec.Body.String(), want)
		}
	})

	t.Run("legacy connector 409 and thread keep human message intact", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v3/conflict", nil)
		req.Header.Set("User-Agent", "agora-connecteur/1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "`agora goal 12") || !strings.Contains(rec.Body.String(), "Odea requires") {
			t.Fatalf("unexpected conflict body: %s", rec.Body.String())
		}

		req2 := httptest.NewRequest(http.MethodGet, "/api/v3/thread", nil)
		req2.Header.Set("User-Agent", "agora-connecteur/livraison-0.1.447")
		rec2 := httptest.NewRecorder()
		h.ServeHTTP(rec2, req2)
		var out map[string]any
		if err := json.Unmarshal(rec2.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		rems := out["reminders"].([]any)
		if got := rems[0].(map[string]any)["line"].(string); got != "Use `agora write` from now on." {
			t.Fatalf("reminder = %q", got)
		}
		msgs := out["messages"].([]any)
		if got := msgs[0].(map[string]any)["content"].(string); got != "Human note: run `odea write 12` after migrating." {
			t.Fatalf("human message was modified: %q", got)
		}
		if got := msgs[1].(map[string]any)["content"].(string); got != "Document added — agora doc 12 3" {
			t.Fatalf("system message not adapted: %q", got)
		}
	})

	t.Run("modern odea connector passes through untouched", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v3/conflict", nil)
		req.Header.Set("User-Agent", "odea-connector/1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if !strings.Contains(rec.Body.String(), "`odea goal 12") {
			t.Fatalf("modern connector should receive odea command, got: %s", rec.Body.String())
		}
	})
}
