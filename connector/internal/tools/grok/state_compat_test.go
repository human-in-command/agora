package grok

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// oldPersisted / oldConversation mirror the on-disk conversation of the
// version in service before the turn-agent base (same JSON tags, same fields —
// the embedded turnspine.Record keeps every one of them, grok keeps session_uuid,
// conversation and tokens). The rollback proof reads a state file written
// by the NEW code with these structs: the old binary must not lose anything.
type oldPersisted struct {
	PID        int      `json:"pid,omitempty"`
	Start      string   `json:"start,omitempty"`
	Output     string   `json:"output,omitempty"`
	Errors     string   `json:"errors,omitempty"`
	PromptFile string   `json:"prompt_file,omitempty"`
	Detached   bool     `json:"detached,omitempty"`
	First      bool     `json:"first,omitempty"`
	Messages   []string `json:"messages,omitempty"`
}

type oldTokens struct {
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheRead  int64  `json:"cache_read"`
	CacheWrite int64  `json:"cache_write"`
	Requests   int64  `json:"requests"`
	Turns      int64  `json:"turns"`
	Context    int64  `json:"context,omitempty"`
	ContextAt  string `json:"context_at,omitempty"`
}

type oldConversation struct {
	Key           string        `json:"key"`
	Job           string        `json:"job"`
	SessionUUID   string        `json:"session_uuid,omitempty"`
	Conversation  string        `json:"conversation,omitempty"`
	Folder        string        `json:"folder"`
	Repository    string        `json:"repository,omitempty"`
	Role          string        `json:"role,omitempty"`
	SID           int64         `json:"session_id,omitempty"`
	Code          string        `json:"code,omitempty"`
	Terminated    bool          `json:"terminated,omitempty"`
	Model         string        `json:"model,omitempty"`
	TurnModel     string        `json:"turn_model,omitempty"`
	TurnSince     string        `json:"turn_since,omitempty"`
	TurnEnd       string        `json:"turn_end,omitempty"`
	Tokens        *oldTokens    `json:"tokens,omitempty"`
	Persisted     *oldPersisted `json:"persisted_turn,omitempty"`
	ToAcknowledge []string      `json:"to_acknowledge,omitempty"`
}

