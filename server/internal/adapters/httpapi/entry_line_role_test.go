package httpapi

// What an entry or departure line reads for its reader (#943): the role of the
// session the line speaks of, for the reader who may read the agent, and the
// public name for every other. The name is resolved here, when the line is read,
// never stored. An agent is not a session: a line that names no session reads no
// role at all.
//
// Pure: the agent identities and the session roles are handed to the pass, no
// database is involved.

import (
	"encoding/json"
	"strings"
	"testing"

	"agora/server/internal/domain"
)

const (
	lineHandle = "api-claude@workstation"
	linePublic = "Billing Platform · Claude Code"
	lineRole   = "Billing Liaison"
	lineSess   = int64(41)
)

func lineIdent(ownerUserID int64) agentIdentityRow {
	return agentIdentityRow{
		AgentID:     7,
		Handle:      lineHandle,
		Name:        "api-claude",
		Machine:     "workstation",
		AgentType:   "claude-code",
		PublicName:  linePublic,
		OwnerUserID: ownerUserID,
	}
}

// sessionRows builds what the pass reads: the role of each session by its id.
func sessionRows(roles map[int64]string) map[int64]sessionRuntimeRow {
	out := make(map[int64]sessionRuntimeRow, len(roles))
	for id, role := range roles {
		out[id] = sessionRuntimeRow{role: role}
	}
	return out
}

func readLine(t *testing.T, m domain.Message, viewerUserID int64, roles map[int64]string, idents ...agentIdentityRow) (string, map[string]any) {
	t.Helper()
	agentsMap := make(map[int64]agentIdentityRow, len(idents))
	for _, ident := range idents {
		agentsMap[ident.AgentID] = ident
	}
	masks := masksForSystemMessage(m, nil, viewerUserID, agentsMap, sessionRows(roles))
	content := domain.SanitizeSystemText(m.Content, masks)
	var eventData map[string]any
	if len(m.EventData) > 0 {
		if err := json.Unmarshal(m.EventData, &eventData); err != nil {
			t.Fatalf("event data %s: %v", m.EventData, err)
		}
		eventData = sanitizeSystemEventDataWithMasks(eventData, masks)
	}
	return content, eventData
}

func lineMessage(t *testing.T, event string, evMap map[string]any, content string) domain.Message {
	t.Helper()
	raw, err := json.Marshal(evMap)
	if err != nil {
		t.Fatalf("marshal event data: %v", err)
	}
	return domain.Message{
		ID:        11,
		Kind:      domain.MessageKindSystem,
		Event:     event,
		Content:   content,
		EventData: raw,
	}
}

func joinedLine(t *testing.T, sessionID int64) domain.Message {
	evMap := map[string]any{"by": "agent", "who": lineHandle, "agent_id": 7, "reason": "the picture in msg 42"}
	if sessionID > 0 {
		evMap["session_id"] = sessionID
	}
	return lineMessage(t, "joined", evMap, lineHandle+" came on its own: the picture in msg 42.")
}

func TestEntryLineReadsTheRoleOfTheSession(t *testing.T) {
	m := joinedLine(t, lineSess)
	roles := map[int64]string{lineSess: lineRole}

	own, ownData := readLine(t, m, 42, roles, lineIdent(42))
	if want := lineHandle + "#" + lineRole + " came on its own: the picture in msg 42."; own != want {
		t.Fatalf("own line = %q, want %q", own, want)
	}
	if got := ownData["who"]; got != lineHandle+"#"+lineRole {
		t.Fatalf("own event who = %v, want the handle qualified by its role", got)
	}

	other, otherData := readLine(t, m, 99, roles, lineIdent(42))
	if want := linePublic + " came on its own: the picture in msg 42."; other != want {
		t.Fatalf("other owner's line = %q, want %q", other, want)
	}
	if got := otherData["who"]; got != linePublic {
		t.Fatalf("other owner's event who = %v, want the public name", got)
	}
	if strings.Contains(other, "api-claude") || strings.Contains(other, "workstation") || strings.Contains(other, lineRole) {
		t.Fatalf("other owner's line = %q, want no handle, no machine and no role", other)
	}
	if got := otherData["reason"]; got != "the picture in msg 42" {
		t.Fatalf("reason = %v, want it untouched", got)
	}
}

