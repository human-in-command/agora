package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
)

const (
	// presenceOnlineWindow is how long an authenticated UI request keeps a user "online".
	presenceOnlineWindow = 2 * time.Minute
	// presenceRecentWindow is how long after the last activity a user is still "recent".
	presenceRecentWindow = 24 * time.Hour
)

// Human presence states exposed to the web interface.
const (
	PresenceOnline  = "online"
	PresenceRecent  = "recent"
	PresenceOffline = "offline"
)

type userPresenceEntry struct {
	lastSeen time.Time
	streams  int
}

// UserPresenceTracker keeps an in-memory, thread-safe record of when each
// signed-in human last used the web interface and how many live event
// streams they hold. It is intentionally lightweight: nothing is persisted.
type UserPresenceTracker struct {
	mu      sync.Mutex
	entries map[int64]*userPresenceEntry
}

// NewUserPresenceTracker returns an empty tracker.
func NewUserPresenceTracker() *UserPresenceTracker {
	return &UserPresenceTracker{entries: make(map[int64]*userPresenceEntry)}
}

func (t *UserPresenceTracker) entry(userID int64) *userPresenceEntry {
	e := t.entries[userID]
	if e == nil {
		e = &userPresenceEntry{}
		t.entries[userID] = e
	}
	return e
}

// Touch records an authenticated interface request for the user.
func (t *UserPresenceTracker) Touch(userID int64, now time.Time) {
	if t == nil || userID <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if e := t.entry(userID); now.After(e.lastSeen) {
		e.lastSeen = now
	}
}

// StreamOpened records a new live event stream for the user.
func (t *UserPresenceTracker) StreamOpened(userID int64, now time.Time) {
	if t == nil || userID <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.entry(userID)
	e.streams++
	if now.After(e.lastSeen) {
		e.lastSeen = now
	}
}

// StreamClosed records the end of a live event stream for the user.
func (t *UserPresenceTracker) StreamClosed(userID int64, now time.Time) {
	if t == nil || userID <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.entry(userID)
	if e.streams > 0 {
		e.streams--
	}
	if now.After(e.lastSeen) {
		e.lastSeen = now
	}
}

// Known reports whether the tracker holds any record for the user.
func (t *UserPresenceTracker) Known(userID int64) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.entries[userID]
	return ok
}

// Snapshot returns the user's presence at `now`. `fallback` is an optional
// persisted last-activity time used when it is more recent than the memory
// record (for example right after a server restart).
func (t *UserPresenceTracker) Snapshot(userID int64, now time.Time, fallback *time.Time) *uiUserPresence {
	var lastSeen time.Time
	streams := 0
	if t != nil {
		t.mu.Lock()
		if e := t.entries[userID]; e != nil {
			lastSeen = e.lastSeen
			streams = e.streams
		}
		t.mu.Unlock()
	}
	if fallback != nil && fallback.After(lastSeen) {
		lastSeen = *fallback
	}
	return buildPresence(lastSeen, streams, now)
}

// uiUserPresence is the public presence object of a human user: all four keys
// are always on the wire, the nullable ones as null.
type uiUserPresence struct {
	State      string  `json:"state"`
	LastSeenAt *string `json:"last_seen_at"`
	SinceS     *int64  `json:"since_s"`
	Online     bool    `json:"online"`
}

// buildPresence derives the public presence object from a last-activity time
// and the number of live streams.
func buildPresence(lastSeen time.Time, streams int, now time.Time) *uiUserPresence {
	if lastSeen.IsZero() && streams <= 0 {
		return &uiUserPresence{State: PresenceOffline}
	}
	if lastSeen.IsZero() || lastSeen.After(now) {
		lastSeen = now
	}
	since := int64(now.Sub(lastSeen) / time.Second)
	state := PresenceOffline
	switch {
	case streams > 0 || now.Sub(lastSeen) <= presenceOnlineWindow:
		state = PresenceOnline
	case now.Sub(lastSeen) <= presenceRecentWindow:
		state = PresenceRecent
	}
	at := lastSeen.UTC().Format(time.RFC3339Nano)
	return &uiUserPresence{
		State:      state,
		LastSeenAt: &at,
		SinceS:     &since,
		Online:     state == PresenceOnline,
	}
}

// loadPersistedActivity returns, for users the tracker has not seen yet, the
// latest persisted sign of activity (interface login or human message).
func (rt *Router) loadPersistedActivity(ctx context.Context, userIDs []int64) map[int64]time.Time {
	out := make(map[int64]time.Time)
	if rt.deps.DB == nil || len(userIDs) == 0 {
		return out
	}
	queries := []string{
		`SELECT user_id, MAX(created_at) FROM ui_sessions WHERE user_id = ANY($1::bigint[]) GROUP BY user_id`,
		`SELECT a.user_id, MAX(lm.created_at)
		   FROM agents a
		   JOIN LATERAL (
		     SELECT m.created_at
		     FROM messages m
		     WHERE m.author_agent = a.id
		     ORDER BY m.id DESC
		     LIMIT 1
		   ) lm ON true
		  WHERE a.agent_type IN ('human', 'humain') AND a.user_id = ANY($1::bigint[])
		  GROUP BY a.user_id`,
	}
	for _, q := range queries {
		rows, err := rt.deps.DB.Query(ctx, q, userIDs)
		if err != nil {
			continue
		}
		for rows.Next() {
			var uid int64
			var at *time.Time
			if rows.Scan(&uid, &at) == nil && at != nil && at.After(out[uid]) {
				out[uid] = *at
			}
		}
		rows.Close()
	}
	return out
}

