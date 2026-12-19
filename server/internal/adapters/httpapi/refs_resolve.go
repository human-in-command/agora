package httpapi

import (
	"context"
	"strconv"
	"time"

	"odea/server/internal/domain"
)

// textRefsResponse is the refs object of a response: the visible targets named
// in its texts, by kind, keyed by id (a deck also by "thread/id"). A kind with
// no target is absent; the object itself is absent when nothing resolved.
type textRefsResponse struct {
	Decks     map[string]textRefDocument `json:"decks,omitempty"`
	Documents map[string]textRefDocument `json:"documents,omitempty"`
	Messages  map[string]textRefMessage  `json:"messages,omitempty"`
	Threads   map[string]textRefThread   `json:"threads,omitempty"`
}

// textRefThread is a referenced thread.
type textRefThread struct {
	Title string `json:"title"`
}

// textRefMessage is a referenced message; created_at is absent when unknown.
type textRefMessage struct {
	Author      string  `json:"author"`
	CreatedAt   *string `json:"created_at,omitempty"`
	ThreadID    int64   `json:"thread_id"`
	ThreadTitle string  `json:"thread_title"`
}

// textRefDocument is a referenced document or deck.
type textRefDocument struct {
	ThreadID    int64  `json:"thread_id"`
	ThreadTitle string `json:"thread_title"`
	Title       string `json:"title"`
}

// resolveTextRefs scans rendered texts for candidate Odea references and resolves
// all visible targets in a single batched SQL query scoped by userSeesThreadSQL on
// each target's owning thread. Anything unknown or belonging to an invisible thread
// is omitted — never leaked.
//
// Returns nil when there are no references, no resolved targets, or the caller is a
// non-UI session (CLI agents do not render HTML links).
func (rt *Router) resolveTextRefs(ctx context.Context, actor domain.Actor, texts ...string) *textRefsResponse {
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

	refs := newTextRefs()
	for rows.Next() {
		var row textRefRow
		if err := rows.Scan(
			&row.kind, &row.id, &row.threadID, &row.title, &row.threadTitle,
			&row.authorName, &row.agentType, &row.ownerUserID, &row.ownerDisplayName, &row.createdAt,
		); err != nil {
			continue
		}
		refs.add(actor.UserID, row)
	}
	if refs.empty() {
		return nil
	}
	return refs
}

// textRefRow is one resolved target, as the resolver query returns it.
type textRefRow struct {
	kind, title, threadTitle, authorName, agentType, ownerDisplayName string
	id, threadID, ownerUserID                                         int64
	createdAt                                                         *time.Time
}

func newTextRefs() *textRefsResponse {
	return &textRefsResponse{
		Threads:   map[string]textRefThread{},
		Messages:  map[string]textRefMessage{},
		Documents: map[string]textRefDocument{},
		Decks:     map[string]textRefDocument{},
	}
}

func (refs *textRefsResponse) empty() bool {
	return len(refs.Threads) == 0 && len(refs.Messages) == 0 && len(refs.Documents) == 0 && len(refs.Decks) == 0
}

// add files one resolved target under its kind. A message by another owner's
// agent shows the public agent name. A deck is keyed by its thread-scoped key
// and by its id, which its origin thread wins.
func (refs *textRefsResponse) add(viewerUserID int64, row textRefRow) {
	key := strconv.FormatInt(row.id, 10)
	switch row.kind {
	case "thread":
		refs.Threads[key] = textRefThread{Title: row.title}
	case "msg":
		displayAuthor := row.authorName
		if isForeignOwner(viewerUserID, row.ownerUserID) && !isHumanAgentType(row.agentType) {
			displayAuthor = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
				OwnerDisplayName: row.ownerDisplayName,
				AgentType:        row.agentType,
			}).Name
		}
		refs.Messages[key] = textRefMessage{
			ThreadID:    row.threadID,
			ThreadTitle: row.threadTitle,
			Author:      displayAuthor,
			CreatedAt:   timeTextOrNil(row.createdAt),
		}
	case "doc":
		refs.Documents[key] = textRefDocument{ThreadID: row.threadID, ThreadTitle: row.threadTitle, Title: row.title}
	case "deck_origin", "deck":
		entry := textRefDocument{ThreadID: row.threadID, ThreadTitle: row.threadTitle, Title: row.title}
		refs.Decks[strconv.FormatInt(row.threadID, 10)+"/"+key] = entry
		if _, exists := refs.Decks[key]; row.kind == "deck_origin" || !exists {
			refs.Decks[key] = entry
		}
	}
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
