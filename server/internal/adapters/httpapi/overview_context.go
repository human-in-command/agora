package httpapi

import (
	"context"
	"reflect"

	"agora/server/internal/domain"
)

// The Work / Personal filter on the Network view (agora#111). Under a filter, the payloads of
// GET /api/v3/ui/overview, /api/v3/ui/recent and /api/v3/pulse lose the other context's
// sessions and threads, and every cross-reference, count and series follows, so the scene,
// its counters, panels and timeline need no client-side filtering. A session or thread with
// no tag (no project, or an untagged one) or both tags always stays.

// filterOverviewByContext filters a built overview payload in place. No-op without a filter.
// `teamVisible`: each team's visibility (`teamsVisibleUnder`); a team it marks hidden leaves
// with its liaisons, whatever its activity. Nil: teams are judged on their activity only.
func filterOverviewByContext(payload *uiOverviewResponse, mode string, teamVisible map[int64]bool) {
	if mode == "" || mode == domain.SpaceKeyAll || payload == nil {
		return
	}
	win := &payload.Window
	keptThreadIDs, hiddenThreadIDs, threads := filterOverviewThreads(win.Threads, mode)
	sessions, _, hiddenCodes := filterOverviewSessions(win.Sessions, win.Threads, mode, keptThreadIDs)
	filterOverviewCrossRefs(sessions, threads, keptThreadIDs, hiddenCodes)
	humans, guests := filterOverviewHumansGuests(win, threads, keptThreadIDs)
	filterOverviewCountsSeries(win, sessions, threads, humans, guests)
	filterOverviewSharing(payload, sessions, threads, hiddenThreadIDs, hiddenCodes, teamVisible)
}

// filterOverviewThreads keeps the threads of the selected context and reports the kept and
// hidden thread ids.
func filterOverviewThreads(rawThreads []uiOverviewThread, mode string) (keptThreadIDs, hiddenThreadIDs map[int64]bool, threads []uiOverviewThread) {
	keptThreadIDs = make(map[int64]bool, len(rawThreads))
	hiddenThreadIDs = make(map[int64]bool)
	threads = make([]uiOverviewThread, 0, len(rawThreads))
	for _, t := range rawThreads {
		if domain.SpaceSetVisible(domain.SpaceSet{Keys: t.Spaces, AllSpaces: t.AllSpaces}, mode) {
			keptThreadIDs[t.ID] = true
			threads = append(threads, t)
		} else {
			hiddenThreadIDs[t.ID] = true
		}
	}
	return keptThreadIDs, hiddenThreadIDs, threads
}

// filterOverviewSessions keeps the sessions of the selected context — a foreign session also
// leaves when every thread it takes part in left — and reports the kept and hidden session
// codes. `rawThreads` feeds the code-to-threads index.
func filterOverviewSessions(rawSessions []uiOverviewSession, rawThreads []uiOverviewThread, mode string, keptThreadIDs map[int64]bool) (sessions []uiOverviewSession, keptCodes, hiddenCodes map[string]bool) {
	threadsOfCode := overviewThreadsOfCode(rawThreads)
	sessions = make([]uiOverviewSession, 0, len(rawSessions))
	keptCodes = make(map[string]bool)
	for _, s := range rawSessions {
		if !domain.SpaceSetVisible(domain.SpaceSet{Keys: s.Spaces, AllSpaces: s.AllSpaces}, mode) {
			continue
		}
		if !s.IsMine && !foreignSessionStays(&s, threadsOfCode, keptThreadIDs) {
			continue
		}
		sessions = append(sessions, s)
		if s.Code != "" {
			keptCodes[s.Code] = true
		}
		for _, c := range s.HandoffCodes {
			if c != "" {
				keptCodes[c] = true
			}
		}
	}
	hiddenCodes = make(map[string]bool)
	for _, s := range rawSessions {
		if s.Code != "" && !keptCodes[s.Code] {
			hiddenCodes[s.Code] = true
		}
		for _, c := range s.HandoffCodes {
			if c != "" && !keptCodes[c] {
				hiddenCodes[c] = true
			}
		}
	}
	return sessions, keptCodes, hiddenCodes
}

// overviewThreadsOfCode indexes each thread by the codes of its session lines and members.
func overviewThreadsOfCode(rawThreads []uiOverviewThread) map[string][]int64 {
	threadsOfCode := make(map[string][]int64)
	for _, t := range rawThreads {
		for _, p := range t.Sessions {
			if p.Code != "" {
				threadsOfCode[p.Code] = append(threadsOfCode[p.Code], t.ID)
			}
		}
		for _, c := range t.Members {
			if c != "" {
				threadsOfCode[c] = append(threadsOfCode[c], t.ID)
			}
		}
	}
	return threadsOfCode
}

