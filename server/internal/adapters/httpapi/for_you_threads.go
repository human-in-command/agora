package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// forYouThreadJSON is an open thread of the viewer in For You. Fields follow
// the sorted JSON names, the order the former map encoder used.
type forYouThreadJSON struct {
	forYouThreadContext
	BackgroundJobAgents  []string          `json:"background_job_agents"`
	Excerpts             []forYouExcerpt   `json:"excerpts"`
	Goal                 *string           `json:"goal"`
	HasBackgroundJob     bool              `json:"has_background_job"`
	HasWorkingAgent      bool              `json:"has_working_agent"`
	LastActivityAt       string            `json:"last_activity_at"`
	LastMessageAuthor    *string           `json:"last_message_author"`
	LastMessageID        int64             `json:"last_message_id"`
	LastMessageKind      *string           `json:"last_message_kind"`
	LastMessageSilent    bool              `json:"last_message_silent"`
	LastVisibleMessageID int64             `json:"last_visible_message_id"`
	Mark                 *forYouThreadMark `json:"mark"`
	MeParticipant        bool              `json:"me_participant"`
	NextWakeup           *forYouNextWakeup `json:"next_wakeup"`
	Pinned               bool              `json:"pinned"`
	Scope                string            `json:"scope"`
	State                string            `json:"state"`
	Subject              string            `json:"subject"`
	ThreadID             int64             `json:"thread_id"`
	WorkingAgents        []string          `json:"working_agents"`
	WorkingVia           *string           `json:"working_via"`
}

func (t *forYouThreadJSON) threadID() int64 { return t.ThreadID }

// forYouThreadMark is the pin or other mark the viewer put on a thread.
type forYouThreadMark struct {
	Kind  string  `json:"kind"`
	Note  *string `json:"note"`
	Since string  `json:"since"`
}

// forYouNextWakeup is the next active wakeup of a thread.
type forYouNextWakeup struct {
	At        string `json:"at"`
	Body      string `json:"body"`
	Recurring bool   `json:"recurring"`
}

// forYouExcerpt is one of the latest messages of a thread card. A foreign
// author shows under a public name, without session code nor repository.
type forYouExcerpt struct {
	Author            string  `json:"author"`
	AuthorRepo        string  `json:"author_repo"`
	AuthorType        string  `json:"author_type"`
	AuteurSessionCode *string `json:"auteur_session_code"`
	AuteurSessionRole *string `json:"auteur_session_role"`
	CreatedAt         string  `json:"created_at"`
	Event             *string `json:"event"`
	EventData         any     `json:"event_data"`
	Excerpt           string  `json:"excerpt"`
	External          bool    `json:"external,omitempty"`
	PublicNameSource  *string `json:"public_name_source,omitempty"`
}

// openThreadRow is one open thread of the viewer with the viewer's pin on it.
type openThreadRow struct {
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

// forYouThreads lists the viewer's open threads, latest activity first, with
// their wakeup, last visible message, excerpts and working state.
func (rt *Router) forYouThreads(ctx context.Context, actor domain.Actor) []forYouThreadJSON {
	out := make([]forYouThreadJSON, 0)
	list := rt.loadOpenThreadRows(ctx, actor.UserID)
	ids := make([]int64, 0, len(list))
	for _, row := range list {
		ids = append(ids, row.id)
	}
	cards := rt.loadThreadCardData(ctx, actor, ids)
	for _, row := range list {
		out = append(out, threadCardOf(row, cards))
	}
	return out
}

// loadOpenThreadRows reads the viewer's open threads. `me_participant` follows
// the rule of the thread list (buildThreadListItemsJSON): the caller's human
// agent has a participant row there, not bound to an ended session. It lets the
// interface file a thread between agents apart from the caller's own, as the
// thread column does.
func (rt *Router) loadOpenThreadRows(ctx context.Context, userID int64) []openThreadRow {
	rows, err := rt.deps.DB.Query(ctx, `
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
	`, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var list []openThreadRow
	for rows.Next() {
		var r openThreadRow
		if err := rows.Scan(&r.id, &r.subject, &r.state, &r.lastAct, &r.goal, &r.lastMid, &r.pinKind, &r.pinNote, &r.pinnedAt,
			&r.scope, &r.meParticipant); err == nil {
			list = append(list, r)
		}
	}
	return list
}

// threadCardData is what the cards of a batch of threads read beyond the
// thread rows.
type threadCardData struct {
	wakeups  map[int64]forYouNextWakeup
	lastVis  map[int64]lastVisibleMessage
	excerpts map[int64][]forYouExcerpt
	working  map[int64]threadWorkingState
}

func (rt *Router) loadThreadCardData(ctx context.Context, actor domain.Actor, ids []int64) threadCardData {
	d := threadCardData{
		wakeups:  make(map[int64]forYouNextWakeup, len(ids)),
		lastVis:  make(map[int64]lastVisibleMessage, len(ids)),
		excerpts: make(map[int64][]forYouExcerpt, len(ids)),
		working:  rt.computeThreadsWorkingState(ctx, actor.UserID, ids, false),
	}
	if len(ids) == 0 {
		return d
	}
	rt.loadNextWakeups(ctx, ids, d.wakeups)
	rt.loadLastVisibleMessages(ctx, actor, ids, d.lastVis)
	rt.loadThreadExcerpts(ctx, actor, ids, d.excerpts)
	return d
}

func threadCardOf(row openThreadRow, d threadCardData) forYouThreadJSON {
	card := forYouThreadJSON{
		Excerpts:             d.excerpts[row.id],
		Goal:                 optionalString(row.goal),
		LastActivityAt:       row.lastAct.UTC().Format(time.RFC3339Nano),
		LastMessageID:        row.lastMid,
		LastVisibleMessageID: row.lastMid,
		MeParticipant:        row.meParticipant,
		Scope:                row.scope,
		State:                row.state,
		Subject:              row.subject,
		ThreadID:             row.id,
	}
	if card.Excerpts == nil {
		card.Excerpts = make([]forYouExcerpt, 0)
	}
	if row.pinKind != nil && row.pinnedAt != nil {
		card.Mark = &forYouThreadMark{Kind: *row.pinKind, Note: row.pinNote, Since: row.pinnedAt.UTC().Format(time.RFC3339Nano)}
		card.Pinned = *row.pinKind == "pin"
	}
	if nw, ok := d.wakeups[row.id]; ok {
		card.NextWakeup = &nw
	}
	if lv, ok := d.lastVis[row.id]; ok {
		card.LastVisibleMessageID = lv.id
		card.LastMessageKind = optionalString(lv.kind)
		card.LastMessageAuthor = lv.author
		card.LastMessageSilent = row.lastMid > 0 && lv.id > 0 && row.lastMid > lv.id
	}
	w := d.working[row.id]
	card.HasWorkingAgent = w.HasWorkingAgent
	card.WorkingVia = optionalString(w.Via)
	card.WorkingAgents = nonNilStrings(w.WorkingAgents)
	card.HasBackgroundJob = w.HasBackgroundJob
	card.BackgroundJobAgents = nonNilStrings(w.BackgroundJobAgents)
	return card
}
