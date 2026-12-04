package delivery

// End-of-session repository check: records each session's initial main-branch
// commit at startup (once per session, never overwritten on re-attach) and,
// when a turn ends or the session detaches after merging work into the main
// branch, asks Agora's at-most-once `/api/v3/sessions/{id}/repository-end-check`.

import (
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/pyjson"
)

type sessionBaseline struct {
	SessionID  int64
	Key        string
	RepoRoot   string
	MainBranch string
	StartSHA   string
	Prompted   bool
}

func (a *Welcome) recordBaseline(sid int64, key, repoRoot string) {
	if sid <= 0 || strings.TrimSpace(repoRoot) == "" || a.Head == nil {
		return
	}
	a.mu.Lock()
	if a.baselines == nil {
		a.baselines = map[int64]*sessionBaseline{}
	}
	if a.baselineByKey == nil {
		a.baselineByKey = map[string]int64{}
	}
	if existing, ok := a.baselines[sid]; ok {
		if key != "" && existing.Key == "" {
			existing.Key = key
			a.baselineByKey[key] = sid
		}
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()

	branch, sha := a.Head(repoRoot)
	if branch == "" || sha == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.baselines[sid]; ok {
		return
	}
	a.baselines[sid] = &sessionBaseline{
		SessionID:  sid,
		Key:        key,
		RepoRoot:   repoRoot,
		MainBranch: branch,
		StartSHA:   sha,
	}
	if key != "" {
		a.baselineByKey[key] = sid
	}
}

func (a *Welcome) forgetBaseline(sid int64, key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if sid == 0 && key != "" {
		sid = a.baselineByKey[key]
	}
	if sid > 0 {
		if b, ok := a.baselines[sid]; ok && b.Key != "" {
			delete(a.baselineByKey, b.Key)
		}
		delete(a.baselines, sid)
	}
	if key != "" {
		delete(a.baselineByKey, key)
	}
}

func (a *Welcome) lookupBaseline(sid int64, key string) *sessionBaseline {
	a.mu.Lock()
	defer a.mu.Unlock()
	if sid == 0 && key != "" {
		sid = a.baselineByKey[key]
	}
	if sid <= 0 {
		return nil
	}
	b := a.baselines[sid]
	if b == nil {
		return nil
	}
	cp := *b
	return &cp
}

func (a *Welcome) markBaselinePrompted(sid int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if b, ok := a.baselines[sid]; ok {
		b.Prompted = true
	}
}

// EndCheckForSession checks whether work was merged into the session's main
// branch since startup and, if so, asks Agora once whether to prompt the agent.
// Returns `(false, "")` immediately without any HTTP call if no baseline exists,
// the session was already checked, or the main branch has not advanced.
func (a *Welcome) EndCheckForSession(sid int64, key string) (bool, string) {
	if a.Merged == nil || a.Call == nil {
		return false, ""
	}
	b := a.lookupBaseline(sid, key)
	if b == nil || b.Prompted || b.RepoRoot == "" || b.MainBranch == "" || b.StartSHA == "" {
		return false, ""
	}
	merged, branch, commits := a.Merged(b.RepoRoot, b.MainBranch, b.StartSHA)
	if !merged {
		return false, ""
	}
	body := pyjson.O(
		"merged_on_main", true,
		"main_branch", branch,
		"commits_count", commits,
		"command_access", true,
	)
	r, err := a.Call("POST", fmt.Sprintf("/api/v3/sessions/%d/repository-end-check", b.SessionID), body, 5*time.Second, b.SessionID)
	if err != nil {
		return false, ""
	}
	a.markBaselinePrompted(b.SessionID)
	ro := pyjson.Obj(r)
	if ro == nil || !pyjson.Truthy(ro.Get("ask")) {
		return false, ""
	}
	question := strings.TrimSpace(pyjson.Str(pyjson.Or(ro.Get("question"), "")))
	if question == "" {
		return false, ""
	}
	return true, question
}

// EndCheck handles the local `end_check` socket signal sent by tool Stop hooks.
func (a *Welcome) EndCheck(raw any, _ int, _ bool) *pyjson.Object {
	m := asMap(raw)
	if m == nil {
		return pyjson.O("code", 0, "ask", false)
	}
	var sid int64
	if v, ok := pyjson.Int(m["session_id"]); ok && v > 0 {
		sid = v
	}
	key, _ := m["key"].(string)
	if key == "" {
		key, _ = m["session_key"].(string)
	}
	ask, question := a.EndCheckForSession(sid, strings.TrimSpace(key))
	if !ask {
		return pyjson.O("code", 0, "ask", false)
	}
	return pyjson.O("code", 0, "ask", true, "question", question)
}
