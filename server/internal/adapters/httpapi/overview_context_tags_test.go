package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"
)

// TestOverviewContextTagsIntegration checks what the Network view's work/personal filter
// reads in GET /api/v3/ui/overview: each session carries its project's `context_tags`
// (a merged project counts as its target, an untagged or foreign project gives none), and
// each thread its derived context (`context_tags`, `awaits_me`, `my_wakeup`), the same as
// the thread list.
func TestOverviewContextTagsIntegration(t *testing.T) {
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
	// post writes an agent message authored by the session inside the overview window.
	post := func(tid, agentID, sessionID int64) int64 {
		t.Helper()
		var id int64
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
			VALUES ($1, $2, 'message', $3, $4, 'work note', $5) RETURNING id`,
			tid, h.ownerUserID, agentID, sessionID, now.Add(-10*time.Minute)).Scan(&id); err != nil {
			t.Fatalf("insert message in thread %d: %v", tid, err)
		}
		return id
	}

	var otherUser int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('other-ov', 'Other', 'other-ov@example.test')
		RETURNING id`).Scan(&otherUser); err != nil {
		t.Fatalf("insert other user: %v", err)
	}
	workRepo := newRepo(h.ownerUserID, "ov-work", []string{"work"})
	persoRepo := newRepo(h.ownerUserID, "ov-perso", []string{"personal"})
	untaggedRepo := newRepo(h.ownerUserID, "ov-untagged", []string{})
	oldRepo := newRepo(h.ownerUserID, "ov-old", []string{"work"})
	exec(`UPDATE repositories SET merged_into_id = $1, merged_at = $2, merged_by = 'test' WHERE id = $3`, persoRepo, now, oldRepo)
	foreignRepo := newRepo(otherUser, "ov-foreign", []string{"work"})

	type sess struct {
		id, agent int64
		code      string
	}
	mk := func(name string, repo int64) sess {
		t.Helper()
		id, code, agent := h.declareSession(t, name)
		exec(`UPDATE sessions SET repository_id = $2 WHERE id = $1`, id, repo)
		return sess{id: id, agent: agent, code: code}
	}
	sWork := mk("ov-work", workRepo)
	sPerso := mk("ov-perso", persoRepo)
	sUntagged := mk("ov-untagged", untaggedRepo)
	sOld := mk("ov-old", oldRepo)
	sForeign := mk("ov-foreign", foreignRepo)

	// a session not linked to a repository: its project comes from its agent's repository name.
	sName := mk("ov-name", workRepo)
	exec(`UPDATE sessions SET repository_id = NULL, cwd = NULL, repo_root = NULL, repo_remote = NULL WHERE id = $1`, sName.id)
	exec(`UPDATE agents SET repo = 'ov-perso' WHERE id = $1`, sName.agent)

	tWork := h.openThread(t, "Overview work thread", 0)
	post(tWork, sWork.agent, sWork.id)
	post(tWork, sName.agent, sName.id)
	tPerso := h.openThread(t, "Overview personal thread", 0)
	post(tPerso, sPerso.agent, sPerso.id)
	post(tPerso, sUntagged.agent, sUntagged.id)
	post(tPerso, sOld.agent, sOld.id)
	post(tPerso, sForeign.agent, sForeign.id)
	tOnlyUntagged := h.openThread(t, "Overview untagged only thread", 0)
	post(tOnlyUntagged, sUntagged.agent, sUntagged.id)
	tAwaits := h.openThread(t, "Overview awaiting thread", 0)
	post(tAwaits, sPerso.agent, sPerso.id)
	var humanAgent int64
	if err := h.pool.QueryRow(ctx, `
		SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human' ORDER BY id LIMIT 1`,
		h.ownerUserID).Scan(&humanAgent); err != nil {
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO agents (name, machine_id, agent_type, repo, user_id)
			VALUES ('operator', $1, 'human', 'aucun', $2) RETURNING id`,
			h.machineID, h.ownerUserID).Scan(&humanAgent); err != nil {
			t.Fatalf("owner's human agent: %v", err)
		}
	}
	reqID := post(tAwaits, sPerso.agent, sPerso.id)
	exec(`UPDATE messages SET kind = 'request' WHERE id = $1`, reqID)
	exec(`INSERT INTO request_statuses (message_id, agent_id) VALUES ($1, $2)`, reqID, humanAgent)
	tWake := h.openThread(t, "Overview wake-up thread", 0)
	post(tWake, sPerso.agent, sPerso.id)
	exec(`
		INSERT INTO wakeups (thread_id, number, body, first_fire_at, ends_at, next_fire_at, set_by_agent)
		VALUES ($1, 1, 'check', $2, $3, $2, $4)`, tWake, now.Add(time.Hour), now.Add(48*time.Hour), humanAgent)

	resp, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var ov struct {
		Window struct {
			Sessions []struct {
				Code   string   `json:"code"`
				Spaces []string `json:"spaces"`
			} `json:"sessions"`
			Threads []struct {
				ID       int64    `json:"id"`
				Spaces   []string `json:"spaces"`
				AwaitsMe bool     `json:"awaits_me"`
				MyWakeup bool     `json:"my_wakeup"`
			} `json:"threads"`
		} `json:"window"`
	}
	if err := json.Unmarshal(raw, &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}

	wantSess := map[string][]string{
		sWork.code: {"work"}, sPerso.code: {"personal"}, sUntagged.code: {},
		sOld.code: {"personal"}, sForeign.code: {}, sName.code: {"personal"},
	}
	seen := map[string]bool{}
	for _, s := range ov.Window.Sessions {
		w, ok := wantSess[s.Code]
		if !ok {
			continue
		}
		seen[s.Code] = true
		if s.Spaces == nil || !reflect.DeepEqual(s.Spaces, w) {
			t.Errorf("session %s: spaces %v, want %v", s.Code, s.Spaces, w)
		}
	}
	for code := range wantSess {
		if !seen[code] {
			t.Errorf("overview: session %s missing", code)
		}
	}

	type thCtx struct {
		tags            []string
		awaits, wakeups bool
	}
	wantTh := map[int64]thCtx{
		tWork:         {[]string{"personal", "work"}, false, false}, // the unlinked session counts too
		tPerso:        {[]string{"personal"}, false, false},         // an untagged project never erases a classified one
		tOnlyUntagged: {[]string{}, false, false},                   // untagged-only stays visible everywhere
		tAwaits:       {[]string{"personal"}, true, false},
		tWake:         {[]string{"personal"}, false, true},
	}
	seenTh := map[int64]bool{}
	for _, th := range ov.Window.Threads {
		w, ok := wantTh[th.ID]
		if !ok {
			continue
		}
		seenTh[th.ID] = true
		got := thCtx{th.Spaces, th.AwaitsMe, th.MyWakeup}
		if th.Spaces == nil || !reflect.DeepEqual(got, w) {
			t.Errorf("thread %d: got %+v, want %+v", th.ID, got, w)
		}
	}
	for tid := range wantTh {
		if !seenTh[tid] {
			t.Errorf("overview: thread %d missing", tid)
		}
	}
}
