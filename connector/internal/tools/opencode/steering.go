package opencode

// The Agent's side of mid-turn delivery for a turn behind its server (serverturn.go):
// the launch of the helper, the hands handed to the turn through the server, how a
// message is known to have entered, and the end of the turn. The shared mechanics
// (handed, seen, given back, persisted) are turnspine/steerflow.go; this file is the
// transport.

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"odea/connector/internal/tools/turnspine"
)

const (
	steerConfirmWait = 30 * time.Minute
	steerPollStep    = 2 * time.Second
	endedMax         = 512 // turn keys remembered as over
	pollLimit        = 10  // messages read at a new step: the last ones only
)

var steerSpec = turnspine.SteerSpec{
	Header:      turnspine.BatchHeader,
	Text:        turnspine.SteerText,
	MarkerID:    turnspine.MarkerIDRe,
	ConfirmWait: steerConfirmWait,
}

// serverTurns: whether turns go behind a server — wherever the helper runs, on the
// measured CLI (1.x); elsewhere a turn is `opencode run` alone, as it always was.
func (a *Agent) serverTurns(modern bool) bool { return a.serve && !modern && a.Goos != "windows" }

// withServer: the command of a turn wrapped in the helper (when turns go behind a server).
func (a *Agent) withServer(argv []string, modern bool) []string {
	if !a.serverTurns(modern) || len(argv) == 0 {
		return argv
	}
	self, err := os.Executable()
	if err != nil || self == "" {
		return argv
	}
	return relayWrap(self, argv)
}

// launchTurnFile: the LaunchFile hook of the shared base. The command of the helper
// gets its files and a password of the turn (written 0600 for a restarted connector,
// given to the helper through its environment); any other command runs on files.
func (a *Agent) launchTurnFile(argv []string, folder string, env []string, output, errs string) (turnspine.Turn, error) {
	if !isServerLaunch(argv) {
		return turnspine.StartOnFiles(argv, folder, env, output, errs)
	}
	serverPath, passwordPath := turnFiles(errs)
	clearTurnTraces(serverPath)
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	pw := hex.EncodeToString(raw)
	if err := os.WriteFile(passwordPath, []byte(pw), 0o600); err != nil {
		return nil, err
	}
	env = append(append([]string(nil), env...), passwordEnv+"="+pw)
	t, err := turnspine.StartOnFiles(fillServerPaths(argv, errs, output), folder, env, output, errs)
	if err != nil {
		_ = os.Remove(passwordPath)
	}
	return t, err
}

// -- the hands of the turns in flight --------------------------------------------------------

func (a *Agent) bookFor(key string, steered map[string][]string, convKey string) *turnspine.HandBook {
	a.smu.Lock()
	defer a.smu.Unlock()
	if a.books == nil {
		a.books = map[string]*turnspine.HandBook{}
	}
	if a.ended[key] {
		return nil // the turn is over: its book is gone for good
	}
	b := a.books[key]
	if b == nil {
		b = turnspine.NewHandBook()
		b.Restore(convKey, steered)
		a.books[key] = b
	}
	return b
}

func (a *Agent) dropBook(key string) {
	a.smu.Lock()
	delete(a.books, key)
	delete(a.polling, key)
	if a.ended == nil || len(a.ended) >= endedMax {
		a.ended = map[string]bool{} // bounded: a turn this old takes no late hand anyway
	}
	a.ended[key] = true
	a.smu.Unlock()
}

// serverPort: turnspine.SteerPort over a turn's server.
type serverPort struct {
	hc      *http.Client
	url     string
	pw      string
	sid     string
	model   string
	variant string
	errs    string
	// out: the turn's output file, read when the server is gone.
	out string
	// reads: the step-driven reading of this turn's server (nil: every call reads).
	reads *stepRead
}

