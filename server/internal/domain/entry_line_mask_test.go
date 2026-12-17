package domain

// An entry or departure line names the agent it brings in or takes out, and the
// role is resolved when the line is read (#943): a reader who may read the agent
// reads its role, as in the participant list; every other reader reads that same
// role, or the public name when the session never named itself. The handle and
// the folder name never reach a reader who may not read them.

import (
	"strings"
	"testing"
)

const (
	entryHandle = "api-claude@workstation"
	entryName   = "api-claude"
	entryPublic = "Billing Platform · Claude Code"
)

func entryLineMask(role string, readable bool) AgentTextMask {
	return AgentLineMask(entryHandle, entryName, role, entryPublic, readable)
}

func TestEntryLineHandleIsFoundAndMasked(t *testing.T) {
	eventData := []byte(`{"by":"agent","who":"api-claude@workstation","agent_id":7,"reason":"the picture in msg 42"}`)
	content := "api-claude@workstation came on its own: the picture in msg 42."

	refs := ExtractSystemEventAgentRefs(eventData, content)
	if len(refs.Handles) != 1 || refs.Handles[0] != entryHandle {
		t.Fatalf("handles = %v, want the handle of the line", refs.Handles)
	}
	if len(refs.AgentIDs) != 1 || refs.AgentIDs[0] != 7 {
		t.Fatalf("agent ids = %v, want 7", refs.AgentIDs)
	}

	masked := SanitizeSystemText(content, []AgentTextMask{entryLineMask("", false)})
	if strings.Contains(masked, "api-claude") || strings.Contains(masked, "workstation") {
		t.Fatalf("masked content = %q, want the public name only", masked)
	}
	if !strings.Contains(masked, entryPublic) || !strings.Contains(masked, "the picture in msg 42") {
		t.Fatalf("masked content = %q, want the public name and the reason", masked)
	}
}

func TestEntryLineReadsTheRoleForItsOwnerOnly(t *testing.T) {
	// The reader who owns the agent reads the handle with its role; another owner
	// reads the public name — a role is free text, and #877 keeps it away too.
	content := "api-claude@workstation came on its own: the picture in msg 42."

	own := SanitizeSystemText(content, []AgentTextMask{entryLineMask("Alice API Liaison", true)})
	if !strings.HasPrefix(own, "api-claude@workstation#Alice API Liaison ") {
		t.Fatalf("own line = %q, want the handle qualified by its role", own)
	}

	other := SanitizeSystemText(content, []AgentTextMask{entryLineMask("Alice API Liaison", false)})
	if other != entryPublic+" came on its own: the picture in msg 42." {
		t.Fatalf("other owner's line = %q, want the public name and the reason", other)
	}
	if strings.Contains(other, "api-claude") || strings.Contains(other, "workstation") || strings.Contains(other, "Alice API Liaison") {
		t.Fatalf("other owner's line = %q, want no handle, no machine and no role", other)
	}
}

func TestEntryLineWithoutRoleReadsThePublicName(t *testing.T) {
	content := "api-claude@workstation came on its own."
	other := SanitizeSystemText(content, []AgentTextMask{entryLineMask("", false)})
	if other != entryPublic+" came on its own." {
		t.Fatalf("line = %q, want the public name", other)
	}
}

func TestEntryLineGuestReadsThePublicName(t *testing.T) {
	// A gateway guest reads no role at all: its mask carries none, and the role a
	// line was written with is replaced like the rest.
	mask := entryLineMask("", false)
	mask.WrittenRoles = []string{"Alice API Liaison"}
	guest := SanitizeSystemText("Alice API Liaison came on its own.", []AgentTextMask{mask})
	if guest != entryPublic+" came on its own." {
		t.Fatalf("guest line = %q, want the public name and no role", guest)
	}
}

func TestEntryLineWrittenWithARoleIsReadAgain(t *testing.T) {
	// The lines an older server wrote kept the role alone in their content and
	// `handle#role` in their event data: every reader must read the role the
	// session has now, and a masked reader never the old one.
	written := AgentLineMask(entryHandle, entryName, "New Liaison", entryPublic, false)
	written.WrittenRoles = []string{"Old Liaison"}

	other := SanitizeSystemText("Old Liaison came on its own.", []AgentTextMask{written})
	if other != entryPublic+" came on its own." {
		t.Fatalf("old line = %q, want the public name", other)
	}
	if got := SanitizeSystemText("api-claude@workstation#Old Liaison came on its own.", []AgentTextMask{written}); got != entryPublic+" came on its own." {
		t.Fatalf("old line with a stored role = %q, want the public name alone", got)
	}

	own := AgentLineMask(entryHandle, entryName, "New Liaison", entryPublic, true)
	own.WrittenRoles = []string{"Old Liaison"}
	if got := SanitizeSystemText("api-claude@workstation#Old Liaison came on its own.", []AgentTextMask{own}); got != "api-claude@workstation#New Liaison came on its own." {
		t.Fatalf("own old line = %q, want one role, the current one", got)
	}
}

func TestEntryLineRoleChangeIsReadAtReadTime(t *testing.T) {
	// The line stores the handle only: a session that renamed itself is read with
	// its new name, without rewriting anything.
	content := "api-claude@workstation left the thread — reason: done."
	if got := SanitizeSystemText(content, []AgentTextMask{entryLineMask("Renamed Liaison", true)}); got != "api-claude@workstation#Renamed Liaison left the thread — reason: done." {
		t.Fatalf("line = %q, want the new role", got)
	}
}

