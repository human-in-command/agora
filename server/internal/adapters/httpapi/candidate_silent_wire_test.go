package httpapi

import (
	"testing"

	"odea/server/internal/domain"
)

// The tests of this file prove that the typed candidates and silent sessions
// write the same JSON as the maps they replaced. Each former value is the map
// literal the handler built, copied as it was.

func TestCandidateSessionItemWire(t *testing.T) {
	t.Parallel()
	model, role, warning := "m1", "Lead", "Session has no active push deliverer."
	for name, c := range map[string]struct {
		item candidateSessionItem
		role any
		mod  any
		warn any
	}{
		"full": {candidateSessionItem{Model: &model, SessionRole: &role, Warning: &warning}, role, model, warning},
		"bare": {candidateSessionItem{}, nil, nil, nil},
	} {
		c.item.Ref, c.item.Handle, c.item.Name, c.item.SessionID, c.item.SessionCode = "a@m#c", "a@m", "a", 7, "c"
		c.item.setSpaces(domain.SpaceSet{Keys: []string{"work"}})
		former := map[string]any{
			"ref": "a@m#c", "handle": "a@m", "name": "a", "machine": "", "agent_type": "", "repo": "",
			"session_id": int64(7), "session_code": "c", "session_role": c.role,
			"display_name": "", "address": "", "model": c.mod, "warning": c.warn,
			"spaces": []string{"work"}, "all_spaces": false,
		}
		assertSameJSONValue(t, name, former, c.item)
	}
}

func TestCandidateAgentItemWire(t *testing.T) {
	t.Parallel()
	unavailable := "No open session and cannot be spawned on this host."
	for name, u := range map[string]*string{"available": nil, "unavailable": &unavailable} {
		item := candidateAgentItem{Ref: "a@m", Handle: "a@m", Name: "a", Machine: "m", Repo: "r", Address: "a@m", LastSeenAt: "t", Unavailable: u}
		item.setSpaces(domain.SpaceSet{AllSpaces: true})
		var un any
		if u != nil {
			un = *u
		}
		former := map[string]any{
			"ref": "a@m", "handle": "a@m", "name": "a", "machine": "m", "agent_type": "", "repo": "r",
			"session_id": nil, "address": "a@m", "last_seen_at": "t", "warning": nil, "unavailable": un,
			"spaces": []string{}, "all_spaces": true,
		}
		assertSameJSONValue(t, name, former, item)
	}
}

func TestCandidatesResponseOmitsThreadWithoutOne(t *testing.T) {
	t.Parallel()
	empty := candidatesResponse{Agents: []candidateAgentItem{}, Sessions: []candidateSessionItem{}}
	assertSameJSONValue(t, "no thread", map[string]any{"sessions": []map[string]any{}, "agents": []map[string]any{}}, empty)
	empty.ThreadID = 9
	assertSameJSONValue(t, "thread", map[string]any{"sessions": []map[string]any{}, "agents": []map[string]any{}, "thread_id": int64(9)}, empty)
}

func TestSilentSessionsResponseWire(t *testing.T) {
	t.Parallel()
	last := "2026-12-05T15:00:00Z"
	presence := "busy"
	session := silentSessionJSON{Address: "a@m#c", Code: "c", Handle: "a@m", InTurn: true, LastMessageAt: &last, Presence: &presence, Role: "", SessionID: 3, SilentMin: 40}
	session.setSpaces(domain.SpaceSet{Keys: []string{"personal"}})
	bare := silentSessionJSON{Address: "a@m#d", Code: "d", Handle: "a@m", SessionID: 4, SilentMin: 31}
	bare.setSpaces(domain.SpaceSet{})
	thread := silentThreadJSON{Sessions: []silentSessionJSON{session, bare}, Subject: "s", ThreadID: 5}
	thread.setSpaces(domain.SpaceSet{AllSpaces: true})
	former := map[string]any{
		"threshold_min": 30, "sessions": 2,
		"threads": []map[string]any{{
			"thread_id": int64(5), "subject": "s", "spaces": []string{}, "all_spaces": true,
			"sessions": []map[string]any{
				{"session_id": int64(3), "code": "c", "handle": "a@m", "address": "a@m#c", "role": "", "silent_min": 40,
					"last_message_at": any(last), "presence": any(presence), "in_turn": true, "spaces": []string{"personal"}, "all_spaces": false},
				{"session_id": int64(4), "code": "d", "handle": "a@m", "address": "a@m#d", "role": "", "silent_min": 31,
					"last_message_at": nil, "presence": nil, "in_turn": false, "spaces": []string{}, "all_spaces": false},
			},
		}},
	}
	assertSameJSONValue(t, "silent", former, silentSessionsResponse{Sessions: 2, Threads: []silentThreadJSON{thread}, ThresholdMin: 30})
}