// messageIDFor (pure): the id of the message of a hand, in the form of the server's own
// (`msg_` + 12 hex digits of time + 14 characters): it sorts in the order of time, as the
// loop of OpenCode needs, and the same hand always gives the same id (a retry is the same
// message). The time is that of the hand (its first number, in nanoseconds).
func messageIDFor(hand string) string {
	nanos, _, _ := strings.Cut(hand, "-")
	n, err := strconv.ParseInt(nanos, 10, 64)
	if err != nil || n <= 0 {
		n = time.Now().UnixNano()
	}
	sum := sha256.Sum256([]byte(hand))
	return fmt.Sprintf("msg_%012x%s", (n/1e6*0x1000)&0xffffffffffff, hex.EncodeToString(sum[:])[:14])
}

func (p *serverPort) messageID(hand string) string { return messageIDFor(hand) }

// promptBody (pure): the body of `prompt_async` — the message id, the text, and the model and
// reasoning level of the conversation (without them the server would pick its own default).
func promptBody(messageID, text, model, variant string) []byte {
	body := map[string]any{
		"messageID": messageID,
		"parts":     []map[string]string{{"type": "text", "text": text}},
	}
	if prov, id, ok := strings.Cut(model, "/"); ok && prov != "" && id != "" {
		body["model"] = map[string]string{"providerID": prov, "modelID": id}
	}
	if variant != "" {
		body["variant"] = variant
	}
	b, _ := json.Marshal(body)
	return b
}

