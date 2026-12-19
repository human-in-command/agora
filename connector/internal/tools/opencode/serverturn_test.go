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
	args := strings.Join(serveArgs(5000), " ")
	if !strings.Contains(args, "--print-logs") || !strings.Contains(args, "--log-level ERROR") || !strings.Contains(args, "127.0.0.1") {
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
	if !strings.HasPrefix(handIDPrefix, "msg") {
		t.Fatal("the server asks for an id that starts with msg")
	}
}

const listing = `[
 {"info":{"id":"msg_a","role":"user"},"parts":[{"type":"text","text":"first"}]},
 {"info":{"id":"msg_b","role":"assistant","parentID":"msg_a"},"parts":[]},
 {"info":{"id":"msg_odea_9-1","role":"user"},"parts":[{"type":"text","text":"[odea-hand:9-1 msgs:77]\n\nhello"}]},
 {"info":{"id":"msg_odea_9-2","role":"user"},"parts":[{"type":"text","text":"[odea-hand:9-2 msgs:78]\n\nlater"}]},
 {"info":{"id":"msg_c","role":"assistant","parentID":"msg_odea_9-1"},"parts":[]}]`

// A message is entered once the model answered it, not when the server recorded it.
func TestEnteredNeedsAnAnswer(t *testing.T) {
	t.Parallel()
	msgs, err := parseMessages([]byte(listing))
	if err != nil || len(msgs) != 5 {
		t.Fatalf("%v %v", msgs, err)
	}
	ids, hands := idsOf(answeredUsers(msgs)), handsOf(answeredUsers(msgs))
	if !ids["77"] || ids["78"] || !hands["9-1"] || hands["9-2"] {
		t.Fatalf("ids %v hands %v", ids, hands)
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
	if !port.EnteredHands()["9-1"] || port.EnteredHands()["9-2"] || !port.EnteredIDs()["77"] {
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
	if !strings.Contains(string(body), `"messageID":"msg_odea_9-1"`) {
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
