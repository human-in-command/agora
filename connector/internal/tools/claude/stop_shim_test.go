package claude

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

type fakeStopService struct {
	unsub    bool
	resp     map[string]any
	called   int
	lastSig  string
	lastBody contract.Signal
}

func (f *fakeStopService) Send(name string, payload contract.Signal, _ time.Duration, _ bool) map[string]any {
	f.called++
	f.lastSig = name
	f.lastBody = payload
	return f.resp
}
func (f *fakeStopService) Unsubscribed(string) bool { return f.unsub }
func (f *fakeStopService) Log(string)               {}

func TestClaudeShimStopBlocksOnceWhenMerged(t *testing.T) {
	c := New(nil, nil, nil)
	svc := &fakeStopService{
		resp: map[string]any{
			"code":     0,
			"ask":      true,
			"question": "Does your work change what this repository does?",
		},
	}
	var out, errs bytes.Buffer
	stdin := []byte(`{"session_id":"abc-123","hook_event_name":"Stop"}`)
	code := c.Run("stop", stdin, nil, svc, &out, &errs)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if svc.called != 1 || svc.lastSig != contract.SignalEndCheck || svc.lastBody.Key != "abc-123" {
		t.Fatalf("unexpected send: called=%d sig=%q key=%q", svc.called, svc.lastSig, svc.lastBody.Key)
	}
	var parsed map[string]any
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid JSON output %q: %v", out.String(), err)
	}
	if parsed["decision"] != "block" || parsed["reason"] != "Does your work change what this repository does?" {
		t.Fatalf("unexpected stop output: %v", parsed)
	}

	// stop_hook_active, subagent, AGORA_OFF=1, and unsubscribed must all be silent no-ops.
	for name, tc := range map[string]struct {
		stdin string
		env   []string
		unsub bool
	}{
		"stop_hook_active": {`{"session_id":"abc-123","stop_hook_active":true}`, nil, false},
		"subagent":         {`{"session_id":"abc-123","agent_id":"sub-1"}`, nil, false},
		"agora_off":        {`{"session_id":"abc-123"}`, []string{"AGORA_OFF=1"}, false},
		"unsubscribed":     {`{"session_id":"abc-123"}`, nil, true},
	} {
		out.Reset()
		s := &fakeStopService{unsub: tc.unsub, resp: svc.resp}
		c.Run("stop", []byte(tc.stdin), tc.env, s, &out, &errs)
		if s.called != 0 || out.Len() != 0 {
			t.Errorf("%s: expected silent no-op, got called=%d out=%q", name, s.called, out.String())
		}
	}
}
