// The wake-up of a dead conversation: driven by the watch of the delivery (one
// per served session), as ZCode hooks onto its own (zcode/delivery.go watchOver →
// zcode/wake.go drive).
//
// The messages of a dead conversation wait on the machine
// (claude-attente/<key>/): dropped there by Deliver when the channel is dead and
// the conversation is known to the table, they are grouped into a single turn
// `claude --resume <key> -p` (a conversation spawned by Agora wakes instead as a
// background session, wake_bg.go, without Remote Control) — never a spontaneous
// restart: without a waiting message the conversation stays dead but served (its
// polling says it is wakeable). A channel that comes back (the conversation
// reopened by a human) receives what was waiting.
package claude

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// watchS: the pace of the wake-up watch (that of the ZCode box).
const watchS = 500 * time.Millisecond

func (c *Claude) pendingFolder(key string) string {
	return filepath.Join(c.stateDir, pendingFolder, state.Safe(key))
}

func (c *Claude) inProgressFolder(key string) string {
	return filepath.Join(c.stateDir, inProgressFolder, state.Safe(key))
}

func files(d string) []string {
	e, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	var out []string
	for _, x := range e {
		if filepath.Ext(x.Name()) == ".json" {
			out = append(out, filepath.Join(d, x.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// identFromName: the message identifier in a file name of our own
// (`…-agora-<ident>.json`), "" otherwise.
func identFromName(name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if i := strings.Index(base, "-agora-"); i >= 0 {
		return base[i+len("-agora-"):]
	}
	return ""
}

// pendingMessages: the conversation's waiting Agora messages, in order.
func pendingMessages(d string) []string {
	var out []string
	for _, f := range files(d) {
		if identFromName(filepath.Base(f)) != "" {
			out = append(out, f)
		}
	}
	return out
}

func already(ident, d string) bool {
	m, _ := filepath.Glob(filepath.Join(d, "*-agora-"+ident+".json"))
	return len(m) > 0
}

func move(de, toPath string) error {
	if err := os.Rename(de, toPath); err == nil {
		return nil
	}
	b, err := os.ReadFile(de)
	if err != nil {
		return err
	}
	if err := os.WriteFile(toPath, b, 0o600); err != nil {
		return err
	}
	return os.Remove(de)
}

// depositPending: a message for a dead but wakeable conversation (known to
// the table): it waits for the resume turn on the machine, as in the ZCode box.
// Returns false if the conversation is not wakeable — the channel error then
// goes back up to Deliver.
func (c *Claude) depositPending(key, text string, msg map[string]any) (bool, error) {
	if !c.WokenByConnector(key) {
		return false, nil
	}
	ident := ""
	if msg != nil {
		if v, ok := msg["id"]; ok && pyjson.Truthy(v) {
			ident = pyjson.Str(v)
		}
	}
	if ident == "" {
		h := sha1.Sum([]byte(text))
		ident = fmt.Sprintf("notice-%s-%x", hex.EncodeToString(h[:])[:12], time.Now().UnixMilli())
	}
	ident = state.Safe(ident)
	d := c.pendingFolder(key)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return true, err
	}
	// Dropped for a previous turn, or already carried by the one in progress:
	// nothing.
	if already(ident, d) || already(ident, c.inProgressFolder(key)) {
		return true, nil
	}
	name := fmt.Sprintf("%013d-agora-%s.json", time.Now().UnixMilli(), ident)
	tmp := filepath.Join(d, "tmp-"+name)
	body := pyjson.Dumps(pyjson.O("content", text), -1)
	if err := os.WriteFile(tmp, []byte(body), 0o600); err != nil {
		return true, err
	}
	_ = os.Chmod(tmp, 0o600)
	return true, os.Rename(tmp, filepath.Join(d, name))
}

// watchOver: the delivery loop that carries the wake-up (one per served session;
// without a conversation known to the table, it does nothing).
func (l *claudeDelivery) watchOver() {
	t := time.NewTicker(watchS)
	defer t.Stop()
	for {
		l.tool.drive(l)
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
	}
}

// drive: called by the delivery watch. A resume turn in progress: nothing; at
// its end, its messages are reported as delivered (success) or put back to
// waiting (failure). Without a turn: waiting messages and a dead channel → one
// `--resume` turn that carries them all; a live channel → the waiting messages go
// through it (the conversation woke on its own).
func (c *Claude) drive(l *claudeDelivery) {
	c.lmu.Lock()
	r := c.byKey(l.key)
	if r == nil || r.Terminated {
		c.lmu.Unlock()
		return
	}
	pid, start, trial := r.PID, r.Start, r.nextTry
	c.lmu.Unlock()
	if pid != 0 {
		if c.alive(pid, start) {
			return // a resume turn in progress
		}
		c.turnEnd(r)
		c.lmu.Lock()
		trial = r.nextTry
		c.lmu.Unlock()
	}
	msgs := pendingMessages(c.pendingFolder(l.key))
	if len(msgs) == 0 {
		// Nothing waits any more (delivered, or taken by a channel that came back): the
		// streak of wake-up failures, if there was one, is closed.
		c.lmu.Lock()
		r.succeed()
		c.lmu.Unlock()
		c.TurnSucceeded(l.key)
		return
	}
	c.lmu.Lock()
	r.seeWaiting(time.Now())
	c.lmu.Unlock()
	if time.Now().Before(trial) {
		return
	}
	if ok, err := isChannel(l.path()); err == nil && ok {
		l.drain(msgs)
		return
	}
	c.lmu.Lock()
	bin, folder, mode := r.Binary, r.Folder, r.Mode
	c.lmu.Unlock()
	if folder == "" {
		// without a working directory, the turn would not start in the right place
		c.noteWake(r, "unknown working directory for conversation")
		return
	}
	if st, err := os.Stat(folder); err != nil || !st.IsDir() {
		// A removed worktree — without this check, the failure read "fork/exec
		// …systemd-run: no such file or directory".
		c.noteWake(r, "working directory for conversation not found: "+folder)
		c.TurnFailed(l.key, false, "working directory of the conversation not found")
		return
	}
	// (C): Claude is logged out on the machine — any wake-up would hit the login
	// and lose its messages. They stay in the queue, the outage is not counted; the
	// return of the login delivers them (one trial wake-up per logoutProbe,
	// against a false observation).
	if reason := c.logout(); reason != "" {
		if !c.probeAnyway(time.Now()) {
			c.holdForLogout(r, reason, time.Now())
			c.TurnFailed(l.key, false, reason)
			return
		}
		c.journal("conversation %s: %s, trial wake-up", l.key, reason)
	}
	// A live process already carries the conversation (woken in the background,
	// reopened elsewhere) without its channel being the one followed yet: nothing is
	// started — neither a copy, nor a refused turn ("That session is running in the
	// background"); its hook shim will re-declare the channel, and vider() will pass
	// it the messages.
	if c.aliveInRegistry(l.key) {
		c.noteWake(r, "a process holds the conversation but its messaging channel is not responding")
		return
	}
	if c.backgroundWake(r) {
		c.wakeInBackground(l, r, msgs)
		return
	}
	text, taken := ResumeText(msgs)
	if len(taken) == 0 {
		return
	}
	e := c.inProgressFolder(l.key)
	if err := os.MkdirAll(e, 0o700); err != nil {
		return
	}
	for _, f := range taken {
		_ = move(f, filepath.Join(e, filepath.Base(f)))
	}
	// ended since the start of piloter? No turn.
	if c.finishedBeforeWake(r, "before claude --resume -p") {
		return
	}
	pid, err := c.resumeTurn(r, ResumeCommand(bin, l.key, text, mode), folder)
	if err != nil {
		c.lmu.Lock()
		r.Output = ""
		c.lmu.Unlock()
		c.turnEnd(r) // the messages go back to waiting
		c.noteWake(r, fmt.Sprintf("claude --resume failed (%v)", err))
		c.TurnFailed(l.key, false, fmt.Sprintf("claude --resume failed (%v)", err))
		c.journal("conversation %s: claude --resume failed (%v)", l.key, err)
		return
	}
	c.journal("conversation %s woken: claude --resume, process %d, %d message(s)", l.key, pid, len(taken))
}

// resumeTurn: starts a detached `claude --resume` for `r` (lmu not held);
// its output goes to a file, read at the end of the turn.
func (c *Claude) resumeTurn(r *launchedConversation, cmd []string, folder string) (int, error) {
	c.lmu.Lock()
	env, role, job := r.Env, r.Role, r.Job
	c.lmu.Unlock()
	d := filepath.Join(c.stateDir, outputsFolder)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return 0, err
	}
	n := fmt.Sprintf("%s-%d-%d", job, time.Now().UnixMilli(), resumeNumber.Add(1))
	base := filepath.Join(d, n)
	// Outside the connector's group, like the spawn — the PID stays that of the
	// turn (systemd-run replaces itself with the command).
	pid, err := c.start(c.outsideService(cmd, "agora-claude-"+n), folder, LaunchEnv(os.Environ(), env, role), base+".json", base+".err")
	if err != nil {
		return 0, err
	}
	start, _ := c.machine.ProcessStart(pid)
	c.lmu.Lock()
	r.PID, r.Start, r.Output = pid, start, base+".json"
	r.turnAt = time.Now() // the ⏳ line says "since"
	// a wake-up is attempted — the "no attempt" delay will start again from what
	// the watch sees after this turn, not before it (a turn can last: a background
	// task holds `claude -p` open).
	r.seenSince = time.Time{}
	c.persist()
	c.lmu.Unlock()
	return pid, nil
}

// turnEnd: the resume turn is over. Success: its messages are reported as
// delivered (the acknowledgement went out at the drop); failure: they go back to
// waiting, and the next attempt waits for the pause.
func (c *Claude) turnEnd(r *launchedConversation) {
	c.lmu.Lock()
	output := r.Output
	c.lmu.Unlock()
	b, _ := os.ReadFile(output)
	ok := TurnSucceeded(b)
	e, a := c.inProgressFolder(r.Key), c.pendingFolder(r.Key)
	var entered []string
	for _, f := range files(e) {
		if identFromName(filepath.Base(f)) == "" {
			continue
		}
		if ok {
			_ = os.Remove(f)
			entered = append(entered, f)
			continue
		}
		_ = move(f, filepath.Join(a, filepath.Base(f)))
	}
	c.noteEntered(r.Key, entered) // the acknowledgement goes out
	// (C): a turn that hits the login is not an outage of the conversation — the
	// machine is noted as logged out, the watch waits.
	errs := ""
	if !ok && output != "" {
		errs = errorsExcerpt(strings.TrimSuffix(output, ".json")+".err", b)
	}
	login := !ok && (LogoutSign(errs) || LogoutSign(string(b)))
	if login {
		c.noteFailedLogin()
	}
	c.lmu.Lock()
	var pause time.Duration
	if !ok {
		if login {
			pause = failurePauseMin
			r.nextTry = time.Now().Add(pause)
			r.wakeReason, r.failingSince, r.seenSince = LoggedOutReason, time.Time{}, time.Now()
		} else {
			pause = r.recordFailurePause(time.Now())
			if output != "" {
				r.fail("claude --resume -p turn failed: " + contract.JournalCause(errs))
			}
		}
	} else {
		r.succeed()
	}
	r.PID, r.Start, r.turnAt = 0, "", time.Time{}
	cb := c.onPlan
	c.persist()
	c.lmu.Unlock()
	if !ok {
		c.journal("resume turn %s for conversation %s failed: %s; messages requeued, retrying in %s",
			output, r.Key, contract.JournalCause(errs), pause)
		outOfCredit := output != "" && (OutOfCreditSign(errs) || OutOfCreditSign(string(b)))
		if cb != nil && outOfCredit {
			detail := errs
			if !OutOfCreditSign(detail) {
				detail = " : " + strings.Join(strings.Fields(string(b)), " ")
			}
			cb("anthropic", "5h", time.Time{}, contract.Prefix("claude --resume -p turn failed"+detail, 120))
		}
		switch {
		case login:
			c.TurnFailed(r.Key, false, LoggedOutReason+errs)
		case output != "" && !outOfCredit:
			c.TurnFailed(r.Key, false, "claude --resume -p turn failed"+errs)
		}
	} else {
		c.TurnSucceeded(r.Key)
	}
}

// drain: the channel is back (the conversation reopened by a human): the
// messages left waiting go through it, one by one like a drop; at the first one
// that fails, we stop — the resume turn will take them.
func (l *claudeDelivery) drain(msgs []string) {
	for _, f := range msgs {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var env struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(b, &env) != nil || env.Content == "" {
			_ = os.Remove(f) // not a message: it will not go in a turn either
			continue
		}
		if err := l.writeToChannel(env.Content); err != nil {
			return
		}
		_ = os.Remove(f)
		l.tool.noteEntered(l.key, []string{f}) // the acknowledgement goes out
	}
}

// writeToChannel: the body of Deliver without its waiting — one connection, the
// message (always attested), the end, then the proof that the conversation took
// it: the queue-operation line Claude Code writes to the transcript when it
// receives it. Without a possible attestation, nothing is written: Claude Code
// would hold the message for approval, and the drop would be counted for a
// message that never enters the conversation.
func (l *claudeDelivery) writeToChannel(text string) error {
	l.mu.Lock()
	path, token, mode := l.socket, l.effectiveToken(), l.mode
	l.mu.Unlock()
	if mode == "" {
		if mode = l.tool.knownMode(l.key); mode != "" {
			l.mu.Lock()
			l.mode = mode // learned: the next drops will not go back over it
			l.mu.Unlock()
		} else {
			return errUnknownMode
		}
	}
	marker := markerOf(text)
	var before map[string]int64
	if marker != "" {
		// The sizes before writing: the proof is read after them, in what the
		// conversation adds (a retried drop does not see the line of its previous
		// attempt again).
		before = transcriptSizes(l.tool.transcriptPaths(l.key))
	}
	channel, err := openChannel(path)
	if err != nil {
		return err
	}
	defer channel.Close()
	_ = channel.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := channel.Write(DeliveryLines(text, token, mode)); err != nil {
		return err
	}
	if !endWrite(channel) {
		return nil
	}
	_ = channel.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.Copy(io.Discard, channel) // to the end, or the timeout (not an error)
	if marker == "" || len(before) == 0 {
		return nil // nothing to confirm: a notice without a clear slice, transcript not found
	}
	return l.waitProof(before, marker)
}

// transcriptSizes: the current size of each transcript file that exists.
func transcriptSizes(paths []string) map[string]int64 {
	out := map[string]int64{}
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil {
			out[p] = st.Size()
		}
	}
	return out
}

// Settings of the arrival confirmation, replaceable by tests. Measured: the
// queue-operation line usually appears within a second of the write, turn in
// progress included (absorbed_mid_turn) — but not always (agora#23; most of
// the unconfirmed drops measured there were a second write of a message
// already taken, now never made: delivery.Deposit). Past the first window, the check goes on for a bounded recheck,
// over every transcript of the conversation (one that appeared meanwhile
// included), before the delivery is called unconfirmed.
var (
	confirmationStep        = 50 * time.Millisecond
	confirmationTimeout     = 2 * time.Second
	confirmationRecheckStep = 250 * time.Millisecond
	confirmationRecheck     = 8 * time.Second
)

// waitProof: the marker in what the transcripts gained since the write;
// otherwise, at the end of the bounded recheck, failure — the message is not
// counted as dropped (held for approval, refused: it shows, and it is retried).
func (l *claudeDelivery) waitProof(before map[string]int64, marker string) error {
	found := func(paths []string) bool {
		for _, p := range paths {
			if tail, err := fileTail(p, before[p]); err == nil && strings.Contains(tail, marker) {
				return true // a file absent at the write is read from its start
			}
		}
		return false
	}
	known := make([]string, 0, len(before))
	for p := range before {
		known = append(known, p)
	}
	end := time.Now().Add(confirmationTimeout)
	for {
		if found(known) {
			return nil
		}
		if !time.Now().Before(end) {
			break
		}
		time.Sleep(confirmationStep)
	}
	end = time.Now().Add(confirmationRecheck)
	for {
		if found(l.tool.transcriptPaths(l.key)) {
			l.tool.journal("delivery to conversation %s confirmed on recheck", l.key)
			return nil
		}
		if !time.Now().Before(end) {
			return &confirmationError{marker: marker}
		}
		time.Sleep(confirmationRecheckStep)
	}
}

// waitMarker: the marker in what the file gained since `depuis`, waited
// for `delai` at most (confirmation of a drop, proof of a background wake-up).
func waitMarker(path string, since int64, marker string, timeout time.Duration) error {
	end := time.Now().Add(timeout)
	for {
		if tail, err := fileTail(path, since); err == nil && strings.Contains(tail, marker) {
			return nil
		}
		if !time.Now().Before(end) {
			return &confirmationError{marker: marker}
		}
		time.Sleep(confirmationStep)
	}
}

// fileTail: the content of the file from an offset (the end of a
// transcript the session is writing).
func fileTail(path string, since int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Seek(since, 0); err != nil {
		return "", err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// markerOf: a printable ASCII slice of the dropped text (without quote or
// backslash), which will be found as is both in the bytes written to the socket
// (pyjson.DumpsAscii does not touch it) and in the queue-operation line Claude
// Code writes to the transcript on receiving the message (it copies the text
// there, raw UTF-8 passes); "" if the text offers no slice long enough. ASCII
// only: non-ASCII does not look the same on both sides (escaped on the wire, raw
// in the transcript).
func markerOf(text string) string {
	const (
		minLength = 16
		maxLength = 48
	)
	start := -1
	for i := 0; i <= len(text); i++ {
		if i < len(text) {
			if c := text[i]; c >= 0x20 && c <= 0x7e && c != '"' && c != '\\' {
				if start < 0 {
					start = i
				}
				if i-start+1 == maxLength {
					return text[start : i+1]
				}
				continue
			}
		}
		if start >= 0 {
			if i-start >= minLength {
				return text[start:i]
			}
			start = -1
		}
	}
	return ""
}

// path: the followed messaging socket.
func (l *claudeDelivery) path() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.socket
}
