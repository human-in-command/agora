package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func detectRequestLang(r *http.Request) string {
	al := strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language")))
	if strings.HasPrefix(al, "fr") {
		return "fr"
	}
	return "en"
}

// sessionRepoSQLExpr returns a PostgreSQL expression resolving the repository
// name for a session joined with its agent (aliases `s` and `a`).
//
// Repo-scoped agents (a.name <> a.agent_type) declare an explicit repository on
// a.repo; that value takes precedence over session paths so subdirectories or
// worktrees in s.cwd do not create spurious repositories. Legacy generic agents
// (a.name = a.agent_type) or agents with an empty a.repo fall back in order to
// the basename of s.repo_root, the basename of s.cwd, a.repo, and finally
// defaultLiteral.
func sessionRepoSQLExpr(defaultLiteral string) string {
	return `COALESCE(` +
		`CASE WHEN a.name <> a.agent_type THEN NULLIF(a.repo, '') END, ` +
		`NULLIF(regexp_replace(regexp_replace(COALESCE(s.repo_root, ''), '[/\\]+$', ''), '^.*[/\\]', ''), ''), ` +
		`NULLIF(regexp_replace(regexp_replace(COALESCE(s.cwd, ''), '[/\\]+$', ''), '^.*[/\\]', ''), ''), ` +
		`NULLIF(a.repo, ''), ` +
		defaultLiteral +
		`)`
}

func (rt *Router) listStaticStylesheets() []string {
	dir := strings.TrimSpace(rt.deps.StaticDir)
	if dir != "" {
		entries, err := os.ReadDir(filepath.Join(dir, "css"))
		if err == nil {
			out := make([]string, 0, len(entries))
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".css") {
					out = append(out, "/static/css/"+e.Name())
				}
			}
			sort.Strings(out)
			return out
		}
	}
	return []string{
		"/static/css/copy.css",
		"/static/css/decks-changes.css",
		"/static/css/participants-modal.css",
		"/static/css/permissions.css",
		"/static/css/plans-ribbon.css",
		"/static/css/readers.css",
		"/static/css/repositories.css",
		"/static/css/sketch.css",
		"/static/css/thread-gateway.css",
		"/static/css/thread-right-column.css",
		"/static/css/unified-document.css",
	}
}

// staticAssetVersion computes a deterministic 12-hex fingerprint of the static
// UI shell (index.html, odea.css, css/*.css, js/*.js) so /api/v3/ui/version
// changes immediately whenever front-end assets are updated on disk.
func (rt *Router) staticAssetVersion() string {
	dir := strings.TrimSpace(rt.deps.StaticDir)
	if dir == "" {
		return ""
	}
	var files []string
	for _, top := range []string{"index.html", "odea.css"} {
		if st, err := os.Stat(filepath.Join(dir, top)); err == nil && !st.IsDir() {
			files = append(files, top)
		}
	}
	for _, sub := range []struct {
		dir    string
		suffix string
	}{
		{dir: "css", suffix: ".css"},
		{dir: "js", suffix: ".js"},
	} {
		entries, err := os.ReadDir(filepath.Join(dir, sub.dir))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), sub.suffix) {
				files = append(files, sub.dir+"/"+e.Name())
			}
		}
	}
	if len(files) == 0 {
		return ""
	}
	sort.Strings(files)
	h := sha256.New()
	for _, rel := range files {
		st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		fmt.Fprintf(h, "%s:%d:%d\n", rel, st.Size(), st.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func (rt *Router) handleUIGetTelemetry(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !actor.PlatformAdmin {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			"not_platform_admin",
			"Reading server telemetry is restricted to the platform administrator.",
			"Sign in as a platform administrator.",
		))
		return
	}
	WriteJSON(w, http.StatusOK, rt.telemetry.Snapshot(rt.deps.Clock.Now().UTC()))
}

