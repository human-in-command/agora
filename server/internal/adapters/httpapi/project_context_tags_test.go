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
		ID        int64    `json:"id"`
		Spaces    []string `json:"spaces"`
		AllSpaces bool     `json:"all_spaces"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatalf("decode created project: %v", err)
	}
	if !reflect.DeepEqual(created.Spaces, []string{"default"}) || created.AllSpaces {
		t.Fatalf("new project spaces = (%#v, all=%v), want ([default], false)", created.Spaces, created.AllSpaces)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE repositories SET context_tags = ARRAY['other'] WHERE id = $1`, created.ID); err == nil {
		t.Fatal("CHECK constraint must reject unknown context tags")
	}

	// Seed work and personal spaces for the operator.
	for _, sp := range []struct{ key, label string }{{"work", "Pro"}, {"personal", "Perso"}} {
		if _, err := h.pool.Exec(ctx, `
			INSERT INTO spaces (owner_user_id, key, label, is_default)
			VALUES ($1, $2, $3, FALSE)
			ON CONFLICT (owner_user_id, key) DO NOTHING
		`, h.ownerUserID, sp.key, sp.label); err != nil {
			t.Fatalf("seed space %s: %v", sp.key, err)
		}
	}

	path := fmt.Sprintf("/api/v3/ui/projects/%d/spaces", created.ID)
	for _, tc := range []struct {
		name    string
		in      []string
		all     bool
		want    []string
		wantAll bool
	}{
		{"work", []string{"work"}, false, []string{"work"}, false},
		{"personal", []string{"personal"}, false, []string{"personal"}, false},
		{"both_dedup_sorted", []string{"work", "personal", "work"}, false, []string{"personal", "work"}, false},
		{"all_spaces", []string{}, true, []string{}, true},
	} {
		resp, raw := rtJSON(t, h.srv, http.MethodPut, path, map[string]any{"spaces": tc.in, "all_spaces": tc.all}, h.opHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: PUT status=%d body=%s", tc.name, resp.StatusCode, raw)
		}
		var put struct {
			Spaces    []string `json:"spaces"`
			AllSpaces bool     `json:"all_spaces"`
		}
		_ = json.Unmarshal(raw, &put)
		if !reflect.DeepEqual(put.Spaces, tc.want) || put.AllSpaces != tc.wantAll {
			t.Fatalf("%s: PUT spaces=(%v, %v) want (%v, %v)", tc.name, put.Spaces, put.AllSpaces, tc.want, tc.wantAll)
		}
		// Read-back through the detail and list endpoints.
		_, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/projects/%d", created.ID), nil, h.opHeaders)
		var got struct {
			Spaces    []string `json:"spaces"`
			AllSpaces bool     `json:"all_spaces"`
		}
		_ = json.Unmarshal(raw, &got)
		if !reflect.DeepEqual(got.Spaces, tc.want) || got.AllSpaces != tc.wantAll {
			t.Fatalf("%s: GET detail spaces=(%v, %v) want (%v, %v)", tc.name, got.Spaces, got.AllSpaces, tc.want, tc.wantAll)
		}
		_, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/projects", nil, h.opHeaders)
		var list struct {
			Items []struct {
				ID        int64    `json:"id"`
				Spaces    []string `json:"spaces"`
				AllSpaces bool     `json:"all_spaces"`
			} `json:"items"`
		}
		_ = json.Unmarshal(raw, &list)
		found := false
		for _, it := range list.Items {
			if it.ID == created.ID {
				found = true
				if !reflect.DeepEqual(it.Spaces, tc.want) || it.AllSpaces != tc.wantAll {
					t.Fatalf("%s: list spaces=(%v, %v) want (%v, %v)", tc.name, it.Spaces, it.AllSpaces, tc.want, tc.wantAll)
				}
			}
		}
		if !found {
			t.Fatalf("%s: project missing from list", tc.name)
		}
	}

	// Unknown space key -> 422; stored value unchanged.
	if _, raw := rtJSON(t, h.srv, http.MethodPut, path, map[string]any{"spaces": []string{"work"}, "all_spaces": false}, h.opHeaders); raw == nil {
		t.Fatal("empty response")
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, path, map[string]any{"spaces": []string{"work", "hobby"}, "all_spaces": false}, h.opHeaders)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("unknown space: status=%d body=%s, want 422", resp.StatusCode, raw)
	}
	var stored []string
	if err := h.pool.QueryRow(ctx, `
		SELECT ARRAY(SELECT s.key FROM repository_spaces rs JOIN spaces s ON s.id = rs.space_id WHERE rs.repository_id = $1 ORDER BY s.key)
	`, created.ID).Scan(&stored); err != nil || !reflect.DeepEqual(stored, []string{"work"}) {
		t.Fatalf("stored spaces after rejected PUT = %v (err=%v), want [work]", stored, err)
	}

	// Agent sessions are refused: operator only.
	_, sessCode, _ := h.declareSession(t, "tag-agent")
	resp, raw = rtJSON(t, h.srv, http.MethodPut, path, map[string]any{"spaces": []string{"personal"}, "all_spaces": false}, h.sessionHeaders(sessCode))
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("agent session PUT: status=%d body=%s, want 4xx", resp.StatusCode, raw)
	}
}
