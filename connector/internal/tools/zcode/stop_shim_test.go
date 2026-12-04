package zcode

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

type fakeZCodeStopService struct {
	unsub    bool
	resp     map[string]any
	called   int
	lastSig  string
	lastBody contract.Signal
}

func (f *fakeZCodeStopService) Send(name string, payload contract.Signal, _ time.Duration, _ bool) map[string]any {
	f.called++
	f.lastSig = name
	f.lastBody = payload
	return f.resp
}
func (f *fakeZCodeStopService) Unsubscribed(string) bool { return f.unsub }
func (f *fakeZCodeStopService) Log(string)               {}

func TestZCodeShimStopAsksRepositoryQuestionOnce(t *testing.T) {
	z := New(nil, nil, nil)
	svc := &fakeZCodeStopService{
		resp: map[string]any{
			"code":     0,
			"ask":      true,
			"question": "Does your work change what this repository does?",
		},
	}
	var out, errs bytes.Buffer
	stdin := []byte(`{"sessionId":"sess_test_end_check_001"}`)
	code := z.Run("stop", stdin, nil, svc, &out, &errs)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if svc.called != 1 || svc.lastSig != contract.SignalEndCheck || svc.lastBody.Key != "sess_test_end_check_001" {
		t.Fatalf("unexpected send: called=%d sig=%q key=%q", svc.called, svc.lastSig, svc.lastBody.Key)
	}
	var parsed map[string]any
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid JSON output %q: %v", out.String(), err)
	}
	if parsed["decision"] != "block" || parsed["reason"] != "Does your work change what this repository does?" {
		t.Fatalf("unexpected stop output: %v", parsed)
	}

	// stopHookActive must stay silent without calling the service.
	out.Reset()
	svc2 := &fakeZCodeStopService{resp: svc.resp}
	z.Run("stop", []byte(`{"sessionId":"sess_test_end_check_001","stopHookActive":true}`), nil, svc2, &out, &errs)
	if svc2.called != 0 || out.Len() != 0 {
		t.Fatalf("stopHookActive should be a no-op: called=%d out=%q", svc2.called, out.String())
	}
}
