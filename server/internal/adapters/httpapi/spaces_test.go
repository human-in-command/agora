package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestSpacesCRUDAndPropagationIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	type spaceDTO struct {
		Key          string `json:"key"`
		Label        string `json:"label"`
		IsDefault    bool   `json:"is_default"`
		ProjectCount int    `json:"project_count"`
	}
	listSpaces := func(headers map[string]string) []spaceDTO {
		t.Helper()
		resp, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/spaces", nil, headers)
		mustStatus(t, resp, raw, http.StatusOK)
		var out struct {
			Items []spaceDTO `json:"items"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode GET /ui/spaces: %v", err)
		}
		return out.Items
	}

	// 1. GET /api/v3/ui/spaces auto-provisions the default space.
	initial := listSpaces(h.opHeaders)
	if len(initial) != 1 || initial[0].Key != "default" || !initial[0].IsDefault || initial[0].ProjectCount != 0 {
		t.Fatalf("initial spaces = %+v, want only default space", initial)
	}

	// 2. POST /api/v3/ui/spaces creates spaces with derived keys; duplicate -> 409 space_key_taken; invalid -> 422.
	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/spaces", map[string]any{"label": "Clients Élite"}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusCreated)
	var created spaceDTO
	_ = json.Unmarshal(raw, &created)
	if created.Key != "clients-elite" || created.Label != "Clients Élite" || created.IsDefault {
		t.Fatalf("created space = %+v, want key=clients-elite label=Clients Élite", created)
	}

	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/spaces", map[string]any{"label": "Clients Elite"}, h.opHeaders)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), `"space_key_taken"`) {
		t.Fatalf("duplicate space key: status=%d body=%s, want 409 space_key_taken", resp.StatusCode, raw)
	}

	for _, badLabel := range []string{"", "All", "12345", "line1\nline2"} {
		resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/spaces", map[string]any{"label": badLabel}, h.opHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("bad label %q: status=%d body=%s, want 422", badLabel, resp.StatusCode, raw)
		}
	}

	// Create a second space for multi-space & ordering checks.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/spaces", map[string]any{"label": "Alpha Lab"}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusCreated)

	// Ordering: default space first, then alphabetical by label.
	ordered := listSpaces(h.opHeaders)
	gotKeys := []string{}
	for _, s := range ordered {
		gotKeys = append(gotKeys, s.Key)
	}
	if !reflect.DeepEqual(gotKeys, []string{"default", "alpha-lab", "clients-elite"}) {
		t.Fatalf("ordered spaces = %v, want [default alpha-lab clients-elite]", gotKeys)
	}

	// 3. PATCH /api/v3/ui/spaces/{key} renames label only; key stays immutable.
	resp, raw = rtJSON(t, h.srv, http.MethodPatch, "/api/v3/ui/spaces/clients-elite", map[string]any{"label": "Clients Pro"}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var renamed spaceDTO
	_ = json.Unmarshal(raw, &renamed)
	if renamed.Key != "clients-elite" || renamed.Label != "Clients Pro" {
		t.Fatalf("renamed space = %+v, want key=clients-elite label=Clients Pro", renamed)
	}

	// 4. DELETE default space -> 409 space_is_default even with confirm=true.
	resp, raw = rtJSON(t, h.srv, http.MethodDelete, "/api/v3/ui/spaces/default?confirm=true", nil, h.opHeaders)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), `"space_is_default"`) {
		t.Fatalf("delete default space: status=%d body=%s, want 409 space_is_default", resp.StatusCode, raw)
	}

	// 5. Create projects:
	//    - defaultProj: no spaces specified -> attached to default.
	//    - orphanProj: only in clients-elite -> should fall back to default after confirmed delete.
	//    - sharedProj: in clients-elite AND alpha-lab -> should keep alpha-lab after confirmed delete.
	//    - allProj: all_spaces=true -> stays visible everywhere.
	createProj := func(name string, spaces []string, allSpaces bool) int64 {
		t.Helper()
		body := map[string]any{"display_name": name}
		if spaces != nil {
			body["spaces"] = spaces
		}
		if allSpaces {
			body["all_spaces"] = true
		}
		resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/projects", body, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusCreated)
		var out struct {
			ID        int64    `json:"id"`
			Spaces    []string `json:"spaces"`
			AllSpaces bool     `json:"all_spaces"`
		}
		_ = json.Unmarshal(raw, &out)
		return out.ID
	}

	defaultProj := createProj("Default Project", nil, false)
	orphanProj := createProj("Orphan Client Project", []string{"clients-elite"}, false)
	sharedProj := createProj("Shared Client Lab Project", []string{"clients-elite", "alpha-lab"}, false)
	allProj := createProj("Launcher Everywhere", []string{}, true)

	// Verify context filtering on GET /api/v3/ui/projects?context=clients-elite.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/projects?context=clients-elite", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var filteredList struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(raw, &filteredList)
	gotIDs := map[int64]bool{}
	for _, it := range filteredList.Items {
		gotIDs[it.ID] = true
	}
	if !gotIDs[orphanProj] || !gotIDs[sharedProj] || !gotIDs[allProj] || gotIDs[defaultProj] {
		t.Fatalf("GET /ui/projects?context=clients-elite ids=%v, want orphan+shared+all and NOT default", gotIDs)
	}

	// Verify unknown space key on ?context= returns 422.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/projects?context=no-such-space", nil, h.opHeaders)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("unknown context space: status=%d body=%s, want 422", resp.StatusCode, raw)
	}

	// 6. Per-user isolation: another user's space key is rejected with 422 both on PUT .../spaces and on ?context=.
	var otherUserID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('other-space-owner', 'Other Owner', 'other-space-owner@example.test')
		RETURNING id
	`).Scan(&otherUserID); err != nil {
		t.Fatalf("seed other user: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO spaces (owner_user_id, key, label, is_default)
		VALUES ($1, 'secret-other', 'Secret Other', FALSE)
	`, otherUserID); err != nil {
		t.Fatalf("seed other user space: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/projects?context=secret-other", nil, h.opHeaders)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("other user's space in ?context=: status=%d body=%s, want 422", resp.StatusCode, raw)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, fmt.Sprintf("/api/v3/ui/projects/%d/spaces", defaultProj),
		map[string]any{"spaces": []string{"secret-other"}, "all_spaces": false}, h.opHeaders)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("other user's space in PUT /spaces: status=%d body=%s, want 422", resp.StatusCode, raw)
	}

	// 7. DELETE non-empty space without confirm=true -> 409 space_in_use listing sorted projects.
	resp, raw = rtJSON(t, h.srv, http.MethodDelete, "/api/v3/ui/spaces/clients-elite", nil, h.opHeaders)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), `"space_in_use"`) {
		t.Fatalf("delete in-use space without confirm: status=%d body=%s, want 409 space_in_use", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "Orphan Client Project, Shared Client Lab Project") {
		t.Fatalf("409 space_in_use why does not list sorted projects: %s", raw)
	}

	// 8. DELETE non-empty space with confirm=true -> succeeds; orphanProj falls back to default, sharedProj keeps alpha-lab.
	resp, raw = rtJSON(t, h.srv, http.MethodDelete, "/api/v3/ui/spaces/clients-elite?confirm=true", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)

	getProjSpaces := func(repoID int64) ([]string, bool) {
		t.Helper()
		resp, raw := rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/ui/projects/%d", repoID), nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		var out struct {
			Spaces    []string `json:"spaces"`
			AllSpaces bool     `json:"all_spaces"`
		}
		_ = json.Unmarshal(raw, &out)
		return out.Spaces, out.AllSpaces
	}
	if sp, all := getProjSpaces(orphanProj); !reflect.DeepEqual(sp, []string{"default"}) || all {
		t.Fatalf("orphanProj after confirmed delete = (%v, all=%v), want ([default], false)", sp, all)
	}
	if sp, all := getProjSpaces(sharedProj); !reflect.DeepEqual(sp, []string{"alpha-lab"}) || all {
		t.Fatalf("sharedProj after confirmed delete = (%v, all=%v), want ([alpha-lab], false)", sp, all)
	}
	if sp, all := getProjSpaces(allProj); len(sp) != 0 || !all {
		t.Fatalf("allProj after confirmed delete = (%v, all=%v), want ([], true)", sp, all)
	}

	// 9. Merge projects unions spaces and all_spaces.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/projects/same",
		map[string]any{"first_repository_id": sharedProj, "second_repository_id": allProj}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var mergeOut struct {
		Target struct {
			ID        int64    `json:"id"`
			Spaces    []string `json:"spaces"`
			AllSpaces bool     `json:"all_spaces"`
		} `json:"target_repository"`
	}
	if err := json.Unmarshal(raw, &mergeOut); err != nil {
		t.Fatalf("decode merge response: %v", err)
	}
	if !reflect.DeepEqual(mergeOut.Target.Spaces, []string{"alpha-lab"}) || !mergeOut.Target.AllSpaces {
		t.Fatalf("target after merge with allProj = (%v, all=%v), want ([alpha-lab], true)", mergeOut.Target.Spaces, mergeOut.Target.AllSpaces)
	}

	// 10. Non-operator (agent session) cannot create/rename/delete spaces.
	_, sessCode, _ := h.declareSession(t, "space-agent")
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/spaces", map[string]any{"label": "Agent Space"}, h.sessionHeaders(sessCode))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("agent POST /ui/spaces: status=%d body=%s, want 403", resp.StatusCode, raw)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodDelete, "/api/v3/ui/spaces/alpha-lab?confirm=true", nil, h.sessionHeaders(sessCode))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("agent DELETE /ui/spaces: status=%d body=%s, want 403", resp.StatusCode, raw)
	}
}
