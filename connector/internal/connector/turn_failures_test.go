package connector

import (
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

func TestFailedTurnsAreReportedOncePerSeries(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	crash := contract.TurnResult{Key: "k", Cause: "exit status 1"}
	signIn := contract.TurnResult{Key: "k", Cause: "Authentication required"}
	first := contract.TurnResult{Key: "k", First: true, Cause: "exit status 1"}
	ok := contract.TurnResult{Key: "k"}

	count := func(results ...contract.TurnResult) int {
		var w turnTroubles
		n := 0
		for i, r := range results {
			if w.due("k", r, now.Add(time.Duration(i)*time.Hour)) {
				n++
			}
		}
		return n
	}
	for name, x := range map[string]struct{ got, want int }{
		"two crashes":                 {count(crash, crash), 0},
		"a success in between":        {count(crash, crash, ok, crash, crash), 0},
		"many crashes":                {count(crash, crash, crash, crash, crash), 1},
		"sign-in, at once, then once": {count(signIn, signIn, crash), 1},
		"a second series":             {count(signIn, signIn, ok, signIn), 2},
		"a first turn, then wake-ups": {count(first, crash, crash, crash), 1},
	} {
		if x.got != x.want {
			t.Errorf("%s: reported %d times, want %d", name, x.got, x.want)
		}
	}

	var worked turnTroubles
	if !worked.due("k", first, now) {
		t.Fatal("a failed first turn must be reported at once")
	}
	worked.wait("k")
	for i, want := range []bool{false, true, false} {
		if got := worked.due("k", crash, now.Add(time.Second)); got != want {
			t.Fatalf("wake-up %d after a first turn that had worked: reported %v, want %v", i+1, got, want)
		}
	}

	var w turnTroubles
	if !w.due("k", contract.TurnResult{Key: "k", Cause: "exit status 1", GaveUp: true}, now) {
		t.Fatal("no attempt will follow: it must be reported at once")
	}
	w = turnTroubles{}
	if !w.due("k", signIn, now) {
		t.Fatal("a sign-in failure must be reported at once")
	}
	w.unsent("k")
	if w.due("k", signIn, now.Add(time.Second)) {
		t.Fatal("a report Odea did not take must wait before it is sent again")
	}
	if !w.due("k", signIn, now.Add(2*time.Minute)) {
		t.Fatal("a report Odea did not take must be sent again")
	}
}

func TestActionDetailInTheLog(t *testing.T) {
	failed := pyjson.O("status", "failed", "detail", "claude --bg (code 1) : the blue notebook")
	if got := journalDetail(failed); strings.Contains(got, "notebook") || !strings.Contains(got, "code 1") {
		t.Errorf("failed: %q", got)
	}
	refused := pyjson.O("status", "rejected", "detail", "missing session_key")
	if got := journalDetail(refused); got != "missing session_key" {
		t.Errorf("rejected: %q", got)
	}
}

// A success is reported the first time a session succeeds since the connector
// started, then only after a reported failure — and the session is marked
// only once the server answered, so a lost success is sent again.
func TestSuccessReportedUntilTheServerAnswers(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	ok := contract.TurnResult{Key: "k"}
	gaveUp := contract.TurnResult{Key: "k", Cause: "Not Found: The requested model demo-7b does not exist (HTTP 404)", GaveUp: true}

	var w turnTroubles
	// first success since start: due
	if !w.successDue("k") {
		t.Fatal("the first success since start must be reported")
	}
	w.due("k", ok, now) // resets the failure series, but does NOT mark
	// the call did not reach the server (no markSuccess): still due
	if !w.successDue("k") {
		t.Fatal("a success the server never took must stay due")
	}
	w.markSuccess("k") // the server answered
	if w.successDue("k") {
		t.Fatal("once marked, a plain success is not reported again")
	}
	// a reported failure, then a success: due again, marked after the answer
	if !w.due("k", gaveUp, now.Add(10*time.Hour)) {
		t.Fatal("a gave-up failure must be reported at once")
	}
	if !w.successDue("k") {
		t.Fatal("a success after a reported failure must be reported")
	}
	w.due("k", ok, now.Add(11*time.Hour))
	if !w.successDue("k") {
		t.Fatal("still unmarked: must stay due until the server answers")
	}
	w.markSuccess("k")
	if w.successDue("k") {
		t.Fatal("marked now: not due anymore")
	}
}
