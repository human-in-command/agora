package opencode

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
