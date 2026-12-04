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
// UI shell (index.html, agora.css, css/*.css, js/*.js) so /api/v3/ui/version
// changes immediately whenever front-end assets are updated on disk.
func (rt *Router) staticAssetVersion() string {
	dir := strings.TrimSpace(rt.deps.StaticDir)
	if dir == "" {
		return ""
	}
	var files []string
	for _, top := range []string{"index.html", "agora.css"} {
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
	actParts := make([]string, 0)

	if rt.deps.DB != nil {
		_ = rt.deps.DB.QueryRow(ctx, `
			SELECT COALESCE(MAX(m.id), 0)
			FROM messages m
			JOIN threads t ON t.id = m.thread_id
			WHERE m.deleted_at IS NULL
			  AND (t.owner_user_id = $1 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'))
		`, actor.UserID).Scan(&lastID)

		var afterID int64
		if raw := strings.TrimSpace(r.URL.Query().Get("after")); raw != "" {
			if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
				afterID = v
			}
		}
		if afterID > 0 {
			if rows, err := rt.deps.DB.Query(ctx, `
				SELECT msg.id, msg.thread_id, msg.kind,
				       COALESCE(CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END, ''),
				       COALESCE(s.code, ''),
				       msg.created_at
				FROM messages msg
				JOIN threads t ON t.id = msg.thread_id
				LEFT JOIN agents a ON a.id = msg.author_agent
				LEFT JOIN machines m ON m.id = a.machine_id
				LEFT JOIN sessions s ON s.id = msg.author_session
				WHERE msg.deleted_at IS NULL
				  AND msg.id > $2
				  AND (t.owner_user_id = $1 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'))
				ORDER BY msg.id ASC
				LIMIT 200
			`, actor.UserID, afterID); err == nil {
				defer rows.Close()
				for rows.Next() {
					var id, tid int64
					var kind, author, code string
					var createdAt time.Time
					if err := rows.Scan(&id, &tid, &kind, &author, &code, &createdAt); err == nil {
						items = append(items, map[string]any{
							"id":           id,
							"thread_id":    tid,
							"kind":         kind,
							"author":       author,
							"session_code": nullableString(code),
							"created_at":   createdAt.UTC().Format(time.RFC3339Nano),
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
		"delivered_at": now.Format(time.RFC3339Nano),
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
		return strings.ToUpper(provider[:1]) + provider[1:]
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
		questions = append(questions, map[string]any{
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
		})
	}

	enrollments := make([]map[string]any, 0, len(data.PendingEnrollments))
	for _, e := range data.PendingEnrollments {
		enrollments = append(enrollments, enrollmentToJSON(e, now))
	}

	alerts := make([]map[string]any, 0, len(data.ProjectAlerts))
	for _, a := range data.ProjectAlerts {
		alerts = append(alerts, map[string]any{
			"id":              a.ID,
			"repository_id":   a.RepositoryID,
			"repository_key":  a.RepositoryKey,
			"repository_name": a.RepositoryName,
			"display_name":    a.RepositoryName,
			"kind":            a.Kind,
			"base_version":    a.BaseVersion,
			"new_version":     a.NewVersion,
			"actor_label":     a.ActorLabel,
			"reason":          a.Reason,
			"created_at":      a.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
	}

	abandonedHandoffs := make([]map[string]any, 0)
	for _, h := range data.UnseenHandoffs {
		if h.AbandonedAt != nil {
			abandonedHandoffs = append(abandonedHandoffs, map[string]any{
				"id":           h.ID,
				"session_id":   h.SessionID,
				"session_code": h.SessionCode,
				"state":        h.State,
				"trigger_kind": h.TriggerKind,
				"reason":       h.Reason,
				"requested_at": h.RequestedAt.UTC().Format(time.RFC3339Nano),
				"abandoned_at": h.AbandonedAt.UTC().Format(time.RFC3339Nano),
			})
		}
	}

	threadsOut := make([]map[string]any, 0)
	documentsOut := make([]map[string]any, 0)
	decksOut := make([]map[string]any, 0)
	compactionsOut := make([]map[string]any, 0)
	contextSessionsOut := make([]map[string]any, 0)
	joinRequestsOut := make([]map[string]any, 0)
	permissionsOut := make([]map[string]any, 0)
	disconnectionsOut := make([]map[string]any, 0)
	newLoginsOut := make([]map[string]any, 0)
	factorChangesOut := make([]map[string]any, 0)
	pendingAgentInvitesOut := make([]map[string]any, 0)

	if rt.deps.DB != nil && actor.UserID > 0 {
		// Load open threads for the user with excerpts, pins, and wakeups.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT t.id, t.subject, t.state, t.last_activity_at, COALESCE(t.goal, ''),
			       COALESCE(t.last_message_id, 0),
			       tp.kind, tp.note, tp.pinned_at
			FROM threads t
			LEFT JOIN thread_pins tp ON tp.thread_id = t.id AND tp.user_id = $1
			WHERE t.state = 'open'
			  AND (t.owner_user_id = $1 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'))
			ORDER BY t.last_activity_at DESC, t.id DESC
			LIMIT 50
		`, actor.UserID); err == nil {
			defer rows.Close()
			type rawTh struct {
				id       int64
				subject  string
				state    string
				lastAct  time.Time
				goal     string
				lastMid  int64
				pinKind  *string
				pinNote  *string
				pinnedAt *time.Time
			}
			var rawList []rawTh
			var rawTIDs []int64
			for rows.Next() {
				var rth rawTh
				if err := rows.Scan(&rth.id, &rth.subject, &rth.state, &rth.lastAct, &rth.goal, &rth.lastMid, &rth.pinKind, &rth.pinNote, &rth.pinnedAt); err == nil {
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
			if len(rawTIDs) > 0 {
				if wRows, wErr := rt.deps.DB.Query(ctx, `
					SELECT DISTINCT ON (thread_id) thread_id, next_fire_at, body
					FROM wakeups
					WHERE thread_id = ANY($1::bigint[]) AND state = 'active' AND next_fire_at IS NOT NULL
					ORDER BY thread_id, next_fire_at ASC
				`, rawTIDs); wErr == nil {
					for wRows.Next() {
						var tid int64
						var wAt time.Time
						var wBody string
						if wRows.Scan(&tid, &wAt, &wBody) == nil {
							wakeupsByThread[tid] = map[string]any{
								"at":   wAt.UTC().Format(time.RFC3339Nano),
								"body": wBody,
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
					       END
					FROM unnest($1::bigint[]) AS t(tid)
					JOIN LATERAL (
					    SELECT id, kind, author_agent
					    FROM messages
					    WHERE thread_id = t.tid AND deleted_at IS NULL AND archived_at IS NULL
					    ORDER BY id DESC
					    LIMIT 1
					) m ON true
					LEFT JOIN agents a ON a.id = m.author_agent
					LEFT JOIN machines mach ON mach.id = a.machine_id
				`, rawTIDs); lvErr == nil {
					for lvRows.Next() {
						var tid int64
						var lv lastVisRow
						if lvRows.Scan(&tid, &lv.id, &lv.kind, &lv.author) == nil {
							lastVisByThread[tid] = lv
						}
					}
					lvRows.Close()
				}
				if eRows, eErr := rt.deps.DB.Query(ctx, `
					SELECT t.tid,
					       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || mach.name END,
					       s.code, s.role, a.agent_type, COALESCE(NULLIF(a.repo, ''), 'aucun'),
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
					for eRows.Next() {
						var tid int64
						var author, aType, aRepo, excerpt string
						var sCode, sRole, evt *string
						var evtRaw []byte
						var createdAt time.Time
						if eRows.Scan(&tid, &author, &sCode, &sRole, &aType, &aRepo, &excerpt, &createdAt, &evt, &evtRaw) == nil {
							var evtData any
							if len(evtRaw) > 0 {
								_ = json.Unmarshal(evtRaw, &evtData)
							}
							excerptsByThread[tid] = append(excerptsByThread[tid], map[string]any{
								"author":              author,
								"auteur_session_code": sCode,
								"auteur_session_role": sRole,
								"author_type":         aType,
								"author_repo":         aRepo,
								"excerpt":             excerpt,
								"created_at":          createdAt.UTC().Format(time.RFC3339Nano),
								"event":               evt,
								"event_data":          evtData,
							})
						}
					}
					eRows.Close()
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
				if lv, ok := lastVisByThread[rth.id]; ok {
					lastVisibleID = lv.id
					lastMsgKind = lv.kind
					lastMsgAuthor = lv.author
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
					"last_message_silent":     false,
					"last_visible_message_id": lastVisibleID,
					"excerpts":                excerpts,
				})
			}
		}

		// Load unread/new documents for the human from unified decks table.
		if dRows, err := rt.deps.DB.Query(ctx, `
			SELECT dk.id, dk.thread_id, t.subject, t.state, dk.title, dk.created_at,
			       COALESCE(a.name, ''), COALESCE(s.role, ''), dk.archived_at,
			       (SELECT COUNT(*) FROM blocks b WHERE b.deck_id = dk.id AND b.archived_at IS NULL) AS blocks_count
			FROM decks dk
			JOIN threads t ON t.id = dk.thread_id
			LEFT JOIN agents a ON a.id = dk.owner_agent
			LEFT JOIN sessions s ON s.id = dk.created_session
			WHERE dk.archived_at IS NULL
			  AND dk.nature NOT IN ('trancher', 'decide')
			  AND (t.owner_user_id = $1 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'))
			ORDER BY dk.id DESC
			LIMIT 20
		`, actor.UserID); err == nil {
			defer dRows.Close()
			for dRows.Next() {
				var did, tid int64
				var tSubj, tState, title, aName, sRole string
				var createdAt time.Time
				var archivedAt *time.Time
				var blocksCount int
				if err := dRows.Scan(&did, &tid, &tSubj, &tState, &title, &createdAt, &aName, &sRole, &archivedAt, &blocksCount); err == nil {
					ts := createdAt.UTC().Format(time.RFC3339Nano)
					documentsOut = append(documentsOut, map[string]any{
						"id":             did,
						"thread_id":      tid,
						"thread_subject": tSubj,
						"title":          title,
						"nature":         "read",
						"audience":       "human",
						"to_review":      0,
						"blocks":         blocksCount,
						"activity_at":    ts,
						"seen_at":        nil,
						"news": map[string]any{
							"added":    blocksCount,
							"modified": 0,
							"remarks":  0,
							"replies":  0,
						},
						"state":        "new",
						"comment":      nil,
						"opened_at":    nil,
						"filed_at":     nil,
						"archived_at":  nullableTime(archivedAt),
						"pinned":       false,
						"pinned_at":    nil,
						"pinned_by":    nil,
						"author":       aName,
						"author_role":  nullableString(sRole),
						"thread_state": tState,
						"created_at":   ts,
						"version_max":  1,
						"resuming":     false,
					})
				}
			}
		}

		// Load untouched review decks awaiting a decision (counted in badge).
		if dkRows, err := rt.deps.DB.Query(ctx, `
			SELECT dk.id, dk.thread_id, t.subject, t.state, dk.title, dk.created_at,
			       COALESCE(a.name, ''), COALESCE(s.role, ''),
			       COALESCE(
			         (SELECT MAX(b.updated_at) FROM blocks b WHERE b.deck_id = dk.id AND b.archived_at IS NULL),
			         dk.created_at
			       ) AS activity_at,
			       (SELECT COUNT(*) FROM blocks b WHERE b.deck_id = dk.id AND b.archived_at IS NULL) AS blocks_count,
			       (SELECT COUNT(*) FROM blocks b WHERE b.deck_id = dk.id AND b.archived_at IS NULL AND b.status IN ('to_review', 'a_voir')) AS to_review_count,
			       COALESCE(
			         (SELECT LEFT(COALESCE(NULLIF(BTRIM(b.content), ''), NULLIF(BTRIM(b.caption), ''), ''), 200)
			          FROM blocks b
			          WHERE b.deck_id = dk.id AND b.archived_at IS NULL AND b.type <> 'section'
			          ORDER BY b.position ASC, b.id ASC LIMIT 1),
			         ''
			       ) AS excerpt,
			       dr.seen_at, dr.opened_at
			FROM decks dk
			JOIN threads t ON t.id = dk.thread_id
			LEFT JOIN agents a ON a.id = dk.owner_agent
			LEFT JOIN sessions s ON s.id = dk.created_session
			LEFT JOIN deck_reads dr ON dr.deck_id = dk.id AND dr.user_id = $1
			WHERE dk.archived_at IS NULL
			  AND dk.nature IN ('decide', 'trancher')
			  AND dk.state = 'ready'
			  AND dk.audience = 'human'
			  AND t.state NOT IN ('archived', 'archive')
			  AND dr.filed_at IS NULL
			  AND (t.owner_user_id = $1 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'))
			  AND EXISTS (
			    SELECT 1 FROM blocks b
			    WHERE b.deck_id = dk.id AND b.archived_at IS NULL AND b.status IN ('to_review', 'a_voir')
			  )
			  AND NOT EXISTS (
			    SELECT 1 FROM blocks b
			    WHERE b.deck_id = dk.id AND b.archived_at IS NULL
			      AND b.status IS NOT NULL AND b.status <> '' AND b.status NOT IN ('to_review', 'a_voir')
			  )
			  AND NOT EXISTS (
			    SELECT 1 FROM block_remarks br
			    JOIN agents ra ON ra.id = br.by_agent
			    WHERE br.deck_id = dk.id AND ra.agent_type IN ('human', 'humain')
			  )
			ORDER BY activity_at DESC, dk.id DESC
			LIMIT 50
		`, actor.UserID); err == nil {
			defer dkRows.Close()
			for dkRows.Next() {
				var did, tid int64
				var tSubj, tState, title, aName, sRole, excerpt string
				var createdAt, activityAt time.Time
				var blocksCount, toReviewCount int
				var seenAt, openedAt *time.Time
				if err := dkRows.Scan(
					&did, &tid, &tSubj, &tState, &title, &createdAt,
					&aName, &sRole, &activityAt, &blocksCount, &toReviewCount, &excerpt,
					&seenAt, &openedAt,
				); err == nil {
					authorDisplay := aName
					if sRole != "" {
						authorDisplay = sRole
					}
					state := "new"
					if openedAt != nil {
						state = "opened"
					}
					decksOut = append(decksOut, map[string]any{
						"id":             did,
						"thread_id":      tid,
						"thread_subject": tSubj,
						"title":          title,
						"nature":         "decide",
						"audience":       "human",
						"to_review":      toReviewCount,
						"blocks":         blocksCount,
						"activity_at":    activityAt.UTC().Format(time.RFC3339Nano),
						"seen_at":        nullableTime(seenAt),
						"news": map[string]any{
							"added":    toReviewCount,
							"modified": 0,
							"remarks":  0,
							"replies":  0,
						},
						"state":        state,
						"comment":      nil,
						"opened_at":    nullableTime(openedAt),
						"filed_at":     nil,
						"archived_at":  nil,
						"pinned":       false,
						"pinned_at":    nil,
						"pinned_by":    nil,
						"author":       authorDisplay,
						"author_role":  nullableString(sRole),
						"thread_state": tState,
						"created_at":   createdAt.UTC().Format(time.RFC3339Nano),
						"version_max":  1,
						"resuming":     false,
						"excerpt":      nullableString(excerpt),
					})
				}
			}
		}

		// Load pending entry requests into threads owned by the user (last 48 hours).
		if jrRows, err := rt.deps.DB.Query(ctx, `
			SELECT DISTINCT ON (er.thread_id, COALESCE(er.session_id, 0), er.agent_id)
			       er.id, er.thread_id, t.subject, a.name, m.name, m.owner_user_id,
			       s.code, s.role, a.repo, COALESCE(er.reason, ''), er.created_at
			FROM entry_requests er
			JOIN threads t ON t.id = er.thread_id
			JOIN agents a ON a.id = er.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.id = er.session_id
			WHERE t.owner_user_id = $1
			  AND t.state NOT IN ('archived', 'archive')
			  AND er.created_at >= $2
			  AND NOT EXISTS (
			    SELECT 1 FROM thread_participants tp
			    WHERE tp.thread_id = er.thread_id
			      AND ((er.session_id IS NOT NULL AND tp.session_id = er.session_id)
			           OR (er.session_id IS NULL AND tp.agent_id = er.agent_id))
			  )
			ORDER BY er.thread_id, COALESCE(er.session_id, 0), er.agent_id, er.created_at DESC
			LIMIT 50
		`, actor.UserID, now.Add(-48*time.Hour)); err == nil {
			defer jrRows.Close()
			for jrRows.Next() {
				var id, tid int64
				var tSubj, aName, mName, reason string
				var ownerUID *int64
				var sCode, sRole, repo *string
				var createdAt time.Time
				if err := jrRows.Scan(&id, &tid, &tSubj, &aName, &mName, &ownerUID, &sCode, &sRole, &repo, &reason, &createdAt); err == nil {
					own := ownerUID == nil || *ownerUID == actor.UserID
					who := aName
					if own {
						who = aName + "@" + mName
					}
					ref := who
					if sCode != nil && *sCode != "" {
						ref = who + "#" + *sCode
					}
					var repoOut any
					if own && repo != nil && *repo != "" {
						repoOut = *repo
					}
					joinRequestsOut = append(joinRequestsOut, map[string]any{
						"id":             id,
						"thread_id":      tid,
						"thread_subject": tSubj,
						"who":            who,
						"agent":          aName,
						"session_code":   sCode,
						"session_role":   sRole,
						"repository":     repoOut,
						"ref":            ref,
						"reason":         reason,
						"requested_on":   createdAt.UTC().Format(time.RFC3339Nano),
					})
				}
			}
		}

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
			SELECT act.id, act.type, act.state, act.requested_at,
			       s.id, s.code, s.role, a.name || '@' || m.name,
			       m.id, a.agent_type, s.model, s.last_seen_at,
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
			FROM actions act
			JOIN sessions s ON s.id = act.target_session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			WHERE act.type IN ('compact', 'compacter')
			  AND act.finished_at IS NULL
			  AND s.ended_at IS NULL
			  AND m.owner_user_id = $1
			ORDER BY act.requested_at ASC, act.id ASC
			LIMIT 50
		`, actor.UserID); err == nil {
			type compRow struct {
				actID, sessID, machID         int64
				actType, actState, sCode      string
				handle, aType                 string
				sRole, model                  *string
				reqAt, lastSeen               time.Time
				ctxUsed, ctxMax               *int
				mNature, mState, mReason      *string
				measAt, measFor               *time.Time
			}
			var cList []compRow
			cMachSet := make(map[int64]struct{})
			for cRows.Next() {
				var cr compRow
				if err := cRows.Scan(
					&cr.actID, &cr.actType, &cr.actState, &cr.reqAt,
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
				compactionsOut = append(compactionsOut, map[string]any{
					"id":           cr.actID,
					"type":         cr.actType,
					"state":        cr.actState,
					"handle":       cr.handle,
					"session_code": cr.sCode,
					"session_role": cr.sRole,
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
			SELECT s.id, s.code, s.role, a.name || '@' || m.name, a.agent_type, COALESCE(a.repo, ''),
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
				mMap, ok := mObj.(map[string]any)
				if !ok {
					continue
				}
				pctVal, ok := mMap["percent"].(int)
				if !ok {
					continue
				}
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
						"metrics":              mMap,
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

		// Load pending permission requests on active sessions owned by the user.
		if pRows, err := rt.deps.DB.Query(ctx, `
			SELECT pr.id, pr.request_id, pr.session_id, pr.kind, COALESCE(pr.tool, ''),
			       pr.input, pr.input_truncated, COALESCE(pr.input_sha256, ''),
			       pr.options, pr.since, pr.expires_on, pr.created_at,
			       s.code, s.role, a.name || '@' || m.name, m.name
			FROM permission_requests pr
			JOIN sessions s ON s.id = pr.session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = pr.machine_id
			WHERE pr.state = 'pending'
			  AND pr.decided_at IS NULL
			  AND s.ended_at IS NULL
			  AND (pr.expires_on IS NULL OR pr.expires_on > $2)
			  AND m.owner_user_id = $1
			ORDER BY COALESCE(pr.since, pr.created_at) ASC, pr.id ASC
			LIMIT 50
		`, actor.UserID, now); err == nil {
			defer pRows.Close()
			for pRows.Next() {
				var id, sessID int64
				var reqID, kind, tool, inputSHA, sCode, handle, mName string
				var inputTrunc bool
				var inputRaw, optsRaw []byte
				var since, expiresOn *time.Time
				var createdAt time.Time
				var sRole *string
				if err := pRows.Scan(
					&id, &reqID, &sessID, &kind, &tool,
					&inputRaw, &inputTrunc, &inputSHA,
					&optsRaw, &since, &expiresOn, &createdAt,
					&sCode, &sRole, &handle, &mName,
				); err == nil {
					var inputVal any
					if len(inputRaw) > 0 {
						_ = json.Unmarshal(inputRaw, &inputVal)
					}
					var opts any = []any{}
					if len(optsRaw) > 0 {
						_ = json.Unmarshal(optsRaw, &opts)
					}
					sinceVal := createdAt
					if since != nil {
						sinceVal = *since
					}
					permissionsOut = append(permissionsOut, map[string]any{
						"id":              id,
						"request_id":      reqID,
						"type":            "permission_request",
						"session_id":      sessID,
						"handle":          handle,
						"machine":         mName,
						"session_code":    sCode,
						"session_role":    sRole,
						"kind":            kind,
						"tool":            nullableString(tool),
						"input":           inputVal,
						"input_truncated": inputTrunc,
						"input_sha256":    nullableString(inputSHA),
						"options":         opts,
						"since":           sinceVal.UTC().Format(time.RFC3339Nano),
						"expires_on":      nullableTime(expiresOn),
						"requested_on":    createdAt.UTC().Format(time.RFC3339Nano),
					})
				}
			}
		}

		// Load disconnected tools on machines owned by the user.
		if dcRows, err := rt.deps.DB.Query(ctx, `
			SELECT tc.machine_id, m.name, tc.tool, tc.since, COALESCE(tc.reason, ''), tc.reconnect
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
				var reconnectRaw []byte
				if err := dcRows.Scan(&machID, &mName, &tool, &since, &reason, &reconnectRaw); err == nil {
					var reco any
					if len(reconnectRaw) > 0 {
						_ = json.Unmarshal(reconnectRaw, &reco)
					}
					disconnectionsOut = append(disconnectionsOut, map[string]any{
						"id":            fmt.Sprintf("%d:%s", machID, tool),
						"type":          "tool_disconnected",
						"machine":       mName,
						"tool":          tool,
						"tool_name":     providerDisplayLabel(tool),
						"since":         nullableTime(since),
						"reason":        nullableString(reason),
						"reconnectable": reco != nil,
						"reconnect":     reco,
						"body":          fmt.Sprintf("%s disconnected on %s", providerDisplayLabel(tool), mName),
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
	}

	badge := len(questions) + len(decksOut) + len(compactionsOut) + len(joinRequestsOut) +
		len(abandonedHandoffs) + len(permissionsOut) + len(disconnectionsOut) + len(alerts) +
		len(newLoginsOut) + len(enrollments) + len(factorChangesOut) + len(pendingAgentInvitesOut)
	return map[string]any{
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
	}
}

func computeOverviewPeriod(now time.Time, windowH int) (windowStart time.Time, bucketMin int, buckets int, sinceVal any) {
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
		return ws, 1440, 30, ws.Format(time.RFC3339)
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

func (rt *Router) buildUIOverviewJSON(ctx context.Context, actor domain.Actor, windowH int) map[string]any {
	if windowH <= 0 {
		windowH = 3
	}
	now := rt.deps.Clock.Now().UTC()
	windowStart, bucketMin, buckets, sinceVal := computeOverviewPeriod(now, windowH)
	series := make([]int, buckets)
	sessionsOut := make([]map[string]any, 0)
	threadsOut := make([]map[string]any, 0)
	humansOut := make([]map[string]any, 0)
	guestsOut := make([]map[string]any, 0)
	availData := overviewSharingData{
		liaisonsBySession: make(map[int64][]map[string]any),
		topLevelLiaisons:  make([]map[string]any, 0),
		agentsByTeam:      make(map[int64][]map[string]any),
	}
	sharedThreadsByTeam := make(map[int64][]overviewSharedThreadSummary)
	orgsOut := make([]map[string]any, 0)
	teamsOut := make([]map[string]any, 0)
	sharingSummary := map[string]any{
		"active":        false,
		"organizations": orgsOut,
		"teams":         teamsOut,
	}

	totalMsgs := 0
	openThreadsCount := 0
	silentCount := 0

	if rt.deps.DB != nil && actor.UserID > 0 {
		availData = rt.loadOverviewAvailabilities(ctx, actor.UserID, now)
		// Count non-system messages in window and fill series buckets.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT m.created_at
			FROM messages m
			JOIN threads t ON t.id = m.thread_id
			WHERE m.kind != 'system' AND m.deleted_at IS NULL AND m.archived_at IS NULL
			  AND m.created_at >= $2
			  AND (t.owner_user_id = $1 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'))
		`, actor.UserID, windowStart); err == nil {
			for rows.Next() {
				var ts time.Time
				if err := rows.Scan(&ts); err == nil {
					totalMsgs++
					idx := int(ts.Sub(windowStart).Minutes()) / bucketMin
					if idx < 0 {
						idx = 0
					}
					if idx >= buckets {
						idx = buckets - 1
					}
					series[idx]++
				}
			}
			rows.Close()
		}

		// Load repo color slots.
		repoSlots := make(map[string]int)
		if rows, err := rt.deps.DB.Query(ctx, `SELECT repo, slot FROM repo_colors`); err == nil {
			for rows.Next() {
				var rName string
				var slot int
				if err := rows.Scan(&rName, &slot); err == nil {
					repoSlots[rName] = slot
				}
			}
			rows.Close()
		}

		// Load open sessions owned by this user, explicitly participating in an open thread
		// visible to them, or serving as an active liaison session on one of their teams.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT s.id, m.id, COALESCE(m.owner_user_id, 0), COALESCE(NULLIF(ou.display_name, ''), ou.login, ''),
			       s.code, COALESCE(s.role, ''),
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
			       a.name,
			       COALESCE(NULLIF(a.repo, ''), 'aucun'), a.agent_type, s.started_at, s.ended_at, s.last_seen_at,
			       s.wake_mode, s.model, s.reasoning, s.push_paused_at, s.delivery_blocked,
			       COALESCE(sd.deliverer, s.deliverer), s.deliverer_at, COALESCE(sd.heartbeat_at, s.deliverer_at),
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN users ou ON ou.id = m.owner_user_id
			LEFT JOIN session_deliverers sd ON sd.session_id = s.id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			WHERE s.ended_at IS NULL
			  AND (
			    m.owner_user_id = $1
			    OR EXISTS (
			      SELECT 1
			      FROM thread_participants tp
			      JOIN threads t ON t.id = tp.thread_id
			      WHERE tp.session_id = s.id
			        AND t.state = 'open'
			        AND (
			          t.owner_user_id = $1
			          OR EXISTS (
			            SELECT 1
			            FROM team_members tm
			            JOIN teams team ON team.id = tm.team_id
			            LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			            WHERE tm.team_id = t.team_id
			              AND tm.user_id = $1
			              AND COALESCE(mb.role, 'member') <> 'guest'
			          )
			        )
			    )
			    OR EXISTS (
			      SELECT 1
			      FROM availabilities av
			      JOIN teams team ON team.id = av.team_id
			      JOIN team_members tm ON tm.team_id = team.id AND tm.user_id = $1
			      LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			      WHERE av.liaison_session_id = s.id
			        AND av.revoked_at IS NULL
			        AND (av.expires_at IS NULL OR av.expires_at > $2)
			        AND COALESCE(mb.role, 'member') <> 'guest'
			    )
			  )
			ORDER BY s.id ASC
		`, actor.UserID, now); err == nil {
			type sessRow struct {
				id               int64
				machineID        int64
				ownerUserID      int64
				ownerDisplayName string
				code             string
				role             string
				handle           string
				agentName        string
				repo             string
				agentType        string
				startedAt        time.Time
				endedAt          *time.Time
				lastSeenAt       time.Time
				wakeMode         string
				model            *string
				reasoning        *string
				pushPausedAt     *time.Time
				delivBlocked     *string
				deliverer        *string
				delivererAt      *time.Time
				heartbeatAt      *time.Time
				ctxUsed          *int
				ctxMax           *int
				mNature          *string
				mState           *string
				mReason          *string
				mMeasuredAt      *time.Time
				mMeasuredFor     *time.Time
			}
			var sList []sessRow
			var sids []int64
			machSet := make(map[int64]struct{})
			for rows.Next() {
				var sr sessRow
				if err := rows.Scan(
					&sr.id, &sr.machineID, &sr.ownerUserID, &sr.ownerDisplayName,
					&sr.code, &sr.role, &sr.handle, &sr.agentName, &sr.repo, &sr.agentType,
					&sr.startedAt, &sr.endedAt, &sr.lastSeenAt,
					&sr.wakeMode, &sr.model, &sr.reasoning, &sr.pushPausedAt, &sr.delivBlocked,
					&sr.deliverer, &sr.delivererAt, &sr.heartbeatAt,
					&sr.ctxUsed, &sr.ctxMax, &sr.mNature, &sr.mState, &sr.mReason, &sr.mMeasuredAt, &sr.mMeasuredFor,
				); err == nil {
					sList = append(sList, sr)
					sids = append(sids, sr.id)
					machSet[sr.machineID] = struct{}{}
				}
			}
			rows.Close()

			machIDs := make([]int64, 0, len(machSet))
			for mid := range machSet {
				machIDs = append(machIDs, mid)
			}
			declaredModels := loadInstallationDeclaredModels(ctx, rt.deps.DB, machIDs)

			var presences map[int64]ports.SessionPresence
			if rt.deps.Orchestration != nil && len(sids) > 0 {
				presences = rt.deps.Orchestration.GetSessionPresences(ctx, sids)
			}

			// Batch-load per-session message counts in window to avoid N+1 scans.
			type sessThCount struct {
				threadID int64
				count    int
			}
			sessCountsByID := make(map[int64][]sessThCount, len(sids))
			if len(sids) > 0 {
				if mRows, mErr := rt.deps.DB.Query(ctx, `
					SELECT m.author_session, m.thread_id, COUNT(*)
					FROM messages m
					JOIN threads t ON t.id = m.thread_id
					WHERE m.author_session = ANY($1::bigint[]) AND m.kind != 'system' AND m.deleted_at IS NULL
					  AND m.created_at >= $2
					  AND (
					    t.owner_user_id = $3
					    OR EXISTS (
					      SELECT 1
					      FROM team_members tm
					      JOIN teams team ON team.id = tm.team_id
					      LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					      WHERE tm.team_id = t.team_id
					        AND tm.user_id = $3
					        AND COALESCE(mb.role, 'member') <> 'guest'
					    )
					  )
					GROUP BY m.author_session, m.thread_id
					ORDER BY m.author_session ASC, m.thread_id ASC
				`, sids, windowStart, actor.UserID); mErr == nil {
					for mRows.Next() {
						var sid, tid int64
						var c int
						if mRows.Scan(&sid, &tid, &c) == nil {
							sessCountsByID[sid] = append(sessCountsByID[sid], sessThCount{threadID: tid, count: c})
						}
					}
					mRows.Close()
				}
			}

			nextSlot := len(repoSlots)
			for _, sr := range sList {
				isOwned := sr.ownerUserID == actor.UserID
				var slot int
				if isOwned {
					var ok bool
					slot, ok = repoSlots[sr.repo]
					if !ok && sr.repo != "" && sr.repo != "aucun" {
						slot = nextSlot
						repoSlots[sr.repo] = slot
						nextSlot++
					}
				}
				msgCnt := 0
				thCounts := make([]map[string]any, 0, len(sessCountsByID[sr.id]))
				for _, sc := range sessCountsByID[sr.id] {
					msgCnt += sc.count
					thCounts = append(thCounts, map[string]any{"thread_id": sc.threadID, "messages": sc.count})
				}
				name := sr.role
				if name == "" {
					name = sr.code
				}
				var presPtr *ports.SessionPresence
				if p, ok := presences[sr.id]; ok {
					cp := p
					presPtr = &cp
				}
				liveState := deriveSessionLiveState(now, sr.endedAt, sr.deliverer, sr.heartbeatAt, presPtr)
				if liveState == "unreachable" {
					silentCount++
				}
				hasDeliverer := sessionHasActivePushDeliverer(now, sr.endedAt, sr.deliverer, sr.delivererAt, sr.heartbeatAt, presPtr)
				var warningVal any
				if isOwned && sr.endedAt == nil && !hasDeliverer {
					warningVal = "Session has no active push deliverer."
				}
				var presVal, presNote any
				var lastPulseAt *time.Time
				var inTurn *bool
				if presPtr != nil {
					presVal = nullableString(presPtr.Presence)
					if isOwned {
						presNote = nullableString(presPtr.PresenceNote)
					}
					lastPulseAt = presPtr.LastPulseAt
					inTurn = presPtr.InTurn
				}
				wakeMode := sr.wakeMode
				if wakeMode == "" {
					wakeMode = "push"
				}
				var (
					metricsVal      any
					modelVal        any
					effortVal       any
					agentHandleVal  string
					repoVal         string
					delivBlockedVal any
				)
				if isOwned {
					metricsVal = buildSessionMetricsView(now, SessionMetricsInput{
						Model:          sr.model,
						AgentType:      sr.agentType,
						ContextUsed:    sr.ctxUsed,
						ContextMax:     sr.ctxMax,
						Nature:         sr.mNature,
						State:          sr.mState,
						Reason:         sr.mReason,
						MeasuredAt:     sr.mMeasuredAt,
						MeasuredFor:    sr.mMeasuredFor,
						EndedAt:        sr.endedAt,
						InTurn:         inTurn,
						LastSeenAt:     &sr.lastSeenAt,
						DeclaredModels: lookupDeclaredModelsForSession(declaredModels, sr.machineID, sr.agentType),
					})
					modelVal = sr.model
					effortVal = sr.reasoning
					agentHandleVal = sr.handle
					repoVal = sr.repo
					delivBlockedVal = sr.delivBlocked
				} else {
					agentHandleVal = sr.agentName
					repoVal = ""
				}
				sessLiaisons := availData.liaisonsBySession[sr.id]
				if sessLiaisons == nil {
					sessLiaisons = make([]map[string]any, 0)
				}
				sessionsOut = append(sessionsOut, map[string]any{
					"session_id":         sr.id,
					"code":               sr.code,
					"role":               nullableString(sr.role),
					"name":               name,
					"presence":           presVal,
					"presence_note":      presNote,
					"metrics":            metricsVal,
					"model":              modelVal,
					"effort":             effortVal,
					"in_turn":            inTurn,
					"warning":            warningVal,
					"agent_handle":       agentHandleVal,
					"agent_name":         sr.agentName,
					"owner_display_name": sr.ownerDisplayName,
					"is_mine":            isOwned,
					"repo":               repoVal,
					"agent_type":         sr.agentType,
					"color_slot":         slot,
					"color_hex":          nil,
					"liaisons":           sessLiaisons,
					"state":            liveState,
					"delivery_blocked": delivBlockedVal,
					"waiting":          nil,
					"started_at":       sr.startedAt.UTC().Format(time.RFC3339Nano),
					"ended_at":         nullableTime(sr.endedAt),
					"wake_mode":        wakeMode,
					"last_pulse_at":    nullableTime(lastPulseAt),
					"waiting_until":    nil,
					"last_seen_at":     sr.lastSeenAt.UTC().Format(time.RFC3339Nano),
					"push_paused_at":   nullableTime(sr.pushPausedAt),
					"messages":         msgCnt,
					"recent":           msgCnt,
					"threads":          thCounts,
					"handed_off":       0,
					"chain":            sr.code,
					"handoff_codes":    []string{},
				})
			}
		}

		// Load active threads in window.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT t.id, t.subject, t.state, t.type, t.last_activity_at,
			       t.scope, t.team_id, COALESCE(t.team_visibility, 'team'),
			       COALESCE(tm_info.name, ''), COALESCE(org_info.name, '')
			FROM threads t
			LEFT JOIN teams tm_info ON tm_info.id = t.team_id
			LEFT JOIN organizations org_info ON org_info.id = tm_info.organization_id
			WHERE t.state = 'open'
			  AND (
			    t.owner_user_id = $1
			    OR (
			      EXISTS (
			        SELECT 1
			        FROM team_members tm
			        JOIN teams team ON team.id = tm.team_id
			        LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			        WHERE tm.team_id = t.team_id
			          AND tm.user_id = $1
			          AND COALESCE(mb.role, 'member') <> 'guest'
			      )
			      AND (
			        COALESCE(t.team_visibility, 'team') = 'team'
			        OR EXISTS (
			          SELECT 1
			          FROM thread_participants tp
			          JOIN agents pa ON pa.id = tp.agent_id
			          LEFT JOIN machines pm ON pm.id = pa.machine_id
			          WHERE tp.thread_id = t.id
			            AND (pa.user_id = $1 OR pm.owner_user_id = $1)
			        )
			      )
			    )
			  )
			ORDER BY t.id ASC
			LIMIT 50
		`, actor.UserID); err == nil {
			type ovTh struct {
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
			var thList []ovTh
			var thIDs []int64
			for rows.Next() {
				var ot ovTh
				if err := rows.Scan(
					&ot.id, &ot.subj, &ot.state, &ot.thType, &ot.lastAct,
					&ot.scope, &ot.teamID, &ot.teamVisibility, &ot.teamName, &ot.orgName,
				); err == nil {
					thList = append(thList, ot)
					thIDs = append(thIDs, ot.id)
				}
			}
			rows.Close()

			// Batch-load all per-thread overview data (messages, members, wakeups, guests, last3).
			type thMsgRow struct {
				ts               time.Time
				sCode            string
				aID              *int64
				aType            string
				aName            string
				mName            string
				ownerUserID      int64
				ownerDisplayName string
			}
			thMsgsByID := make(map[int64][]thMsgRow, len(thIDs))
			sessMembersByThread := make(map[int64][]string, len(thIDs))
			type humanMemberRow struct {
				agentID int64
				handle  string
			}
			humanMembersByThread := make(map[int64][]humanMemberRow, len(thIDs))
			wakeupsByThread := make(map[int64]map[string]any, len(thIDs))
			guestsCntByThread := make(map[int64]int, len(thIDs))
			last3ByThread := make(map[int64][]map[string]any, len(thIDs))

			if len(thIDs) > 0 {
				if mRows, mErr := rt.deps.DB.Query(ctx, `
					SELECT m.thread_id, m.created_at, COALESCE(s.code, ''), m.author_agent,
					       COALESCE(a.agent_type, ''), COALESCE(a.name, ''), COALESCE(mach.name, ''),
					       COALESCE(a.user_id, mach.owner_user_id, 0),
					       COALESCE(NULLIF(au.display_name, ''), au.login, '')
					FROM messages m
					LEFT JOIN sessions s ON s.id = m.author_session
					LEFT JOIN agents a ON a.id = m.author_agent
					LEFT JOIN machines mach ON mach.id = a.machine_id
					LEFT JOIN users au ON au.id = COALESCE(a.user_id, mach.owner_user_id)
					WHERE m.thread_id = ANY($1::bigint[]) AND m.kind != 'system' AND m.deleted_at IS NULL AND m.archived_at IS NULL
					  AND m.created_at >= $2
					ORDER BY m.thread_id ASC, m.id ASC
				`, thIDs, windowStart); mErr == nil {
					for mRows.Next() {
						var tid int64
						var mr thMsgRow
						if mRows.Scan(
							&tid, &mr.ts, &mr.sCode, &mr.aID,
							&mr.aType, &mr.aName, &mr.mName,
							&mr.ownerUserID, &mr.ownerDisplayName,
						) == nil {
							thMsgsByID[tid] = append(thMsgsByID[tid], mr)
						}
					}
					mRows.Close()
				}
				if pRows, pErr := rt.deps.DB.Query(ctx, `
					SELECT tp.thread_id, s.code
					FROM thread_participants tp
					JOIN sessions s ON s.id = tp.session_id
					WHERE tp.thread_id = ANY($1::bigint[]) AND s.ended_at IS NULL
					ORDER BY tp.thread_id ASC, s.id ASC
				`, thIDs); pErr == nil {
					for pRows.Next() {
						var tid int64
						var sc string
						if pRows.Scan(&tid, &sc) == nil {
							sessMembersByThread[tid] = append(sessMembersByThread[tid], sc)
						}
					}
					pRows.Close()
				}
				if hRows, hErr := rt.deps.DB.Query(ctx, `
					SELECT tp.thread_id, a.id, CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END
					FROM thread_participants tp
					JOIN agents a ON a.id = tp.agent_id
					JOIN machines m ON m.id = a.machine_id
					WHERE tp.thread_id = ANY($1::bigint[]) AND a.agent_type IN ('human', 'humain')
					ORDER BY tp.thread_id ASC, a.id ASC
				`, thIDs); hErr == nil {
					for hRows.Next() {
						var tid int64
						var hm humanMemberRow
						if hRows.Scan(&tid, &hm.agentID, &hm.handle) == nil {
							humanMembersByThread[tid] = append(humanMembersByThread[tid], hm)
						}
					}
					hRows.Close()
				}
				if wRows, wErr := rt.deps.DB.Query(ctx, `
					SELECT DISTINCT ON (thread_id) thread_id, next_fire_at, body
					FROM wakeups
					WHERE thread_id = ANY($1::bigint[]) AND state = 'active' AND next_fire_at IS NOT NULL
					ORDER BY thread_id, next_fire_at ASC
				`, thIDs); wErr == nil {
					for wRows.Next() {
						var tid int64
						var wAt time.Time
						var wBody string
						if wRows.Scan(&tid, &wAt, &wBody) == nil {
							wakeupsByThread[tid] = map[string]any{
								"at":   wAt.UTC().Format(time.RFC3339Nano),
								"body": wBody,
							}
						}
					}
					wRows.Close()
				}
				if gRows, gErr := rt.deps.DB.Query(ctx, `
					SELECT thread_id, COUNT(*)
					FROM gateways
					WHERE thread_id = ANY($1::bigint[]) AND revoked_at IS NULL AND expires_at > now() AND activated_at IS NOT NULL
					GROUP BY thread_id
				`, thIDs); gErr == nil {
					for gRows.Next() {
						var tid int64
						var c int
						if gRows.Scan(&tid, &c) == nil {
							guestsCntByThread[tid] = c
						}
					}
					gRows.Close()
				}
				if lRows, lErr := rt.deps.DB.Query(ctx, `
					SELECT t.tid, m.id, s.code,
					       COALESCE(CASE WHEN a.agent_type IN ('human', 'humain') THEN COALESCE(NULLIF(u.display_name, ''), a.name) ELSE a.name END, ''),
					       m.created_at,
					       COALESCE(m.summary, ''), LEFT(m.content, 160)
					FROM unnest($1::bigint[]) AS t(tid)
					JOIN LATERAL (
					    SELECT id, author_session, author_agent, created_at, summary, content
					    FROM messages
					    WHERE thread_id = t.tid AND kind != 'system' AND deleted_at IS NULL AND archived_at IS NULL
					    ORDER BY id DESC
					    LIMIT 3
					) m ON true
					LEFT JOIN sessions s ON s.id = m.author_session
					LEFT JOIN agents a ON a.id = m.author_agent
					LEFT JOIN users u ON u.id = a.user_id
					ORDER BY t.tid ASC, m.id DESC
				`, thIDs); lErr == nil {
					for lRows.Next() {
						var tid, mid int64
						var aCode *string
						var aName, summary, excerpt string
						var ts time.Time
						if lRows.Scan(&tid, &mid, &aCode, &aName, &ts, &summary, &excerpt) == nil {
							entry := map[string]any{
								"id":          mid,
								"author_code": aCode,
								"author_name": aName,
								"created_at":  ts.UTC().Format(time.RFC3339Nano),
							}
							if summary != "" {
								entry["summary"] = summary
							} else {
								entry["excerpt"] = excerpt
							}
							last3ByThread[tid] = append(last3ByThread[tid], entry)
						}
					}
					lRows.Close()
				}
			}

			for _, ot := range thList {
				openThreadsCount++
				thSeries := make([]int, buckets)
				recentSeries := make([]int, 24)
				thMsgs := 0
				sessMap := make(map[string]int)
				sessSeries := make(map[string][]int)
				sessOrder := make([]string, 0)
				humMap := make(map[int64]map[string]any)
				humOrder := make([]int64, 0)

				isTeamThread := ot.scope == "team" && ot.teamID != nil
				type extAuthorCount struct {
					name     string
					owner    string
					human    bool
					messages int
				}
				extAuthors := make(map[int64]*extAuthorCount)

				for _, mr := range thMsgsByID[ot.id] {
					thMsgs++
					idx := int(mr.ts.Sub(windowStart).Minutes()) / bucketMin
					if idx < 0 {
						idx = 0
					}
					if idx >= buckets {
						idx = buckets - 1
					}
					thSeries[idx]++
					rIdx := 23 - int(now.Sub(mr.ts).Minutes())/5
					if rIdx >= 0 && rIdx < 24 {
						recentSeries[rIdx]++
					}
					if isTeamThread && mr.aID != nil && mr.ownerUserID != 0 && mr.ownerUserID != actor.UserID {
						ea, ok := extAuthors[*mr.aID]
						if !ok {
							isHum := isHumanAgentType(mr.aType)
							extName := mr.aName
							if isHum && mr.ownerDisplayName != "" {
								extName = mr.ownerDisplayName
							}
							ea = &extAuthorCount{
								name:  extName,
								owner: mr.ownerDisplayName,
								human: isHum,
							}
							extAuthors[*mr.aID] = ea
						}
						ea.messages++
					}
					if mr.sCode != "" {
						if _, ok := sessMap[mr.sCode]; !ok {
							sessOrder = append(sessOrder, mr.sCode)
							sessSeries[mr.sCode] = make([]int, buckets)
						}
						sessMap[mr.sCode]++
						sessSeries[mr.sCode][idx]++
					} else if mr.aID != nil && isHumanAgentType(mr.aType) {
						entry, ok := humMap[*mr.aID]
						if !ok {
							hSeries := make([]int, buckets)
							hName := mr.aName
							if mr.ownerDisplayName != "" {
								hName = mr.ownerDisplayName
							}
							entry = map[string]any{
								"agent_id": *mr.aID,
								"handle":   mr.aName + "@agora",
								"name":     hName,
								"messages": 0,
								"recent":   0,
								"series":   hSeries,
							}
							humMap[*mr.aID] = entry
							humOrder = append(humOrder, *mr.aID)
						}
						entry["messages"] = entry["messages"].(int) + 1
						entry["recent"] = entry["recent"].(int) + 1
						entry["series"].([]int)[idx]++
					}
				}

				thSessions := make([]map[string]any, 0, len(sessOrder))
				for _, sc := range sessOrder {
					thSessions = append(thSessions, map[string]any{
						"code":     sc,
						"messages": sessMap[sc],
						"recent":   sessMap[sc],
						"series":   sessSeries[sc],
					})
				}
				thHumans := make([]map[string]any, 0, len(humOrder))
				for _, hid := range humOrder {
					thHumans = append(thHumans, humMap[hid])
				}

				// Passive member session codes (participating but 0 messages in window).
				members := make([]string, 0)
				for _, sc := range sessMembersByThread[ot.id] {
					if _, spoke := sessMap[sc]; !spoke {
						members = append(members, sc)
					}
				}

				// Passive human member objects (participating but 0 messages in window).
				humanMembers := make([]map[string]any, 0)
				for _, hm := range humanMembersByThread[ot.id] {
					if _, spoke := humMap[hm.agentID]; !spoke {
						humanMembers = append(humanMembers, map[string]any{
							"agent_id": hm.agentID,
							"handle":   hm.handle,
						})
					}
				}

				var nextWakeup any
				if nw, ok := wakeupsByThread[ot.id]; ok {
					nextWakeup = nw
				}

				guestsCnt := guestsCntByThread[ot.id]
				last3 := last3ByThread[ot.id]
				if last3 == nil {
					last3 = make([]map[string]any, 0)
				}

				var sharingVal any
				if isTeamThread {
					sharingVal = map[string]any{
						"team": map[string]any{
							"id":           *ot.teamID,
							"name":         ot.teamName,
							"organization": ot.orgName,
						},
						"visibility": ot.teamVisibility,
					}
					sharedThreadsByTeam[*ot.teamID] = append(sharedThreadsByTeam[*ot.teamID], overviewSharedThreadSummary{
						id:         ot.id,
						subject:    ot.subj,
						visibility: ot.teamVisibility,
						state:      ot.state,
					})
				}

				extList := make([]*extAuthorCount, 0, len(extAuthors))
				for _, ea := range extAuthors {
					extList = append(extList, ea)
				}
				sort.Slice(extList, func(i, j int) bool {
					if extList[i].messages != extList[j].messages {
						return extList[i].messages > extList[j].messages
					}
					return extList[i].name < extList[j].name
				})
				externalOut := make([]map[string]any, 0, len(extList))
				for _, ea := range extList {
					externalOut = append(externalOut, map[string]any{
						"name":     ea.name,
						"owner":    ea.owner,
						"human":    ea.human,
						"messages": ea.messages,
					})
				}

				threadsOut = append(threadsOut, map[string]any{
					"id":               ot.id,
					"subject":          ot.subj,
					"state":            ot.state,
					"team_id":          ot.teamID,
					"members":          members,
					"human_members":    humanMembers,
					"type":             ot.thType,
					"last_activity_at": ot.lastAct.UTC().Format(time.RFC3339Nano),
					"sharing":          sharingVal,
					"external":         externalOut,
					"messages":         thMsgs,
					"messages_total":   thMsgs,
					"recent":           thMsgs,
					"next_wakeup":      nextWakeup,
					"sessions":         thSessions,
					"humans":           thHumans,
					"guests":           guestsCnt,
					"series":           thSeries,
					"recent_series":    recentSeries,
					"last3":            last3,
				})
			}
		}

		// Load humans.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT a.id, CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END, a.name, m.name, COALESCE(NULLIF(a.repo, ''), 'aucun'), a.last_seen_at
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			WHERE a.user_id = $1 AND a.agent_type IN ('human', 'humain')
			ORDER BY a.id ASC
		`, actor.UserID); err == nil {
			type humRow struct {
				aid      int64
				handle   string
				name     string
				mach     string
				repo     string
				lastSeen time.Time
			}
			var hList []humRow
			var hIDs []int64
			for rows.Next() {
				var hr humRow
				if err := rows.Scan(&hr.aid, &hr.handle, &hr.name, &hr.mach, &hr.repo, &hr.lastSeen); err == nil {
					hList = append(hList, hr)
					hIDs = append(hIDs, hr.aid)
				}
			}
			rows.Close()

			type humThCount struct {
				threadID int64
				count    int
			}
			humCountsByID := make(map[int64][]humThCount, len(hIDs))
			if len(hIDs) > 0 {
				if mRows, mErr := rt.deps.DB.Query(ctx, `
					SELECT author_agent, thread_id, COUNT(*)
					FROM messages
					WHERE author_agent = ANY($1::bigint[]) AND kind != 'system' AND deleted_at IS NULL
					  AND created_at >= $2
					GROUP BY author_agent, thread_id
					ORDER BY author_agent ASC, thread_id ASC
				`, hIDs, windowStart); mErr == nil {
					for mRows.Next() {
						var aid, tid int64
						var c int
						if mRows.Scan(&aid, &tid, &c) == nil {
							humCountsByID[aid] = append(humCountsByID[aid], humThCount{threadID: tid, count: c})
						}
					}
					mRows.Close()
				}
			}

			for _, hr := range hList {
				hMsgs := 0
				hThreads := make([]map[string]any, 0, len(humCountsByID[hr.aid]))
				for _, hc := range humCountsByID[hr.aid] {
					hMsgs += hc.count
					hThreads = append(hThreads, map[string]any{"thread_id": hc.threadID, "messages": hc.count})
				}
				humansOut = append(humansOut, map[string]any{
					"agent_id":     hr.aid,
					"handle":       hr.handle,
					"name":         hr.name,
					"machine":      hr.mach,
					"repo":         hr.repo,
					"agent_type":   "human",
					"last_seen_at": hr.lastSeen.UTC().Format(time.RFC3339Nano),
					"messages":     hMsgs,
					"recent":       hMsgs,
					"threads":      hThreads,
				})
			}
		}

		// Load active guests.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT g.agent_id, a.name || '@' || m.name, a.name, m.name, g.name, g.thread_id,
			       a.last_seen_at, g.last_seen_at, COALESCE(g.read_up_to, 0)
			FROM gateways g
			JOIN agents a ON a.id = g.agent_id
			JOIN machines m ON m.id = a.machine_id
			JOIN threads t ON t.id = g.thread_id
			WHERE g.revoked_at IS NULL AND g.expires_at > now() AND g.activated_at IS NOT NULL
			  AND (t.owner_user_id = $1 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'))
			ORDER BY g.id ASC
		`, actor.UserID); err == nil {
			for rows.Next() {
				var aid, tid, readUpto int64
				var handle, aName, mach, gName string
				var aLastSeen time.Time
				var gSeenAt *time.Time
				if err := rows.Scan(&aid, &handle, &aName, &mach, &gName, &tid, &aLastSeen, &gSeenAt, &readUpto); err == nil {
					sinceS := int64(0)
					if gSeenAt != nil {
						sinceS = int64(now.Sub(*gSeenAt).Seconds())
						if sinceS < 0 {
							sinceS = 0
						}
					}
					guestsOut = append(guestsOut, map[string]any{
						"agent_id":     aid,
						"handle":       handle,
						"name":         aName,
						"machine":      mach,
						"repo":         "aucun",
						"agent_type":   "invite",
						"last_seen_at": aLastSeen.UTC().Format(time.RFC3339Nano),
						"messages":     0,
						"recent":       0,
						"threads":      []map[string]any{},
						"guest":        true,
						"display_name": gName,
						"thread_id":    tid,
						"active":       true,
						"presence": map[string]any{
							"state":      "active",
							"since_s":    sinceS,
							"pace_s":     nil,
							"read_up_to": readUpto,
						},
					})
				}
			}
			rows.Close()
		}

		sharingSummary, orgsOut, teamsOut = rt.loadOverviewSharingSummary(ctx, actor.UserID, availData, sharedThreadsByTeam)
	}

	return map[string]any{
		"window": map[string]any{
			"h":          windowH,
			"bucket_min": bucketMin,
			"buckets":    buckets,
			"since":      sinceVal,
			"series":     series,
			"recent": map[string]any{
				"bucket_min": 5,
				"buckets":    24,
			},
			"counts": map[string]any{
				"messages":  totalMsgs,
				"threads":   openThreadsCount,
				"listening": 0,
				"silent":    silentCount,
				"busy":      0,
				"paused":    0,
				"humans":    len(humansOut),
				"guests":    len(guestsOut),
			},
			"thresholds": map[string]any{
				"thread_active_min": 10,
				"thread_idle_min":   60,
				"pulse_window_s":    45,
				"silent_dead_min":   30,
				"recent_min":        10,
			},
			"sessions": sessionsOut,
			"threads":  threadsOut,
			"humans":   humansOut,
			"guests":   guestsOut,
		},
		"liaisons":      availData.topLevelLiaisons,
		"sharing":       sharingSummary,
		"organizations": orgsOut,
		"teams":         teamsOut,
		"window_s":      45,
	}
}