func TestEntryLineOfOneAgentWithTwoSessions(t *testing.T) {
	// An agent is not a session: each line reads the role of the session it names,
	// never the latest one of the agent.
	roles := map[int64]string{41: "Billing Liaison", 42: "Dev — #912"}

	first, _ := readLine(t, joinedLine(t, 41), 42, roles, lineIdent(42))
	if want := lineHandle + "#Billing Liaison came on its own: the picture in msg 42."; first != want {
		t.Fatalf("line of session 41 = %q, want %q", first, want)
	}
	second, _ := readLine(t, joinedLine(t, 42), 42, roles, lineIdent(42))
	if want := lineHandle + "#Dev — #912 came on its own: the picture in msg 42."; second != want {
		t.Fatalf("line of session 42 = %q, want %q", second, want)
	}
}

func TestEntryLineWithoutASessionKeepsThePlainHandle(t *testing.T) {
	// A line that names no session (an older one) reads no role: less, but never
	// the role of another session of the agent.
	roles := map[int64]string{lineSess: lineRole}
	own, _ := readLine(t, joinedLine(t, 0), 42, roles, lineIdent(42))
	if want := lineHandle + " came on its own: the picture in msg 42."; own != want {
		t.Fatalf("own line = %q, want the plain handle", own)
	}
	other, _ := readLine(t, joinedLine(t, 0), 99, roles, lineIdent(42))
	if want := linePublic + " came on its own: the picture in msg 42."; other != want {
		t.Fatalf("other owner's line = %q, want the public name", other)
	}
}

func TestEntryLineOfASessionRenamedSince(t *testing.T) {
	// The role is read from the session at read time: a session that renamed
	// itself is read with its new name, and the old one is replaced.
	raw := map[string]any{"by": "agent", "who": lineHandle + "#Old Liaison", "agent_id": 7, "session_id": lineSess}
	m := lineMessage(t, "joined", raw, "Old Liaison came on its own.")
	roles := map[int64]string{lineSess: "New Liaison"}

	// The line kept the role alone, no handle: its owner reads the role the
	// session has now, and nothing is invented.
	own, ownData := readLine(t, m, 42, roles, lineIdent(42))
	if want := "New Liaison came on its own."; own != want {
		t.Fatalf("own line = %q, want %q", own, want)
	}
	if got := ownData["who"]; got != lineHandle+"#New Liaison" {
		t.Fatalf("event who = %v, want the current role", got)
	}

	other, _ := readLine(t, m, 99, roles, lineIdent(42))
	if want := linePublic + " came on its own."; other != want {
		t.Fatalf("other owner's line = %q, want the public name", other)
	}
}

func TestEntryLineOfASessionEndedSince(t *testing.T) {
	// A session that ended still gives its role to the line it wrote: ending does
	// not rename anything.
	raw := map[string]any{"who": lineHandle, "agent_id": 7, "session_id": lineSess, "reason": "done"}
	m := lineMessage(t, "left", raw, lineHandle+" left the thread — reason: done.")
	own, _ := readLine(t, m, 42, map[int64]string{lineSess: lineRole}, lineIdent(42))
	if want := lineHandle + "#" + lineRole + " left the thread — reason: done."; own != want {
		t.Fatalf("own line = %q, want %q", own, want)
	}
	other, otherData := readLine(t, m, 99, map[int64]string{lineSess: lineRole}, lineIdent(42))
	if want := linePublic + " left the thread — reason: done."; other != want {
		t.Fatalf("other owner's line = %q, want %q", other, want)
	}
	if got := otherData["who"]; got != linePublic {
		t.Fatalf("event who = %v, want the public name", got)
	}
}

func TestInviteLineNamesBothSides(t *testing.T) {
	// The line of an arrival by invitation names two agents, each with the session
	// it speaks of: the one that came in and the one that brought it in.
	const (
		inviteeSess = int64(51)
		inviterSess = int64(52)
	)
	raw := map[string]any{
		"invite":        lineHandle + "#Billing Liaison",
		"agent_id":      7,
		"session_id":    inviteeSess,
		"qui":           "alice@pc",
		"by_agent_id":   8,
		"by_session_id": inviterSess,
		"reason":        "the picture in msg 42",
	}
	m := lineMessage(t, "invited", raw, lineHandle+"#Billing Liaison invited by alice@pc: the picture in msg 42.")
	roles := map[int64]string{inviteeSess: lineRole, inviterSess: "PO Odea"}
	inviter := agentIdentityRow{
		AgentID:     8,
		Handle:      "alice@pc",
		Name:        "alice",
		Machine:     "pc",
		AgentType:   "claude-code",
		PublicName:  "Alice · Claude Code",
		OwnerUserID: 42,
	}

	own, ownData := readLine(t, m, 42, roles, lineIdent(42), inviter)
	if want := lineHandle + "#" + lineRole + " invited by alice@pc#PO Odea: the picture in msg 42."; own != want {
		t.Fatalf("own line = %q, want %q", own, want)
	}
	if got := ownData["qui"]; got != "alice@pc#PO Odea" {
		t.Fatalf("own event qui = %v, want the inviter qualified by its role", got)
	}

	other, otherData := readLine(t, m, 99, roles, lineIdent(42), inviter)
	if want := linePublic + " invited by Alice · Claude Code: the picture in msg 42."; other != want {
		t.Fatalf("other owner's line = %q, want %q", other, want)
	}
	if got := otherData["invite"]; got != linePublic {
		t.Fatalf("other owner's event invite = %v, want the public name", got)
	}
	if got := otherData["qui"]; got != "Alice · Claude Code" {
		t.Fatalf("other owner's event qui = %v, want the inviter's public name", got)
	}
}

