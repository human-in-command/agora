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

// One fact only: does the server know this session is fine? A reported
// failure sets it to no; only the server's answer to a success sets it to
// yes — a lost success stays due, and a failure that arrives while a success
// report is in flight wins over the late answer.
func TestSuccessReportedUntilTheServerAnswers(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	ok := contract.TurnResult{Key: "k"}
	gaveUp := contract.TurnResult{Key: "k", Cause: "Not Found: The requested model demo-7b does not exist (HTTP 404)", GaveUp: true}

	var w turnTroubles
	// first success since start: due
	if !w.successDue("k") {
		t.Fatal("the first success since start must be reported")
	}
	w.due("k", ok, now) // resets the failure series, but does NOT set "well"
	// the call did not reach the server: still due
	seq := w.beginSuccess("k")
	w.endSuccess("k", seq, false)
	if !w.successDue("k") {
		t.Fatal("a success the server never took must stay due")
	}
	seq = w.beginSuccess("k")
	w.endSuccess("k", seq, true) // the server answered
	if w.successDue("k") {
		t.Fatal("once the server answered, a plain success is not reported again")
	}
	// a reported failure, then a success: due again until the server answers
	if !w.due("k", gaveUp, now.Add(10*time.Hour)) {
		t.Fatal("a gave-up failure must be reported at once")
	}
	if !w.successDue("k") {
		t.Fatal("a success after a reported failure must be reported")
	}
	w.due("k", ok, now.Add(11*time.Hour))
	seq = w.beginSuccess("k")
	w.endSuccess("k", seq, false)
	if !w.successDue("k") {
		t.Fatal("still unanswered: must stay due until the server answers")
	}
	seq = w.beginSuccess("k")
	w.endSuccess("k", seq, true)
	if w.successDue("k") {
		t.Fatal("answered now: not due anymore")
	}
}

// The crossing: a failure arrives while a success report is in flight — the
// late answer must not write "well".
func TestFailureDuringInFlightSuccessWins(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	ok := contract.TurnResult{Key: "k"}
	gaveUp := contract.TurnResult{Key: "k", Cause: "Not Found: The requested model demo-7b does not exist (HTTP 404)", GaveUp: true}

	var w turnTroubles
	if !w.due("k", gaveUp, now) {
		t.Fatal("the first failure must be reported")
	}
	w.due("k", ok, now.Add(time.Minute)) // a success comes
	seqSent := w.beginSuccess("k")       // its report goes out
	// meanwhile another failure is seen and reported
	if !w.due("k", gaveUp, now.Add(2*time.Minute)) {
		t.Fatal("a new failure after a reported one must be reported again")
	}
	w.endSuccess("k", seqSent, true) // the late answer arrives
	if !w.successDue("k") {
		t.Fatal("a failure arrived while the success was in flight: the late answer must not mark the session well")
	}
	// the next success is reported again and clears it for good
	w.due("k", ok, now.Add(3*time.Minute))
	seqSent = w.beginSuccess("k")
	w.endSuccess("k", seqSent, true)
	if w.successDue("k") {
		t.Fatal("no failure since the report: the answered success must mark the session well")
	}
}