func (rt *Router) buildUIRecentJSON(ctx context.Context, actor domain.Actor, r *http.Request) map[string]any {
	now := rt.deps.Clock.Now().UTC()
	var lastID int64
	items := make([]map[string]any, 0)
	deliveries := make([]map[string]any, 0)
	actParts := make([]string, 0)

	if rt.deps.DB != nil {
		_ = rt.deps.DB.QueryRow(ctx, `
			SELECT COALESCE((
				SELECT m.id
				FROM messages m
				JOIN threads t ON t.id = m.thread_id
				WHERE m.deleted_at IS NULL
				  AND `+userSeesThreadSQL("t", "$1")+`
				ORDER BY m.id DESC
				LIMIT 1
			), 0)
		`, actor.UserID).Scan(&lastID)

		q := r.URL.Query()
		var afterID int64
		afterGiven := false
		if raw := strings.TrimSpace(q.Get("after")); raw != "" {
			if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= 0 {
				afterID = v
				afterGiven = true
			}
		}
		// since_s (clamped to 60s) seeds a cold start: with no cursor, return the
		// messages of the last few seconds so live traffic shows up right away.
		sinceS := queryInt(r, "since_s", 0)
		if sinceS > 60 {
			sinceS = 60
		}
		var sinceTime *time.Time
		if sinceS > 0 && afterID == 0 {
			t := now.Add(-time.Duration(sinceS) * time.Second)
			sinceTime = &t
		}

		recentSelect := `
			SELECT msg.id, msg.thread_id, msg.kind,
			       COALESCE(a.id, 0),
			       COALESCE(a.name, ''),
			       COALESCE(CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END, ''),
			       COALESCE(a.agent_type, ''),
			       COALESCE(
			         (a.id IS NOT NULL AND COALESCE(a.user_id, m.owner_user_id) IS NOT NULL AND COALESCE(a.user_id, m.owner_user_id) <> $1)
			         OR a.agent_type IN ('invite', 'guest'),
			         false
			       ),
			       COALESCE(s.code, ''),
			       msg.created_at
			FROM messages msg
			JOIN threads t ON t.id = msg.thread_id
			LEFT JOIN agents a ON a.id = msg.author_agent
			LEFT JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.id = msg.author_session
			WHERE msg.deleted_at IS NULL
			  AND ` + userSeesThreadSQL("t", "$1") + `
		`
		var msgQuery string
		var msgArgs []any
		switch {
		case sinceTime != nil:
			msgQuery = recentSelect + " AND msg.created_at >= $2 ORDER BY msg.id ASC LIMIT 200"
			msgArgs = []any{actor.UserID, *sinceTime}
		case afterGiven:
			msgQuery = recentSelect + " AND msg.id > $2 ORDER BY msg.id ASC LIMIT 200"
			msgArgs = []any{actor.UserID, afterID}
		}
		if msgQuery != "" {
			if rows, err := rt.deps.DB.Query(ctx, msgQuery, msgArgs...); err == nil {
				defer rows.Close()
				type rawRecent struct {
					id, tid, agentID                    int64
					kind, authorName, author, agentType string
					external                            bool
					code                                string
					createdAt                           time.Time
				}
				var rawList []rawRecent
				var foreignIDs []int64
				for rows.Next() {
					var r rawRecent
					if err := rows.Scan(&r.id, &r.tid, &r.kind, &r.agentID, &r.authorName, &r.author, &r.agentType, &r.external, &r.code, &r.createdAt); err == nil {
						if r.external && r.agentID > 0 && !isHumanAgentType(r.agentType) && !domain.IsGuestAgentType(r.agentType) {
							foreignIDs = append(foreignIDs, r.agentID)
						}
						rawList = append(rawList, r)
					}
				}
				pubNames := rt.resolvePublicAgentNames(ctx, foreignIDs, nil)
				for _, r := range rawList {
					ts := r.createdAt.UTC().Format(time.RFC3339Nano)
					author := r.author
					var handleVal any = author
					var sessCodeVal any = nullableString(r.code)
					var pubSrc any
					if r.external {
						if r.agentID > 0 && !isHumanAgentType(r.agentType) && !domain.IsGuestAgentType(r.agentType) {
							if pn, ok := pubNames[r.agentID]; ok {
								author = pn.Name
								pubSrc = pn.Source
							} else {
								pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.agentType})
								author = pn.Name
								pubSrc = pn.Source
							}
						} else {
							author = r.authorName
						}
						handleVal = nil
						sessCodeVal = nil
					}
					entry := map[string]any{
						"id":           r.id,
						"thread_id":    r.tid,
						"kind":         r.kind,
						"author":       author,
						"handle":       handleVal,
						"agent_type":   r.agentType,
						"external":     r.external,
						"session_code": sessCodeVal,
						"created_at":   ts,
						"at":           ts,
					}
					if pubSrc != nil {
						entry["public_name_source"] = pubSrc
					}
					items = append(items, entry)
				}
			}
		}

		// Delivery receipts since delivered_after (or since_s on a cold start),
		// strictly scoped to sessions owned by the viewer in visible threads.
		var delSince *time.Time
		if raw := strings.TrimSpace(q.Get("delivered_after")); raw != "" {
			if ts, err := time.Parse(time.RFC3339, raw); err == nil {
				delSince = &ts
			}
		}
		if delSince == nil && sinceTime != nil {
			delSince = sinceTime
		}
		if delSince != nil {
			if dRows, err := rt.deps.DB.Query(ctx, `
				SELECT s.code, tr.thread_id, tr.received_upto, tr.received_at
				FROM thread_receipts tr
				JOIN sessions s ON s.id = tr.session_id
				JOIN agents a ON a.id = s.agent_id
				JOIN machines m ON m.id = a.machine_id
				JOIN threads t ON t.id = tr.thread_id
				WHERE tr.received_at >= $2
				  AND m.owner_user_id = $1
				  AND `+userSeesThreadSQL("t", "$1")+`
				ORDER BY tr.received_at ASC
				LIMIT 200
			`, actor.UserID, *delSince); err == nil {
				defer dRows.Close()
				for dRows.Next() {
					var code string
					var tid, upto int64
					var at time.Time
					if err := dRows.Scan(&code, &tid, &upto, &at); err == nil {
						deliveries = append(deliveries, map[string]any{
							"session_code": code,
							"thread_id":    tid,
							"upto":         upto,
							"at":           at.UTC().Format(time.RFC3339Nano),
						})
					}
				}
			}
		}

		// Build activity_rev string from open sessions: "<id>:<state>:<detail>:<in_turn>" joined by "|".
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT s.id
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE s.ended_at IS NULL
			  AND a.agent_type NOT IN ('human', 'humain')
			  AND m.owner_user_id = $1
			ORDER BY s.id ASC
		`, actor.UserID); err == nil {
			var openSIDs []int64
			for rows.Next() {
				var sid int64
				if err := rows.Scan(&sid); err == nil {
					openSIDs = append(openSIDs, sid)
				}
			}
			rows.Close()

			var presMap map[int64]ports.SessionPresence
			if rt.deps.Orchestration != nil && len(openSIDs) > 0 {
				presMap = rt.deps.Orchestration.GetSessionPresences(ctx, openSIDs)
			}
			for _, sid := range openSIDs {
				state := "unknown"
				detail := ""
				turn := "0"
				if p, ok := presMap[sid]; ok {
					cp := p
					actObj, inTurn := buildSessionActivityView(now, nil, &cp, nil)
					if am, ok := actObj.(map[string]any); ok {
						if st, ok := am["state"].(string); ok && st != "" && am["stale"] != true {
							state = st
							if dt, ok := am["detail"].(string); ok {
								detail = dt
							}
						}
					}
					if inTurn {
						turn = "1"
					}
				}
				actParts = append(actParts, strconv.FormatInt(sid, 10)+":"+state+":"+detail+":"+turn)
			}
		}
	}

	return map[string]any{
		"last_id":      lastID,
		"items":        items,
		"messages":     items,
		"deliveries":   deliveries,
		"delivered_at": now.Format(time.RFC3339Nano),
		"server_time":  now.Format(time.RFC3339Nano),
		"activity_rev": strings.Join(actParts, "|"),
	}
}

func normalizeQuotaWindow(window string) string {
	return domain.NormalizeQuotaWindow(window)
}

func normalizeReliability(rel string) string {
	switch strings.ToLower(strings.TrimSpace(rel)) {
	case "officiel", "official":
		return "official"
	case "observe", "observed":
		return "observed"
	case "suppose", "assumed":
		return "assumed"
	default:
		return strings.TrimSpace(rel)
	}
}

func quotaUnit(window string) string {
	low := strings.ToLower(strings.TrimSpace(window))
	if strings.HasPrefix(low, "solde") || strings.HasPrefix(low, "balance") {
		return "amount"
	}
	return "percent"
}

func providerDisplayLabel(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "anthropic":
		return "Claude"
	case "openai":
		return "OpenAI"
	case "google":
		return "Google"
	case "zai":
		return "Z.AI"
	case "openrouter":
		return "OpenRouter"
	case "cursor":
		return "Cursor"
	default:
		if provider == "" {
			return ""
		}
		first, size := utf8.DecodeRuneInString(provider)
		return strings.ToUpper(string(first)) + provider[size:]
	}
}

func computeRequestLate(q ports.UIPendingRequest, now time.Time, lateAfterMin int) any {
	if q.CreatedAt.IsZero() {
		return nil
	}
	waited := int(now.Sub(q.CreatedAt).Minutes())
	threshold := lateAfterMin
	if q.StartedAt != nil && q.ETAMinutes != nil && *q.ETAMinutes > 0 {
		threshold = *q.ETAMinutes
	}
	if waited < threshold {
		return nil
	}
	step := "not received yet"
	if q.StartedAt != nil {
		step = "in progress"
	} else if q.ReceivedAt != nil {
		step = "received, not done"
	}
	return fmt.Sprintf("%s for %d min after request", step, waited)
}

func (rt *Router) buildUIForYouJSON(ctx context.Context, actor domain.Actor, data ports.UIForYouData) map[string]any {
	now := rt.deps.Clock.Now().UTC()

	questions := make([]map[string]any, 0, len(data.PendingRequests))
	for _, q := range data.PendingRequests {
		var opts any
		if len(q.Options) > 0 {
			_ = json.Unmarshal(q.Options, &opts)
		}
		content := strings.TrimSpace(q.Content)
		if content == "" {
			content = strings.TrimSpace(q.Summary)
		}
		qObj := map[string]any{
			"request_id":          q.MessageID,
			"message_id":          q.MessageID,
			"thread_id":           q.ThreadID,
			"thread_subject":      q.ThreadSubject,
			"author_handle":       q.AuthorHandle,
			"author_session_code": q.AuthorSessionCode,
			"author_session_role": q.AuthorSessionRole,
			"author_repo":         q.AuthorRepo,
			"content":             content,
			"summary":             q.Summary,
			"options":             opts,
			"recommended":         q.Recommended,
			"created_at":          q.CreatedAt.UTC().Format(time.RFC3339Nano),
			"late":                computeRequestLate(q, now, 15),
		}
		if domain.ReminderRankAt(q.RemindAt, now) == domain.ReminderRankTop {
			qObj["remind_back"] = true
		}
		if q.AuthorExternal {
			qObj["author_external"] = true
			if q.AuthorAgentType != "" {
				qObj["author_agent_type"] = formatAgentTypeV3(q.AuthorAgentType)
			}
			if q.AuthorPublicNameSource != "" {
				qObj["author_public_name_source"] = q.AuthorPublicNameSource
			}
			if q.AuthorOwnerName != "" {
				qObj["author_owner_display_name"] = q.AuthorOwnerName
			}
			if q.AuthorRef != "" {
				qObj["author_ref"] = q.AuthorRef
			}
		}
		questions = append(questions, qObj)
	}

	enrollments := make([]enrollmentJSON, 0, len(data.PendingEnrollments))
	for _, e := range data.PendingEnrollments {
		enrollments = append(enrollments, enrollmentToJSON(e, now))
	}

	timer := stageTimerFromContext(ctx)
	alerts := rt.loadForYouProjectAlerts(ctx, actor, data, now)
	timer.mark("project_alerts")

	abandonedHandoffs := make([]map[string]any, 0)
	handoffMeta := make(map[int64]struct {
		requester   string
		prevName    string
		succID      *int64
		succCode    string
		succName    string
		doneAt      *time.Time
		abandonedAt *time.Time
	})
	if rt.deps.DB != nil && len(data.UnseenHandoffs) > 0 {
		hIDs := make([]int64, 0, len(data.UnseenHandoffs))
		for _, h := range data.UnseenHandoffs {
			hIDs = append(hIDs, h.ID)
		}
		if hRows, err := rt.deps.DB.Query(ctx, `
			SELECT h.id,
			       COALESCE(NULLIF(h.requester_name, ''), h.requester_handle, ''),
			       COALESCE(NULLIF(ps.role, ''), ps.code, ''),
			       h.successor_session_id,
			       COALESCE(ss.code, ''),
			       COALESCE(NULLIF(ss.role, ''), ss.code, ''),
			       h.done_at, h.abandoned_at
			FROM handoffs h
			LEFT JOIN sessions ps ON ps.id = h.session_id
			LEFT JOIN sessions ss ON ss.id = h.successor_session_id
			WHERE h.id = ANY($1::bigint[])
		`, hIDs); err == nil {
			for hRows.Next() {
				var id int64
				var m struct {
					requester   string
					prevName    string
					succID      *int64
					succCode    string
					succName    string
					doneAt      *time.Time
					abandonedAt *time.Time
				}
				if hRows.Scan(&id, &m.requester, &m.prevName, &m.succID, &m.succCode, &m.succName, &m.doneAt, &m.abandonedAt) == nil {
					handoffMeta[id] = m
				}
			}
			hRows.Close()
		}
	}
	for _, h := range data.UnseenHandoffs {
		if (h.State == "abandoned" && h.AbandonedAt != nil) || (h.State == "done" && h.Silent && h.DoneAt != nil) {
			hm := handoffMeta[h.ID]
			prevName := hm.prevName
			if prevName == "" {
				prevName = h.SessionCode
			}
			var succObj any
			if hm.succID != nil {
				succObj = map[string]any{
					"id":   *hm.succID,
					"code": hm.succCode,
					"name": hm.succName,
				}
			}
			feedback := ""
			if h.State == "done" {
				feedback = "silent"
			}
			abandonedHandoffs = append(abandonedHandoffs, map[string]any{
				"id":           h.ID,
				"session_id":   h.SessionID,
				"session_code": h.SessionCode,
				"state":        h.State,
				"feedback":     feedback,
				"trigger_kind": h.TriggerKind,
				"reason":       h.Reason,
				"requester":    hm.requester,
				"previous": map[string]any{
					"id":   h.SessionID,
					"code": h.SessionCode,
					"name": prevName,
				},
				"successor":    succObj,
				"requested_at": h.RequestedAt.UTC().Format(time.RFC3339Nano),
				"abandoned_at": nullableTime(h.AbandonedAt),
				"done_at":      nullableTime(hm.doneAt),
			})
		}
	}

	threadsOut := make([]map[string]any, 0)
	documentsOut := make([]map[string]any, 0)
	decksOut := make([]map[string]any, 0)
	compactionsOut := make([]map[string]any, 0)
	compactionSessIDs := make([]int64, 0)
	contextSessionsOut := make([]map[string]any, 0)
	joinRequestsOut := make([]map[string]any, 0)
	permissionsOut := make([]map[string]any, 0)
	disconnectionsOut := make([]map[string]any, 0)
	newLoginsOut := make([]map[string]any, 0)
	factorChangesOut := make([]map[string]any, 0)
	pendingAgentInvitesOut := make([]map[string]any, 0)
	gatewayProposalsOut := make([]map[string]any, 0)

	if rt.deps.DB != nil && actor.UserID > 0 {
		// Load open threads for the user with excerpts, pins, and wakeups.
		// `me_participant` follows the rule of the thread list (buildThreadListItemsJSON):
		// the caller's human agent has a participant row there, not bound to an ended
		// session. It lets the interface file a thread between agents apart from the
		// caller's own, as the thread column does.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT t.id, t.subject, t.state, t.last_activity_at, COALESCE(t.goal, ''),
			       COALESCE(t.last_message_id, 0),
			       tp.kind, tp.note, tp.pinned_at,
			       t.scope,
			       EXISTS (
				       SELECT 1
				       FROM thread_participants mp
				       JOIN agents ma ON ma.id = mp.agent_id
				       LEFT JOIN sessions ms ON ms.id = mp.session_id
				       WHERE mp.thread_id = t.id
				         AND ma.user_id = $1
				         AND ma.agent_type IN ('human', 'humain')
				         AND (mp.session_id IS NULL OR ms.ended_at IS NULL)
			       )
			FROM threads t
			LEFT JOIN thread_pins tp ON tp.thread_id = t.id AND tp.user_id = $1
			WHERE t.state = 'open'
			  AND `+userSeesThreadSQL("t", "$1")+`
			ORDER BY t.last_activity_at DESC, t.id DESC
			LIMIT 200
		`, actor.UserID); err == nil {
			defer rows.Close()
			type rawTh struct {
				id            int64
				subject       string
				state         string
				lastAct       time.Time
				goal          string
				lastMid       int64
				pinKind       *string
				pinNote       *string
				pinnedAt      *time.Time
				scope         string
				meParticipant bool
			}
			var rawList []rawTh
			var rawTIDs []int64
			for rows.Next() {
				var rth rawTh
				if err := rows.Scan(&rth.id, &rth.subject, &rth.state, &rth.lastAct, &rth.goal, &rth.lastMid, &rth.pinKind, &rth.pinNote, &rth.pinnedAt,
					&rth.scope, &rth.meParticipant); err == nil {
					rawList = append(rawList, rth)
					rawTIDs = append(rawTIDs, rth.id)
				}
			}
			rows.Close()

			// Batch-load next active wakeups, last visible messages, and top-3 excerpts across open threads.
			wakeupsByThread := make(map[int64]map[string]any, len(rawTIDs))
			type lastVisRow struct {
				id     int64
				kind   string
				author *string
			}
			lastVisByThread := make(map[int64]lastVisRow, len(rawTIDs))
			excerptsByThread := make(map[int64][]map[string]any, len(rawTIDs))
			workingByThread := rt.computeThreadsWorkingState(ctx, actor.UserID, rawTIDs, false)
			if len(rawTIDs) > 0 {
				if wRows, wErr := rt.deps.DB.Query(ctx, `
					SELECT DISTINCT ON (thread_id) thread_id, next_fire_at, body,
					       (interval_seconds IS NOT NULL OR days IS NOT NULL) AS recurring
					FROM wakeups
					WHERE thread_id = ANY($1::bigint[]) AND state = 'active' AND next_fire_at IS NOT NULL
					ORDER BY thread_id, next_fire_at ASC, id ASC
				`, rawTIDs); wErr == nil {
					for wRows.Next() {
						var tid int64
						var wAt time.Time
						var wBody string
						var wRecurring bool
						if wRows.Scan(&tid, &wAt, &wBody, &wRecurring) == nil {
							wakeupsByThread[tid] = map[string]any{
								"at":        wAt.UTC().Format(time.RFC3339Nano),
								"body":      wBody,
								"recurring": wRecurring,
							}
						}
					}
					wRows.Close()
				}
				if lvRows, lvErr := rt.deps.DB.Query(ctx, `
					SELECT t.tid, m.id, m.kind,
					       CASE
					         WHEN a.id IS NULL THEN NULL
					         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
					         ELSE a.name || '@' || mach.name
					       END,
					       COALESCE(a.id, 0),
					       COALESCE(a.name, ''),
					       COALESCE(a.agent_type, ''),
					       COALESCE(a.user_id, mach.owner_user_id, 0)
					FROM unnest($1::bigint[]) AS t(tid)
					JOIN LATERAL (
					    SELECT id, kind, author_agent
					    FROM messages
					    WHERE thread_id = t.tid
					      AND deleted_at IS NULL
					      AND archived_at IS NULL
					      AND NOT (
					          kind = 'system'
					          AND event = 'goal'
					          AND (event_data->>'confirmed' = 'true' OR event_data->>'reconfirme' = 'true')
					      )
					    ORDER BY id DESC
					    LIMIT 1
					) m ON true
					LEFT JOIN agents a ON a.id = m.author_agent
					LEFT JOIN machines mach ON mach.id = a.machine_id
				`, rawTIDs); lvErr == nil {
					type rawLV struct {
						tid      int64
						lv       lastVisRow
						agentID  int64
						aName    string
						aType    string
						ownerUID int64
					}
					var rawLVs []rawLV
					var foreignLVIDs []int64
					for lvRows.Next() {
						var r rawLV
						if lvRows.Scan(&r.tid, &r.lv.id, &r.lv.kind, &r.lv.author, &r.agentID, &r.aName, &r.aType, &r.ownerUID) == nil {
							if r.lv.author != nil && r.agentID > 0 && isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
								foreignLVIDs = append(foreignLVIDs, r.agentID)
							}
							rawLVs = append(rawLVs, r)
						}
					}
					lvRows.Close()
					lvPub := rt.resolvePublicAgentNames(ctx, foreignLVIDs, nil)
					for _, r := range rawLVs {
						if r.lv.author != nil && r.agentID > 0 && isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
							var masked string
							if pn, ok := lvPub[r.agentID]; ok {
								masked = pn.Name
							} else {
								masked = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.aType}).Name
							}
							r.lv.author = &masked
						}
						lastVisByThread[r.tid] = r.lv
					}
				}
				if eRows, eErr := rt.deps.DB.Query(ctx, `
					SELECT t.tid,
					       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || mach.name END,
					       a.id, a.name,
					       COALESCE(a.user_id, mach.owner_user_id, 0),
					       s.code, s.role, a.agent_type, `+sessionRepoSQLExpr("'aucun'")+`,
					       COALESCE(NULLIF(m.summary, ''), LEFT(m.content, 160)),
					       m.created_at, m.event, m.event_data
					FROM unnest($1::bigint[]) AS t(tid)
					JOIN LATERAL (
					    SELECT id, author_agent, author_session, summary, content, created_at, event, event_data
					    FROM messages
					    WHERE thread_id = t.tid AND kind != 'system' AND deleted_at IS NULL AND archived_at IS NULL
					    ORDER BY id DESC
					    LIMIT 3
					) m ON true
					JOIN agents a ON a.id = m.author_agent
					JOIN machines mach ON mach.id = a.machine_id
					LEFT JOIN sessions s ON s.id = m.author_session
					ORDER BY t.tid ASC, m.id DESC
				`, rawTIDs); eErr == nil {
					type rawExcerpt struct {
						tid, agentID, ownerUID           int64
						author, aName, aType, aRepo, exc string
						sCode, sRole, evt                *string
						evtRaw                           []byte
						createdAt                        time.Time
					}
					var rawExcs []rawExcerpt
					var foreignExcIDs []int64
					for eRows.Next() {
						var r rawExcerpt
						if eRows.Scan(&r.tid, &r.author, &r.agentID, &r.aName, &r.ownerUID, &r.sCode, &r.sRole, &r.aType, &r.aRepo, &r.exc, &r.createdAt, &r.evt, &r.evtRaw) == nil {
							if isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
								foreignExcIDs = append(foreignExcIDs, r.agentID)
							}
							rawExcs = append(rawExcs, r)
						}
					}
					eRows.Close()
					excPub := rt.resolvePublicAgentNames(ctx, foreignExcIDs, nil)
					for _, r := range rawExcs {
						var evtData any
						if len(r.evtRaw) > 0 {
							_ = json.Unmarshal(r.evtRaw, &evtData)
						}
						isForeign := isForeignOwner(actor.UserID, r.ownerUID)
						isGuest := isGatewayParticipant(r.aType, "", r.author)
						author := r.author
						sCode := r.sCode
						aRepo := r.aRepo
						var pubSrc any
						if isForeign {
							if !isHumanAgentType(r.aType) && !isGuest {
								if pn, ok := excPub[r.agentID]; ok {
									author = pn.Name
									pubSrc = pn.Source
								} else {
									pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.aType})
									author = pn.Name
									pubSrc = pn.Source
								}
								sCode = nil
							}
							aRepo = ""
						}
						entry := map[string]any{
							"author":              author,
							"auteur_session_code": sCode,
							"auteur_session_role": r.sRole,
							"author_type":         r.aType,
							"author_repo":         aRepo,
							"excerpt":             r.exc,
							"created_at":          r.createdAt.UTC().Format(time.RFC3339Nano),
							"event":               r.evt,
							"event_data":          evtData,
						}
						if isForeign || isGuest {
							entry["external"] = true
						}
						if pubSrc != nil {
							entry["public_name_source"] = pubSrc
						}
						excerptsByThread[r.tid] = append(excerptsByThread[r.tid], entry)
					}
				}
			}

			for _, rth := range rawList {
				var markObj any
				pinned := false
				if rth.pinKind != nil && rth.pinnedAt != nil {
					markObj = map[string]any{
						"kind":  *rth.pinKind,
						"note":  rth.pinNote,
						"since": rth.pinnedAt.UTC().Format(time.RFC3339Nano),
					}
					pinned = *rth.pinKind == "pin"
				}

				var nextWakeup any
				if nw, ok := wakeupsByThread[rth.id]; ok {
					nextWakeup = nw
				}

				var lastMsgAuthor *string
				var lastMsgKind string
				lastVisibleID := rth.lastMid
				lastMessageSilent := false
				if lv, ok := lastVisByThread[rth.id]; ok {
					lastVisibleID = lv.id
					lastMsgKind = lv.kind
					lastMsgAuthor = lv.author
					if rth.lastMid > 0 && lv.id > 0 && rth.lastMid > lv.id {
						lastMessageSilent = true
					}
				}

				excerpts := excerptsByThread[rth.id]
				if excerpts == nil {
					excerpts = make([]map[string]any, 0)
				}

				var lmAuthorVal any
				if lastMsgAuthor != nil {
					lmAuthorVal = *lastMsgAuthor
				}
				threadsOut = append(threadsOut, map[string]any{
					"thread_id":               rth.id,
					"subject":                 rth.subject,
					"state":                   rth.state,
					"mark":                    markObj,
					"pinned":                  pinned,
					"last_activity_at":        rth.lastAct.UTC().Format(time.RFC3339Nano),
					"goal":                    nullableString(rth.goal),
					"next_wakeup":             nextWakeup,
					"last_message_id":         rth.lastMid,
					"last_message_author":     lmAuthorVal,
					"last_message_kind":       nullableString(lastMsgKind),
					"last_message_silent":     lastMessageSilent,
					"last_visible_message_id": lastVisibleID,
					"scope":                   rth.scope,
					"me_participant":          rth.meParticipant,
					"excerpts":                excerpts,
					"has_working_agent":       workingByThread[rth.id].HasWorkingAgent,
					"working_via":             nullableString(workingByThread[rth.id].Via),
					"working_agents":          nonNilStrings(workingByThread[rth.id].WorkingAgents),
					"has_background_job":      workingByThread[rth.id].HasBackgroundJob,
					"background_job_agents":   nonNilStrings(workingByThread[rth.id].BackgroundJobAgents),
				})
			}
		}

		timer.mark("sections")
		documentsTyped, decksTyped := rt.loadForYouDocumentsAndDecks(ctx, actor.UserID, now)
		documentsOut, decksOut = deckInboxItemsToMaps(documentsTyped), deckInboxItemsToMaps(decksTyped)
		timer.mark("documents_decks")

		joinRequestsOut = rt.loadForYouJoinRequests(ctx, actor.UserID, now)
		timer.mark("join_requests")

		// Load unseen new-IP sign-in alerts for the user.
		if nlRows, err := rt.deps.DB.Query(ctx, `
			SELECT id, at, ok, COALESCE(ip, ''), COALESCE(origin, ''), COALESCE(browser, ''), new_ip, COALESCE(method, '')
			FROM ui_logins
			WHERE user_id = $1 AND ok = TRUE AND new_ip = TRUE AND seen_at IS NULL
			ORDER BY at DESC, id DESC
			LIMIT 20
		`, actor.UserID); err == nil {
			defer nlRows.Close()
			for nlRows.Next() {
				var id int64
				var at time.Time
				var okVal, newIP bool
				var ip, origin, browser, method string
				if err := nlRows.Scan(&id, &at, &okVal, &ip, &origin, &browser, &newIP, &method); err == nil {
					newLoginsOut = append(newLoginsOut, map[string]any{
						"id":      id,
						"at":      at.UTC().Format(time.RFC3339Nano),
						"ok":      okVal,
						"ip":      nullableString(ip),
						"origin":  nullableString(origin),
						"browser": nullableString(browser),
						"new_ip":  newIP,
						"method":  nullableString(method),
					})
				}
			}
		}

		// Load unseen auth factor alerts (passkeys added or removed) for the user.
		if fcRows, err := rt.deps.DB.Query(ctx, `
			SELECT id, at, action, kind, COALESCE(label, ''), COALESCE(ip, ''), COALESCE(origin, ''), COALESCE(browser, '')
			FROM ui_factor_alerts
			WHERE user_id = $1 AND seen_at IS NULL
			ORDER BY at DESC, id DESC
			LIMIT 20
		`, actor.UserID); err == nil {
			defer fcRows.Close()
			for fcRows.Next() {
				var id int64
				var at time.Time
				var action, kind, label, ip, origin, browser string
				if err := fcRows.Scan(&id, &at, &action, &kind, &label, &ip, &origin, &browser); err == nil {
					text := "Sign-in method changed"
					if action == "added" || action == "ajout" {
						text = "Passkey added"
					} else if action == "removed" || action == "retrait" {
						text = "Passkey removed"
					}
					if label != "" {
						text = text + " (" + label + ")"
					}
					factorChangesOut = append(factorChangesOut, map[string]any{
						"id":      id,
						"at":      at.UTC().Format(time.RFC3339Nano),
						"action":  action,
						"kind":    kind,
						"label":   nullableString(label),
						"ip":      nullableString(ip),
						"origin":  nullableString(origin),
						"browser": nullableString(browser),
						"text":    text,
					})
				}
			}
		}

		// Load open compaction actions for the user's active sessions.
		compactionBySession := make(map[int64]int64)
		if cRows, err := rt.deps.DB.Query(ctx, `
			SELECT act.id, act.type, act.state, act.requested_at, act.requester_handle, act.parameters,
			       s.id, s.code, s.role, a.name || '@' || m.name,
			       m.id, a.agent_type, s.model, s.last_seen_at,
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
			FROM actions act
			JOIN sessions s ON s.id = act.target_session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			WHERE act.type IN ('agora/session.compact', 'compact', 'compacter')
			  AND act.finished_at IS NULL
			  AND s.ended_at IS NULL
			  AND m.owner_user_id = $1
			ORDER BY act.requested_at ASC, act.id ASC
			LIMIT 50
		`, actor.UserID); err == nil {
			type compRow struct {
				actID, sessID, machID    int64
				actType, actState, sCode string
				requesterHandle          string
				paramsRaw                []byte
				handle, aType            string
				sRole, model             *string
				reqAt, lastSeen          time.Time
				ctxUsed, ctxMax          *int
				mNature, mState, mReason *string
				measAt, measFor          *time.Time
			}
			var cList []compRow
			cMachSet := make(map[int64]struct{})
			for cRows.Next() {
				var cr compRow
				if err := cRows.Scan(
					&cr.actID, &cr.actType, &cr.actState, &cr.reqAt, &cr.requesterHandle, &cr.paramsRaw,
					&cr.sessID, &cr.sCode, &cr.sRole, &cr.handle,
					&cr.machID, &cr.aType, &cr.model, &cr.lastSeen,
					&cr.ctxUsed, &cr.ctxMax, &cr.mNature, &cr.mState, &cr.mReason, &cr.measAt, &cr.measFor,
				); err == nil {
					cList = append(cList, cr)
					cMachSet[cr.machID] = struct{}{}
				}
			}
			cRows.Close()
			cMachIDs := make([]int64, 0, len(cMachSet))
			for mid := range cMachSet {
				cMachIDs = append(cMachIDs, mid)
			}
			cDeclared := loadInstallationDeclaredModels(ctx, rt.deps.DB, cMachIDs)
			for _, cr := range cList {
				compactionBySession[cr.sessID] = cr.actID
				var whyVal, humanLineVal any
				if len(cr.paramsRaw) > 0 {
					var pMap map[string]any
					if json.Unmarshal(cr.paramsRaw, &pMap) == nil {
						for _, k := range []string{"why", "reason"} {
							if s, ok := pMap[k].(string); ok && strings.TrimSpace(s) != "" {
								whyVal = strings.TrimSpace(s)
								break
							}
						}
						if s, ok := pMap["human_line"].(string); ok && strings.TrimSpace(s) != "" {
							humanLineVal = strings.TrimSpace(s)
						}
					}
				}
				compactionSessIDs = append(compactionSessIDs, cr.sessID)
				compactionsOut = append(compactionsOut, map[string]any{
					"id":           cr.actID,
					"type":         cr.actType,
					"state":        cr.actState,
					"handle":       cr.handle,
					"session_code": cr.sCode,
					"session_role": cr.sRole,
					"requester":    nullableString(cr.requesterHandle),
					"why":          whyVal,
					"human_line":   humanLineVal,
					"requested_on": cr.reqAt.UTC().Format(time.RFC3339Nano),
					"metrics": buildSessionMetricsView(now, SessionMetricsInput{
						Model:          cr.model,
						AgentType:      cr.aType,
						ContextUsed:    cr.ctxUsed,
						ContextMax:     cr.ctxMax,
						Nature:         cr.mNature,
						State:          cr.mState,
						Reason:         cr.mReason,
						MeasuredAt:     cr.measAt,
						MeasuredFor:    cr.measFor,
						LastSeenAt:     &cr.lastSeen,
						DeclaredModels: lookupDeclaredModelsForSession(cDeclared, cr.machID, cr.aType),
					}),
				})
			}
		}

		// Load active sessions measuring their context window, fullest first.
		if csRows, err := rt.deps.DB.Query(ctx, `
			SELECT s.id, s.code, s.role, a.name || '@' || m.name, a.agent_type, `+sessionRepoSQLExpr("''")+`,
			       m.id, s.model, s.last_seen_at,
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
			FROM session_metrics sm
			JOIN sessions s ON s.id = sm.session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE s.ended_at IS NULL
			  AND sm.context_used IS NOT NULL
			  AND m.owner_user_id = $1
			LIMIT 200
		`, actor.UserID); err == nil {
			type ctxSessRow struct {
				sessID, machID           int64
				sCode, handle, aType     string
				repo                     string
				sRole, model             *string
				lastSeen                 time.Time
				ctxUsed                  int
				ctxMax                   *int
				mNature, mState, mReason *string
				measAt, measFor          *time.Time
			}
			var csList []ctxSessRow
			csMachSet := make(map[int64]struct{})
			for csRows.Next() {
				var cr ctxSessRow
				if err := csRows.Scan(
					&cr.sessID, &cr.sCode, &cr.sRole, &cr.handle, &cr.aType, &cr.repo,
					&cr.machID, &cr.model, &cr.lastSeen,
					&cr.ctxUsed, &cr.ctxMax, &cr.mNature, &cr.mState, &cr.mReason, &cr.measAt, &cr.measFor,
				); err == nil {
					csList = append(csList, cr)
					csMachSet[cr.machID] = struct{}{}
				}
			}
			csRows.Close()
			csMachIDs := make([]int64, 0, len(csMachSet))
			for mid := range csMachSet {
				csMachIDs = append(csMachIDs, mid)
			}
			csDeclared := loadInstallationDeclaredModels(ctx, rt.deps.DB, csMachIDs)
			type scoredCtxSess struct {
				pct     int
				ctxUsed int
				entry   map[string]any
			}
			scored := make([]scoredCtxSess, 0, len(csList))
			for _, cr := range csList {
				used := cr.ctxUsed
				mObj := buildSessionMetricsView(now, SessionMetricsInput{
					Model:          cr.model,
					AgentType:      cr.aType,
					ContextUsed:    &used,
					ContextMax:     cr.ctxMax,
					Nature:         cr.mNature,
					State:          cr.mState,
					Reason:         cr.mReason,
					MeasuredAt:     cr.measAt,
					MeasuredFor:    cr.measFor,
					LastSeenAt:     &cr.lastSeen,
					DeclaredModels: lookupDeclaredModelsForSession(csDeclared, cr.machID, cr.aType),
				})
				if mObj == nil {
					continue
				}
				pctPtr := mObj.metricsPercent()
				if pctPtr == nil {
					continue
				}
				pctVal := *pctPtr
				var compReq any
				if cid, ok := compactionBySession[cr.sessID]; ok {
					compReq = cid
				}
				scored = append(scored, scoredCtxSess{
					pct:     pctVal,
					ctxUsed: cr.ctxUsed,
					entry: map[string]any{
						"session_id":           cr.sessID,
						"code":                 cr.sCode,
						"role":                 cr.sRole,
						"handle":               cr.handle,
						"agent_type":           cr.aType,
						"repo":                 nullableString(cr.repo),
						"compaction_requested": compReq,
						"metrics":              mObj,
					},
				})
			}
			sort.Slice(scored, func(i, j int) bool {
				if scored[i].pct != scored[j].pct {
					return scored[i].pct > scored[j].pct
				}
				return scored[i].ctxUsed > scored[j].ctxUsed
			})
			if len(scored) > 50 {
				scored = scored[:50]
			}
			for _, sc := range scored {
				contextSessionsOut = append(contextSessionsOut, sc.entry)
			}
		}

		// Load open permission requests on active sessions owned by the user.
		if pRows, err := rt.deps.DB.Query(ctx, `
			SELECT pr.id, pr.request_id, pr.session_id, pr.kind, COALESCE(pr.tool, ''),
			       pr.input, pr.input_truncated, COALESCE(pr.input_sha256, ''),
			       pr.options, pr.state, pr.since, pr.expires_on, pr.created_at,
			       s.code, s.role, a.name || '@' || m.name, COALESCE(a.agent_type, ''),
			       COALESCE(a.repo, ''), m.name
			FROM permission_requests pr
			JOIN sessions s ON s.id = pr.session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = pr.machine_id
			WHERE pr.state = 'open'
			  AND pr.decided_at IS NULL
			  AND s.ended_at IS NULL
			  AND (pr.expires_on IS NULL OR pr.expires_on > $2)
			  AND m.owner_user_id = $1
			ORDER BY COALESCE(pr.since, pr.created_at) ASC, pr.id ASC
			LIMIT 50
		`, actor.UserID, now); err == nil {
			defer pRows.Close()
			for pRows.Next() {
				var row uiPermissionRow
				if err := pRows.Scan(
					&row.ID, &row.RequestID, &row.SessionID, &row.Kind, &row.Tool,
					&row.InputRaw, &row.InputTruncated, &row.InputSHA256,
					&row.OptionsRaw, &row.State, &row.Since, &row.ExpiresOn, &row.CreatedAt,
					&row.SessionCode, &row.SessionRole, &row.Handle, &row.AgentType,
					&row.Repo, &row.Machine,
				); err == nil {
					permissionsOut = append(permissionsOut, buildUIPermissionCard(row))
				}
			}
		}

		// Permission wait cards: blockages not yet seen, for sessions that do
		// not already have an open permission request card.
		withRequest := make(map[int64]struct{}, len(permissionsOut))
		for _, pc := range permissionsOut {
			if sid, ok := pc["session_id"].(int64); ok {
				withRequest[sid] = struct{}{}
			}
		}
		for _, wc := range rt.loadOpenPermissionWaitCards(ctx, actor.UserID) {
			if wc.Seen {
				continue
			}
			if _, dup := withRequest[wc.SessionID]; dup {
				continue
			}
			permissionsOut = append(permissionsOut, buildPermissionWaitCard(wc, "action"))
		}

		// Load disconnected tools on machines owned by the user.
		if dcRows, err := rt.deps.DB.Query(ctx, `
			SELECT tc.machine_id, m.name, tc.tool, COALESCE(tc.since, tc.updated_at), COALESCE(tc.reason, ''), tc.reconnect
			FROM tool_connections tc
			JOIN machines m ON m.id = tc.machine_id
			WHERE tc.state NOT IN ('connected', 'connecte', 'ok')
			  AND m.owner_user_id = $1
			ORDER BY COALESCE(tc.since, tc.updated_at) ASC, tc.machine_id ASC
			LIMIT 50
		`, actor.UserID); err == nil {
			defer dcRows.Close()
			for dcRows.Next() {
				var machID int64
				var mName, tool, reason string
				var since *time.Time
				var reconnectable bool
				if err := dcRows.Scan(&machID, &mName, &tool, &since, &reason, &reconnectable); err == nil {
					disconnectionsOut = append(disconnectionsOut, map[string]any{
						"id":            fmt.Sprintf("%d:%s", machID, tool),
						"machine_id":    machID,
						"type":          "tool_disconnected",
						"machine":       mName,
						"tool":          tool,
						"tool_name":     providerDisplayLabel(tool),
						"since":         nullableTime(since),
						"reason":        nullableString(reason),
						"reconnectable": reconnectable,
						"reconnect":     nil,
					})
				}
			}
		}

		// Load pending team invitations targeting agents owned by the user.
		if piRows, err := rt.deps.DB.Query(ctx, `
			SELECT p.id, p.thread_id, th.subject, p.team_id, tm.name,
			       p.target_agent_id, a.name, m.name, p.target_session_id,
			       p.requester_handle, p.reason, p.created_at
			FROM pending_agent_invites p
			JOIN threads th ON th.id = p.thread_id
			JOIN teams tm ON tm.id = p.team_id
			JOIN agents a ON a.id = p.target_agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE p.owner_user_id = $1
			  AND p.state = 'pending'
			  AND th.state NOT IN ('archived', 'archive')
			ORDER BY p.created_at DESC, p.id DESC
			LIMIT 50
		`, actor.UserID); err == nil {
			defer piRows.Close()
			for piRows.Next() {
				var id, tid, teamID, targetAgentID int64
				var threadSubj, teamName, targetAgentName, targetMachineName, requesterHandle, reason string
				var targetSessionID *int64
				var createdAt time.Time
				if err := piRows.Scan(
					&id, &tid, &threadSubj, &teamID, &teamName,
					&targetAgentID, &targetAgentName, &targetMachineName, &targetSessionID,
					&requesterHandle, &reason, &createdAt,
				); err == nil {
					pendingAgentInvitesOut = append(pendingAgentInvitesOut, map[string]any{
						"id":                  id,
						"thread_id":           tid,
						"thread_subject":      threadSubj,
						"team_id":             teamID,
						"team_name":           teamName,
						"target_agent_id":     targetAgentID,
						"target_agent_name":   targetAgentName,
						"target_machine_name": targetMachineName,
						"target_session_id":   targetSessionID,
						"requester_handle":    requesterHandle,
						"reason":              reason,
						"created_at":          createdAt.UTC().Format(time.RFC3339Nano),
					})
				}
			}
		}

		// Load guest gateway proposals waiting for an operator decision.
		if gpRows, err := rt.deps.DB.Query(ctx, `
			SELECT g.id, g.thread_id, th.subject, g.name, g.duration_h, g.include_history, g.permissions,
			       g.requester_handle, g.created_at, g.action, g.target_gateway_id, gw.read_up_to
			FROM gateway_proposals g
			JOIN threads th ON th.id = g.thread_id
			LEFT JOIN gateways gw ON gw.id = g.target_gateway_id
			WHERE g.state = 'pending'
			  AND th.state NOT IN ('archived', 'archive')
			  AND `+userSeesThreadSQL("th", "$1")+`
			ORDER BY g.created_at DESC, g.id DESC
			LIMIT 50
		`, actor.UserID); err == nil {
			defer gpRows.Close()
			for gpRows.Next() {
				var id, tid int64
				var subject, name, perms, requester, action string
				var durH int
				var includeHistory bool
				var createdAt time.Time
				var targetGatewayID, readUpTo *int64
				if err := gpRows.Scan(&id, &tid, &subject, &name, &durH, &includeHistory, &perms, &requester, &createdAt, &action, &targetGatewayID, &readUpTo); err == nil {
					gatewayProposalsOut = append(gatewayProposalsOut, map[string]any{
						"id":                id,
						"thread_id":         tid,
						"thread_subject":    subject,
						"action":            domain.GatewayProposal{Action: action}.NormalizedAction(),
						"target_gateway_id": targetGatewayID,
						"read_up_to":        readUpTo,
						"name":              name,
						"duration_h":        durH,
						"history_scope":     domain.GatewayProposal{IncludeHistory: includeHistory}.HistoryScope(),
						"permissions":       domain.GatewayProposal{Permissions: perms}.NormalizedPermissions(),
						"requester_handle":  requester,
						"created_at":        createdAt.UTC().Format(time.RFC3339Nano),
					})
				}
			}
		}
	}

	// Context (work/personal) of every thread-scoped and session-scoped card in For You,
	// loaded in one thread batch and one session batch for the interface's context filter.
	threadIDSet := make(map[int64]struct{})
	addThreadIDs := func(items []map[string]any) {
		for _, item := range items {
			if id, ok := item["thread_id"].(int64); ok && id > 0 {
				threadIDSet[id] = struct{}{}
			}
		}
	}
	addThreadIDs(threadsOut)
	addThreadIDs(questions)
	addThreadIDs(documentsOut)
	addThreadIDs(decksOut)
	addThreadIDs(joinRequestsOut)
	addThreadIDs(pendingAgentInvitesOut)
	addThreadIDs(gatewayProposalsOut)
	contexts := map[int64]threadContext{}
	if len(threadIDSet) > 0 {
		forYouThreadIDs := make([]int64, 0, len(threadIDSet))
		for id := range threadIDSet {
			forYouThreadIDs = append(forYouThreadIDs, id)
		}
		contexts = rt.loadThreadContexts(ctx, actor.UserID, forYouThreadIDs)
	}
	for _, th := range threadsOut {
		id, _ := th["thread_id"].(int64)
		for k, v := range threadContextJSON(contexts[id]) {
			th[k] = v
		}
	}
	applyThreadSpaces := func(items []map[string]any) {
		for _, item := range items {
			id, _ := item["thread_id"].(int64)
			setItemSpaces(item, contexts[id].spaces)
		}
	}
	applyThreadSpaces(questions)
	applyThreadSpaces(documentsOut)
	applyThreadSpaces(decksOut)
	applyThreadSpaces(joinRequestsOut)
	applyThreadSpaces(pendingAgentInvitesOut)
	applyThreadSpaces(gatewayProposalsOut)

	sessionIDSet := make(map[int64]struct{})
	addSessionIDs := func(items []map[string]any) {
		for _, item := range items {
			if sid, ok := item["session_id"].(int64); ok && sid > 0 {
				sessionIDSet[sid] = struct{}{}
			}
		}
	}
	addSessionIDs(abandonedHandoffs)
	addSessionIDs(contextSessionsOut)
	addSessionIDs(permissionsOut)
	for _, sid := range compactionSessIDs {
		if sid > 0 {
			sessionIDSet[sid] = struct{}{}
		}
	}
	sessSpaces := map[int64]domain.SpaceSet{}
	if len(sessionIDSet) > 0 {
		forYouSessionIDs := make([]int64, 0, len(sessionIDSet))
		for sid := range sessionIDSet {
			forYouSessionIDs = append(forYouSessionIDs, sid)
		}
		sessSpaces = rt.loadSessionSpaces(ctx, actor.UserID, forYouSessionIDs)
	}
	applySessionSpaces := func(items []map[string]any) {
		for _, item := range items {
			sid, _ := item["session_id"].(int64)
			setItemSpaces(item, sessSpaces[sid])
		}
	}
	applySessionSpaces(abandonedHandoffs)
	applySessionSpaces(contextSessionsOut)
	applySessionSpaces(permissionsOut)
	for i, item := range compactionsOut {
		if i < len(compactionSessIDs) {
			setItemSpaces(item, sessSpaces[compactionSessIDs[i]])
		} else {
			setItemSpaces(item, domain.SpaceSet{})
		}
	}

	badge := len(questions) + len(decksOut) + len(compactionsOut) + len(joinRequestsOut) +
		len(abandonedHandoffs) + len(permissionsOut) + len(disconnectionsOut) + len(alerts) +
		len(newLoginsOut) + len(enrollments) + len(factorChangesOut) + len(pendingAgentInvitesOut) +
		len(gatewayProposalsOut)
	out := map[string]any{
		"questions":             questions,
		"threads":               threadsOut,
		"documents":             documentsOut,
		"decks":                 decksOut,
		"compactions":           compactionsOut,
		"context_sessions":      contextSessionsOut,
		"join_requests":         joinRequestsOut,
		"abandoned_handoffs":    abandonedHandoffs,
		"permissions":           permissionsOut,
		"disconnections":        disconnectionsOut,
		"project_alerts":        alerts,
		"badge":                 badge,
		"new_logins":            newLoginsOut,
		"short_code":            false,
		"enrollments":           enrollments,
		"factor_changes":        factorChangesOut,
		"pending_agent_invites": pendingAgentInvitesOut,
		"gateway_proposals":     gatewayProposalsOut,
		"welcome":               data.Welcome,
	}
	if len(questions) > 0 {
		refTexts := make([]string, 0, len(questions)*2)
		for _, q := range questions {
			if c, ok := q["content"].(string); ok && c != "" {
				refTexts = append(refTexts, c)
			}
			if s, ok := q["summary"].(string); ok && s != "" {
				refTexts = append(refTexts, s)
			}
			refTexts = appendOptionRefTexts(refTexts, q["options"])
		}
		if refs := rt.resolveTextRefs(ctx, actor, refTexts...); refs != nil {
			out["refs"] = refs
		}
	}
	return out
}

