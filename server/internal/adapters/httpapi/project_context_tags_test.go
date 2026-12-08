package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"agora/server/db/migrations"
)

func TestProjectContextTagsMigrationEmbedded(t *testing.T) {
	t.Parallel()
	raw, err := fs.ReadFile(migrations.FS, "000020_project_context_tags.sql")
	if err != nil {
		t.Fatalf("read migration 000020: %v", err)
	}
	sql := string(raw)
	for _, want := range []string{
		"ADD COLUMN IF NOT EXISTS context_tags TEXT[] NOT NULL DEFAULT '{}'",
		"CHECK (context_tags <@ ARRAY['work', 'personal']::text[])",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("migration 000020 missing %q", want)
		}
	}
	if strings.Contains(strings.ToUpper(sql), "CONCURRENTLY") {
		t.Error("migration 000020 must not use CONCURRENTLY")
	}
}

func TestProjectContextTagsIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	// Migration 000020: column exists, defaults to empty, CHECK rejects unknown tags.
	var colType string
	if err := h.pool.QueryRow(ctx, `
		SELECT data_type FROM information_schema.columns
		WHERE table_name = 'repositories' AND column_name = 'context_tags'`).Scan(&colType); err != nil || colType != "ARRAY" {
		t.Fatalf("context_tags column missing (type=%q err=%v)", colType, err)
	}

	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/projects", map[string]any{"display_name": "Tagged Project"}, h.opHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project: status=%d body=%s", resp.StatusCode, raw)
	}
	var created struct {
		ID          int64    `json:"id"`
		ContextTags []string `json:"context_tags"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatalf("decode created project: %v", err)
	}
	if created.ContextTags == nil || len(created.ContextTags) != 0 {
		t.Fatalf("new project context_tags = %#v, want []", created.ContextTags)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE repositories SET context_tags = ARRAY['other'] WHERE id = $1`, created.ID); err == nil {
		t.Fatal("CHECK constraint must reject unknown context tags")
	}

	path := fmt.Sprintf("/api/v3/ui/projects/%d/context-tags", created.ID)
	for _, tc := range []struct {
		name string
		in   []string
		want []string
	}{
		{"work", []string{"work"}, []string{"work"}},
		{"personal", []string{"personal"}, []string{"personal"}},
		{"both_dedup_sorted", []string{"work", "personal", "work"}, []string{"personal", "work"}},
		{"empty", []string{}, []string{}},
	} {
		resp, raw := rtJSON(t, h.srv, http.MethodPut, path, map[string]any{"context_tags": tc.in}, h.opHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: PUT status=%d body=%s", tc.name, resp.StatusCode, raw)
		}
		var put struct {
			ContextTags []string `json:"context_tags"`
		}
		_ = json.Unmarshal(raw, &put)
		if !reflect.DeepEqual(put.ContextTags, tc.want) {
			t.Fatalf("%s: PUT context_tags=%v want %v", tc.name, put.ContextTags, tc.want)
		}
		// Read-back through the detail and list endpoints.
		_, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/projects/%d", created.ID), nil, h.opHeaders)
		var got struct {
			ContextTags []string `json:"context_tags"`
		}
		_ = json.Unmarshal(raw, &got)
		if !reflect.DeepEqual(got.ContextTags, tc.want) {
			t.Fatalf("%s: GET detail context_tags=%v want %v", tc.name, got.ContextTags, tc.want)
		}
		_, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/projects", nil, h.opHeaders)
		var list struct {
			Items []struct {
				ID          int64    `json:"id"`
				ContextTags []string `json:"context_tags"`
			} `json:"items"`
		}
		_ = json.Unmarshal(raw, &list)
		found := false
		for _, it := range list.Items {
			if it.ID == created.ID {
				found = true
				if !reflect.DeepEqual(it.ContextTags, tc.want) {
					t.Fatalf("%s: list context_tags=%v want %v", tc.name, it.ContextTags, tc.want)
				}
			}
		}
		if !found {
			t.Fatalf("%s: project missing from list", tc.name)
		}
	}

	// Invalid tag -> 422; stored value unchanged.
	if _, raw := rtJSON(t, h.srv, http.MethodPut, path, map[string]any{"context_tags": []string{"work"}}, h.opHeaders); raw == nil {
		t.Fatal("empty response")
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, path, map[string]any{"context_tags": []string{"work", "hobby"}}, h.opHeaders)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid tag: status=%d body=%s, want 422", resp.StatusCode, raw)
	}
	var stored []string
	if err := h.pool.QueryRow(ctx, `SELECT context_tags FROM repositories WHERE id = $1`, created.ID).Scan(&stored); err != nil || !reflect.DeepEqual(stored, []string{"work"}) {
		t.Fatalf("stored tags after rejected PUT = %v (err=%v), want [work]", stored, err)
	}

	// Agent sessions are refused: operator only.
	_, sessCode, _ := h.declareSession(t, "tag-agent")
	resp, raw = rtJSON(t, h.srv, http.MethodPut, path, map[string]any{"context_tags": []string{"personal"}}, h.sessionHeaders(sessCode))
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("agent session PUT: status=%d body=%s, want 4xx", resp.StatusCode, raw)
	}
}