// filterOverviewCrossRefs: a kept session lists only kept threads, a kept thread only kept
// sessions and members.
func filterOverviewCrossRefs(sessions []uiOverviewSession, threads []uiOverviewThread, keptThreadIDs map[int64]bool, hiddenCodes map[string]bool) {
	for i := range sessions {
		ths := sessions[i].Threads
		kept := make([]uiOverviewSessionThread, 0, len(ths))
		for _, p := range ths {
			if keptThreadIDs[p.ThreadID] {
				kept = append(kept, p)
			}
		}
		if len(kept) != len(ths) {
			sessions[i].Threads = kept
		}
	}
	for i := range threads {
		if len(hiddenCodes) == 0 {
			break
		}
		filterOverviewThreadCrossRefs(&threads[i], hiddenCodes)
	}
}

// filterOverviewThreadCrossRefs keeps in one thread only the sessions and members whose
// code is not hidden.
func filterOverviewThreadCrossRefs(t *uiOverviewThread, hiddenCodes map[string]bool) {
	if len(t.Sessions) > 0 {
		kept := make([]uiOverviewThreadSession, 0, len(t.Sessions))
		for _, p := range t.Sessions {
			if !hiddenCodes[p.Code] {
				kept = append(kept, p)
			}
		}
		if len(kept) != len(t.Sessions) {
			t.Sessions = kept
		}
	}
	if len(t.Members) > 0 {
		kept := make([]string, 0, len(t.Members))
		for _, code := range t.Members {
			if !hiddenCodes[code] {
				kept = append(kept, code)
			}
		}
		if len(kept) != len(t.Members) {
			t.Members = kept
		}
	}
}

// filterOverviewHumansGuests filters the human lines (only their messages in kept threads,
// with recomputed counts) and keeps the guests of kept threads only.
func filterOverviewHumansGuests(win *uiOverviewWindow, threads []uiOverviewThread, keptThreadIDs map[int64]bool) (humans []uiOverviewHuman, guests []uiOverviewGuest) {
	recentByHandle := make(map[string]int)
	for _, t := range threads {
		for _, hx := range t.Humans {
			if hx.Handle != "" {
				recentByHandle[hx.Handle] += hx.Recent
			}
		}
	}
	rawHumans := win.Humans
	humans = make([]uiOverviewHuman, 0, len(rawHumans))
	for _, x := range rawHumans {
		humans = append(humans, filterOverviewHuman(x, recentByHandle, keptThreadIDs))
	}
	rawGuests := win.Guests
	guests = make([]uiOverviewGuest, 0, len(rawGuests))
	for _, g := range rawGuests {
		if keptThreadIDs[g.ThreadID] {
			guests = append(guests, g)
		}
	}
	return humans, guests
}