func TestOneAgentInvitingItselfReadsEachFieldFromItsOwnSession(t *testing.T) {
	// The same agent, two sessions: one invites the other. Each field reads the
	// role of its own session, and the text of the line — where the same handle
	// stands twice — keeps the plain handle rather than guess the order (#943).
	const (
		entrantSess = int64(61)
		inviterSess = int64(62)
	)
	raw := map[string]any{
		"invite":        lineHandle,
		"agent_id":      7,
		"session_id":    entrantSess,
		"qui":           lineHandle,
		"by_agent_id":   7,
		"by_session_id": inviterSess,
	}
	content := lineHandle + " invited by " + lineHandle + "."
	m := lineMessage(t, "invited", raw, content)
	roles := map[int64]string{entrantSess: "PO & Dev Odea", inviterSess: "PO Odea"}

	own, ownData := readLine(t, m, 42, roles, lineIdent(42))
	if got := ownData["invite"]; got != lineHandle+"#PO & Dev Odea" {
		t.Fatalf("own invite = %v, want the entrant's role", got)
	}
	if got := ownData["qui"]; got != lineHandle+"#PO Odea" {
		t.Fatalf("own qui = %v, want the inviter's role", got)
	}
	if own != content {
		t.Fatalf("own line = %q, want the plain handle: no guess on the order", own)
	}
	if strings.Contains(own, "invited by "+lineHandle+"#") {
		t.Fatalf("own line = %q, want no role attributed to the wrong side", own)
	}

	other, otherData := readLine(t, m, 99, roles, lineIdent(42))
	if got := otherData["invite"]; got != linePublic {
		t.Fatalf("other owner's invite = %v, want the public name", got)
	}
	if got := otherData["qui"]; got != linePublic {
		t.Fatalf("other owner's qui = %v, want the public name", got)
	}
	if want := linePublic + " invited by " + linePublic + "."; other != want {
		t.Fatalf("other owner's line = %q, want %q", other, want)
	}
	if strings.Contains(other, "PO") {
		t.Fatalf("other owner's line = %q, want no role at all", other)
	}
}

func TestOtherLinesReusingInvitedKeepTheirWords(t *testing.T) {
	// A handoff or a quota line also uses the `invited` event: it names no session,
	// so it keeps the words it was written with, for its owner.
	raw := map[string]any{"event": "invited", "invited": lineHandle + "#Old Liaison", "active": 3}
	m := lineMessage(t, "invited", raw, "Sessions suspended: "+lineHandle+"#Old Liaison waits for a seat.")
	roles := map[int64]string{lineSess: "Billing Liaison"}

	own, _ := readLine(t, m, 42, roles, lineIdent(42))
	if own != m.Content {
		t.Fatalf("own line = %q, want the words it was written with: %q", own, m.Content)
	}
}

func TestOtherSystemLinesKeepTheirPublicName(t *testing.T) {
	// Only the entry and departure lines resolve a role: the other lines of a
	// thread keep the words they were written with.
	raw := map[string]any{"agent_id": 7, "session_id": lineSess}
	m := lineMessage(t, "removed", raw, lineHandle+" was removed from the thread.")
	content, data := readLine(t, m, 99, map[int64]string{lineSess: lineRole}, lineIdent(42))
	if want := linePublic + " was removed from the thread."; content != want {
		t.Fatalf("line = %q, want %q", content, want)
	}
	if got := data["agent_id"]; got != float64(7) {
		t.Fatalf("agent_id = %v, want it untouched", got)
	}
	if strings.Contains(content, lineRole) {
		t.Fatalf("line = %q, want no role outside an entry line", content)
	}
}
