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
func filterOverviewByContext(payload map[string]any, mode string, teamVisible map[int64]bool) {
	if mode == domain.ContextModeAll || payload == nil {
		return
	}
	win, _ := payload["window"].(map[string]any)
	if win == nil {
		return
	}
	rawSessions, _ := win["sessions"].([]map[string]any)
	rawThreads, _ := win["threads"].([]map[string]any)

	// Threads: their derived tags.
	keptThreadIDs := make(map[int64]bool, len(rawThreads))
	hiddenThreadIDs := make(map[int64]bool)
	threads := make([]map[string]any, 0, len(rawThreads))
	for _, t := range rawThreads {
		id := anyInt64(t["id"])
		if domain.ContextVisible(contextTagsOf(t), mode) {
			keptThreadIDs[id] = true
			threads = append(threads, t)
		} else {
			hiddenThreadIDs[id] = true
		}
	}

	// Sessions: their own tags; a foreign session (another user's, whose tags come from the
	// threads it takes part in) also leaves when every thread it takes part in left.
	threadsOfCode := make(map[string][]int64)
	for _, t := range rawThreads {
		id := anyInt64(t["id"])
		for _, p := range mapList(t["sessions"]) {
			if c, _ := p["code"].(string); c != "" {
				threadsOfCode[c] = append(threadsOfCode[c], id)
			}
		}
		for _, c := range stringList(t["members"]) {
			threadsOfCode[c] = append(threadsOfCode[c], id)
		}
	}
	sessions := make([]map[string]any, 0, len(rawSessions))
	keptCodes := make(map[string]bool)
	for _, s := range rawSessions {
		if !domain.ContextVisible(contextTagsOf(s), mode) {
			continue
		}
		if mine, ok := s["is_mine"].(bool); ok && !mine && !foreignSessionStays(s, threadsOfCode, keptThreadIDs) {
			continue
		}
		sessions = append(sessions, s)
		if c, _ := s["code"].(string); c != "" {
			keptCodes[c] = true
		}
		for _, c := range stringList(s["handoff_codes"]) {
			keptCodes[c] = true
		}
	}
	hiddenCodes := make(map[string]bool)
	for _, s := range rawSessions {
		if c, _ := s["code"].(string); c != "" && !keptCodes[c] {
			hiddenCodes[c] = true
		}
		for _, c := range stringList(s["handoff_codes"]) {
			if !keptCodes[c] {
				hiddenCodes[c] = true
			}
		}
	}

	// Cross-references: a kept session lists only kept threads, a kept thread only kept
	// sessions.
	for i, s := range sessions {
		if ths, ok := s["threads"].([]map[string]any); ok {
			kept := keepWhere(ths, func(p map[string]any) bool { return keptThreadIDs[anyInt64(p["thread_id"])] })
			if len(kept) != len(ths) {
				sessions[i] = copyWith(s, "threads", kept)
			}
		}
	}
	for i, t := range threads {
		if len(hiddenCodes) == 0 {
			break
		}
		c := t
		if ts, ok := t["sessions"].([]map[string]any); ok {
			kept := keepWhere(ts, func(p map[string]any) bool { c, _ := p["code"].(string); return !hiddenCodes[c] })
			if len(kept) != len(ts) {
				c = copyWith(c, "sessions", kept)
			}
		}
		if mem, ok := t["members"].([]string); ok {
			kept := make([]string, 0, len(mem))
			for _, code := range mem {
				if !hiddenCodes[code] {
					kept = append(kept, code)
				}
			}
			if len(kept) != len(mem) {
				c = copyWith(c, "members", kept)
			}
		}
		threads[i] = c
	}

	// Humans: only their messages in kept threads.
	recentByHandle := make(map[string]int)
	for _, t := range threads {
		for _, hx := range mapList(t["humans"]) {
			if hd, _ := hx["handle"].(string); hd != "" {
				recentByHandle[hd] += int(anyInt64(hx["recent"]))
			}
		}
	}
	rawHumans, _ := win["humans"].([]map[string]any)
	humans := make([]map[string]any, 0, len(rawHumans))
	for _, x := range rawHumans {
		ths, ok := x["threads"].([]map[string]any)
		if !ok {
			humans = append(humans, x)
			continue
		}
		kept := keepWhere(ths, func(p map[string]any) bool { return keptThreadIDs[anyInt64(p["thread_id"])] })
		if len(kept) == len(ths) {
			humans = append(humans, x)
			continue
		}
		msgs := 0
		for _, p := range kept {
			msgs += int(anyInt64(p["messages"]))
		}
		recent := 0
		if hd, _ := x["handle"].(string); hd != "" {
			if n, ok := recentByHandle[hd]; ok {
				recent = n
			} else if msgs > 0 {
				recent = min(int(anyInt64(x["recent"])), msgs)
			}
		}
		c := copyWith(x, "threads", kept)
		c["messages"] = msgs
		c["recent"] = recent
		humans = append(humans, c)
	}

	// Gateway guests: those of a kept thread.
	rawGuests, _ := win["guests"].([]map[string]any)
	guests := keepWhere(rawGuests, func(g map[string]any) bool {
		if _, ok := g["thread_id"]; ok && g["thread_id"] != nil {
			return keptThreadIDs[anyInt64(g["thread_id"])]
		}
		return true
	})

	// Counts and series, from what stays.
	listening, busy, paused, silent, messages := 0, 0, 0, 0, 0
	for _, s := range sessions {
		if s["ended_at"] != nil || s["state"] == "ended" {
			continue
		}
		switch {
		case s["push_paused_at"] != nil || s["state"] == "paused":
			paused++
		case s["state"] == "busy" || s["state"] == "working":
			busy++
		case s["state"] == "listening":
			listening++
		case s["state"] == "unreachable" || s["state"] == "silent":
			silent++
		}
	}
	for _, t := range threads {
		messages += int(anyInt64(t["messages"]))
	}
	counts := map[string]any{}
	if old, ok := win["counts"].(map[string]any); ok {
		for k, v := range old {
			counts[k] = v
		}
	}
	counts["messages"] = messages
	counts["threads"] = len(threads)
	counts["listening"] = listening
	counts["busy"] = busy
	counts["paused"] = paused
	counts["silent"] = silent
	counts["humans"] = len(humans)
	counts["guests"] = len(guests)
	if series, ok := win["series"].([]int); ok {
		out := make([]int, len(series))
		for _, t := range threads {
			if ts, ok := t["series"].([]int); ok {
				for i, n := range ts {
					if i < len(out) {
						out[i] += n
					}
				}
			}
		}
		win["series"] = out
	}
	win["sessions"] = sessions
	win["threads"] = threads
	win["humans"] = humans
	win["guests"] = guests
	win["counts"] = counts

	// Sharing: liaisons of hidden sessions leave, so do team agents of hidden sessions and
	// shared threads that left; a team whose whole activity left goes too.
	teamHidden := func(id any) bool {
		v, known := teamVisible[anyInt64(id)]
		return known && !v
	}
	if ls, ok := payload["liaisons"].([]map[string]any); ok {
		payload["liaisons"] = keepWhere(ls, func(l map[string]any) bool {
			if team, ok := l["team"].(map[string]any); ok && teamHidden(team["id"]) {
				return false
			}
			c, _ := l["session_code"].(string)
			return c == "" || !hiddenCodes[c]
		})
	}
	for i, s := range sessions {
		if ls, ok := s["liaisons"].([]map[string]any); ok && len(ls) > 0 {
			kept := keepWhere(ls, func(l map[string]any) bool { return !teamHidden(l["id"]) })
			if len(kept) != len(ls) {
				sessions[i] = copyWith(s, "liaisons", kept)
			}
		}
	}
	filterTeams := func(list []map[string]any) []map[string]any {
		out := make([]map[string]any, 0, len(list))
		for _, team := range list {
			if teamHidden(team["id"]) {
				continue
			}
			agents, _ := team["agents"].([]map[string]any)
			shared, _ := team["shared_threads"].([]map[string]any)
			keptAgents := keepWhere(agents, func(a map[string]any) bool {
				c, _ := a["session_code"].(string)
				return c == "" || !hiddenCodes[c]
			})
			keptShared := keepWhere(shared, func(th map[string]any) bool { return !hiddenThreadIDs[anyInt64(th["id"])] })
			// The team rule (`teamVisible`, shared with the Teams tab) decides when it is
			// known; only without it does a team whose whole activity left go.
			hadActivity := len(agents) > 0 || len(shared) > 0
			if teamVisible == nil && hadActivity && len(keptAgents) == 0 && len(keptShared) == 0 {
				continue
			}
			if len(keptAgents) == len(agents) && len(keptShared) == len(shared) {
				out = append(out, team)
				continue
			}
			c := copyWith(team, "agents", keptAgents)
			c["shared_threads"] = keptShared
			out = append(out, c)
		}
		return out
	}
	liaisons, _ := payload["liaisons"].([]map[string]any)
	teams, hasTeams := payload["teams"].([]map[string]any)
	if hasTeams {
		teams = filterTeams(teams)
		payload["teams"] = teams
	}
	keptOrgIDs := make(map[int64]bool)
	for _, t := range teams {
		if t["organization_id"] != nil {
			keptOrgIDs[anyInt64(t["organization_id"])] = true
		}
	}
	for _, l := range liaisons {
		if team, ok := l["team"].(map[string]any); ok && team["organization_id"] != nil {
			keptOrgIDs[anyInt64(team["organization_id"])] = true
		}
	}
	filterOrgs := func(list []map[string]any) []map[string]any {
		if hasTeams && len(teams) == 0 && len(liaisons) == 0 {
			return []map[string]any{}
		}
		if len(keptOrgIDs) == 0 {
			return list
		}
		return keepWhere(list, func(o map[string]any) bool { return keptOrgIDs[anyInt64(o["id"])] })
	}
	if orgs, ok := payload["organizations"].([]map[string]any); ok {
		payload["organizations"] = filterOrgs(orgs)
	}
	if sh, ok := payload["sharing"].(map[string]any); ok {
		c := make(map[string]any, len(sh))
		for k, v := range sh {
			c[k] = v
		}
		if st, ok := sh["teams"].([]map[string]any); ok {
			c["teams"] = filterTeams(st)
		}
		if so, ok := sh["organizations"].([]map[string]any); ok {
			c["organizations"] = filterOrgs(so)
		}
		active := len(liaisons) > 0
		for _, t := range teams {
			if active {
				break
			}
			if len(mapList(t["agents"])) > 0 {
				active = true
			}
			for _, th := range mapList(t["shared_threads"]) {
				if openThreadState(th["state"]) {
					active = true
				}
			}
		}
		for _, t := range threads {
			if !active && openThreadState(t["state"]) && (!isNilValue(t["sharing"]) || !isNilValue(t["team_id"])) {
				active = true
			}
		}
		c["active"] = active
		payload["sharing"] = c
	}
}

