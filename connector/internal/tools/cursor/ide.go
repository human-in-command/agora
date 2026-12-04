package cursor

// The adapter of the Cursor IDE (`cursor-ide`). A window carries all its
// conversations in a single process (measured): the session is the conversation,
// designated by its `conversation_id`; the kept pid is that of the main Cursor,
// which only serves to know whether the window is still alive. Declaration: the
// `sessionStart` hook (shim.go); delivery: the mailbox the turn hooks collect
// (mailbox.go). The IDE is neither spawned nor ended remotely: cursor-agent does
// that (agent.go).

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/shared/toolcompat"
)

// IDE: the adapter.
type IDE struct {
	machine contract.Machine
	conf    *pyjson.Object
	// cursorFolder: `~/.cursor`; boites: the root of the mailboxes; parent: the
	// parent process of the hook shim; candidats: the locations of Cursor.exe —
	// replaceable by tests.
	cursorFolder string
	mailboxes    string
	attachments  string // attachment.go
	parent       func() int
	candidates   func() []string

	vmu     sync.Mutex
	version versionCache

	deliveries deliveries.Deliveries

	// Journal: the service log, injected (nil: silent).
	Journal func(string)
}

// NewIDE: the adapter of the IDE. `conf`: its section of the machine
// configuration (nil: defaults).
func NewIDE(m contract.Machine, conf *pyjson.Object, journal func(string)) *IDE {
	if conf == nil {
		conf = pyjson.New()
	}
	i := &IDE{machine: m, conf: conf, cursorFolder: cursorFolder(), mailboxes: CursorMailboxes(),
		attachments: CursorAttachments(), parent: os.Getppid,
		Journal: journal}
	i.candidates = func() []string {
		return ideCandidates(m.Name(), os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles"), machine.PersonalFolder())
	}
	return i
}

func (*IDE) Name() string      { return IDETool }
func (*IDE) ShortName() string { return IDETool }
func (*IDE) Label() string     { return "Cursor (IDE)" }

// TestedRange declares the inclusive SemVer range of Cursor IDE versions
// tested with this adapter.
func (*IDE) TestedRange() toolcompat.VersionRange {
	return toolcompat.VersionRange{Min: "3.0.0", Max: "3.99.99"}
}

// WelcomeCap: contract.WelcomeCap — not measured: what Cursor's box
// carries at the head of the first turn is not known.
func (*IDE) WelcomeCap() (int, int) { return 0, 0 }

// ideCandidates: where to look for the IDE, the user installation first (spec §2:
// an outdated system installation may coexist). Outside Windows: assumed.
func ideCandidates(goos, localAppData, programFiles, home string) []string {
	var out []string
	switch goos {
	case "windows":
		if localAppData != "" {
			out = append(out, joinPath(goos, localAppData, "Programs", "cursor", "Cursor.exe"))
		}
		if programFiles != "" {
			out = append(out, joinPath(goos, programFiles, "Cursor", "Cursor.exe"))
		}
	case "darwin":
		out = append(out, "/Applications/Cursor.app/Contents/MacOS/Cursor")
		if home != "" {
			out = append(out, filepath.Join(home, "Applications", "Cursor.app", "Contents", "MacOS", "Cursor"))
		}
	default:
		out = append(out, "/usr/share/cursor/cursor", "/opt/Cursor/cursor", "/opt/cursor/cursor")
		if home != "" {
			out = append(out, filepath.Join(home, ".local", "bin", "cursor"))
		}
	}
	return out
}

// versionScript: the launcher that returns the IDE version (spec §2:
// `resources\app\bin\cursor --version`, three lines).
func versionScript(exe, goos string) string {
	d := filepath.Dir(exe)
	switch goos {
	case "windows":
		return filepath.Join(d, "resources", "app", "bin", "cursor.cmd")
	case "darwin":
		return filepath.Join(filepath.Dir(d), "Resources", "app", "bin", "cursor")
	}
	return filepath.Join(d, "resources", "app", "bin", "cursor")
}

// DetectInstallation: Cursor.exe (`binaire` configuration, otherwise the
// known locations); absent: nil, without error.
func (i *IDE) DetectInstallation() (*contract.Installation, error) {
	var b, other string
	if v := i.conf.Get("binaire"); pyjson.Truthy(v) {
		b = firstFile([]string{machine.Expand(pyjson.Str(v))})
	} else {
		c := i.candidates()
		b = firstFile(c)
		for _, x := range c {
			if x != b && machine.IsRegularFile(x) {
				other = x
				break
			}
		}
	}
	if b == "" {
		return nil, nil
	}
	inst := &contract.Installation{Tool: IDETool, Binary: b}
	script := versionScript(b, i.machine.Name())
	i.vmu.Lock()
	v := i.version.read(script, func() string { return versionOf(script) })
	i.vmu.Unlock()
	if v != "" {
		inst.Version, inst.SourceVersion = v, "cursor --version"
	}
	if other != "" {
		inst.SourceVersion = strings.TrimPrefix(inst.SourceVersion+"; another installation present: "+other, "; ")
	}
	return inst, nil
}

// LocalSession: the conversation, by its `conversation_id`; with a pid, the
// window must be alive.
func (i *IDE) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	key := strings.TrimSpace(ref.SessionKey)
	if !ConversationRe.MatchString(key) {
		return nil, &contract.No{Reason: "conversation Cursor sans conversation_id lisible"}
	}
	s := &contract.LocalSession{Tool: IDETool, Key: key}
	if ref.PID != nil && *ref.PID > 1 {
		if alive, err := i.machine.ProcessAlive(*ref.PID, ""); err == nil && !alive {
			return nil, &contract.No{Reason: fmt.Sprintf("Cursor window closed (process %d)", *ref.PID)}
		}
		s.PID = *ref.PID
		s.Start, _ = i.machine.ProcessStart(s.PID)
	}
	if ref.SessionID != nil {
		s.SessionID, s.WithSessionID = *ref.SessionID, true
	}
	return s, nil
}

