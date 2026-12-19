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
// the thread list, the thread detail and the For you cards: current active participants
// decide alone, history deciding only when the thread has no active agent participant (an
// active participant without a project leaves the thread untagged); untagged projects do not erase classified ones; merged projects
// count as their target; dual-context projects stay visible on both sides; foreign
// repositories are ignored; and additional endpoints (activity, pulse, silent-sessions,
// projects/summary, for-you questions) expose derived context_tags.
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
	dualRepo := newRepo(h.ownerUserID, "dual-platform", []string{"personal", "work"})
	untaggedRepo := newRepo(h.ownerUserID, "untagged-tool", []string{})
	oldRepo := newRepo(h.ownerUserID, "perso-old", []string{"work"}) // merged: its own tags no longer count
	exec(`UPDATE repositories SET merged_into_id = $1, merged_at = $2, merged_by = 'test' WHERE id = $3`, persoRepo, now, oldRepo)
	foreignRepo := newRepo(otherUser, "foreign-work", []string{"work"})

	sPerso, _, aPerso := h.declareSession(t, "ctx-perso")
	sWork, _, aWork := h.declareSession(t, "ctx-work")
	sDual, _, aDual := h.declareSession(t, "ctx-dual")
	sUntagged, _, aUntagged := h.declareSession(t, "ctx-untagged")
	sOld, _, aOld := h.declareSession(t, "ctx-old")
	sForeign, _, aForeign := h.declareSession(t, "ctx-foreign")
	sActivePerso, _, aActivePerso := h.declareSession(t, "ctx-active-perso")
	bind(sPerso, persoRepo)
	bind(sWork, workRepo)
	bind(sDual, dualRepo)
	bind(sUntagged, untaggedRepo)
	bind(sOld, oldRepo)
	bind(sForeign, foreignRepo)
	bind(sActivePerso, persoRepo)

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
	// 3. A personal and an untagged project: the untagged project does not erase personal.
	tUntagged := h.openThread(t, "Untagged project thread", 0)
	post(tUntagged, aPerso, sPerso)
	post(tUntagged, aUntagged, sUntagged)
	// 3b. Only an untagged project: stays untagged (visible everywhere).
	tOnlyUntagged := h.openThread(t, "Only untagged project thread", 0)
	post(tOnlyUntagged, aUntagged, sUntagged)
	// 3c. Current active participant overrides departed historical author:
	// sWork wrote historically and is no longer a participant; sActivePerso is currently active.
	tCurrentBeatsHistory := h.openThread(t, "Active participant beats history", 0)
	post(tCurrentBeatsHistory, aWork, sWork)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4)`, tCurrentBeatsHistory, aActivePerso, sActivePerso, now.Add(-2*time.Hour))
	exec(`UPDATE sessions SET started_at = $2 WHERE id = $1`, sActivePerso, now.Add(-2*time.Hour))
	// 3d. Dual-context project alongside a work project: stays both [personal, work].
	tDual := h.openThread(t, "Dual context project thread", 0)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4)`, tDual, aDual, sDual, now)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4)`, tDual, aWork, sWork, now)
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

	// 12. An active participant without a project of the user's and a departed work author:
	// the active participant decides, the thread stays untagged (history ignored).
	tActiveNoProject := h.openThread(t, "Active participant without project", 0)
	post(tActiveNoProject, aWork, sWork)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4)`, tActiveNoProject, aUnknown, sUnknown, now)

	type ctxView struct {
		ContextTags     []string `json:"spaces"`
		ContextProjects []string `json:"context_projects"`
		AwaitsMe        bool     `json:"awaits_me"`
		MyWakeup        bool     `json:"my_wakeup"`
	}
	want := map[int64]ctxView{
		tLeft:                {[]string{"personal"}, []string{"perso-game"}, false, false},
		tMulti:               {[]string{"personal", "work"}, []string{"perso-game", "work-app"}, false, false},
		tUntagged:            {[]string{"personal"}, []string{"perso-game", "untagged-tool"}, false, false},
		tOnlyUntagged:        {[]string{}, []string{"untagged-tool"}, false, false},
		tCurrentBeatsHistory: {[]string{"personal"}, []string{"perso-game"}, false, false},
		tDual:                {[]string{"personal", "work"}, []string{"dual-platform", "work-app"}, false, false},
		tHuman:               {[]string{}, []string{}, false, false},
		tMerged:              {[]string{"personal"}, []string{"perso-game"}, false, false},
		tForeign:             {[]string{}, []string{}, false, false},
		tAwaits:              {[]string{"personal"}, []string{"perso-game"}, true, false},
		tDone:                {[]string{"personal"}, []string{"perso-game"}, false, false},
		tMyWake:              {[]string{"personal"}, []string{"perso-game"}, false, true},
		tAgentWake:           {[]string{"personal"}, []string{"perso-game"}, false, false},
		tRemote:              {[]string{"work"}, []string{"team/remote-app"}, false, false},
		tName:                {[]string{"personal"}, []string{"perso/name-app"}, false, false},
		tUnknown:             {[]string{}, []string{}, false, false},
		tActiveNoProject:     {[]string{}, []string{}, false, false},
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

	// Thread list under the context filter (`context=`), read in small pages: exactly the
	// threads untagged or carrying the mode's tag, the cursor walking past hidden ones.
	visibleUnder := func(tags []string, mode string) bool {
		if len(tags) == 0 {
			return true
		}
		for _, tag := range tags {
			if tag == mode {
				return true
			}
		}
		return false
	}
	for _, mode := range []string{"work", "personal"} {
		got := map[int64]bool{}
		cursor := ""
		firstTotal := -1
		for pages := 0; ; pages++ {
			if pages > 50 {
				t.Fatalf("context=%s: cursor never ends", mode)
			}
			path := "/api/v3/threads?state=open&limit=2&context=" + mode
			if cursor != "" {
				path += "&after=" + cursor
			}
			resp, raw := rtJSON(t, h.srv, http.MethodGet, path, nil, h.opHeaders)
			mustStatus(t, resp, raw, http.StatusOK)
			var page struct {
				Items []struct {
					ID          int64    `json:"id"`
					ContextTags []string `json:"spaces"`
				} `json:"items"`
				Total      *int    `json:"total"`
				HasMore    bool    `json:"has_more"`
				NextCursor *string `json:"next_cursor"`
			}
			if err := json.Unmarshal(raw, &page); err != nil {
				t.Fatalf("decode context=%s page: %v", mode, err)
			}
			if pages == 0 {
				if page.Total == nil {
					t.Fatalf("context=%s: first page total is null, want the filtered total", mode)
				}
				firstTotal = *page.Total
			} else if page.Total != nil {
				t.Errorf("context=%s: page %d total = %d, want null (given on the first page only)", mode, pages, *page.Total)
			}
			if len(page.Items) > 2 {
				t.Errorf("context=%s: page of %d items, limit 2", mode, len(page.Items))
			}
			for _, it := range page.Items {
				if got[it.ID] {
					t.Errorf("context=%s: thread %d listed twice", mode, it.ID)
				}
				got[it.ID] = true
				if !visibleUnder(it.ContextTags, mode) {
					t.Errorf("context=%s: thread %d listed with tags %v", mode, it.ID, it.ContextTags)
				}
			}
			if !page.HasMore || page.NextCursor == nil {
				break
			}
			cursor = *page.NextCursor
		}
		if firstTotal != len(got) {
			t.Errorf("context=%s: first page total = %d, threads listed = %d", mode, firstTotal, len(got))
		}
		for tid, w := range want {
			if visibleUnder(w.ContextTags, mode) != got[tid] {
				t.Errorf("context=%s: thread %d (tags %v) listed=%v", mode, tid, w.ContextTags, got[tid])
			}
		}
	}
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/threads?context=hobby", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusUnprocessableEntity)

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

	// For you thread cards and pending question cards.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/for-you", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var forYou struct {
		Threads []struct {
			ThreadID int64 `json:"thread_id"`
			ctxView
		} `json:"threads"`
		Questions []struct {
			ThreadID    int64    `json:"thread_id"`
			ContextTags []string `json:"spaces"`
		} `json:"questions"`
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
	foundAwaitsQuestion := false
	for _, q := range forYou.Questions {
		if q.ThreadID == tAwaits {
			foundAwaitsQuestion = true
			if !reflect.DeepEqual(q.ContextTags, []string{"personal"}) {
				t.Errorf("for-you question on thread %d: context_tags = %v, want [personal]", tAwaits, q.ContextTags)
			}
		}
	}
	if !foundAwaitsQuestion {
		t.Errorf("for-you: expected pending question for thread %d", tAwaits)
	}

	// "For you" under the context filter: the personal question and threads leave, and the
	// question leaves the badge.
	var allBadge struct {
		Badge int `json:"badge"`
	}
	_ = json.Unmarshal(raw, &allBadge)
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/for-you?context=work", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var workForYou struct {
		Threads []struct {
			ThreadID    int64    `json:"thread_id"`
			ContextTags []string `json:"spaces"`
		} `json:"threads"`
		Questions []struct {
			ThreadID    int64    `json:"thread_id"`
			ContextTags []string `json:"spaces"`
		} `json:"questions"`
		Badge int `json:"badge"`
	}
	if err := json.Unmarshal(raw, &workForYou); err != nil {
		t.Fatalf("decode for-you context=work: %v", err)
	}
	for _, q := range workForYou.Questions {
		if !visibleUnder(q.ContextTags, "work") {
			t.Errorf("for-you context=work: question on thread %d with tags %v", q.ThreadID, q.ContextTags)
		}
	}
	for _, th := range workForYou.Threads {
		if !visibleUnder(th.ContextTags, "work") {
			t.Errorf("for-you context=work: thread %d with tags %v", th.ThreadID, th.ContextTags)
		}
	}
	if workForYou.Badge >= allBadge.Badge {
		t.Errorf("for-you context=work: badge %d, want below the unfiltered %d (the personal question leaves it)",
			workForYou.Badge, allBadge.Badge)
	}

	// Additional endpoints exposing context_tags: /api/v3/activity, /api/v3/pulse,
	// /api/v3/ui/silent-sessions, /api/v3/projects/summary.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/activity", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var actBody struct {
		Machines []struct {
			Sessions []struct {
				ID          int64    `json:"id"`
				ContextTags []string `json:"spaces"`
			} `json:"sessions"`
		} `json:"machines"`
	}
	if err := json.Unmarshal(raw, &actBody); err != nil {
		t.Fatalf("decode activity: %v", err)
	}
	actTags := map[int64][]string{}
	for _, m := range actBody.Machines {
		for _, s := range m.Sessions {
			actTags[s.ID] = s.ContextTags
		}
	}
	for sid, wantTags := range map[int64][]string{
		sWork: {"work"}, sPerso: {"personal"}, sDual: {"personal", "work"}, sUntagged: {},
	} {
		if got, ok := actTags[sid]; !ok || !reflect.DeepEqual(got, wantTags) {
			t.Errorf("activity session %d: got %v (present=%v), want %v", sid, got, ok, wantTags)
		}
	}

	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/pulse", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var pulseBody struct {
		Items []struct {
			Sessions []struct {
				SessionID   int64    `json:"session_id"`
				ContextTags []string `json:"spaces"`
			} `json:"sessions"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &pulseBody); err != nil {
		t.Fatalf("decode pulse: %v", err)
	}
	pulseTags := map[int64][]string{}
	for _, it := range pulseBody.Items {
		for _, s := range it.Sessions {
			pulseTags[s.SessionID] = s.ContextTags
		}
	}
	for sid, wantTags := range map[int64][]string{
		sWork: {"work"}, sPerso: {"personal"}, sDual: {"personal", "work"},
	} {
		if got, ok := pulseTags[sid]; !ok || !reflect.DeepEqual(got, wantTags) {
			t.Errorf("pulse session %d: got %v (present=%v), want %v", sid, got, ok, wantTags)
		}
	}

	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/silent-sessions?threshold_min=30", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var silentBody struct {
		Threads []struct {
			ThreadID    int64    `json:"thread_id"`
			ContextTags []string `json:"spaces"`
			Sessions    []struct {
				SessionID   int64    `json:"session_id"`
				ContextTags []string `json:"spaces"`
			} `json:"sessions"`
		} `json:"threads"`
	}
	if err := json.Unmarshal(raw, &silentBody); err != nil {
		t.Fatalf("decode silent-sessions: %v", err)
	}
	foundSilent := false
	for _, th := range silentBody.Threads {
		if th.ThreadID != tCurrentBeatsHistory {
			continue
		}
		foundSilent = true
		if !reflect.DeepEqual(th.ContextTags, []string{"personal"}) {
			t.Errorf("silent-sessions thread %d: context_tags = %v, want [personal]", th.ThreadID, th.ContextTags)
		}
		for _, s := range th.Sessions {
			if s.SessionID == sActivePerso && !reflect.DeepEqual(s.ContextTags, []string{"personal"}) {
				t.Errorf("silent-sessions session %d: context_tags = %v, want [personal]", s.SessionID, s.ContextTags)
			}
		}
	}
	if !foundSilent {
		t.Errorf("silent-sessions: expected thread %d with idle session %d", tCurrentBeatsHistory, sActivePerso)
	}

	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/projects/summary", nil, h.machHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var summaryBody struct {
		Items []struct {
			ID          int64    `json:"id"`
			ContextTags []string `json:"spaces"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &summaryBody); err != nil {
		t.Fatalf("decode projects/summary: %v", err)
	}
	summaryTags := map[int64][]string{}
	for _, it := range summaryBody.Items {
		summaryTags[it.ID] = it.ContextTags
	}
	for rid, wantTags := range map[int64][]string{
		workRepo: {"work"}, persoRepo: {"personal"}, dualRepo: {"personal", "work"}, untaggedRepo: {},
	} {
		if got, ok := summaryTags[rid]; !ok || !reflect.DeepEqual(got, wantTags) {
			t.Errorf("projects/summary repo %d: got %v (present=%v), want %v", rid, got, ok, wantTags)
		}
	}

	// Additional endpoints for Machines screen and Participant Picker modals:
	// /api/v3/machines, /api/v3/ui/candidates (sessions + idle agents), and /api/v3/ui/launch.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/machines", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var machinesBody struct {
		Machines []struct {
			Sessions []struct {
				SessionID   int64    `json:"session_id"`
				ContextTags []string `json:"spaces"`
			} `json:"sessions"`
		} `json:"machines"`
	}
	if err := json.Unmarshal(raw, &machinesBody); err != nil {
		t.Fatalf("decode machines: %v", err)
	}
	machSessTags := map[int64][]string{}
	for _, m := range machinesBody.Machines {
		for _, s := range m.Sessions {
			machSessTags[s.SessionID] = s.ContextTags
		}
	}
	for sid, wantTags := range map[int64][]string{
		sWork: {"work"}, sPerso: {"personal"}, sDual: {"personal", "work"}, sUntagged: {},
	} {
		if got, ok := machSessTags[sid]; !ok || !reflect.DeepEqual(got, wantTags) {
			t.Errorf("machines session %d: got %v (present=%v), want %v", sid, got, ok, wantTags)
		}
	}

	exec(`INSERT INTO installations (machine_id, tool, capabilities) VALUES ($1, 'claude-code', $2::jsonb)`,
		h.machineID, `{"repositories":[
			{"name":"work-app","path":"/srv/work-app"},
			{"name":"perso-game","path":"/srv/perso-game"},
			{"name":"dual-platform","path":"/srv/dual-platform"},
			{"name":"untagged-tool","path":"/srv/untagged-tool"}
		]}`)
	exec(`INSERT INTO installations (machine_id, tool, capabilities) VALUES ($1, 'gemini', '{"synthetic":true}'::jsonb)`, h.machineID)
	exec(`INSERT INTO installations (machine_id, tool, capabilities) VALUES ($1, 'codex', '{"state":"detected"}'::jsonb)`, h.machineID)
	exec(`INSERT INTO installations (machine_id, tool, capabilities) VALUES ($1, 'opencode', '{}'::jsonb)`, h.machineID)
	exec(`INSERT INTO inventory_choices (machine_id, kind, key, state, decided_by) VALUES ($1, 'tool', 'open-code', 'excluded', 'test')`, h.machineID)
	exec(`INSERT INTO inventory_choices (machine_id, kind, key, state, decided_by) VALUES ($1, 'tool', 'claude-code', 'confirmed', 'test')`, h.machineID)

	exec(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('idle-perso', $1, 'claude-code', 'perso-game')`, h.machineID)
	exec(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('idle-work', $1, 'claude', 'work-app')`, h.machineID)
	exec(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('idle-none', $1, 'gemini', 'aucun')`, h.machineID)
	exec(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('idle-detected', $1, 'codex', 'work-app')`, h.machineID)
	exec(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('idle-excluded', $1, 'opencode', 'work-app')`, h.machineID)

	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/candidates", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var candBody struct {
		Sessions []struct {
			SessionID   int64    `json:"session_id"`
			ContextTags []string `json:"spaces"`
		} `json:"sessions"`
		Agents []struct {
			Name            string   `json:"name"`
			ContextTags     []string `json:"spaces"`
			UnavailableCode *string  `json:"unavailable_code"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(raw, &candBody); err != nil {
		t.Fatalf("decode candidates: %v", err)
	}
	candSessTags := map[int64][]string{}
	for _, s := range candBody.Sessions {
		candSessTags[s.SessionID] = s.ContextTags
	}
	for sid, wantTags := range map[int64][]string{
		sWork: {"work"}, sPerso: {"personal"}, sDual: {"personal", "work"}, sUntagged: {},
	} {
		if got, ok := candSessTags[sid]; !ok || !reflect.DeepEqual(got, wantTags) {
			t.Errorf("candidates session %d: got %v (present=%v), want %v", sid, got, ok, wantTags)
		}
	}
	candAgentTags := map[string][]string{}
	candAgentUnavailable := map[string]bool{}
	for _, a := range candBody.Agents {
		candAgentTags[a.Name] = a.ContextTags
		candAgentUnavailable[a.Name] = a.UnavailableCode != nil && *a.UnavailableCode != ""
	}
	for name, wantTags := range map[string][]string{
		"idle-perso": {"personal"}, "idle-work": {"work"}, "idle-none": {}, "idle-detected": {"work"}, "idle-excluded": {"work"},
	} {
		if got, ok := candAgentTags[name]; !ok || !reflect.DeepEqual(got, wantTags) {
			t.Errorf("candidates agent %q: got %v (present=%v), want %v", name, got, ok, wantTags)
		}
	}
	// Spawnability reuses app.filterAvailableInstallations: confirmed tool + alias are spawnable,
	// synthetic, capability-detected, and alias-excluded installations are marked unavailable.
	for name, wantUnavail := range map[string]bool{
		"idle-perso": false, "idle-work": false, "idle-none": true, "idle-detected": true, "idle-excluded": true,
	} {
		if got := candAgentUnavailable[name]; got != wantUnavail {
			t.Errorf("candidates agent %q unavailable=%v, want %v", name, got, wantUnavail)
		}
	}

	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/launch", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var launchBody struct {
		Offers []struct {
			Tool         string `json:"tool"`
			Repositories []struct {
				Name        string   `json:"name"`
				ContextTags []string `json:"spaces"`
			} `json:"repositories"`
			RepositoryDetails []struct {
				Name        string   `json:"name"`
				ContextTags []string `json:"spaces"`
			} `json:"repository_details"`
		} `json:"offers"`
	}
	if err := json.Unmarshal(raw, &launchBody); err != nil {
		t.Fatalf("decode launch: %v", err)
	}
	launchRepoTags := map[string][]string{}
	launchDetailTags := map[string][]string{}
	foundClaudeOffer := false
	for _, off := range launchBody.Offers {
		if off.Tool != "claude-code" {
			continue
		}
		foundClaudeOffer = true
		for _, r := range off.Repositories {
			launchRepoTags[r.Name] = r.ContextTags
		}
		for _, r := range off.RepositoryDetails {
			launchDetailTags[r.Name] = r.ContextTags
		}
	}
	if !foundClaudeOffer {
		t.Fatalf("launch: expected claude-code offer")
	}
	for name, wantTags := range map[string][]string{
		"work-app": {"work"}, "perso-game": {"personal"}, "dual-platform": {"personal", "work"}, "untagged-tool": {},
	} {
		if got, ok := launchRepoTags[name]; !ok || !reflect.DeepEqual(got, wantTags) {
			t.Errorf("launch repositories[%q]: got %v (present=%v), want %v", name, got, ok, wantTags)
		}
		if got, ok := launchDetailTags[name]; !ok || !reflect.DeepEqual(got, wantTags) {
			t.Errorf("launch repository_details[%q]: got %v (present=%v), want %v", name, got, ok, wantTags)
		}
	}

	// Session-scoped reads under the context filter: every item carrying context tags is
	// visible under the mode, while the unfiltered reads do carry personal-only items.
	var hiddenUnfiltered int
	for _, path := range []string{"/api/v3/ui/sessions", "/api/v3/activity", "/api/v3/ui/usage",
		"/api/v3/ui/candidates", "/api/v3/machines", "/api/v3/pulse", "/api/v3/ui/projects", "/api/v3/ui/launch"} {
		resp, raw = rtJSON(t, h.srv, http.MethodGet, path, nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		hiddenUnfiltered += countContextHidden(t, raw, "work", visibleUnder)
		resp, raw = rtJSON(t, h.srv, http.MethodGet, path+"?context=work", nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		if n := countContextHidden(t, raw, "work", visibleUnder); n != 0 {
			t.Errorf("%s?context=work: %d item(s) of the other context", path, n)
		}
		resp, raw = rtJSON(t, h.srv, http.MethodGet, path+"?context=hobby", nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusUnprocessableEntity)
	}
	if hiddenUnfiltered == 0 {
		t.Errorf("session-scoped reads: no personal-only item without a filter, the check proves nothing")
	}

	// The consumption per session (the Network strip sums it): the other context's sessions
	// leave, untagged and dual-tagged ones stay.
	consumedAt := h.clk.Now().UTC().Add(-10 * time.Minute).Truncate(time.Minute)
	for _, sid := range []int64{sWork, sPerso, sDual, sUntagged} {
		if _, err := h.pool.Exec(ctx, `
			INSERT INTO activity_minutes (session_id, minute, output_tokens) VALUES ($1, $2, 100)
			ON CONFLICT (session_id, minute) DO UPDATE SET output_tokens = EXCLUDED.output_tokens
		`, sid, consumedAt); err != nil {
			t.Fatalf("seed activity minutes: %v", err)
		}
	}
	for _, c := range []struct {
		mode string
		want map[int64]bool
	}{
		{"all", map[int64]bool{sWork: true, sPerso: true, sDual: true, sUntagged: true}},
		{"work", map[int64]bool{sWork: true, sPerso: false, sDual: true, sUntagged: true}},
		{"personal", map[int64]bool{sWork: false, sPerso: true, sDual: true, sUntagged: true}},
	} {
		resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/activity/history?since=60&step=5&context="+c.mode, nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		var hist struct {
			Sessions []struct {
				ID int64 `json:"id"`
			} `json:"sessions"`
		}
		if err := json.Unmarshal(raw, &hist); err != nil {
			t.Fatalf("decode activity/history: %v", err)
		}
		got := map[int64]bool{}
		for _, s := range hist.Sessions {
			got[s.ID] = true
		}
		for sid, want := range c.want {
			if got[sid] != want {
				t.Errorf("activity/history context=%s: session %d present=%v, want %v", c.mode, sid, got[sid], want)
			}
		}
	}
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/activity/history?context=hobby", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusUnprocessableEntity)

	// The Network view: the window's sessions and threads of the other context leave, and the
	// counts follow.
	type ovItem struct {
		ContextTags []string `json:"spaces"`
	}
	type ovBody struct {
		Window struct {
			Sessions []ovItem       `json:"sessions"`
			Threads  []ovItem       `json:"threads"`
			Counts   map[string]int `json:"counts"`
		} `json:"window"`
	}
	var ovAll, ovWork ovBody
	for _, c := range []struct {
		path string
		into *ovBody
	}{{"/api/v3/ui/overview?window_h=720", &ovAll}, {"/api/v3/ui/overview?window_h=720&context=work", &ovWork}} {
		resp, raw = rtJSON(t, h.srv, http.MethodGet, c.path, nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		if err := json.Unmarshal(raw, c.into); err != nil {
			t.Fatalf("decode %s: %v", c.path, err)
		}
	}
	hiddenOv := 0
	for _, it := range append(append([]ovItem{}, ovAll.Window.Sessions...), ovAll.Window.Threads...) {
		if !visibleUnder(it.ContextTags, "work") {
			hiddenOv++
		}
	}
	if hiddenOv == 0 {
		t.Errorf("ui/overview: no personal-only session or thread without a filter, the check proves nothing")
	}
	for _, it := range append(append([]ovItem{}, ovWork.Window.Sessions...), ovWork.Window.Threads...) {
		if !visibleUnder(it.ContextTags, "work") {
			t.Errorf("ui/overview?context=work: item with tags %v", it.ContextTags)
		}
	}
	if got := ovWork.Window.Counts["threads"]; got != len(ovWork.Window.Threads) {
		t.Errorf("ui/overview?context=work: counts.threads %d, want %d", got, len(ovWork.Window.Threads))
	}
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/overview?context=hobby", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusUnprocessableEntity)
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/recent?context=work", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)

	// `active` says whether any session is open, whatever the filter: a filter that hides every
	// open session does not mean the actions are cut.
	var sessAll, sessPerso, sessWork struct {
		Active bool `json:"active"`
		Open   int  `json:"open"`
	}
	for _, c := range []struct {
		path string
		into any
	}{{"/api/v3/ui/sessions", &sessAll}, {"/api/v3/ui/sessions?context=personal", &sessPerso},
		{"/api/v3/ui/sessions?context=work", &sessWork}} {
		resp, raw = rtJSON(t, h.srv, http.MethodGet, c.path, nil, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		if err := json.Unmarshal(raw, c.into); err != nil {
			t.Fatalf("decode %s: %v", c.path, err)
		}
	}
	if sessWork.Active != sessAll.Active || sessPerso.Active != sessAll.Active {
		t.Errorf("ui/sessions active: all=%v work=%v personal=%v, want the same", sessAll.Active, sessWork.Active, sessPerso.Active)
	}
	if sessWork.Open+sessPerso.Open < sessAll.Open {
		t.Errorf("ui/sessions open: work %d + personal %d < all %d", sessWork.Open, sessPerso.Open, sessAll.Open)
	}
	var sessExplicitAll struct {
		Open int `json:"open"`
	}
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/sessions?context=all", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	if err := json.Unmarshal(raw, &sessExplicitAll); err != nil {
		t.Fatalf("decode ui/sessions?context=all: %v", err)
	}
	if sessExplicitAll.Open != sessAll.Open {
		t.Errorf("ui/sessions?context=all: open %d, want the unfiltered %d (thread cards and menus read it)",
			sessExplicitAll.Open, sessAll.Open)
	}

	// Once the active participant ends, thread context falls back to historical authors.
	exec(`UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, sActivePerso, now)
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", tCurrentBeatsHistory), nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var afterEnd ctxView
	_ = json.Unmarshal(raw, &afterEnd)
	if !reflect.DeepEqual(afterEnd.ContextTags, []string{"personal", "work"}) {
		t.Errorf("after active participant ended: context_tags = %v, want [personal work]", afterEnd.ContextTags)
	}

	// Reassigning a project's space shows at the next read (nothing is copied onto threads).
	exec(`
		INSERT INTO repository_spaces (repository_id, space_id)
		SELECT $1, id FROM spaces WHERE owner_user_id = $2 AND key = 'work'
		ON CONFLICT DO NOTHING`, untaggedRepo, h.ownerUserID)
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
			ContextTags []string `json:"spaces"`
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
	// Documents under the context filter: the other context's documents leave the list and
	// its total.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/documents?view=all&limit=200&context=work", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var workDocs struct {
		Items []struct {
			ID          int64    `json:"id"`
			ContextTags []string `json:"spaces"`
		} `json:"items"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(raw, &workDocs); err != nil {
		t.Fatalf("decode work documents: %v", err)
	}
	if workDocs.Total != len(workDocs.Items) {
		t.Errorf("documents context=work: total %d, items %d", workDocs.Total, len(workDocs.Items))
	}
	gotWorkDocs := map[int64]bool{}
	for _, it := range workDocs.Items {
		gotWorkDocs[it.ID] = true
		if !visibleUnder(it.ContextTags, "work") {
			t.Errorf("documents context=work: document %d listed with tags %v", it.ID, it.ContextTags)
		}
	}
	for id, tags := range wantDocs {
		if visibleUnder(tags, "work") != gotWorkDocs[id] {
			t.Errorf("documents context=work: document %d (tags %v) listed=%v", id, tags, gotWorkDocs[id])
		}
	}
	// A read limited to one thread (the documents panel of a thread opened by link) is not a
	// list: the filter does not apply, even when the thread belongs to the other context.
	resp, raw = rtJSON(t, h.srv, http.MethodGet,
		fmt.Sprintf("/api/v3/ui/documents?thread_id=%d&view=all&context=work", tLeft), nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var oneThread struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(raw, &oneThread); err != nil {
		t.Fatalf("decode thread documents: %v", err)
	}
	foundPersonalDoc := false
	for _, it := range oneThread.Items {
		if tags, ok := wantDocs[it.ID]; ok && reflect.DeepEqual(tags, []string{"personal"}) {
			foundPersonalDoc = true
		}
	}
	if !foundPersonalDoc || oneThread.Total != len(oneThread.Items) {
		t.Errorf("documents thread_id=%d context=work: personal document missing (items %d, total %d)",
			tLeft, len(oneThread.Items), oneThread.Total)
	}

	// Merging repositories unions context_tags onto the surviving target repository.
	mergeUntagged := newRepo(h.ownerUserID, "merge-untagged", []string{})
	mergePerso := newRepo(h.ownerUserID, "merge-perso", []string{"personal"})
	mergeWork := newRepo(h.ownerUserID, "merge-work", []string{"work"})
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/projects/same", map[string]any{
		"first_repository_id":  mergeUntagged,
		"second_repository_id": mergePerso,
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var merge1 struct {
		Target struct {
			ID          int64    `json:"id"`
			ContextTags []string `json:"spaces"`
		} `json:"target_repository"`
	}
	if err := json.Unmarshal(raw, &merge1); err != nil {
		t.Fatalf("decode first merge: %v", err)
	}
	if !reflect.DeepEqual(merge1.Target.ContextTags, []string{"personal"}) {
		t.Errorf("merge untagged+personal: target context_tags = %v, want [personal]", merge1.Target.ContextTags)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/projects/same", map[string]any{
		"first_repository_id":  merge1.Target.ID,
		"second_repository_id": mergeWork,
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var merge2 struct {
		Target struct {
			ID          int64    `json:"id"`
			ContextTags []string `json:"spaces"`
		} `json:"target_repository"`
	}
	if err := json.Unmarshal(raw, &merge2); err != nil {
		t.Fatalf("decode second merge: %v", err)
	}
	if !reflect.DeepEqual(merge2.Target.ContextTags, []string{"personal", "work"}) {
		t.Errorf("merge personal+work: target context_tags = %v, want [personal work]", merge2.Target.ContextTags)
	}

	// Sheet write authorization stays strict: when a repository has a declared presence path,
	// a same-user session in another directory sharing the same basename (/tmp/work-app) is
	// refused (403 not_repository_session), even though ProjectIndex.Resolve can still use
	// the basename fallback for context tagging.
	exec(`INSERT INTO repository_presences (repository_id, machine_id, path, updated_at, updated_by)
		VALUES ($1, $2, '/srv/repos/work-app', $3, 'test')`, workRepo, h.machineID, now)
	sTmpSameName, tmpCode, aTmpSameName := h.declareSession(t, "ctx-tmp-same-name")
	exec(`UPDATE sessions SET repository_id = NULL, repo_remote = NULL, repo_root = NULL, cwd = '/tmp/work-app' WHERE id = $1`, sTmpSameName)
	exec(`UPDATE agents SET repo = 'work-app' WHERE id = $1`, aTmpSameName)
	resp, raw = rtJSON(t, h.srv, http.MethodPut, fmt.Sprintf("/api/v3/projects/%d/sheet", workRepo), map[string]any{
		"base_version": 0,
		"title":        "Unauthorized Sheet Edit",
		"mission":      "Must be refused from /tmp/work-app",
	}, h.sessionHeaders(tmpCode))
	var sheetErr struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &sheetErr)
	if resp.StatusCode != http.StatusForbidden || sheetErr.Error != "not_repository_session" {
		t.Fatalf("sheet edit from /tmp/work-app: status=%d err=%q body=%s, want 403 not_repository_session", resp.StatusCode, sheetErr.Error, raw)
	}
}

// countContextHidden walks a JSON body and counts the objects whose `context_tags` are not
// visible under mode.
func countContextHidden(t *testing.T, raw []byte, mode string, visible func([]string, string) bool) int {
	t.Helper()
	var body any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	n := 0
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if rawTags, ok := x["spaces"].([]any); ok {
				if allSp, _ := x["all_spaces"].(bool); !allSp {
					tags := make([]string, 0, len(rawTags))
					for _, tg := range rawTags {
						if s, ok := tg.(string); ok {
							tags = append(tags, s)
						}
					}
					if !visible(tags, mode) {
						n++
					}
				}
			}
			for _, c := range x {
				walk(c)
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	walk(body)
	return n
}
