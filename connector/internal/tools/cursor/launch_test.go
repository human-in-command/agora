package cursor

// cursor-agent spawned by the connector — the session declared BEFORE its first
// turn under a provisional key (the job), the turn started with its Odea
// identity, Cursor's session_id attached afterwards (turn result, or the CLI's
// sessionStart), the resume and the end.

import (
	"agora/connector/internal/tools/turnspine"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rests: the delivery has no resume turn in flight any more. The end-of-turn
// log line goes out before the turn's defers (eraseTurn persists the state
// through a temporary file): without this wait, the TempDir cleanup and that write
// cross.
func rests(q *turnspine.Queue[*conversation]) bool { return !q.InProgress() }

// cliSessionStart: the input of the sessionStart hook that cursor-agent
// 2026.10.01 fires in -p.
const cliSessionStart = `{"conversation_id":"` + agentKey + `","generation_id":"g","model":"auto",` +
	`"hook_event_name":"sessionStart","cursor_version":"2026.10.01-e373342","workspace_roots":["/home/emma/ws"]}`

func trialIDE(t *testing.T, folder string) (*IDE, *fakeService) {
	i := NewIDE(&fakeMachine{name: "linux"}, nil, nil)
	i.mailboxes = filepath.Join(t.TempDir(), "boites")
	i.attachments = folder
	return i, &fakeService{}
}

func TestCLISessionStartWithoutJobIgnored(t *testing.T) {
	d := t.TempDir()
	for name, env := range map[string][]string{
		"sans job":      {"CURSOR_INVOKED_AS=cursor-agent"},
		"job illisible": {"CURSOR_INVOKED_AS=cursor-agent", "ODEA_CURSOR_JOB=../../x"},
	} {
		i, svc := trialIDE(t, d)
		var output, errs strings.Builder
		i.Run("demarrer", []byte(cliSessionStart), env, svc, &output, &errs)
		if len(svc.commands) != 0 || !strings.Contains(strings.Join(svc.journal, "\n"), "hook ignored") {
			t.Fatalf("%s : %q %q", name, svc.commands, svc.journal)
		}
	}
	if l, _ := os.ReadDir(d); len(l) != 0 {
		t.Fatalf("rien de noté : %v", l)
	}
}

func TestNoteAttachmentFirstOneWins(t *testing.T) {
	d := filepath.Join(t.TempDir(), "l")
	if ok, err := noteAttachment(d, "cursor-1-1", agentKey); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := noteAttachment(d, "cursor-1-1", "ffffffff-aaaa-4bbb-8ccc-0123456789ab"); ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := readAttachment(d, "cursor-1-1"); got != agentKey {
		t.Fatalf("%q", got)
	}
	for _, x := range [][2]string{{"../x", agentKey}, {"cursor-1-2", "../../etc"}} {
		if ok, err := noteAttachment(d, x[0], x[1]); ok || err == nil {
			t.Fatalf("%q accepté", x)
		}
	}
}

func TestExitCode(t *testing.T) {
	if got := turnspine.ExitCode(nil); got != "code 0" {
		t.Fatal(got)
	}
	if got := turnspine.ExitCode(errors.New("signal: killed")); got != "signal: killed" {
		t.Fatal(got)
	}
}
