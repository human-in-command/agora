package opencode

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"odea/connector/internal/tools/turnspine"
)

// liveMachine: every process is alive and started at "s".
type liveMachine struct{ fakeMachine }

func (liveMachine) ProcessAlive(int, string) (bool, error) { return true, nil }
func (liveMachine) ProcessStart(int) (string, error)       { return "s", nil }

// A turn whose server is not up yet is watched: the waiting messages are looked at again
// at each step until its session attaches, and the watch ends with the turn.
func TestWatchAttachFollowsTheTurnUntilItsSessionAttaches(t *testing.T) {
	t.Parallel()
	a := newTestAgent()
	a.Machine = liveMachine{}
	dir := t.TempDir()
	errs := filepath.Join(dir, "t.err")
	conv := &conversation{}
	conv.SetSpinePersisted(&persistedTurn{PID: 7, Start: "s", Errors: errs, Output: filepath.Join(dir, "t.out")})
	conv.Conversation = "ses_x"
	a.Convs["k"] = conv
	serverPath, passwordPath := turnFiles(errs)

	if p, _, _ := a.livePort("k"); p != nil {
		t.Fatal("no server yet: no port")
	}
	steps, attachedAt := 0, 0
	a.Sleep = func(time.Duration) {
		steps++
		switch steps {
		case 2: // the helper has written its server
			must(t, os.WriteFile(serverPath, []byte(`{"url":"http://127.0.0.1:5000"}`), 0o600))
			must(t, os.WriteFile(passwordPath, []byte("pw"), 0o600))
		case 3: // seen by the watch at the step after
			if p, _, _ := a.livePort("k"); p != nil {
				attachedAt = steps
			}
			must(t, os.WriteFile(turnClosedPath(serverPath), []byte("closed"), 0o600))
		}
	}
	a.watchAttach("k")
	a.watchAttach("k") // a second watch of the same conversation is not made
	a.Jobs.Wait()
	if attachedAt != 3 || steps != 3 {
		t.Fatalf("the watch should look again until the attach, then end with the turn: steps=%d attachedAt=%d", steps, attachedAt)
	}
	if len(a.attaching) != 0 {
		t.Fatal("the watch is forgotten when it ends")
	}
}

// Without a running turn nothing is watched: the queue starts a turn that carries the messages.
func TestWatchAttachWithoutATurnWatchesNothing(t *testing.T) {
	t.Parallel()
	a := newTestAgent()
	a.Machine = liveMachine{}
	a.Convs["k"] = &conversation{}
	a.watchAttach("k")
	a.Jobs.Wait()
	if len(a.attaching) != 0 {
		t.Fatal("nothing to watch")
	}
}

// The launch prompt of the run counts as landed once the session shows a user message.
func TestHasUserMessage(t *testing.T) {
	t.Parallel()
	if hasUserMessage(nil) || hasUserMessage([]sessionMessage{{Role: "assistant"}}) {
		t.Fatal("no user message: the launch prompt has not landed")
	}
	if !hasUserMessage([]sessionMessage{{Role: "user"}}) {
		t.Fatal("a user message: the launch prompt has landed")
	}
}

// launchPromptLanded: true only on a readable listing that holds a user message; an empty
// session, a refusal or a cut is "not yet".
func TestLaunchPromptLanded(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		status int
		body   string
		fail   bool
		want   bool
	}{
		{name: "user message", status: 200, body: `[{"info":{"id":"m1","role":"user"},"parts":[]}]`, want: true},
		{name: "assistant only", status: 200, body: `[{"info":{"id":"m1","role":"assistant"},"parts":[]}]`},
		{name: "empty", status: 200, body: `[]`},
		{name: "5xx", status: 503, body: `[{"info":{"id":"m1","role":"user"}}]`},
		{name: "cut", fail: true},
	}
	for _, c := range cases {
		p := &serverPort{url: "http://127.0.0.1:5000", sid: "ses_x", hc: &http.Client{Transport: fakeTransport(
			func(*http.Request) (*http.Response, error) {
				if c.fail {
					return nil, io.ErrUnexpectedEOF
				}
				return &http.Response{StatusCode: c.status, Body: io.NopCloser(strings.NewReader(c.body))}, nil
			})}}
		if got := launchPromptLanded(p); got != c.want {
			t.Fatalf("%s: got %v", c.name, got)
		}
	}
}

// recorded: only a 200 and a 404 are definite answers; anything else is unknown.
func TestRecordedKnownOnlyForADefiniteAnswer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status      int
		fail        bool
		have, known bool
	}{
		{status: 200, have: true, known: true},
		{status: 404, known: true},
		{status: 500},
		{status: 503},
		{status: 401},
		{fail: true},
	}
	for _, c := range cases {
		p := &serverPort{url: "http://127.0.0.1:5000", sid: "ses_x", hc: &http.Client{Transport: fakeTransport(
			func(*http.Request) (*http.Response, error) {
				if c.fail {
					return nil, io.ErrUnexpectedEOF
				}
				return &http.Response{StatusCode: c.status, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}}
		if have, known := p.recorded("m"); have != c.have || known != c.known {
			t.Fatalf("%+v: have=%v known=%v", c, have, known)
		}
	}
}

// A hand kept as handed (the send was never confirmed) whose message the finished turn's
// record does not show goes back to the queue: nothing is lost.
func TestUnconfirmedHandGoesBackAtTheEndOfTheTurn(t *testing.T) {
	t.Parallel()
	a := newTestAgent()
	a.Convs["k"] = &conversation{}
	q := turnspine.NewQueue[*conversation](a, "k")
	q.SetAfterFunc(func(time.Duration, func()) *time.Timer { return nil })
	a.Queues.Keep("k", q)
	a.PrepareTurn = func(string, []turnspine.Entry) (turnspine.TurnPrep[*conversation], int, bool) {
		return turnspine.TurnPrep[*conversation]{}, turnspine.TurnWaiting, false
	}
	_ = q.Deliver("hello", map[string]any{"id": "5"})
	_, hand := q.TakeInTurn(time.Hour)
	if hand == "" || q.Pending() != 0 {
		t.Fatalf("the message is handed: hand=%q pending=%d", hand, q.Pending())
	}
	a.finishSteers("k", "tk", map[string][]string{hand: {"5"}}, `{"type":"odea_entered_done"}`)
	if q.Pending() != 1 {
		t.Fatalf("the record does not show it: it is back in the queue, pending=%d", q.Pending())
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