// TestOldStateFileReadContinuedAndRollbackSafe: a state file written by the
// version in service (testdata/state_grok_agent_old.json) is read by the new
// adapter, continued (its fields land where the old code put them, its
// persisted acknowledgements drive the queue), written back with the same
// content — and a file written by the NEW code, read by the OLD binary's
// structs, loses nothing (rollback safe: the new fields are unknown to it and
// ignored, every old field is present with the same tag).
func TestOldStateFileReadContinuedAndRollbackSafe(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "state_grok_agent_old.json"))
	if err != nil {
		t.Fatal(err)
	}

	// The new adapter reads the old file and continues the conversation.
	dir := t.TempDir()
	a := newTestAgent()
	a.FileState = filepath.Join(dir, "grok.json")
	if err := os.WriteFile(a.FileState, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Load()
	c := a.Convs["grok-1766000000-1"]
	if c == nil {
		t.Fatal("the old state file was not read")
	}
	if c.SpineSID() != 42 || c.SpineCode() != "ab12" ||
		c.Model != "grok-build" || c.TurnModel != "grok-build" ||
		c.SessionUUID != "11111111-2222-4333-8444-555555555555" ||
		c.Conversation != "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee" ||
		c.SpineFolder() != "/repo" || c.SpineRepository() != "demo" ||
		c.SpineRole() != "worker" || c.SpineTurnSince() != "2026-12-17T10:00:00.000000Z" ||
		c.TurnEnd != "2026-12-17T10:05:00.000000Z" {
		t.Fatalf("fields did not land where the old code put them: %+v", c.Record)
	}
	if c.Tokens == nil || c.Tokens.Input != 100 || c.Tokens.Turns != 1 || c.Tokens.Context != 11205 {
		t.Fatalf("tokens: %+v", c.Tokens)
	}
	ev := c.SpinePersisted()
	if ev == nil || ev.PID != 4242 || ev.Output == "" || !ev.Detached || ev.First || len(ev.Messages) != 1 || ev.Messages[0] != "17" {
		t.Fatalf("persisted turn: %+v", ev)
	}
	// the old prompt_file is read back too: the file is deleted with the turn's
	// outputs, never left on disk
	if ev.PromptFile != "/state/grok-tours/grok-1766000000-1.prompt" {
		t.Fatalf("prompt_file = %q, want the old one", ev.PromptFile)
	}
	// the persisted acknowledgements are where the old code left them
	if got := c.SpineAcks(); len(got) != 1 || got[0] != "18" {
		t.Fatalf("to_acknowledge = %v, want [18]", got)
	}

	// written back: every field the old version knows keeps its value
	a.Persist()
	written, err := os.ReadFile(a.FileState)
	if err != nil {
		t.Fatal(err)
	}
	var oldAfter []oldConversation
	if err := json.Unmarshal(written, &oldAfter); err != nil {
		t.Fatalf("the new file does not read with the old structs: %v", err)
	}
	var oldBefore []oldConversation
	if err := json.Unmarshal(raw, &oldBefore); err != nil {
		t.Fatal(err)
	}
	if len(oldAfter) != 1 || len(oldBefore) != 1 {
		t.Fatalf("len %d / %d", len(oldAfter), len(oldBefore))
	}
	want, got := oldBefore[0], oldAfter[0]
	if got.Key != want.Key || got.Job != want.Job || got.SessionUUID != want.SessionUUID ||
		got.Conversation != want.Conversation ||
		got.Folder != want.Folder || got.Repository != want.Repository || got.Role != want.Role ||
		got.SID != want.SID || got.Code != want.Code || got.Terminated != want.Terminated ||
		got.Model != want.Model || got.TurnModel != want.TurnModel ||
		got.TurnSince != want.TurnSince || got.TurnEnd != want.TurnEnd ||
		got.ToAcknowledge == nil || len(got.ToAcknowledge) != 1 || got.ToAcknowledge[0] != "18" {
		t.Fatalf("rollback lost conversation fields:\nold: %+v\nnew: %+v", want, got)
	}
	if (got.Tokens == nil) != (want.Tokens == nil) || (got.Tokens != nil && *got.Tokens != *want.Tokens) {
		t.Fatalf("tokens: old %+v new %+v", want.Tokens, got.Tokens)
	}
	if (got.Persisted == nil) != (want.Persisted == nil) || (got.Persisted != nil &&
		(got.Persisted.PID != want.Persisted.PID || got.Persisted.Start != want.Persisted.Start ||
			got.Persisted.Output != want.Persisted.Output || got.Persisted.Errors != want.Persisted.Errors ||
			got.Persisted.PromptFile != want.Persisted.PromptFile ||
			got.Persisted.Detached != want.Persisted.Detached || got.Persisted.First != want.Persisted.First ||
			len(got.Persisted.Messages) != len(want.Persisted.Messages))) {
		t.Fatalf("persisted turn: old %+v new %+v", want.Persisted, got.Persisted)
	}

	// continued: the persisted acknowledgement drives the queue as before
	d, err := a.OpenDelivery(&contract.LocalSession{Tool: Tool, Key: c.SpineKey()}, contract.Signal{SessionID: 42, WithSessionID: true})
	if err != nil {
		t.Fatalf("OpenDelivery on the continued conversation: %v", err)
	}
	if got := d.(interface{ Entered() []string }).Entered(); len(got) != 1 || got[0] != "18" {
		t.Fatalf("resumed acks = %v, want [18]", got)
	}

	// sanity: the spine's Record round-trips the same file through its own tags
	var recs []turnspine.Record
	if err := json.Unmarshal(raw, &recs); err != nil || len(recs) != 1 || recs[0].Key != want.Key {
		t.Fatalf("the spine's Record does not read the old file: %v %+v", err, recs)
	}
}