// Send: `POST /session/{id}/prompt_async` — 204, the turn sees the message after the
// tool in flight. The message id is derived from the hand: the same hand is never a new message.
func (p *serverPort) Send(hand, text string) bool {
	end, ok := beginSend(p.errs, p.messageID(hand))
	if !ok {
		return false // the run is over: the message waits for the next turn
	}
	defer end()
	b := promptBody(p.messageID(hand), text, p.model, p.variant)
	req, err := http.NewRequest(http.MethodPost, p.url+"/session/"+p.sid+"/prompt_async", bytes.NewReader(b))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(serverUser, p.pw)
	resp, err := p.hc.Do(req)
	if err != nil {
		// The answer is unknown (a timeout, a cut): the server may have the message. It is
		// asked for it by its id. Only a definite "no" gives the hand back to the queue; when
		// the check is unanswered too (a busy server), the hand stays handed and the turn's
		// record decides at its end: giving it back now would send the same messages again
		// under another hand.
		have, known := p.recorded(p.messageID(hand))
		return have || !known
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK
}

// recorded: `GET /session/{id}/message/{messageID}` — whether the server has this message.
// known is true only for a definite answer (200: it has it; 404: it has not); any other
// status (a 5xx of a busy server, a 401) or a transport error tells nothing.
func (p *serverPort) recorded(id string) (have, known bool) {
	req, err := http.NewRequest(http.MethodGet, p.url+"/session/"+p.sid+"/message/"+id, nil)
	if err != nil {
		return false, false
	}
	req.SetBasicAuth(serverUser, p.pw)
	resp, err := p.hc.Do(req)
	if err != nil {
		return false, false
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return true, true
	case http.StatusNotFound:
		return false, true
	}
	return false, false
}

// turnIsClosed: the helper wrote that the run is over.
func turnIsClosed(errs string) bool {
	if errs == "" {
		return false
	}
	serverPath, _ := turnFiles(errs)
	_, err := os.Stat(turnClosedPath(serverPath))
	return err == nil
}

// answered: the user messages the model answered, read from the server while it is up,
// else from what the helper wrote to the turn's output at the end of the run.
func (p *serverPort) answered() []sessionMessage {
	if p.url != "" {
		fetch := func() ([]sessionMessage, error) { return fetchMessages(p.hc, p.url, p.pw, p.sid, pollLimit) }
		if p.reads == nil {
			if msgs, err := fetch(); err == nil {
				return answeredUsers(msgs)
			}
		} else if msgs, ok := p.reads.read(p.out, fetch); ok {
			return answeredUsers(msgs)
		}
	}
	return answeredInOutput(p.out)
}

func (p *serverPort) EnteredIDs() map[string]bool   { return idsOf(p.answered()) }
func (p *serverPort) EnteredHands() map[string]bool { return handsOf(p.answered()) }

func idsOf(msgs []sessionMessage) map[string]bool {
	out := map[string]bool{}
	for _, m := range msgs {
		for _, h := range turnspine.MarkersIn(m.Text) {
			for _, id := range h.IDs {
				out[id] = true
			}
		}
	}
	return out
}

func handsOf(msgs []sessionMessage) map[string]bool {
	out := map[string]bool{}
	for _, m := range msgs {
		for _, h := range turnspine.MarkersIn(m.Text) {
			out[h.Hand] = true
		}
	}
	return out
}

// answeredInOutput: the `odea_entered` lines of a turn's output.
func answeredInOutput(path string) []sessionMessage {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return answeredFromOutput(string(b))
}

// answeredFromOutput (pure): the user messages the helper wrote down at the end of the run.
func answeredFromOutput(output string) []sessionMessage {
	var out []sessionMessage
	for _, l := range strings.Split(output, "\n") {
		if !strings.Contains(l, `"odea_entered"`) {
			continue
		}
		var e event
		if json.Unmarshal([]byte(l), &e) == nil && e.Type == "odea_entered" && e.Part.Text != "" {
			out = append(out, sessionMessage{Role: "user", Text: e.Part.Text})
		}
	}
	return out
}

// livePort: the port of the turn in flight of this conversation; nil when it takes no
// message now (no turn, no server, no session yet).
func (a *Agent) livePort(key string) (*serverPort, *persistedTurn, *conversation) {
	a.Mu.Lock()
	c := a.Convs[key]
	if c == nil || c.SpineTerminated() {
		a.Mu.Unlock()
		return nil, nil, nil
	}
	ev := c.SpinePersisted()
	sid, model, variant := c.Conversation, c.Model, c.Variant
	a.Mu.Unlock()
	if ev == nil || ev.Errors == "" || !a.alive(ev.PID, ev.Start) || turnIsClosed(ev.Errors) {
		return nil, nil, nil
	}
	url, pw, ok := readServer(ev.Errors)
	if !ok {
		return nil, nil, nil
	}
	if sid == "" {
		b, _ := os.ReadFile(ev.Output)
		sid = ParseOutput(string(b)).Session
	}
	if sid == "" {
		return nil, nil, nil
	}
	return &serverPort{hc: &http.Client{Timeout: 5 * time.Second}, url: url, pw: pw, sid: sid, model: model, variant: variant, errs: ev.Errors, out: ev.Output, reads: a.readsFor(key, ev.Errors)}, ev, c
}

// SteerWaiting: turnspine.MidTurnSteerer. The waiting messages are handed to the turn's
// server (it shows them to the turn after the tool in flight); they count as received once
// a step started after them.
func (a *Agent) SteerWaiting(key string) bool {
	p, ev, _ := a.livePort(key)
	if p == nil {
		a.watchAttach(key)
		return false
	}
	tk := turnKey(ev)
	a.Mu.Lock()
	steered := ev.Steered
	a.Mu.Unlock()
	book := a.bookFor(tk, steered, key)
	if book == nil {
		return false
	}
	if !turnspine.SteerWaiting(&a.Core, key, p, book, steerSpec) {
		return false
	}
	a.startPolling(tk, key, book)
	return true
}

// turnInFlight: a turn of this conversation runs (its process is alive, its end not
// written) — whether or not its server and session are known yet.
func (a *Agent) turnInFlight(key string) bool {
	a.Mu.Lock()
	c := a.Convs[key]
	if c == nil || c.SpineTerminated() {
		a.Mu.Unlock()
		return false
	}
	ev := c.SpinePersisted()
	a.Mu.Unlock()
	return ev != nil && ev.Errors != "" && a.alive(ev.PID, ev.Start) && !turnIsClosed(ev.Errors)
}

// watchAttach: a message waits while a turn runs but its session is not attached yet (the
// cold start of the server). Nothing else would hand it over before the end of the turn:
// the turn is watched until its session attaches, then the waiting messages are handed once.
func (a *Agent) watchAttach(key string) {
	if !a.turnInFlight(key) {
		return // no turn: the queue starts one that carries the messages itself
	}
	a.smu.Lock()
	if a.attaching == nil {
		a.attaching = map[string]bool{}
	}
	if a.attaching[key] {
		a.smu.Unlock()
		return
	}
	a.attaching[key] = true
	a.smu.Unlock()
	a.SpineInBackground(func() {
		defer func() {
			a.smu.Lock()
			delete(a.attaching, key)
			a.smu.Unlock()
		}()
		for a.turnInFlight(key) {
			if p, _, _ := a.livePort(key); p != nil && launchPromptLanded(p) && a.SteerWaiting(key) {
				return
			}
			a.waitSteer()
		}
	})
}

// launchPromptLanded: the session shows a user message, so the run's own launch prompt
// is in. A session id exists as soon as the run creates the session, before that prompt
// is posted: a message handed in between races the launch prompt on the same session.
// A read that fails is "not yet": the watch looks again at the next step.
func launchPromptLanded(p *serverPort) bool {
	msgs, err := fetchMessages(p.hc, p.url, p.pw, p.sid, pollLimit)
	return err == nil && hasUserMessage(msgs)
}

// hasUserMessage (pure): at least one message of the user.
func hasUserMessage(msgs []sessionMessage) bool {
	for _, m := range msgs {
		if m.Role == "user" {
			return true
		}
	}
	return false
}

// startPolling: while hands wait to be seen, the server is asked now and then.
func (a *Agent) startPolling(tk, key string, book *turnspine.HandBook) {
	a.smu.Lock()
	if a.polling == nil {
		a.polling = map[string]bool{}
	}
	if a.polling[tk] {
		a.smu.Unlock()
		return
	}
	a.polling[tk] = true
	a.smu.Unlock()
	// idle: the book is empty and the flag cleared in one step under smu, so a hand added
	// meanwhile either shows in the book here or finds the flag cleared and starts a poll.
	idle := func() bool {
		a.smu.Lock()
		defer a.smu.Unlock()
		if len(book.IDs()) > 0 {
			return false
		}
		delete(a.polling, tk)
		return true
	}
	a.SpineInBackground(func() {
		for {
			p, _, _ := a.livePort(key)
			if p == nil {
				a.smu.Lock()
				delete(a.polling, tk)
				a.smu.Unlock()
				return // the turn is over: its end settles the hands
			}
			if idle() {
				return
			}
			for hand := range p.EnteredHands() {
				turnspine.ConfirmHand(&a.Core, book, hand)
			}
			a.waitSteer()
		}
	})
}

func (a *Agent) waitSteer() {
	if a.Sleep != nil {
		a.Sleep(steerPollStep)
		return
	}
	time.Sleep(steerPollStep)
}

// finishSteers: the turn is over — each hand still pending is decided by what the
// turn's output says (entered: acknowledged; not seen: back in the queue).
func (a *Agent) finishSteers(key, tk string, steered map[string][]string, output string) {
	a.smu.Lock()
	delete(a.reads, key) // the turn is over: its step reader goes
	a.smu.Unlock()
	if tk == "" {
		return
	}
	a.smu.Lock()
	book := a.books[tk]
	a.smu.Unlock()
	if book == nil && len(steered) > 0 {
		book = a.bookFor(tk, steered, key) // nil only when the turn is already over
	}
	if book != nil {
		turnspine.FinishSteers(&a.Core, book, &outputPort{output: output})
	}
	a.dropBook(tk)
}

// outputPort: a finished turn read from its output alone.
type outputPort struct{ output string }

func (p *outputPort) Send(string, string) bool { return false }

// Complete: the helper wrote the whole record (turnspine: without it nothing is given back).
func (p *outputPort) Complete() bool { return strings.Contains(p.output, `"odea_entered_done"`) }
func (p *outputPort) EnteredIDs() map[string]bool {
	return idsOf(answeredFromOutput(p.output))
}
func (p *outputPort) EnteredHands() map[string]bool {
	return handsOf(answeredFromOutput(p.output))
}

// clearTurnTraces: what a dead turn of the same files left (server file, closing marker, send traces).
func clearTurnTraces(serverPath string) {
	_ = os.Remove(serverPath)
	_ = os.Remove(turnClosedPath(serverPath))
	removeSendMarkers(serverPath)
}
