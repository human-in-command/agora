package httpapi

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

// forYouHandoffJSON is a session change that ended without a successor, or a
// silent one, shown in For You. Fields follow the sorted JSON names, the order
// the former map encoder used.
type forYouHandoffJSON struct {
	forYouSpaces
	AbandonedAt *string           `json:"abandoned_at"`
	DoneAt      *string           `json:"done_at"`
	Feedback    string            `json:"feedback"`
	ID          int64             `json:"id"`
	Previous    forYouSessionRef  `json:"previous"`
	Reason      string            `json:"reason"`
	RequestedAt string            `json:"requested_at"`
	Requester   string            `json:"requester"`
	SessionCode string            `json:"session_code"`
	SessionID   int64             `json:"session_id"`
	State       string            `json:"state"`
	Successor   *forYouSessionRef `json:"successor"`
	TriggerKind string            `json:"trigger_kind"`
}

// forYouSessionRef names a session in a handoff card.
type forYouSessionRef struct {
	Code string `json:"code"`
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (h *forYouHandoffJSON) sessionID() int64 { return h.SessionID }

// handoffMeta is what a handoff card reads beyond the unseen handoff itself.
type handoffMeta struct {
	requester   string
	prevName    string
	succID      *int64
	succCode    string
	succName    string
	doneAt      *time.Time
	abandonedAt *time.Time
}

// forYouHandoffs lists the unseen handoffs that deserve a card: the abandoned
// ones and the silent completed ones.
func (rt *Router) forYouHandoffs(ctx context.Context, unseen []ports.UIUnseenHandoff) []forYouHandoffJSON {
	out := make([]forYouHandoffJSON, 0)
	meta := rt.loadHandoffMeta(ctx, unseen)
	for _, h := range unseen {
		if (h.State == "abandoned" && h.AbandonedAt != nil) || (h.State == "done" && h.Silent && h.DoneAt != nil) {
			out = append(out, handoffCardOf(h, meta[h.ID]))
		}
	}
	return out
}

func handoffCardOf(h ports.UIUnseenHandoff, hm handoffMeta) forYouHandoffJSON {
	prevName := hm.prevName
	if prevName == "" {
		prevName = h.SessionCode
	}
	card := forYouHandoffJSON{
		AbandonedAt: optionalTimeString(h.AbandonedAt),
		DoneAt:      optionalTimeString(hm.doneAt),
		ID:          h.ID,
		Previous:    forYouSessionRef{Code: h.SessionCode, ID: h.SessionID, Name: prevName},
		Reason:      h.Reason,
		RequestedAt: h.RequestedAt.UTC().Format(time.RFC3339Nano),
		Requester:   hm.requester,
		SessionCode: h.SessionCode,
		SessionID:   h.SessionID,
		State:       h.State,
		TriggerKind: h.TriggerKind,
	}
	if h.State == "done" {
		card.Feedback = "silent"
	}
	if hm.succID != nil {
		card.Successor = &forYouSessionRef{Code: hm.succCode, ID: *hm.succID, Name: hm.succName}
	}
	return card
}

// loadHandoffMeta reads the requester and the sessions around the unseen
// handoffs; without a database it reads nothing.
func (rt *Router) loadHandoffMeta(ctx context.Context, unseen []ports.UIUnseenHandoff) map[int64]handoffMeta {
	meta := make(map[int64]handoffMeta)
	if rt.deps.DB == nil || len(unseen) == 0 {
		return meta
	}
	ids := make([]int64, 0, len(unseen))
	for _, h := range unseen {
		ids = append(ids, h.ID)
	}
	rows, err := rt.deps.DB.Query(ctx, `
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
	`, ids)
	if err != nil {
		return meta
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var m handoffMeta
		if rows.Scan(&id, &m.requester, &m.prevName, &m.succID, &m.succCode, &m.succName, &m.doneAt, &m.abandonedAt) == nil {
			meta[id] = m
		}
	}
	return meta
}
