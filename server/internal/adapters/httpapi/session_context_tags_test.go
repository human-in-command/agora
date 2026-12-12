package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

// TestSessionContextTagsIntegration checks the derived work/personal context of sessions in
// the Sessions list and the Consumption table: the session's own project (linked, or for
// an unlinked session resolved from its remote through a forge alias or from its agent's
// repository name), a merged project counted as its target, and no tag (always visible)
// for an untagged project, a foreign repository or a session without a project.
func TestSessionContextTagsIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	now := h.clk.Now()

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	newRepo := func(owner int64, name string, spaces []string) int64 {
		t.Helper()
		var id int64
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO repositories (owner_user_id, canonical_key, display_name)
			VALUES ($1, $2, $3) RETURNING id`, owner, "forge.test/"+name, name).Scan(&id); err != nil {
			t.Fatalf("insert repository %s: %v", name, err)
		}
		for _, k := range spaces {
			var spID int64
			if err := h.pool.QueryRow(ctx, `
				INSERT INTO spaces (owner_user_id, key, label, is_default)
				VALUES ($1, $2, $2, FALSE)
				ON CONFLICT (owner_user_id, key) DO UPDATE SET key = EXCLUDED.key
				RETURNING id`, owner, k).Scan(&spID); err != nil {
				t.Fatalf("ensure space %s: %v", k, err)
			}
			exec(`INSERT INTO repository_spaces (repository_id, space_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, spID)
		}
		return id
	}
	var otherUser int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('other-sess', 'Other', 'other-sess@example.test')
		RETURNING id`).Scan(&otherUser); err != nil {
		t.Fatalf("insert other user: %v", err)
	}

	workRepo := newRepo(h.ownerUserID, "s-work-app", []string{"work"})
	persoRepo := newRepo(h.ownerUserID, "s-perso-game", []string{"personal"})
	bothRepo := newRepo(h.ownerUserID, "s-both", []string{"personal", "work"})
	untaggedRepo := newRepo(h.ownerUserID, "s-untagged", []string{})
	oldRepo := newRepo(h.ownerUserID, "s-perso-old", []string{"work"})
	exec(`UPDATE repositories SET merged_into_id = $1, merged_at = $2, merged_by = 'test' WHERE id = $3`, persoRepo, now, oldRepo)
	foreignRepo := newRepo(otherUser, "s-foreign", []string{"work"})
	// Sessions not linked to a repository (often the case): the project comes from the git
	// remote through the forge host alias, else from the agent's repository name.
	exec(`INSERT INTO forge_aliases (owner_user_id, alias_host, canonical_host, created_by)
		VALUES ($1, 'git-alias-s.test', 'forge.test', 'test')`, h.ownerUserID)
	newRepo(h.ownerUserID, "s-team/remote-app", []string{"work"})
	newRepo(h.ownerUserID, "s-perso/name-app", []string{"personal"})

	want := map[int64][]string{}
	for _, c := range []struct {
		role string
		repo int64
		tags []string
	}{
		{"sc-work", workRepo, []string{"work"}},
		{"sc-perso", persoRepo, []string{"personal"}},
		{"sc-both", bothRepo, []string{"personal", "work"}},
		{"sc-untagged", untaggedRepo, []string{}},
		{"sc-merged", oldRepo, []string{"personal"}},
		{"sc-foreign", foreignRepo, []string{}},
		{"sc-none", 0, []string{}},
		{"sc-remote", 0, []string{"work"}},
		{"sc-name", 0, []string{"personal"}},
	} {
		sid, _, aid := h.declareSession(t, c.role)
		switch {
		case c.repo > 0:
			exec(`UPDATE sessions SET repository_id = $2 WHERE id = $1`, sid, c.repo)
		case c.role == "sc-remote":
			// Unlinked, its remote on an aliased forge host.
			exec(`UPDATE sessions SET repository_id = NULL, cwd = NULL, repo_root = NULL,
				repo_remote = 'https://git-alias-s.test/s-team/remote-app.git' WHERE id = $1`, sid)
		case c.role == "sc-name":
			// Unlinked, no remote: the agent's repository name.
			exec(`UPDATE sessions SET repository_id = NULL, cwd = NULL, repo_root = NULL, repo_remote = NULL WHERE id = $1`, sid)
			exec(`UPDATE agents SET repo = 'name-app' WHERE id = $1`, aid)
		default:
			// No project at all: an unknown remote and agent repository.
			exec(`UPDATE sessions SET repository_id = NULL, cwd = NULL, repo_root = NULL,
				repo_remote = 'https://code.example.test/someone/no-sheet-s.git' WHERE id = $1`, sid)
			exec(`UPDATE agents SET repo = 'no-sheet-s' WHERE id = $1`, aid)
		}
		want[sid] = c.tags
	}

	type item struct {
		ID     int64    `json:"id"`
		Spaces []string `json:"spaces"`
	}
	check := func(label, path string) {
		t.Helper()
		resp, raw := rtJSON(t, h.srv, http.MethodGet, path, nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		var body struct {
			Sessions []item `json:"sessions"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("decode %s: %v", label, err)
		}
		seen := map[int64]bool{}
		for _, s := range body.Sessions {
			w, ok := want[s.ID]
			if !ok {
				continue
			}
			seen[s.ID] = true
			if !reflect.DeepEqual(s.Spaces, w) {
				t.Errorf("%s session %d: spaces = %v, want %v", label, s.ID, s.Spaces, w)
			}
		}
		for sid := range want {
			if !seen[sid] {
				t.Errorf("%s: session %d missing", label, sid)
			}
		}
	}
	check("sessions", "/api/v3/ui/sessions")
	check("usage", "/api/v3/ui/usage?window=24h")
}