// Version: that of the installation.
func (i *IDE) Version(*contract.LocalSession) string {
	if inst, _ := i.DetectInstallation(); inst != nil {
		return inst.Version
	}
	return ""
}

// Listening, AckOnInput, ReplyFooter: at rest, nothing collects the box before the
// next turn (the IDE has no watch); the acknowledgement waits for the collection
// by a hook; each message carries the reply instruction.
func (*IDE) Listening() bool   { return false }
func (*IDE) AckOnInput() bool  { return true }
func (*IDE) ReplyFooter() bool { return true }

// IdleWakeup: contract.PartialWakeup — the IDE has no watch: at rest, the box
// is only collected on the next turn.
func (*IDE) IdleWakeup(string) string { return "on the human's next message" }

// MultipleSessionsPerProcess: a window carries all its conversations.
func (*IDE) MultipleSessionsPerProcess() bool { return true }

// IsProcess: contract.ChecksProcess — the pid of a signal is a Cursor.
func (*IDE) IsProcess(argv []string) bool { return IsCursorProcess(argv) }

// AllMeans: contract.AllMeans.
func (*IDE) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{
		"agora/session.wake.push": {Via: "Cursor hooks (~/.cursor/hooks.json): stop → followup_message, " +
			"beforeSubmitPrompt and postToolUse → additional_context", Reliability: contract.Assumed},
	}
}

// WhyNot: contract.WhyNot.
func (*IDE) WhyNot() map[string]string {
	return map[string]string{
		"agora/host.session.spawn":       "the IDE cannot be spawned remotely; cursor-agent can",
		"agora/session.terminate":        "an IDE conversation has no process of its own",
		"agora/session.pause_on_compact": "Cursor's preCompact hook is not yet verified",
		"agora/session.context.read":     "Cursor does not reliably provide context usage to its hooks",
		"agora/session.model.read":       "model only arrives in hooks, not read back yet",
		"agora/session.busy.read":        "current turn is not tracked yet",
		"agora/session.activity.read":    "current turn is not tracked yet (stop/beforeSubmitPrompt hooks would report it)",
		"agora/session.tokens.read":      "usage only arrives in the stop hook, not read back yet",
		"agora/host.sessions.list":       "Cursor has no registry of open conversations",
	}
}

// Detail: contract.Details (an open delivery only).
func (i *IDE) Detail(id string, ctx any) string {
	s, _ := ctx.(*contract.LocalSession)
	if id != "agora/session.wake.push" || s == nil {
		return ""
	}
	if liv := i.deliveries.De(s); liv != nil {
		return liv.Detail()
	}
	return ""
}

// DeliverCondition: contract.Delivers.
func (i *IDE) DeliverCondition(s *contract.LocalSession) string {
	if i.deliveries.De(s) != nil {
		return ""
	}
	return "no deliverer: the conversation is handed to the connector at startup (sessionStart hook)"
}

