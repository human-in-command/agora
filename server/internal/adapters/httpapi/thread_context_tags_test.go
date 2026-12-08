package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"
)

// TestThreadContextTagsIntegration checks the derived work/personal context of threads in
// the thread list, the thread detail and the For you thread cards: projects of every
// session that worked in the thread (message authors, even after leaving; the opener;
// current participants), merged projects, foreign repositories ignored, and the "human
// awaited" flags that keep a thread visible under the context filter.
func TestThreadContextTagsIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	now := h.clk.Now()

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	newRepo := func(owner int64, name string, tags []string) int64 {
		t.Helper()
		var id int64
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO repositories (owner_user_id, canonical_key, display_name, context_tags)
			VALUES ($1, $2, $3, $4) RETURNING id`, owner, "forge.test/"+name, name, tags).Scan(&id); err != nil {
			t.Fatalf("insert repository %s: %v", name, err)
		}
		return id
	}
	bind := func(sessionID, repoID int64) {
		t.Helper()
		exec(`UPDATE sessions SET repository_id = $2 WHERE id = $1`, sessionID, repoID)
	}
	// post writes an agent message authored by the session (straight in the table: the
	// write guards are not the subject here).
	post := func(tid, agentID, sessionID int64) int64 {
		t.Helper()
		var id int64
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content)
			VALUES ($1, $2, 'message', $3, $4, 'work note') RETURNING id`,
			tid, h.ownerUserID, agentID, sessionID).Scan(&id); err != nil {
			t.Fatalf("insert message in thread %d: %v", tid, err)
		}
		return id
	}

	var otherUser int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email) VALUES ('other', 'Other', 'other@example.test')
		RETURNING id`).Scan(&otherUser); err != nil {
		t.Fatalf("insert other user: %v", err)
	}

	workRepo := newRepo(h.ownerUserID, "work-app", []string{"work"})
	persoRepo := newRepo(h.ownerUserID, "perso-game", []string{"personal"})
	untaggedRepo := newRepo(h.ownerUserID, "untagged-tool", []string{})
	oldRepo := newRepo(h.ownerUserID, "perso-old", []string{"work"}) // merged: its own tags no longer count
	exec(`UPDATE repositories SET merged_into_id = $1, merged_at = $2, merged_by = 'test' WHERE id = $3`, persoRepo, now, oldRepo)
	foreignRepo := newRepo(otherUser, "foreign-work", []string{"work"})

	sPerso, _, aPerso := h.declareSession(t, "ctx-perso")
	sWork, _, aWork := h.declareSession(t, "ctx-work")
	sUntagged, _, aUntagged := h.declareSession(t, "ctx-untagged")
	sOld, _, aOld := h.declareSession(t, "ctx-old")
	sForeign, _, aForeign := h.declareSession(t, "ctx-foreign")
	bind(sPerso, persoRepo)
	bind(sWork, workRepo)
	bind(sUntagged, untaggedRepo)
	bind(sOld, oldRepo)
	bind(sForeign, foreignRepo)

	// 1. A personal session wrote, then left (its participant row is gone): still personal.
	tLeft := h.openThread(t, "Left personal thread", 0)

	// The owner's human agent: the one opening a thread may have created, else one made the
	// way the package's other PostgreSQL tests do.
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
	post(tLeft, aPerso, sPerso)
	exec(`DELETE FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, tLeft, sPerso)
	// 2. Work and personal sessions: both tags.
	tMulti := h.openThread(t, "Multi project thread", 0)
	post(tMulti, aPerso, sPerso)
	post(tMulti, aWork, sWork)
	// 3. A personal and an untagged project: unknown stays visible, no tag.
	tUntagged := h.openThread(t, "Untagged project thread", 0)
	post(tUntagged, aPerso, sPerso)
	post(tUntagged, aUntagged, sUntagged)
	// 4. Human only: no project, no tag.
	tHuman := h.openThread(t, "Human only thread", 0)
	// 5. Merged project: counts as its target (personal), under the target's name.
	tMerged := h.openThread(t, "Merged project thread", 0)
	post(tMerged, aOld, sOld)
	// 6. A foreign repository is ignored: no project, no tag.
	tForeign := h.openThread(t, "Foreign project thread", 0)
	post(tForeign, aForeign, sForeign)
	// 7. Personal thread with an open request to the human: awaited.
	tAwaits := h.openThread(t, "Awaiting human thread", 0)
	post(tAwaits, aPerso, sPerso)
	reqID := post(tAwaits, aPerso, sPerso)
	exec(`UPDATE messages SET kind = 'request' WHERE id = $1`, reqID)
	exec(`INSERT INTO request_statuses (message_id, agent_id) VALUES ($1, $2)`, reqID, humanAgent)
	// 8. Personal thread with a request done and one to an agent only: not awaited.
	tDone := h.openThread(t, "Answered request thread", 0)
	doneID := post(tDone, aPerso, sPerso)
	exec(`UPDATE messages SET kind = 'request' WHERE id = $1`, doneID)
	exec(`INSERT INTO request_statuses (message_id, agent_id, done_at, result) VALUES ($1, $2, $3, 'ok')`, doneID, humanAgent, now)
	agentReq := post(tDone, aPerso, sPerso)
	exec(`UPDATE messages SET kind = 'request' WHERE id = $1`, agentReq)
	exec(`INSERT INTO request_statuses (message_id, agent_id) VALUES ($1, $2)`, agentReq, aWork)
	// 9. Personal thread with an active wake-up set by the human; 10. one set by an agent.
	tMyWake := h.openThread(t, "Human wake-up thread", 0)
	post(tMyWake, aPerso, sPerso)
	tAgentWake := h.openThread(t, "Agent wake-up thread", 0)
	post(tAgentWake, aPerso, sPerso)
	for _, w := range []struct{ tid, agent int64 }{{tMyWake, humanAgent}, {tAgentWake, aPerso}} {
		exec(`
			INSERT INTO wakeups (thread_id, number, body, first_fire_at, ends_at, next_fire_at, set_by_agent)
			VALUES ($1, 1, 'check', $2, $3, $2, $4)`, w.tid, now.Add(time.Hour), now.Add(48*time.Hour), w.agent)
	}

	// 11. Sessions not linked to a repository (often the case): the project comes from the
	// git remote through the forge host alias, else from the agent's repository name.
	exec(`INSERT INTO forge_aliases (owner_user_id, alias_host, canonical_host, created_by)
		VALUES ($1, 'git-alias.test', 'forge.test', 'test')`, h.ownerUserID)
	newRepo(h.ownerUserID, "team/remote-app", []string{"work"})
	newRepo(h.ownerUserID, "perso/name-app", []string{"personal"})
	sRemote, _, aRemote := h.declareSession(t, "ctx-remote")
	sName, _, aName := h.declareSession(t, "ctx-name")
	sUnknown, _, aUnknown := h.declareSession(t, "ctx-unknown")
	exec(`UPDATE sessions SET repository_id = NULL, cwd = NULL, repo_root = NULL,
		repo_remote = 'https://git-alias.test/team/remote-app.git' WHERE id = $1`, sRemote)
	exec(`UPDATE sessions SET repository_id = NULL, cwd = NULL, repo_root = NULL, repo_remote = NULL WHERE id = $1`, sName)
	exec(`UPDATE agents SET repo = 'name-app' WHERE id = $1`, aName)
	exec(`UPDATE sessions SET repository_id = NULL, cwd = NULL, repo_root = NULL,
		repo_remote = 'https://code.example.test/someone/no-sheet.git' WHERE id = $1`, sUnknown)
	exec(`UPDATE agents SET repo = 'no-sheet' WHERE id = $1`, aUnknown)
	tRemote := h.openThread(t, "Unlinked session by remote", 0)
	post(tRemote, aRemote, sRemote)
	tName := h.openThread(t, "Unlinked session by agent repository", 0)
	post(tName, aName, sName)
	tUnknown := h.openThread(t, "Unlinked session without project", 0)
	post(tUnknown, aUnknown, sUnknown)

	type ctxView struct {
		ContextTags     []string `json:"context_tags"`
		ContextProjects []string `json:"context_projects"`
		AwaitsMe        bool     `json:"awaits_me"`
		MyWakeup        bool     `json:"my_wakeup"`
	}
	want := map[int64]ctxView{
		tLeft:      {[]string{"personal"}, []string{"perso-game"}, false, false},
		tMulti:     {[]string{"personal", "work"}, []string{"perso-game", "work-app"}, false, false},
		tUntagged:  {[]string{}, []string{"perso-game", "untagged-tool"}, false, false},
		tHuman:     {[]string{}, []string{}, false, false},
		tMerged:    {[]string{"personal"}, []string{"perso-game"}, false, false},
		tForeign:   {[]string{}, []string{}, false, false},
		tAwaits:    {[]string{"personal"}, []string{"perso-game"}, true, false},
		tDone:      {[]string{"personal"}, []string{"perso-game"}, false, false},
		tMyWake:    {[]string{"personal"}, []string{"perso-game"}, false, true},
		tAgentWake: {[]string{"personal"}, []string{"perso-game"}, false, false},
		tRemote:    {[]string{"work"}, []string{"team/remote-app"}, false, false},
		tName:      {[]string{"personal"}, []string{"perso/name-app"}, false, false},
		tUnknown:   {[]string{}, []string{}, false, false},
	}

	// Thread list.
	resp, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/threads?state=open&limit=200", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var list struct {
		Items []struct {
			ID int64 `json:"id"`
			ctxView
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("decode thread list: %v", err)
	}
	seen := map[int64]bool{}
	for _, it := range list.Items {
		w, ok := want[it.ID]
		if !ok {
			continue
		}
		seen[it.ID] = true
		if !reflect.DeepEqual(it.ctxView, w) {
			t.Errorf("list thread %d: got %+v, want %+v", it.ID, it.ctxView, w)
		}
	}
	for tid := range want {
		if !seen[tid] {
			t.Errorf("list: thread %d missing", tid)
		}
	}

	// Thread detail.
	for tid, w := range want {
		resp, raw := rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", tid), nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		var got ctxView
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("decode thread %d detail: %v", tid, err)
		}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("detail thread %d: got %+v, want %+v", tid, got, w)
		}
	}

	// For you thread cards.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/for-you", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var forYou struct {
		Threads []struct {
			ThreadID int64 `json:"thread_id"`
			ctxView
		} `json:"threads"`
	}
	if err := json.Unmarshal(raw, &forYou); err != nil {
		t.Fatalf("decode for-you: %v", err)
	}
	seen = map[int64]bool{}
	for _, it := range forYou.Threads {
		w, ok := want[it.ThreadID]
		if !ok {
			continue
		}
		seen[it.ThreadID] = true
		if !reflect.DeepEqual(it.ctxView, w) {
			t.Errorf("for-you thread %d: got %+v, want %+v", it.ThreadID, it.ctxView, w)
		}
	}
	for tid := range want {
		if !seen[tid] {
			t.Errorf("for-you: thread %d missing", tid)
		}
	}

	// Retagging a project shows at the next read (nothing is copied onto threads).
	exec(`UPDATE repositories SET context_tags = ARRAY['work'] WHERE id = $1`, untaggedRepo)
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", tUntagged), nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var retagged ctxView
	_ = json.Unmarshal(raw, &retagged)
	if !reflect.DeepEqual(retagged.ContextTags, []string{"personal", "work"}) {
		t.Errorf("after retag: context_tags = %v, want [personal work]", retagged.ContextTags)
	}

	// Documents screen: each document carries the context of its thread.
	newDoc := func(tid int64, title string) int64 {
		t.Helper()
		var id int64
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO decks (thread_id, title, nature, audience, owner_agent, created_at)
			VALUES ($1, $2, 'read', 'human', $3, $4) RETURNING id`, tid, title, aPerso, now).Scan(&id); err != nil {
			t.Fatalf("insert document %s: %v", title, err)
		}
		return id
	}
	wantDocs := map[int64][]string{
		newDoc(tLeft, "Personal doc"):   {"personal"},
		newDoc(tMulti, "Multi doc"):     {"personal", "work"},
		newDoc(tHuman, "Human doc"):     {},
		newDoc(tForeign, "Foreign doc"): {},
	}
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/documents?view=all&limit=200", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var docs struct {
		Items []struct {
			ID          int64    `json:"id"`
			ContextTags []string `json:"context_tags"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &docs); err != nil {
		t.Fatalf("decode documents: %v", err)
	}
	seenDocs := map[int64]bool{}
	for _, it := range docs.Items {
		w, ok := wantDocs[it.ID]
		if !ok {
			continue
		}
		seenDocs[it.ID] = true
		if !reflect.DeepEqual(it.ContextTags, w) {
			t.Errorf("document %d: context_tags = %v, want %v", it.ID, it.ContextTags, w)
		}
	}
	for id := range wantDocs {
		if !seenDocs[id] {
			t.Errorf("documents: document %d missing", id)
		}
	}
}
