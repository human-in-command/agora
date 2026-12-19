package opencode

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRelayWrapAndPaths(t *testing.T) {
	t.Parallel()
	argv := relayWrap("/odea", []string{"/bin/opencode", "run", "--format", "json", "hello"})
	if !isServerLaunch(argv) {
		t.Fatalf("not a helper command: %v", argv)
	}
	filled := fillServerPaths(argv, "/t/turn.err", "/t/turn.out")
	joined := strings.Join(filled, " ")
	for _, want := range []string{"/t/turn.server", "/t/turn.password", "/t/turn.out"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("%s missing from %v", want, filled)
		}
	}
	if strings.Contains(joined, "{") {
		t.Fatalf("a placeholder is left: %v", filled)
	}
	// the password is never an argument
	if strings.Contains(joined, "assword=") {
		t.Fatalf("password in the command: %v", filled)
	}
	o, run, err := readHelperArgs(filled[2:])
	if err != nil || o.bin != "/bin/opencode" || o.serverFile != "/t/turn.server" || run[0] != "run" || run[len(run)-1] != "hello" {
		t.Fatalf("%+v %v %v", o, run, err)
	}
	if _, _, err := readHelperArgs([]string{"--bin", "x"}); err == nil {
		t.Fatal("a command without run must be refused")
	}
}

func TestAttachArgs(t *testing.T) {
	t.Parallel()
	got := attachArgs([]string{"run", "--format", "json", "hi"}, "http://127.0.0.1:5000")
	if strings.Join(got, " ") != "run --attach http://127.0.0.1:5000 --format json hi" {
		t.Fatalf("%v", got)
	}
}

// The model calls are the server's: its log goes where the quota refusals are read from.
func TestServerLogsReachTheErrorOutput(t *testing.T) {
	t.Parallel()
	args := strings.Join(serveArgs(), " ")
	if !strings.Contains(args, "--print-logs") || !strings.Contains(args, "--log-level ERROR") || !strings.Contains(args, "127.0.0.1") ||
		!strings.Contains(args, "--port 0") {
		t.Fatalf("%s", args)
	}
	line := `level=ERROR message="stream error" error.error="usage limit reached for the month"`
	if _, v := refusalLine(line); v == 0 {
		t.Fatal("a refusal line of the server's log must be read")
	}
}

func TestPromptBody(t *testing.T) {
	t.Parallel()
	var b map[string]any
	if err := json.Unmarshal(promptBody("msg_odea_1-2", "hi", "openrouter/x/y", "high"), &b); err != nil {
		t.Fatal(err)
	}
	m, _ := b["model"].(map[string]any)
	if b["messageID"] != "msg_odea_1-2" || m["providerID"] != "openrouter" || m["modelID"] != "x/y" || b["variant"] != "high" {
		t.Fatalf("%v", b)
	}
}

const listing = `[
 {"info":{"id":"msg_01","role":"user"},"parts":[{"type":"text","text":"first"}]},
 {"info":{"id":"msg_02","role":"assistant","parentID":"msg_01","time":{"completed":5}},"parts":[]},
 {"info":{"id":"msg_03","role":"user"},"parts":[{"type":"text","text":"[odea-hand:9-1 msgs:77]\n\nhello"}]},
 {"info":{"id":"msg_04","role":"assistant","parentID":"msg_03","time":{"completed":9}},"parts":[]},
 {"info":{"id":"msg_05","role":"user"},"parts":[{"type":"text","text":"[odea-hand:9-2 msgs:78]\n\nlater"}]}]`

// A message is entered once a step of the model started after it — an assistant message
// created after it (the assistant's parent is the LAST user message, not each one) — not
// when the server recorded it.
func TestEnteredNeedsAStepAfterIt(t *testing.T) {
	t.Parallel()
	msgs, err := parseMessages([]byte(listing))
	if err != nil || len(msgs) != 5 {
		t.Fatalf("%v %v", msgs, err)
	}
	ids, hands := idsOf(answeredUsers(msgs)), handsOf(answeredUsers(msgs))
	if !ids["77"] || ids["78"] || !hands["9-1"] || hands["9-2"] {
		t.Fatalf("ids %v hands %v", ids, hands)
	}
	if settled(msgs) {
		t.Fatal("a message without a step after it is not settled")
	}
	msgs = append(msgs, sessionMessage{ID: "msg_06", Role: "assistant", ParentID: "msg_05", Done: true})
	if !settled(msgs) {
		t.Fatalf("everything answered and complete: %+v", msgs)
	}
	msgs[len(msgs)-1].Done = false
	if settled(msgs) {
		t.Fatal("an answer under way is not settled")
	}
}

