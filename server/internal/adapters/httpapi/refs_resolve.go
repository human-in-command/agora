package httpapi

import (
	"context"
	"strconv"
	"time"

	"agora/server/internal/domain"
)

// resolveTextRefs scans rendered texts for candidate Agora references and resolves
// all visible targets in a single batched SQL query scoped by userSeesThreadSQL on
// each target's owning thread. Anything unknown or belonging to an invisible thread
// is omitted — never leaked.
//
// Returns nil when there are no references, no resolved targets, or the caller is a
// non-UI session (CLI agents do not render HTML links).
func (rt *Router) resolveTextRefs(ctx context.Context, actor domain.Actor, texts ...string) map[string]any {
	if rt.deps.DB == nil || actor.UserID <= 0 || actor.Kind == domain.ActorSession {
		return nil
	}
	extracted := domain.ExtractTextRefs(texts...)
	if extracted.Empty() {
		return nil
	}

	threadIDs := extracted.ThreadIDs
	if threadIDs == nil {
		threadIDs = []int64{}
	}
	msgIDs := extracted.MessageIDs
	if msgIDs == nil {
		msgIDs = []int64{}
	}
	docIDs := extracted.DocumentIDs
	if docIDs == nil {
		docIDs = []int64{}
	}

	visSQL := userSeesThreadSQL("t", "$1")
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT 'thread' AS kind,
		       t.id AS id,
		       t.id AS thread_id,
		       t.subject AS title,
		       '' AS thread_title,
		       '' AS author_name,
		       '' AS agent_type,
		       0::bigint AS owner_user_id,
		       '' AS owner_display_name,
		       NULL::timestamptz AS created_at
		FROM threads t
		WHERE t.id = ANY($2::bigint[])
		  AND `+visSQL+`
		UNION ALL
		SELECT 'msg' AS kind,
		       m.id AS id,
		       m.thread_id AS thread_id,
		       '' AS title,
		       t.subject AS thread_title,
		       COALESCE(a.name, '') AS author_name,
		       COALESCE(a.agent_type, '') AS agent_type,
		       COALESCE(a.user_id, mc.owner_user_id, 0) AS owner_user_id,
		       COALESCE(NULLIF(u.display_name, ''), NULLIF(u.login, ''), '') AS owner_display_name,
		       m.created_at AS created_at
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mc ON mc.id = a.machine_id
		LEFT JOIN users u ON u.id = COALESCE(a.user_id, mc.owner_user_id)
		WHERE m.id = ANY($3::bigint[])
		  AND m.deleted_at IS NULL
		  AND `+visSQL+`
		UNION ALL
		SELECT 'doc' AS kind,
		       d.id AS id,
		       d.thread_id AS thread_id,
		       d.title AS title,
		       t.subject AS thread_title,
		       '' AS author_name,
		       '' AS agent_type,
		       0::bigint AS owner_user_id,
		       '' AS owner_display_name,
		       NULL::timestamptz AS created_at
		FROM documents d
		JOIN threads t ON t.id = d.thread_id
		WHERE d.id = ANY($4::bigint[])
		  AND `+visSQL+`
		UNION ALL
		SELECT CASE WHEN dt.is_origin THEN 'deck_origin' ELSE 'deck' END AS kind,
		       dk.id AS id,
		       dt.thread_id AS thread_id,
		       dk.title AS title,
		       t.subject AS thread_title,
		       '' AS author_name,
		       '' AS agent_type,
		       0::bigint AS owner_user_id,
		       '' AS owner_display_name,
		       NULL::timestamptz AS created_at
		FROM deck_threads dt
		JOIN decks dk ON dk.id = dt.deck_id
		JOIN threads t ON t.id = dt.thread_id
		WHERE dk.id = ANY($4::bigint[])
		  AND `+visSQL+`
	`, actor.UserID, threadIDs, msgIDs, docIDs)
	if err != nil {
		return nil
	}
	defer rows.Close()

	threadsMap := make(map[string]map[string]any)
	messagesMap := make(map[string]map[string]any)
	documentsMap := make(map[string]map[string]any)
	decksMap := make(map[string]map[string]any)

	for rows.Next() {
		var (
			kind, title, threadTitle, authorName, agentType, ownerDisplayName string
			id, threadID, ownerUserID                                         int64
			createdAt                                                         *time.Time
		)
		if err := rows.Scan(
			&kind, &id, &threadID, &title, &threadTitle,
			&authorName, &agentType, &ownerUserID, &ownerDisplayName, &createdAt,
		); err != nil {
			continue
		}
		key := strconv.FormatInt(id, 10)
		switch kind {
		case "thread":
			threadsMap[key] = map[string]any{
				"title": title,
			}
		case "msg":
			displayAuthor := authorName
			if isForeignOwner(actor.UserID, ownerUserID) && !isHumanAgentType(agentType) {
				displayAuthor = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: ownerDisplayName,
					AgentType:        agentType,
				}).Name
			}
			entry := map[string]any{
				"thread_id":    threadID,
				"thread_title": threadTitle,
				"author":       displayAuthor,
			}
			if createdAt != nil {
				entry["created_at"] = createdAt.UTC().Format(time.RFC3339Nano)
			}
			messagesMap[key] = entry
		case "doc":
			documentsMap[key] = map[string]any{
				"thread_id":    threadID,
				"thread_title": threadTitle,
				"title":        title,
			}
		case "deck_origin", "deck":
			entry := map[string]any{
				"thread_id":    threadID,
				"thread_title": threadTitle,
				"title":        title,
			}
			scopedKey := strconv.FormatInt(threadID, 10) + "/" + key
			decksMap[scopedKey] = entry
			if kind == "deck_origin" {
				decksMap[key] = entry
			} else if _, exists := decksMap[key]; !exists {
				decksMap[key] = entry
			}
		}
	}

	if len(threadsMap) == 0 && len(messagesMap) == 0 && len(documentsMap) == 0 && len(decksMap) == 0 {
		return nil
	}
	out := make(map[string]any, 4)
	if len(threadsMap) > 0 {
		out["threads"] = threadsMap
	}
	if len(messagesMap) > 0 {
		out["messages"] = messagesMap
	}
	if len(documentsMap) > 0 {
		out["documents"] = documentsMap
	}
	if len(decksMap) > 0 {
		out["decks"] = decksMap
	}
	return out
}

// appendOptionRefTexts collects option labels from a JSON-unmarshaled question options
// slice ([]any or []string) so references inside option texts are resolved alongside the body.
func appendOptionRefTexts(dst []string, raw any) []string {
	switch opts := raw.(type) {
	case []string:
		for _, s := range opts {
			if s != "" {
				dst = append(dst, s)
			}
		}
	case []any:
		for _, item := range opts {
			switch v := item.(type) {
			case string:
				if v != "" {
					dst = append(dst, v)
				}
			case map[string]any:
				for _, field := range []string{"label", "text", "title"} {
					if s, ok := v[field].(string); ok && s != "" {
						dst = append(dst, s)
						break
					}
				}
			}
		}
	}
	return dst
}