// OpenDelivery: contract.Delivers — the conversation's box.
func (i *IDE) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	if !ConversationRe.MatchString(s.Key) {
		return nil, contract.NewRefusal("invalid Cursor conversation (%s)", pyjson.ReprString(s.Key))
	}
	b := mailboxOf(i.mailboxes, s.Key)
	if err := prepare(b); err != nil {
		return nil, contract.NewRefusal("cannot prepare Cursor mailbox (%v)", err)
	}
	l := &ideDelivery{tool: i, key: s.Key, mailbox: b, pid: s.PID, start: s.Start,
		expectedSet: map[string]string{}, entered: map[string]bool{}, renderedSet: map[string]bool{}, stop: make(chan struct{})}
	if s.WithSessionID {
		l.sid = s.SessionID
	}
	if sig.WithSessionID {
		l.sid = sig.SessionID
	}
	u, _, _ := subfolders(b)
	for _, f := range jsonFiles(u) { // dropped by a previous deliverer, not collected yet
		if id := identOf(filepath.Base(f)); id != "" {
			l.expectedSet[id] = id
		}
	}
	go l.watchOver()
	return i.deliveries.Keep(s.Key, l), nil
}

func (i *IDE) journal(format string, a ...any) {
	if i.Journal != nil {
		i.Journal("cursor-ide : " + fmt.Sprintf(format, a...))
	}
}

// -- the welcome -----------------------------------------------------------------------------

// commandLine: how the conversation speaks on Agora.
func commandLine(name string) string {
	return "Agora — this conversation speaks via \"agora -s " + name + " <command>\" (e.g. agora -s " + name +
		" threads): without -s, an agora command does not target it (a Cursor window holds multiple " +
		"conversations, and an inherited AGORA_SESSION_* would target another session)."
}

// StartWelcome: contract.CustomWelcome — declaration, welcome sheet,
// and the conversation handed to the deliverer. The hook shim has already
// filtered (identity, CLI, AGORA_OFF, unsubscribe); its output goes into the box,
// at the head of the first turn.
func (i *IDE) StartWelcome(a contract.WelcomeContext, sig contract.Signal, peerPID int, aPID bool, _ bool) contract.RenderedWelcome {
	quietTime := func(l string) contract.RenderedWelcome {
		return contract.RenderedWelcome{Output: "Agora — " + l + " The conversation continues without Agora."}
	}
	repo := machine.EffectiveRepository(sig.Cwd, sig.Repository, a.RootOf)
	r, err := a.Declare(sig, repo, false)
	if err != nil {
		var rf *api.Refusal
		if errors.As(err, &rf) {
			return quietTime(fmt.Sprintf("declaration refused (%s: %s).", rf.ErrorName, strings.TrimSpace(rf.Why())))
		}
		return quietTime(fmt.Sprintf("unreachable (%s).", err))
	}
	ro := pyjson.Obj(r)
	sid, ok := pyjson.Int(ro.Get("session_id"))
	if !ok || sid <= 0 {
		return quietTime("unexpected response from Agora on declaration.")
	}
	ident := pyjson.Obj(pyjson.Or(ro.Get("identity"), pyjson.New()))
	code, role := pyjson.Str(pyjson.Or(ro.Get("code"), "")), pyjson.Str(pyjson.Or(ro.Get("role"), ""))
	name := code
	if name == "" {
		name = fmt.Sprint(sid)
	}
	if err := writeSession(mailboxOf(i.mailboxes, sig.Key), name); err != nil {
		a.Record(fmt.Sprintf("cursor-ide: session %d: unreadable mailbox (%v)", sid, err))
	}
	// a single identity line, that of the welcome sheet; the connector's only
	// without a welcome sheet.
	var lines []string
	received := false
	if sheet, err := a.Do("GET", fmt.Sprintf("/api/v3/sessions/%d/welcome?format=json&access=command", sid), nil,
		10*time.Second, sid); err == nil {
		if t := strings.TrimRight(pyjson.Str(pyjson.Or(pyjson.Obj(pyjson.Or(sheet, pyjson.New())).Get("text"), "")), "\n"); t != "" {
			lines, received = append(lines, t), true
		}
	} else {
		lines = append(lines, fmt.Sprintf("welcome sheet unreachable: GET /api/v3/sessions/%d/welcome.", sid))
	}
	if !received {
		lines = append([]string{a.IdentityLine(ident, sid, code, role)}, lines...)
	}
	lines = append(lines, commandLine(name))
	// the "Wake-up" line of all tools (WakeupLines).
	served, reason := false, "delivery disabled on this machine"
	if l := a.DelivererOf(); l != nil {
		s := sig
		s.SessionID, s.WithSessionID, s.Access, s.Repository = sid, true, "commande", repo
		s.Name = pyjson.Str(pyjson.Or(ident.Get("name"), ""))
		v, err := a.ValidateSignal(s)
		if err == nil {
			_, err = l.ServeSignal(v, peerPID, aPID, false)
		}
		if err != nil {
			reason = err.Error()
			a.Record(fmt.Sprintf("cursor-ide: session %d not delivered: %v", sid, err))
		} else {
			served = true
		}
	}
	lines = append(lines, a.WakeupLines(sig, sid, served, reason)...)
	return contract.RenderedWelcome{Code: 0, Output: strings.Join(lines, "\n"), Served: served, SessionID: sid, WithSessionID: true}
}