// Two messages posted in one step share one answer.
func TestTwoMessagesOneAnswer(t *testing.T) {
	t.Parallel()
	msgs := []sessionMessage{
		{ID: "msg_01", Role: "user", Text: "[odea-hand:1-1 msgs:1]"},
		{ID: "msg_02", Role: "user", Text: "[odea-hand:1-2 msgs:2]"},
		{ID: "msg_03", Role: "assistant", ParentID: "msg_02", Done: true},
	}
	if h := handsOf(answeredUsers(msgs)); !h["1-1"] || !h["1-2"] {
		t.Fatalf("both entered: %v", h)
	}
}

func TestMessageIDIsChronologicalAndStable(t *testing.T) {
	t.Parallel()
	a, b := messageIDFor("1766100000000000000-1"), messageIDFor("1766100005000000000-2")
	if len(a) != 30 || !strings.HasPrefix(a, "msg_") || a >= b {
		t.Fatalf("%s %s", a, b)
	}
	if messageIDFor("1766100000000000000-1") != a {
		t.Fatal("the same hand is the same message")
	}
}

// What the helper writes at the end of the run is read back when the server is gone.
func TestAnsweredSurvivesTheServer(t *testing.T) {
	t.Parallel()
	msgs, _ := parseMessages([]byte(listing))
	out := stepLine + strings.Join(enteredLines("ses_x", msgs), "\n") + "\n"
	if ParseOutput(out).Steps != 1 {
		t.Fatal("the extra lines must not disturb the events")
	}
	port := &outputPort{output: out}
	if port.Complete() {
		t.Fatal("without the closing line the record is not complete")
	}
	port = &outputPort{output: out + `{"type":"odea_entered_done"}` + "\n"}
	if !port.Complete() || !port.EnteredHands()["9-1"] || port.EnteredHands()["9-2"] || !port.EnteredIDs()["77"] {
		t.Fatalf("%v %v", port.EnteredHands(), port.EnteredIDs())
	}
}

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSendPostsToPromptAsync(t *testing.T) {
	t.Parallel()
	var got *http.Request
	var body []byte
	p := &serverPort{url: "http://127.0.0.1:5000", pw: "secret", sid: "ses_x", model: "a/b",
		hc: &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			got = r
			body, _ = io.ReadAll(r.Body)
			return &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}}
	if !p.Send("9-1", "hello") {
		t.Fatal("204 is a success")
	}
	user, pw, _ := got.BasicAuth()
	if got.Method != "POST" || got.URL.Path != "/session/ses_x/prompt_async" || user != "opencode" || pw != "secret" {
		t.Fatalf("%s %s %s", got.Method, got.URL, user)
	}
	if !strings.Contains(string(body), `"messageID":"`+messageIDFor("9-1")+`"`) {
		t.Fatalf("%s", body)
	}
	fail := &serverPort{url: "http://127.0.0.1:5000", sid: "ses_x", hc: &http.Client{Transport: fakeTransport(
		func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}}
	if fail.Send("9-2", "x") {
		t.Fatal("a refusal of the server is not a hand")
	}
}

// A cut or a timeout leaves the answer unknown: the hand stays handed (the record of the
// turn decides at its end), never given back to be sent again under another hand.
func TestSendWithAnUnknownAnswerStaysHanded(t *testing.T) {
	t.Parallel()
	cut := &serverPort{url: "http://127.0.0.1:5000", sid: "ses_x", hc: &http.Client{Transport: fakeTransport(
		func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF })}}
	if !cut.Send("9-3", "x") {
		t.Fatal("an unknown answer is not a refusal: the hand stays handed")
	}
}