// filterOverviewHuman filters one human line's threads and recomputes its counts.
func filterOverviewHuman(x uiOverviewHuman, recentByHandle map[string]int, keptThreadIDs map[int64]bool) uiOverviewHuman {
	ths := x.Threads
	if ths == nil {
		return x
	}
	kept := make([]uiOverviewHumanThread, 0, len(ths))
	for _, p := range ths {
		if keptThreadIDs[p.ThreadID] {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(ths) {
		return x
	}
	msgs := 0
	for _, p := range kept {
		msgs += p.Messages
	}
	recent := 0
	if x.Handle != "" {
		if n, ok := recentByHandle[x.Handle]; ok {
			recent = n
		} else if msgs > 0 {
			recent = min(x.Recent, msgs)
		}
	}
	c := x
	c.Threads = kept
	c.Messages = msgs
	c.Recent = recent
	return c
}

// filterOverviewCountsSeries recomputes the counts and the series from what stays, and
// stores the filtered lists back into the window.
func filterOverviewCountsSeries(win *uiOverviewWindow, sessions []uiOverviewSession, threads []uiOverviewThread, humans []uiOverviewHuman, guests []uiOverviewGuest) {
	listening, busy, silent, messages := 0, 0, 0, 0
	for _, s := range sessions {
		if s.EndedAt != nil || s.State == "ended" {
			continue
		}
		switch {
		case s.State == "busy" || s.State == "working":
			busy++
		case s.State == "listening":
			listening++
		case s.State == "unreachable" || s.State == "silent":
			silent++
		}
	}
	for _, t := range threads {
		messages += t.Messages
	}
	counts := win.Counts
	counts.Messages = messages
	counts.Threads = len(threads)
	counts.Listening = listening
	counts.Busy = busy
	counts.Silent = silent
	counts.Humans = len(humans)
	counts.Guests = len(guests)
	if win.Series != nil {
		out := make([]int, len(win.Series))
		for _, t := range threads {
			for i, n := range t.Series {
				if i < len(out) {
					out[i] += n
				}
			}
		}
		win.Series = out
	}
	win.Sessions = sessions
	win.Threads = threads
	win.Humans = humans
	win.Guests = guests
	win.Counts = counts
}

// foreignSessionStays: a foreign session with no thread and no team liaison stays; otherwise
// it stays while it has a liaison or one of its threads stays.
func foreignSessionStays(s *uiOverviewSession, threadsOfCode map[string][]int64, keptThreadIDs map[int64]bool) bool {
	if len(s.Liaisons) > 0 {
		return true
	}
	ids := make([]int64, 0)
	for _, p := range s.Threads {
		ids = append(ids, p.ThreadID)
	}
	if s.Code != "" {
		ids = append(ids, threadsOfCode[s.Code]...)
	}
	for _, hc := range s.HandoffCodes {
		if hc != "" {
			ids = append(ids, threadsOfCode[hc]...)
		}
	}
	if len(ids) == 0 {
		return true
	}
	for _, id := range ids {
		if keptThreadIDs[id] {
			return true
		}
	}
	return false
}

// filterRecentByContext drops from a GET /api/v3/ui/recent payload the messages and
// deliveries of threads of the other context. No-op without a filter.
func (rt *Router) filterRecentByContext(ctx context.Context, userID int64, payload *uiRecentResponse, mode string) {
	if mode == "" || mode == domain.SpaceKeyAll || payload == nil {
		return
	}
	seen := make(map[int64]bool)
	ids := make([]int64, 0)
	addID := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, it := range payload.Items {
		addID(it.ThreadID)
	}
	for _, d := range payload.Deliveries {
		addID(d.ThreadID)
	}
	if len(ids) == 0 {
		return
	}
	contexts := rt.loadThreadContexts(ctx, userID, ids)
	visible := func(threadID int64) bool {
		return domain.SpaceSetVisible(contexts[threadID].spaces, mode)
	}
	items := make([]uiRecentItem, 0, len(payload.Items))
	for _, it := range payload.Items {
		if visible(it.ThreadID) {
			items = append(items, it)
		}
	}
	deliveries := make([]uiRecentDelivery, 0, len(payload.Deliveries))
	for _, d := range payload.Deliveries {
		if visible(d.ThreadID) {
			deliveries = append(deliveries, d)
		}
	}
	payload.Items = items
	payload.Deliveries = deliveries
}

func openThreadState(v any) bool {
	s, _ := v.(string)
	return s == "" || s == "open" || s == "ouvert"
}

func keepWhere(list []map[string]any, keep func(map[string]any) bool) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, it := range list {
		if it != nil && keep(it) {
			out = append(out, it)
		}
	}
	return out
}

func copyWith(m map[string]any, key string, v any) map[string]any {
	c := make(map[string]any, len(m))
	for k, x := range m {
		c[k] = x
	}
	c[key] = v
	return c
}

func mapList(v any) []map[string]any {
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		out := make([]map[string]any, 0, len(x))
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func stringList(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func anyInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case float64:
		return int64(x)
	case *int64:
		if x != nil {
			return *x
		}
	}
	return 0
}

// isNilValue: nil, or a typed nil (pointer, map, slice) held in an `any`.
func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

// pulseForeignSessionsVisible: for the open sessions of other users among sessionIDs, whether
// each stays under mode: it takes part in no thread, or in one thread of the visible context
// (the rule of the Network view, so the watch drawer and the scene agree).
func (rt *Router) pulseForeignSessionsVisible(ctx context.Context, userID int64, sessionIDs []int64, mode string) map[int64]bool {
	out := make(map[int64]bool, len(sessionIDs))
	for _, sid := range sessionIDs {
		out[sid] = true
	}
	if rt.deps.DB == nil || len(sessionIDs) == 0 {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT tp.session_id, tp.thread_id
		FROM thread_participants tp
		WHERE tp.session_id = ANY($1::bigint[])
	`, sessionIDs)
	if err != nil {
		return out
	}
	threadsOf := make(map[int64][]int64)
	tids := make([]int64, 0)
	for rows.Next() {
		var sid, tid int64
		if rows.Scan(&sid, &tid) == nil {
			threadsOf[sid] = append(threadsOf[sid], tid)
			tids = append(tids, tid)
		}
	}
	rows.Close()
	contexts := rt.loadThreadContexts(ctx, userID, tids)
	for sid, ths := range threadsOf {
		visible := false
		for _, tid := range ths {
			if domain.SpaceSetVisible(contexts[tid].spaces, mode) {
				visible = true
				break
			}
		}
		out[sid] = visible
	}
	return out
}
