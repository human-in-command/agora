package opencode

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The password of the turn never reaches what Odea reads, even cut across two writes
// or at the end of a stream without a newline.
func TestSecretMaskerHidesThePassword(t *testing.T) {
	t.Parallel()
	const pw = "0123456789abcdef0123456789abcdef"
	var out bytes.Buffer
	w := maskedWriter(&out, pw)
	_, _ = w.Write([]byte(`{"output":"OPENCODE_SERVER_PASSWORD=` + pw[:10]))
	_, _ = w.Write([]byte(pw[10:] + `"}` + "\n" + `tail ` + pw))
	_ = w.Close()
	got := out.String()
	if strings.Contains(got, pw) || strings.Count(got, maskedSecret) != 2 {
		t.Fatalf("%q", got)
	}
	if !strings.HasPrefix(got, `{"output":"OPENCODE_SERVER_PASSWORD=[hidden]"}`+"\n") {
		t.Fatalf("%q", got)
	}
}

func TestSecretMaskerPassesWithoutSecret(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	w := maskedWriter(&out, "")
	_, _ = w.Write([]byte("abc"))
	if out.String() != "abc" {
		t.Fatal(out.String())
	}
}

// A message posted after a step read the session but before its assistant was created has
// an id below that assistant's, yet the step did not see it: not entered.
func TestEnteredNeedsTheStepToHaveSeenIt(t *testing.T) {
	t.Parallel()
	msgs := []sessionMessage{
		{ID: "msg_01", Role: "user", Text: "[odea-hand:1-1 msgs:1]"},
		{ID: "msg_02", Role: "user", Text: "[odea-hand:1-2 msgs:2]"}, // posted after the step read
		{ID: "msg_03", Role: "assistant", ParentID: "msg_01", Done: true},
	}
	h := handsOf(answeredUsers(msgs))
	if !h["1-1"] || h["1-2"] {
		t.Fatalf("%v", h)
	}
}

// Only what this turn handed is waited for: old unanswered messages and assistants
// before the first hand do not hold the end of the turn.
func TestSettledIgnoresOlderMessages(t *testing.T) {
	t.Parallel()
	msgs := []sessionMessage{
		{ID: "msg_01", Role: "user", Text: "old, never answered"},
		{ID: "msg_02", Role: "assistant", ParentID: "msg_01"}, // no completed time
		{ID: "msg_03", Role: "user", Text: "[odea-hand:1-1 msgs:1]"},
		{ID: "msg_04", Role: "assistant", ParentID: "msg_03", Done: true},
	}
	if !settled(msgs) {
		t.Fatal("only this turn's messages count")
	}
	if !settled(msgs[:2]) {
		t.Fatal("no hand handed: nothing to wait for")
	}
}

// A send in flight is seen by the closing helper; a closed turn takes no send.
func TestSendGuard(t *testing.T) {
	t.Parallel()
	errs := t.TempDir() + "/t.err"
	serverPath, _ := turnFiles(errs)
	end, ok := beginSend(errs, "msg_a")
	if !ok || !sendsInFlight(serverPath, time.Now()) {
		t.Fatal("a send in flight must be seen")
	}
	end()
	if sendsInFlight(serverPath, time.Now()) {
		t.Fatal("the send ended")
	}
	_, _ = beginSend(errs, "msg_b")
	if sendsInFlight(serverPath, time.Now().Add(time.Minute)) {
		t.Fatal("the file of a dead connector is not waited for")
	}
	if err := writeFileAtomic(turnClosedPath(serverPath), []byte("closed")); err != nil {
		t.Fatal(err)
	}
	if _, ok := beginSend(errs, "msg_c"); ok {
		t.Fatal("a closed turn takes no send")
	}
}

// What the helper relays lands in three places Odea reads — the output file, the error
// file and the server's log (itself written to the error file): none holds the password.
func TestRelayedFilesHoldNoPassword(t *testing.T) {
	t.Parallel()
	const pw = "feedfacefeedfacefeedfacefeedface"
	dir := t.TempDir()
	open := func(name string) *os.File {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	outF, errF := open("t.out"), open("t.err")
	stdout, stderr := maskedWriter(outF, pw), maskedWriter(errF, pw)
	serverLog := maskedWriter(errF, pw)
	_, _ = stdout.Write([]byte(`{"type":"tool_use","output":"OPENCODE_SERVER_PASSWORD=` + pw + `"}` + "\n"))
	_, _ = stderr.Write([]byte("env: " + pw + "\n"))
	_, _ = serverLog.Write([]byte("ERROR quota " + pw + "\n"))
	for _, c := range []interface{ Close() error }{stdout, stderr, serverLog, outF, errF} {
		_ = c.Close()
	}
	for _, name := range []string{"t.out", "t.err"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || strings.Contains(string(b), pw) || !strings.Contains(string(b), maskedSecret) {
			t.Fatalf("%s: %q %v", name, b, err)
		}
	}
}

func TestRemoveSendMarkers(t *testing.T) {
	t.Parallel()
	errs := t.TempDir() + "/t.err"
	serverPath, _ := turnFiles(errs)
	_, _ = beginSend(errs, "msg_a")
	removeSendMarkers(serverPath)
	if sendsInFlight(serverPath, time.Now()) {
		t.Fatal("markers of a finished turn are removed")
	}
}

// No message posted: no trace, the helper reads nothing. A send leaves its trace
// (in flight, then done) and the markers go with the turn.
func TestSendLeavesATrace(t *testing.T) {
	t.Parallel()
	errs := t.TempDir() + "/t.err"
	serverPath, _ := turnFiles(errs)
	if anySend(serverPath) {
		t.Fatal("no message posted: no trace")
	}
	end, _ := beginSend(errs, "msg_a")
	if !anySend(serverPath) {
		t.Fatal("a send in flight is a trace")
	}
	end()
	if !anySend(serverPath) || sendsInFlight(serverPath, time.Now()) {
		t.Fatal("the send is over, its trace stays")
	}
	removeSendMarkers(serverPath)
	if anySend(serverPath) {
		t.Fatal("the markers go with the turn")
	}
}

// The final reading is bounded.
func TestFinalReadingIsBounded(t *testing.T) {
	t.Parallel()
	hc := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("limit") != strconv.Itoa(finalLimit) {
			t.Errorf("unbounded reading: %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("[]"))}, nil
	})}
	if _, err := fetchMessages(hc, "http://127.0.0.1:1", "pw", "ses", finalLimit); err != nil {
		t.Fatal(err)
	}
}