func TestLaunchHookFillsFilesAndKeepsThePasswordOutOfTheCommand(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	errs := filepath.Join(dir, "t.err")
	_, passwordPath := turnFiles(errs)
	if _, err := os.Stat(passwordPath); err == nil {
		t.Fatal("no stale password")
	}
	argv := relayWrap("/odea", []string{"/bin/opencode", "run", "x"})
	for _, a := range fillServerPaths(argv, errs, filepath.Join(dir, "t.out")) {
		if strings.Contains(a, "OPENCODE_SERVER_PASSWORD") {
			t.Fatal("password in an argument")
		}
	}
}

func TestServerFilesAreRemovedWithTheTurn(t *testing.T) {
	t.Parallel()
	errs := filepath.Join(t.TempDir(), "t.err")
	serverPath, passwordPath := turnFiles(errs)
	for _, p := range []string{serverPath, passwordPath} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removeServerFiles(errs)
	for _, p := range []string{serverPath, passwordPath} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s left behind", p)
		}
	}
	removeServerFiles("") // nothing to do, nothing to break
}

// A send whose answer is unknown is looked for by its id before it counts as failed.
func TestUncertainSendIsVerified(t *testing.T) {
	t.Parallel()
	calls := 0
	p := &serverPort{url: "http://127.0.0.1:5000", pw: "x", sid: "ses_x",
		hc: &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method == "POST" {
				return nil, io.ErrUnexpectedEOF // timed out after the server had it
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})}}
	if !p.Send("9-1", "hello") || calls != 2 {
		t.Fatalf("the message is on the server: sent=%v calls=%d", p.Send("9-1", "hello"), calls)
	}
	missing := &serverPort{url: "http://127.0.0.1:5000", pw: "x", sid: "ses_x",
		hc: &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == "POST" {
				return nil, io.ErrUnexpectedEOF
			}
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}}
	if missing.Send("9-2", "x") {
		t.Fatal("a message the server does not have is not sent")
	}
}

// A closed turn takes no message.
func TestClosedTurnTakesNothing(t *testing.T) {
	t.Parallel()
	errs := filepath.Join(t.TempDir(), "t.err")
	serverPath, _ := turnFiles(errs)
	if turnIsClosed(errs) {
		t.Fatal("open")
	}
	if err := os.WriteFile(turnClosedPath(serverPath), []byte("closed"), 0o600); err != nil {
		t.Fatal(err)
	}
	posted := false
	p := &serverPort{url: "http://127.0.0.1:5000", pw: "x", sid: "ses_x", errs: errs,
		hc: &http.Client{Transport: fakeTransport(func(*http.Request) (*http.Response, error) {
			posted = true
			return &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}}
	if p.Send("9-1", "x") || posted {
		t.Fatal("nothing is posted to a closed turn")
	}
}

// The server that answers must know this turn's password and refuse a request without it.
func TestOwnServerNeedsThePassword(t *testing.T) {
	t.Parallel()
	hc := func(open bool) *http.Client {
		return &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			_, pw, ok := r.BasicAuth()
			switch {
			case ok && pw == "secret":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
			case open:
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
	}
	if !ownServer(hc(false), "http://127.0.0.1:5000", "secret") {
		t.Fatal("our server")
	}
	if ownServer(hc(true), "http://127.0.0.1:5000", "secret") {
		t.Fatal("a server that answers without a password is not ours")
	}
	if ownServer(hc(false), "http://127.0.0.1:5000", "other") {
		t.Fatal("a wrong password is refused")
	}
}

// A book dropped at the end of a turn is not made again by a late hand of that turn.
func TestBookIsNotRecreatedAfterTheTurnEnded(t *testing.T) {
	t.Parallel()
	a := &Agent{}
	if a.bookFor("t1", nil, "k") == nil {
		t.Fatal("a live turn has a book")
	}
	a.dropBook("t1")
	if a.bookFor("t1", nil, "k") != nil || len(a.books) != 0 {
		t.Fatal("the book of an ended turn came back")
	}
	if a.bookFor("t2", nil, "k") == nil {
		t.Fatal("another turn is not concerned")
	}
}