// -- delivery --------------------------------------------------------------------------------

type ideDelivery struct {
	tool    *IDE
	key     string
	mailbox string

	mu          sync.Mutex
	pid         int
	start       string
	sid         int64
	expectedSet map[string]string // file id → Agora id
	entered     map[string]bool
	renderedSet map[string]bool
	stop        chan struct{}
	stopped     bool
	purgedAt    time.Time
}

func (l *ideDelivery) Deliver(text string, msg map[string]any) error {
	ident := ""
	if msg != nil {
		if v, ok := msg["id"]; ok && pyjson.Truthy(v) {
			ident = pyjson.Str(v)
		}
	}
	if ident == "" { // a connector notice: delivered, never acknowledged
		h := sha1.Sum([]byte(text))
		ident = fmt.Sprintf("avis-%s-%d", hex.EncodeToString(h[:])[:12], time.Now().UnixMilli())
	}
	safeName := state.Safe(ident)
	u, r, _ := subfolders(l.mailbox)
	l.mu.Lock()
	defer l.mu.Unlock()
	if already(r, safeName) {
		l.expectedSet[safeName] = ident
		l.entered[ident] = true
		return nil
	}
	if !already(u, safeName) {
		if err := deposit(l.mailbox, ident, text); err != nil {
			return contract.NewFailure("Cursor mailbox: %v", err)
		}
	}
	l.expectedSet[safeName] = ident
	return nil
}

// collected: a message of ours moved into `read/` has entered (collected by a turn
// hook).
func (l *ideDelivery) collected() {
	_, r, _ := subfolders(l.mailbox)
	readList := map[string]bool{}
	for _, f := range jsonFiles(r) {
		if id := identOf(filepath.Base(f)); id != "" {
			readList[id] = true
		}
	}
	l.mu.Lock()
	for safeName, id := range l.expectedSet {
		if readList[safeName] {
			l.entered[id] = true
			delete(l.expectedSet, safeName)
		}
	}
	purge := time.Now().After(l.purgedAt)
	if purge {
		l.purgedAt = time.Now().Add(time.Hour)
	}
	l.mu.Unlock()
	if purge {
		purgeRead(l.mailbox)
	}
}

func (l *ideDelivery) watchOver() {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		l.collected()
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
	}
}

// Entered: the entered ids not returned yet.
func (l *ideDelivery) Entered() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for id := range l.entered {
		if !l.renderedSet[id] {
			l.renderedSet[id] = true
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// Pulse: is the Cursor window alive?
func (l *ideDelivery) Pulse() (bool, string, bool) {
	l.mu.Lock()
	pid, start := l.pid, l.start
	l.mu.Unlock()
	if pid <= 1 {
		return true, "unknown Cursor window: conversation assumed alive", false
	}
	alive, err := l.tool.machine.ProcessAlive(pid, start)
	if err != nil {
		return true, "Cursor window unverifiable (" + err.Error() + ")", false
	}
	if !alive {
		return false, fmt.Sprintf("Cursor window closed (process %d)", pid), false
	}
	return true, "Cursor window open", false
}

// Refresh: the conversation restated (another window, new number).
func (l *ideDelivery) Refresh(sig contract.Signal) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if sig.WithSessionID {
		l.sid = sig.SessionID
	}
	if sig.WithPID && sig.PID > 1 && sig.PID != l.pid {
		l.pid = sig.PID
		l.start, _ = l.tool.machine.ProcessStart(sig.PID)
	}
}

func (l *ideDelivery) Detail() string {
	return "by the machine connector; picked up by Cursor hooks — at turn end (stop, " +
		"followup_message) ou en plein tour (beforeSubmitPrompt, postToolUse, additional_context) ; au repos, " +
		"au prochain message de l'utilisateur"
}

func (l *ideDelivery) SessionID() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sid
}

func (l *ideDelivery) Close() error {
	l.mu.Lock()
	if !l.stopped {
		l.stopped = true
		close(l.stop)
	}
	l.mu.Unlock()
	l.tool.deliveries.Forget(l.key, l)
	return nil
}
