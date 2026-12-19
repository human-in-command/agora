package opencode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

// finishFixture: a helper whose output holds a session, with `sent` traces; the fake server
// lists the last `limit` of `listing` and counts its calls.
func finishFixture(t *testing.T, sent string, listing []map[string]any) (helperOptions, *int, string) {
	t.Helper()
	dir := t.TempDir()
	o := helperOptions{serverFile: dir + "/t.server", out: dir + "/t.out", quiet: time.Nanosecond}
	if err := os.WriteFile(o.out, []byte(stepLine), 0o600); err != nil {
		t.Fatal(err)
	}
	if sent != "" {
		if err := os.WriteFile(dir+"/t.sent."+sent, []byte("1"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	o.hc = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		part := listing
		if n > 0 && n < len(part) {
			part = part[len(part)-n:]
		}
		b, _ := json.Marshal(part)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})}
	return o, &calls, dir
}

func longSession(n int) []map[string]any {
	var l []map[string]any
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("msg_%05d", i)
		switch {
		case i == 10:
			l = append(l, map[string]any{"info": map[string]any{"id": id, "role": "user"},
				"parts": []map[string]string{{"type": "text", "text": "[odea-hand:9-1 msgs:77]\n\nhello"}}})
		default:
			l = append(l, map[string]any{"info": map[string]any{"id": id, "role": "assistant", "parentID": "msg_00010",
				"time": map[string]any{"completed": 1}}, "parts": []any{}})
		}
	}
	return l
}

// A message handed far back (beyond the last 200) is still read and entered.
func TestFinishReadsBackToTheFirstHandedMessage(t *testing.T) {
	t.Parallel()
	o, calls, _ := finishFixture(t, "msg_00010", longSession(450))
	finishServer(o, "http://127.0.0.1:1", "pw", false, nil)
	b, _ := os.ReadFile(o.out)
	if !strings.Contains(string(b), `"odea_entered"`) || !strings.Contains(string(b), `[odea-hand:9-1 msgs:77]`) ||
		!strings.Contains(string(b), `odea_entered_done`) || *calls != 2 {
		t.Fatalf("calls %d: %s", *calls, b)
	}
}

// Past the cap the reading fails at once with the sentinel (no retry of a deterministic
// failure): no record, never "not seen".
func TestFinishNeverTreatsTruncationAsNotSeen(t *testing.T) {
	t.Parallel()
	o, calls, _ := finishFixture(t, "msg_00001", longSession(5000))
	finishServer(o, "http://127.0.0.1:1", "pw", false, nil)
	b, _ := os.ReadFile(o.out)
	if strings.Contains(string(b), `odea_entered_done`) || *calls != 3 {
		t.Fatalf("calls %d (200, 800, 3200 once): %s", *calls, b)
	}
	if _, err := fetchSince(o.hc, "http://127.0.0.1:1", "pw", "ses", "msg_00001"); !errors.Is(err, errTruncated) {
		t.Fatalf("%v", err)
	}
}

// The window stops as soon as its oldest message is the floor (or older).
func TestFetchSinceStopsAtTheFloor(t *testing.T) {
	t.Parallel()
	o, calls, _ := finishFixture(t, "", longSession(450))
	// 450 messages: the 200 last start at msg_00250 — exactly the floor.
	if msgs, err := fetchSince(o.hc, "http://127.0.0.1:1", "pw", "ses", "msg_00250"); err != nil || len(msgs) != 200 || *calls != 1 {
		t.Fatalf("%d %v calls %d", len(msgs), err, *calls)
	}
	if msgs, err := fetchSince(o.hc, "http://127.0.0.1:1", "pw", "ses", "msg_00249"); err != nil || len(msgs) != 450 || *calls != 3 {
		t.Fatalf("%d %v calls %d", len(msgs), err, *calls)
	}
}

func TestFirstSentTakesTheSmallestWellNamed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, n := range []string{"t.sent.msg_0005", "t.sending.msg_0003", "t.sent.msg_0009", "t.sent.", "t.sent.junk"} {
		if err := os.WriteFile(dir+"/"+n, []byte("1"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := firstSent(dir + "/t.server"); got != "msg_0003" {
		t.Fatal(got)
	}
	if firstSent(t.TempDir()+"/t.server") != "" {
		t.Fatal("no trace: no floor")
	}
}

// A launch clears what a dead turn of the same files left.
func TestLaunchClearsStaleTraces(t *testing.T) {
	t.Parallel()
	errs := t.TempDir() + "/t.err"
	serverPath, _ := turnFiles(errs)
	for _, p := range []string{serverPath, turnClosedPath(serverPath), sentPath(errs, "msg_a"), sendingPath(errs, "msg_b")} {
		if err := os.WriteFile(p, []byte("1"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	clearTurnTraces(serverPath)
	if anySend(serverPath) || turnIsClosed(errs) {
		t.Fatal("stale traces remain")
	}
	if _, err := os.Stat(serverPath); err == nil {
		t.Fatal("stale server file remains")
	}
}

// Nothing posted: no pause (the pause given is an hour), no reading, the record complete.
func TestFinishWithoutSendNeitherPausesNorReads(t *testing.T) {
	t.Parallel()
	o, calls, _ := finishFixture(t, "", longSession(50))
	o.quiet = time.Hour
	finishServer(o, "http://127.0.0.1:1", "pw", false, nil)
	b, _ := os.ReadFile(o.out)
	if *calls != 0 || !strings.Contains(string(b), `odea_entered_done`) {
		t.Fatalf("calls %d: %s", *calls, b)
	}
}