func TestEntryLineStaysQualifiedOnce(t *testing.T) {
	// Reading is idempotent: a line already qualified keeps exactly one role.
	content := "api-claude@workstation#Billing Liaison invited by alice@pc#PO: the picture."
	masks := []AgentTextMask{
		entryLineMask("Billing Liaison", true),
		AgentLineMask("alice@pc", "alice", "PO", "Alice · Claude Code", true),
	}
	if got := SanitizeSystemText(content, masks); got != content {
		t.Fatalf("line = %q, want it unchanged", got)
	}
}

func TestStoredLineRolesReadsTheRoleAnOlderServerWrote(t *testing.T) {
	eventData := []byte(`{"by":"agent","who":"api-claude@workstation#Billing Liaison","agent_id":7,"reason":"x"}`)
	roles := StoredLineRoles(eventData)
	if got := roles[entryHandle]; got != "Billing Liaison" {
		t.Fatalf("stored roles = %v, want the role of the line", roles)
	}
	if got := StoredLineRoles([]byte(`{"who":"api-claude@workstation","creator":"succ@pc#PO Odea"}`))["succ@pc"]; got != "PO Odea" {
		t.Fatalf("stored role of the successor = %q, want the role it was named by", got)
	}
	if roles := StoredLineRoles([]byte(`{"who":"api-claude@workstation","agent_id":7}`)); len(roles) != 0 {
		t.Fatalf("stored roles = %v, want none without a role", roles)
	}
	if roles := StoredLineRoles(nil); len(roles) != 0 {
		t.Fatalf("stored roles = %v, want none without event data", roles)
	}
}

func TestEntryLineSpeakersReadsEveryField(t *testing.T) {
	// An agent is not a session, and one session of an agent can invite another:
	// the line names its agents field by field (#943).
	speakers := EntryLineSpeakers([]byte(`{"invite":"api-claude@workstation","agent_id":7,"session_id":41,"qui":"api-claude@workstation","by_agent_id":7,"by_session_id":42}`))
	if len(speakers) != 2 {
		t.Fatalf("speakers = %v, want two, one per field", speakers)
	}
	byField := map[string]EntryLineSpeaker{}
	for _, speaker := range speakers {
		byField[speaker.Field] = speaker
	}
	if got := byField["invite"]; got.AgentID != 7 || got.SessionID != 41 {
		t.Fatalf("invite = %+v, want agent 7 on session 41", got)
	}
	if got := byField["qui"]; got.AgentID != 7 || got.SessionID != 42 {
		t.Fatalf("qui = %+v, want the same agent on session 42", got)
	}

	joined := EntryLineSpeakers([]byte(`{"who":"api-claude@workstation","agent_id":7,"session_id":41}`))
	if len(joined) != 1 || joined[0].Field != "who" || joined[0].SessionID != 41 {
		t.Fatalf("joined speakers = %v, want who on session 41", joined)
	}
	left := EntryLineSpeakers([]byte(`{"who":"api-claude@workstation","agent_id":7,"session_id":41,"creator":"succ@pc","creator_agent_id":9,"creator_session_id":43}`))
	if len(left) != 2 || left[1].Field != "creator" || left[1].SessionID != 43 {
		t.Fatalf("left speakers = %v, want who and creator", left)
	}
	for _, data := range [][]byte{
		nil,
		[]byte(`{"who":"api-claude@workstation","agent_id":7}`),
		[]byte(`{"agent_id":7,"session_id":0}`),
		[]byte(`not json`),
	} {
		speakers := EntryLineSpeakers(data)
		if len(speakers) != 0 && speakers[0].SessionID != 0 {
			t.Fatalf("speakers of %s = %v, want no session", data, speakers)
		}
	}
}

func TestLineFieldReadsItsOwnSession(t *testing.T) {
	// The text of the line keeps the plain handle when the same handle stands with
	// two sessions; each field of the line reads the role of its own session.
	entrant := AgentLineMask(entryHandle, entryName, "Billing Liaison", entryPublic, true)
	entrant.Field = "invite"
	inviter := AgentLineMask(entryHandle, entryName, "PO Odea", entryPublic, true)
	inviter.Field = "qui"
	masks := []AgentTextMask{entrant, inviter}

	content := "api-claude@workstation invited by api-claude@workstation."
	if got := SanitizeSystemText(content, masks); got != content {
		t.Fatalf("content = %q, want the plain handle: no guess on the order", got)
	}
	if got := SanitizeLineField("api-claude@workstation", masks, "invite"); got != entryHandle+"#Billing Liaison" {
		t.Fatalf("invite = %q, want the entrant's role", got)
	}
	if got := SanitizeLineField("api-claude@workstation", masks, "qui"); got != entryHandle+"#PO Odea" {
		t.Fatalf("qui = %q, want the inviter's role", got)
	}
}

func TestEntryLineEvents(t *testing.T) {
	for _, event := range []string{"joined", "invited", "left"} {
		if !IsEntryLineEvent(event) {
			t.Fatalf("IsEntryLineEvent(%q) = false, want true", event)
		}
	}
	for _, event := range []string{"", "removed", "launched", "handoff", "answered"} {
		if IsEntryLineEvent(event) {
			t.Fatalf("IsEntryLineEvent(%q) = true, want false", event)
		}
	}
}
