package zcode

// ZCode's welcome hook shim never returns 0 bytes by accident — an input without a
// session says so in one line, the deliberately silent outputs stay so — and its
// output always fits within MaxHookOutput, as valid JSON.

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// serviceJournal: an unavailable contract.ShimService, which keeps its log.
type serviceJournal struct{ lines *[]string }

func (serviceJournal) Send(string, contract.Signal, time.Duration, bool) map[string]any { return nil }
func (serviceJournal) Unsubscribed(string) bool                                         { return false }
func (s serviceJournal) Log(l string)                                                   { *s.lines = append(*s.lines, l) }

func contextOf(t *testing.T, output string) string {
	t.Helper()
	var o map[string]string
	if err := json.Unmarshal([]byte(output), &o); err != nil {
		t.Fatalf("JSON invalide (%v) : %.200q", err, output)
	}
	return o["additionalContext"]
}

func TestCutAtHookCeiling(t *testing.T) {
	var l []string
	for len(strings.Join(l, "\n")) < 40000 {
		l = append(l, "ligne de fiche — accents é à ç, guillemets \"x\" "+strings.Repeat("x", 60))
	}
	var w bytes.Buffer
	sayContext(&w, l)
	if w.Len() > MaxHookOutput {
		t.Fatalf("%d octets > %d", w.Len(), MaxHookOutput)
	}
	c := contextOf(t, w.String())
	if !strings.HasSuffix(c, "\n"+CutLine) || !strings.HasPrefix(c, l[0]+"\n") {
		t.Errorf("coupe : …%q", c[len(c)-120:])
	}
	// Negative proof: under the ceiling, nothing moves.
	w.Reset()
	sayContext(&w, l[:3])
	if c := contextOf(t, w.String()); c != strings.Join(l[:3], "\n") {
		t.Errorf("sous le plafond : %q", c)
	}
}

func TestInputWithoutSessionOneLine(t *testing.T) {
	var j []string
	var w, e bytes.Buffer
	code := welcomeShim(map[string]any{}, map[string]string{}, false, serviceJournal{&j}, &w, &e, &simulatedMachine{})
	c := contextOf(t, strings.TrimSpace(w.String()))
	if code != 0 || !strings.Contains(c, "provided no session") || strings.Count(c, "\n") != 0 {
		t.Errorf("code %d, contexte %q", code, c)
	}
	if len(j) != 1 || !strings.Contains(j[0], "missing session_id") {
		t.Errorf("journal : %v", j)
	}
}

func TestSilentSubagent(t *testing.T) {
	var j []string
	var w, e bytes.Buffer
	welcomeShim(map[string]any{"session_id": "sess_subagent_42"}, map[string]string{}, false,
		serviceJournal{&j}, &w, &e, &simulatedMachine{})
	if w.Len() != 0 {
		t.Errorf("un sous-agent ne reçoit rien : %q", w.String())
	}
	if len(j) != 1 || !strings.Contains(j[0], "subagent") {
		t.Errorf("journal : %v", j)
	}
	// AGORA_OFF=1: silent too.
	w.Reset()
	welcomeShim(map[string]any{"session_id": "sess_x"}, map[string]string{"AGORA_OFF": "1"}, false,
		serviceJournal{&j}, &w, &e, &simulatedMachine{})
	if w.Len() != 0 {
		t.Errorf("AGORA_OFF : %q", w.String())
	}
}