// presenceForUsers returns the presence object of each requested user.
func (rt *Router) presenceForUsers(ctx context.Context, userIDs []int64) map[int64]*uiUserPresence {
	out := make(map[int64]*uiUserPresence, len(userIDs))
	if len(userIDs) == 0 {
		return out
	}
	now := rt.deps.Clock.Now().UTC()
	var unknown []int64
	for _, id := range userIDs {
		if id > 0 && !rt.presence.Known(id) {
			unknown = append(unknown, id)
		}
	}
	persisted := rt.loadPersistedActivity(ctx, unknown)
	for _, id := range userIDs {
		if id <= 0 {
			continue
		}
		var fb *time.Time
		if at, ok := persisted[id]; ok {
			fb = &at
		}
		out[id] = rt.presence.Snapshot(id, now, fb)
	}
	return out
}

// formatLastMessageFields derives the public last_message_at (RFC3339 or nil)
// and last_message_since_s (int64 seconds or nil) pair from an optional timestamp.
func formatLastMessageFields(at *time.Time, now time.Time) (*string, *int64) {
	if at == nil || at.IsZero() {
		return nil, nil
	}
	since := int64(now.Sub(*at) / time.Second)
	if since < 0 {
		since = 0
	}
	s := at.UTC().Format(time.RFC3339Nano)
	return &s, &since
}

// lastMessageForUsers returns, for each requested user ID, the timestamp of
// their latest non-system human message. When threadID > 0, it scopes to that
// single thread; otherwise it scopes across all threads visible to viewerUserID
// in a single batched query.
func (rt *Router) lastMessageForUsers(ctx context.Context, viewerUserID int64, userIDs []int64, threadID int64) map[int64]time.Time {
	out := make(map[int64]time.Time)
	if rt.deps.DB == nil || len(userIDs) == 0 {
		return out
	}
	if threadID > 0 {
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT COALESCE(a.user_id, mach.owner_user_id), MAX(m.created_at)
			FROM messages m
			JOIN agents a ON a.id = m.author_agent
			JOIN machines mach ON mach.id = a.machine_id
			WHERE m.thread_id = $1
			  AND m.deleted_at IS NULL
			  AND m.archived_at IS NULL
			  AND m.kind <> 'system'
			  AND a.agent_type IN ('human', 'humain')
			  AND COALESCE(a.user_id, mach.owner_user_id) = ANY($2::bigint[])
			GROUP BY 1
		`, threadID, userIDs)
		if err != nil {
			return out
		}
		defer rows.Close()
		for rows.Next() {
			var uid int64
			var at *time.Time
			if rows.Scan(&uid, &at) == nil && uid > 0 && at != nil {
				out[uid] = at.UTC()
			}
		}
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT COALESCE(a.user_id, mach.owner_user_id), MAX(lm.created_at)
		FROM agents a
		JOIN machines mach ON mach.id = a.machine_id
		JOIN LATERAL (
			SELECT m.created_at
			FROM messages m
			JOIN threads t ON t.id = m.thread_id
			WHERE m.author_agent = a.id
			  AND m.deleted_at IS NULL
			  AND m.archived_at IS NULL
			  AND m.kind <> 'system'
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
			    OR EXISTS (
			      SELECT 1
			      FROM thread_participants tp
			      JOIN agents pa ON pa.id = tp.agent_id
			      JOIN machines pm ON pm.id = pa.machine_id
			      WHERE tp.thread_id = t.id
			        AND COALESCE(pa.user_id, pm.owner_user_id) = $1
			    )
			  )
			ORDER BY m.id DESC
			LIMIT 1
		) lm ON true
		WHERE a.agent_type IN ('human', 'humain')
		  AND COALESCE(a.user_id, mach.owner_user_id) = ANY($2::bigint[])
		GROUP BY 1
	`, viewerUserID, userIDs)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var uid int64
		var at *time.Time
		if rows.Scan(&uid, &at) == nil && uid > 0 && at != nil {
			out[uid] = at.UTC()
		}
	}
	return out
}

// presenceMiddleware marks the authenticated human as active on every
// interface request.
func presenceMiddleware(rt *Router, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v3/ui/") {
			if actor, ok := ActorFromContext(r.Context()); ok && actor.IsAuthenticated() && actor.UserID > 0 &&
				actor.Kind == domain.ActorOperator {
				rt.presence.Touch(actor.UserID, rt.deps.Clock.Now().UTC())
			}
		}
		next.ServeHTTP(w, r)
	})
}