func computeOverviewPeriod(now time.Time, windowH int) (windowStart time.Time, bucketMin int, buckets int, sinceVal *string) {
	alignGrid := func(bMin, count int) time.Time {
		stepSec := int64(bMin * 60)
		gridUnix := (now.UTC().Unix() / stepSec) * stepSec
		gridNow := time.Unix(gridUnix, 0).UTC()
		return gridNow.Add(-time.Duration((count-1)*bMin) * time.Minute)
	}
	switch windowH {
	case 3:
		return alignGrid(5, 36), 5, 36, nil
	case 24:
		return alignGrid(30, 48), 30, 48, nil
	case 168:
		return alignGrid(240, 42), 240, 42, nil
	case 720:
		ws := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -29)
		return ws, 1440, 30, ptrOf(ws.Format(time.RFC3339))
	default:
		if windowH <= 0 {
			return alignGrid(5, 36), 5, 36, nil
		}
		bMin := 5
		cnt := (windowH * 60) / bMin
		if cnt <= 0 {
			cnt = 36
		}
		return alignGrid(bMin, cnt), bMin, cnt, nil
	}
}

type overviewSessRow struct {
	id, agentID, machineID, ownerUserID    int64
	ownerDisplayName, code, role           string
	handle, agentName, repo, agentType     string
	startedAt, lastSeenAt                  time.Time
	endedAt                                *time.Time
	wakeMode                               string
	model, reasoning, delivBlocked         *string
	deliverer                              *string
	delivererAt, heartbeatAt               *time.Time
	ctxUsed, ctxMax                        *int
	mNature, mState, mReason               *string
	mMeasuredAt, mMeasuredFor              *time.Time
	relaunchOf, toolAccountID              *int64
	machine, accountProvider, accountLabel string
	hibernated                             bool
	hibernatedAt                           *time.Time
}