// foreignSessionStays: a foreign session with no thread and no team liaison stays; otherwise
// it stays while it has a liaison or one of its threads stays.
func foreignSessionStays(s map[string]any, threadsOfCode map[string][]int64, keptThreadIDs map[int64]bool) bool {
	liaisons := mapList(s["liaisons"])
	if len(liaisons) > 0 {
		return true
	}
	ids := make([]int64, 0)
	for _, p := range mapList(s["threads"]) {
		if p["thread_id"] != nil {
			ids = append(ids, anyInt64(p["thread_id"]))
		}
	}
	if c, _ := s["code"].(string); c != "" {
		ids = append(ids, threadsOfCode[c]...)
	}
	for _, hc := range stringList(s["handoff_codes"]) {
		ids = append(ids, threadsOfCode[hc]...)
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
func (rt *Router) filterRecentByContext(ctx context.Context, userID int64, payload map[string]any, mode string) {
	if mode == domain.ContextModeAll || payload == nil {
		return
	}
	items, _ := payload["items"].([]map[string]any)
	deliveries, _ := payload["deliveries"].([]map[string]any)
	seen := make(map[int64]bool)
	ids := make([]int64, 0)
	for _, list := range [][]map[string]any{items, deliveries} {
		for _, it := range list {
			if id := anyInt64(it["thread_id"]); id > 0 && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	contexts := rt.loadThreadContexts(ctx, userID, ids)
	visible := func(it map[string]any) bool {
		return domain.ContextVisible(contexts[anyInt64(it["thread_id"])].tags, mode)
	}
	if items != nil {
		payload["items"] = keepWhere(items, visible)
	}
	if deliveries != nil {
		payload["deliveries"] = keepWhere(deliveries, visible)
	}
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
			if domain.ContextVisible(contexts[tid].tags, mode) {
				visible = true
				break
			}
		}
		out[sid] = visible
	}
	return out
}