type overviewSessThCount struct {
	threadID int64
	count    int
	recent   int
}

type overviewThreadRow struct {
	id             int64
	subj           string
	state          string
	thType         string
	lastAct        time.Time
	scope          string
	teamID         *int64
	teamVisibility string
	teamName       string
	orgName        string
}

type overviewThMsgRow struct {
	ts               time.Time
	sCode            string
	aID              *int64
	aType            string
	aName            string
	mName            string
	ownerUserID      int64
	ownerDisplayName string
}

type overviewLast3Row struct {
	tid, mid, agentID, authorOwner int64
	aCode                          *string
	aName, aType, summary, excerpt string
	ts                             time.Time
}

type overviewExtAuthor struct {
	name             string
	owner            string
	agentType        string
	publicNameSource string
	human            bool
	messages         int
}

type overviewHumRow struct {
	aid      int64
	handle   string
	name     string
	mach     string
	repo     string
	lastSeen time.Time
}

func (rt *Router) buildUIOverviewJSON(ctx context.Context, actor domain.Actor, windowH int) uiOverviewResponse {
	if windowH < 0 {
		windowH = 3
	}
	const silentDeadMin = 30
	timer := stageTimerFromContext(ctx)
	now := rt.deps.Clock.Now().UTC()
	recentCutoff := now.Add(-10 * time.Minute)
	presenceCut := now.Add(-time.Duration(silentDeadMin) * time.Minute)
	allTime := windowH == 0

	windowStart, bucketMin, buckets, sinceVal := rt.overviewWindowBounds(ctx, actor, windowH, now, allTime)
	series := make([]int, buckets)
	sessionsOut := make([]uiOverviewSession, 0)
	threadsOut := make([]uiOverviewThread, 0)
	humansOut := make([]uiOverviewHuman, 0)
	guestsOut := make([]uiOverviewGuest, 0)
	availData := overviewSharingData{
		liaisonsBySession: make(map[int64][]uiOverviewSessionLiaison),
		topLevelLiaisons:  make([]uiOverviewLiaison, 0),
		agentsByTeam:      make(map[int64][]uiOverviewTeamAgent),
	}
	sharedThreadsByTeam := make(map[int64][]overviewSharedThreadSummary)
	orgsOut := make([]uiOverviewOrg, 0)
	teamsOut := make([]uiOverviewTeam, 0)
	sharingSummary := uiOverviewSharing{
		Active:        false,
		Organizations: orgsOut,
		Teams:         teamsOut,
	}

	totalMsgs := 0
	openThreadsCount := 0
	listeningCount := 0
	busyCount := 0
	silentCount := 0
	var resolveChainCode func(string) string

	if rt.deps.DB != nil && actor.UserID > 0 {
		availData = rt.loadOverviewAvailabilities(ctx, actor.UserID, now)
		// Count non-system messages in window and aggregate directly into series buckets in SQL.
		series, totalMsgs = rt.loadOverviewWindowSeries(ctx, actor, series, windowStart, buckets, bucketMin)

		timer.mark("window_series")

		// Load repo color slots and optional custom colors for the current user.
		repoSlots, repoColors := rt.loadRepoColorSlots(ctx, actor.UserID)

		timer.mark("repo_colors")

		sessionsOut, listeningCount, busyCount, silentCount, resolveChainCode = rt.loadOverviewSessions(ctx, actor, availData, now, presenceCut, windowStart, recentCutoff, allTime, repoSlots, repoColors, timer)
		timer.mark("sessions")

		threadsOut, openThreadsCount = rt.loadOverviewThreads(ctx, actor, now, recentCutoff, windowStart, allTime, buckets, bucketMin, resolveChainCode, sharedThreadsByTeam, timer)
		timer.mark("threads")

		humansOut = rt.loadOverviewHumans(ctx, actor, windowStart, recentCutoff, timer)
		timer.mark("humans")

		guestsOut, sharingSummary, orgsOut, teamsOut = rt.loadOverviewGuestsSharing(ctx, actor, now, windowStart, recentCutoff, availData, sharedThreadsByTeam, sessionsOut, threadsOut, timer)
		timer.mark("guests_sharing")

	}

	return uiOverviewResponse{
		Window: uiOverviewWindow{
			H:         windowH,
			BucketMin: bucketMin,
			Buckets:   buckets,
			Since:     sinceVal,
			Series:    series,
			Recent: uiOverviewRecentMeta{
				BucketMin: 5,
				Buckets:   24,
			},
			Counts: uiOverviewCounts{
				Messages:  totalMsgs,
				Threads:   openThreadsCount,
				Listening: listeningCount,
				Silent:    silentCount,
				Busy:      busyCount,
				Humans:    len(humansOut),
				Guests:    len(guestsOut),
			},
			Thresholds: uiOverviewThresholds{
				ThreadActiveMin: 10,
				ThreadIdleMin:   60,
				PulseWindowS:    45,
				SilentDeadMin:   silentDeadMin,
				RecentMin:       10,
			},
			Sessions: sessionsOut,
			Threads:  threadsOut,
			Humans:   humansOut,
			Guests:   guestsOut,
		},
		Liaisons:      availData.topLevelLiaisons,
		Sharing:       sharingSummary,
		Organizations: orgsOut,
		Teams:         teamsOut,
		WindowS:       45,
	}
}
