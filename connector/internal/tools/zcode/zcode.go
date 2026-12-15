// Package zcode is the ZCode (GLM) adapter (formerly `agora_outil_zcode.py`, ported
// as is). Code specific to ZCode exists only here.
//
// What it reads, read-only: ZCode's local database (`~/.zcode/cli/db/db.sqlite`:
// table `session` — the session exists, is not archived, its CLI version;
// `model_usage` and `turn_usage` — model, context, last turn), through a pure Go
// SQLite (modernc.org/sqlite, without cgo: cross-compilation holds) — the access
// itself: sqlite.go (extracted from here by responsibility).
//
// Delivery (mailbox, deliverer lock, acknowledgement on actual entry, "dead
// conversation" verdict): delivery.go.
//
// Spawn and wake-up: the conversation held by a live engine — holding only —,
// launch.go.
//
// What ZCode cannot do: announce a compaction, compact, list its live sessions.
package zcode

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
	"agora/connector/internal/loginpilot"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/shared/toolcompat"
)

// Constants taken from the Python.
const (
	Tool      = "zcode"
	Base      = "~/.zcode/cli/db/db.sqlite"
	Mailboxes = "~/.zcode/mailbox"
	DeadS     = 3600.0 // (C1): without a sign of life for this long, the conversation is dead
	metricS   = 2 * time.Second

	// Credentials: ~/.zcode/v2/credentials.json, read by the Z.ai provider
	// (`internal/providers`) — moved from `fournisseurs.go`: the path lives with the
	// tool, not with the provider.
	Credentials = "~/.zcode/v2/credentials.json"
)

var (
	VersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]{0,39}$`)
	ReSession = regexp.MustCompile(`^sess_[A-Za-z0-9._-]+$`)
)

// Metric: what the database says about a session (absent fields: unknown).
type Metric struct {
	Model          string
	Context        int64
	WithContext    bool
	InTurn, WithTr bool
	At             string // when the value was taken (ISO)
	Reasoning      string // the reasoning level of the same turn (`variant`)
	Activity       contract.Activity
	WithActivity   bool
	Tokens         *contract.Tokens // nil, no request
}

type datedMetric struct {
	when    time.Time
	m       *Metric
	failure string // the reason of the last read failure ("": read)
}

// ZCode: the adapter.
type ZCode struct {
	contract.TurnReporter

	// followedSet: the monitors of re-adopted turns (resume.go) — they write the state until
	// their last line; tests wait for them.
	followedSet sync.WaitGroup

	machine   contract.Machine
	conf      *pyjson.Object
	base      string
	mailboxes string
	stateDir  string
	home      string

	mu             sync.Mutex
	metrics        map[string]datedMetric
	allowedGlobals []string
	// checked: the project's tick box in Odea (approval.go); nil: nothing is approved.
	checked func(repo string) bool
	// the sessions the connector serves, by key
	deliveries deliveries.Deliveries

	// The conversations spawned by the connector, by job (lmu), and what touches the
	// system (replaceable by tests).
	lmu          sync.Mutex
	launchedList map[string]*launchedConversation

	// Journal: the service log, injected (New; nil: silent).
	Journal func(string)

	// gitRoot: the git root of a directory ("": none); nil: machine.GitRoot (tests
	// replace it).
	gitRoot func(string) string

	// holding: the live engines.
	holding holding

	// planUntil: exhausted GLM plan, wake-ups suspended until then (lmu; common to the
	// account, hence to all conversations).
	planUntil time.Time
	// onPlan: immediately reports a 429 / exhausted plan to the server.
	onPlan func(provider, window string, resumed time.Time, detail string)

	// the vault read for the login state ("": the default one; tests replace it) and the
	// login in progress (one at a time).
	vault string
	guard loginpilot.Guard
}

// New: `OutilZCode(machine, conf)`. `journal`: injected (nil: silent).
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *ZCode {
	if conf == nil {
		conf = pyjson.New()
	}
	base := Base
	if v := conf.Get("base"); pyjson.Truthy(v) {
		base = pyjson.Str(v)
	} else if v := os.Getenv("ODEA_ZCODE_DB"); v != "" {
		base = v
	}
	stateDir := state.StateDir()
	z := &ZCode{machine: m, conf: conf, base: machine.Expand(base), mailboxes: ZCodeMailboxes(),
		stateDir: stateDir, home: machine.PersonalFolder(), metrics: map[string]datedMetric{},
		Journal: journal, holding: holding{byFolder: map[string]*heldEngine{},
			offService: machine.OutsideService, activeScopes: machine.ActiveScopes}}
	z.loadLaunched()
	z.loadPlan() // the suspension survives a restart
	return z
}

func (*ZCode) Name() string        { return Tool }
func (*ZCode) ShortName() string   { return "zcode" }
func (*ZCode) Label() string       { return "ZCode" }
func (*ZCode) Providers() []string { return []string{"zai"} }

// TestedRange declares the inclusive SemVer range of ZCode CLI versions
// tested with this adapter.
func (*ZCode) TestedRange() toolcompat.VersionRange {
	return toolcompat.VersionRange{Min: "0.16.0", Max: "0.29.99"}
}

// SkillDirs: contract.SkillsRead — the user's skill roots that ZCode resolves by
// default (`resolveDefaultSkillRoots` in /opt/ZCode/resources/glm/zcode.cjs, "user"
// scope): `~/.zcode/skills` and `~/.agents/skills`. Those of the project (the same
// names under the working directory and its parents) are not searched.
func (*ZCode) SkillDirs() []string {
	h := machine.PersonalFolder()
	return []string{filepath.Join(h, ".zcode", "skills"), filepath.Join(h, ".agents", "skills")}
}

// MaxHookOutput: `maxOutputBytes` of ZCode's hooks
// (/opt/ZCode/resources/glm/zcode.cjs): beyond it, ZCode cuts the output then reads
// it as JSON, which fails silently — empty additionalContext.
const MaxHookOutput = 32768

// WelcomeCap: contract.WelcomeCap — 24,000 characters (`CTa=24e3`: ZCode cuts
// an additionalContext beyond it, followed by "...") and MaxHookOutput bytes
// (zcode.cjs).
func (*ZCode) WelcomeCap() (int, int) { return 24000, MaxHookOutput }

// CredentialsPath: contract.CredentialsPath, read by the Z.ai provider
// (`internal/providers`) without it importing the ZCode adapter.
func (*ZCode) CredentialsPath() string { return Credentials }

// Delivery attributes taken from the relay.
const (
	Listening   = false
	AckOnInput  = true
	ReplyFooter = true
)

// WhyNot: what ZCode cannot do, and why.
func (*ZCode) WhyNot() map[string]string {
	return map[string]string{
		"agora/session.compact.trigger": "session/compact only exists in app-server, for sessions of its " +
			"own process",
		"agora/host.sessions.list": "ZCode has no registry of live sessions",
	}
}

// AllMeans: the `@implementation` of each capability.
func (*ZCode) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{
		"agora/session.wake.push":    {Via: "ZCode mailbox (~/.zcode/mailbox/<session>/unread)", Reliability: contract.Observed},
		"agora/session.context.read": {Via: "local ZCode database: input_tokens of the last main_turn request", Reliability: contract.Observed},
		"agora/session.model.read":   {Via: "local ZCode database: model_id of the last main_turn request", Reliability: contract.Observed},
		"agora/session.busy.read": {Via: "local ZCode database: last message of the session (user, or unfinished " +
			"assistant or tool call), closed by turn_usage", Reliability: contract.Observed},
		"agora/session.activity.read": {Via: "local ZCode database: same as turn state (working or idle); permission " +
			"waits are not visible there", Reliability: contract.Observed},
		"agora/session.tokens.read": {Via: "local ZCode database: sum of session model_usage (uncached input), " +
			"excluding subagents", Reliability: contract.Observed},
		"agora/host.session.spawn": {Via: "held zcode app-server engine session, wake-up via session/send",
			Reliability: contract.Observed},
		"agora/session.terminate": {Via: "session closed in the engine, conversation removed from restarts",
			Reliability: contract.Observed},
		"agora/session.effort.set": {Via: "session/setThoughtLevel on the held zcode app-server engine", Reliability: contract.Observed},
	}
}

// Detail: `precision_livrer` (an open delivery only).
func (z *ZCode) Detail(id string, ctx any) string {
	s, _ := ctx.(*contract.LocalSession)
	if id != "agora/session.wake.push" || s == nil {
		return ""
	}
	if liv := z.deliveries.De(s); liv != nil {
		return liv.Detail()
	}
	return ""
}

// -- detection ---------------------------------------------------------------------

// Binary: the configuration, otherwise `zcode` in the PATH or at the known locations, otherwise the ZCode app
// at its known locations (on Windows, the desktop installation puts no CLI in the
// PATH — the CLI lives in the app, the connector starts it directly).
func (z *ZCode) Binary() string {
	if b := z.conf.Get("binaire"); pyjson.Truthy(b) {
		p := machine.Expand(pyjson.Str(b))
		if executable(p, z.machine.Name()) {
			return p
		}
		return ""
	}
	if p := machine.FindExecutable("zcode"); p != "" {
		return p
	}
	return firstPresent(appCandidates(z.machine.Name(), os.Getenv("LOCALAPPDATA")))
}

// executable: is the configured path an executable? On Windows, `os.Stat` never sets
// the x bit: the extension decides (fix ported from claude).
func executable(p, goos string) bool {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	if goos == "windows" {
		return windowsExecutable(p)
	}
	return st.Mode()&0o111 != 0
}

// windowsExecutable: a name Windows executes (.exe, .cmd, .bat, .com).
func windowsExecutable(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".exe", ".cmd", ".bat", ".com":
		return true
	}
	return false
}

// appCandidates: where the ZCode app installs itself outside the PATH. On Windows, the
// desktop installer puts it in %LOCALAPPDATA%\Programs\ZCode (measured on a Windows
// machine); on Linux, the official package puts it in /opt/ZCode (measured on a Linux
// server).
func appCandidates(goos, localAppData string) []string {
	switch goos {
	case "windows":
		if localAppData == "" {
			return nil
		}
		return []string{filepath.Join(localAppData, "Programs", "ZCode", "ZCode.exe")}
	case "linux":
		return []string{"/opt/ZCode/zcode"}
	}
	return nil
}

// firstPresent: the first path that is a file ("": none).
func firstPresent(paths []string) string {
	for _, p := range paths {
		if machine.IsRegularFile(p) {
			return p
		}
	}
	return ""
}

func (z *ZCode) read(query string, args ...any) []any {
	if !machine.IsRegularFile(z.base) {
		return nil
	}
	return line(z.base, 3, 200*time.Millisecond, time.Second, query, args...)
}

// DetectInstallation: the `zcode` launcher; its version is that of the CLI that
// wrote the last session of the local database, otherwise the one the CLI itself
// returns (the database is empty before the first session — the embedded app answers
// `--version` in a few seconds).
func (z *ZCode) DetectInstallation() (*contract.Installation, error) {
	b := z.Binary()
	if b == "" {
		return nil, nil
	}
	r := z.read("SELECT version FROM session WHERE version IS NOT NULL ORDER BY time_updated DESC LIMIT 1")
	if r != nil {
		if v, ok := text(r[0]); ok && VersionRe.MatchString(v) {
			return &contract.Installation{Tool: Tool, Binary: b, Version: v,
				SourceVersion: "local ZCode database (last session)"}, nil
		}
	}
	if v := z.versionCLI(b); v != "" {
		return &contract.Installation{Tool: Tool, Binary: b, Version: v, SourceVersion: "zcode --version"}, nil
	}
	return &contract.Installation{Tool: Tool, Binary: b}, nil
}

// ReVersionCLI: what `--version` returns that is readable — at least one dot
// ("0.17.0"): the output of the embedded app mixes start-up timings ("46ms", measured
// on a Windows machine) that a mere numeric field would catch.
var ReVersionCLI = regexp.MustCompile(`^[0-9]+(\.[0-9A-Za-z+~-]+)+$`)

// versionCLI: what the CLI returns for `--version`, bounded to 20 s (the Electron app
// in Node mode takes a few seconds to start); "" if nothing readable. The command
// line goes through cliLine (the embedded app requires its script as first
// argument).
func (z *ZCode) versionCLI(b string) string {
	argv := append(cliLine(b, scriptCLI(b), z.machine.Name()), "--version")
	cmd, end := machine.CommandWithTimeout(20*time.Second, argv[0], argv[1:]...)
	defer end()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	for _, f := range strings.Fields(string(out)) {
		if ReVersionCLI.MatchString(f) {
			return f
		}
	}
	return ""
}

// LocalSession: the session in ZCode's database (`session_key` = sess_…).
func (z *ZCode) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	key := ""
	if v := ref.SessionKey; v != "" {
		key = v
	}
	if !ReSession.MatchString(key) {
		return nil, &contract.No{Reason: "ZCode session without sess_… ID"}
	}
	if !machine.IsRegularFile(z.base) {
		return nil, &contract.No{Reason: "local ZCode database not found on this machine"}
	}
	r := z.read("SELECT directory, time_archived, version FROM session WHERE id = ?", key)
	if r == nil {
		// a held conversation declares itself (SessionStart, at the first session/send)
		// before ZCode writes it into its database; it was born from a session/create of the
		// connector: it already knows it.
		if d := z.nascentHold(key); d != "" {
			s := &contract.LocalSession{Tool: Tool, Key: key, Folder: d}
			if ref.SessionID != nil {
				s.SessionID, s.WithSessionID = *ref.SessionID, true
			}
			return s, nil
		}
		return nil, &contract.No{Reason: "session not found in local ZCode database (or database unreadable)"}
	}
	if r[1] != nil {
		return nil, &contract.No{Reason: "session archived in ZCode"}
	}
	s := &contract.LocalSession{Tool: Tool, Key: key}
	s.Folder, _ = text(r[0])
	if v, ok := text(r[2]); ok && VersionRe.MatchString(v) {
		s.Version = v
	}
	if ref.SessionID != nil {
		s.SessionID, s.WithSessionID = *ref.SessionID, true
	}
	return s, nil
}

// Version: that of the session, otherwise that of the installation.
func (z *ZCode) Version(s *contract.LocalSession) string {
	if s != nil && s.Version != "" {
		return s.Version
	}
	i, _ := z.DetectInstallation()
	if i == nil {
		return ""
	}
	return i.Version
}

// DeadAfterS follows `morte_apres_s`.
func (z *ZCode) DeadAfterS() float64 {
	raw := ""
	if v := z.conf.Get("morte_apres_min"); pyjson.Truthy(v) {
		raw = pyjson.Str(v)
	} else {
		raw = os.Getenv("ODEA_ZCODE_DEAD_AFTER_MIN")
	}
	if raw == "" {
		return DeadS
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return DeadS
	}
	return f * 60
}

// -- session scope -------------------------------------------------------------------

// DeliverCondition follows `condition_livrer`.
func (z *ZCode) DeliverCondition(s *contract.LocalSession) string {
	if liv, ok := z.deliveries.De(s).(*zcodeDelivery); ok && liv != nil {
		if b := liv.activeMailbox(); b != nil && !*b {
			return "ZCODE_MESSAGE_ENABLED missing: ZCode mailbox is disabled"
		}
		return ""
	}
	return "no deliverer: the machine connector does not deliver to this session (it " +
		"will be handed over on its next prompt)"
}

func (z *ZCode) metric(s *contract.LocalSession) (*Metric, string) {
	z.mu.Lock()
	defer z.mu.Unlock()
	md, ok := z.metrics[s.Key]
	if !ok || md.m == nil || time.Since(md.when) > metricS {
		m, failure := ReadMetric(z.base, s.Key)
		if m == nil {
			m = &Metric{}
		}
		md = datedMetric{time.Now(), m, failure}
		z.metrics[s.Key] = md
	}
	return md.m, md.failure
}

// Forget: the measurements of sessions no longer followed.
func (z *ZCode) Forget(keptList map[string]bool) {
	z.mu.Lock()
	defer z.mu.Unlock()
	for k := range z.metrics {
		if !keptList[k] {
			delete(z.metrics, k)
		}
	}
}

func (z *ZCode) baseCondition() string {
	if !machine.IsRegularFile(z.base) {
		return "local ZCode database not found on this machine"
	}
	return ""
}

func (z *ZCode) ReadContext(s *contract.LocalSession) (*contract.Context, error) {
	m, failure := z.metric(s)
	if m.WithContext {
		return &contract.Context{Used: m.Context, At: m.At,
			Nature: contract.NatureFill}, nil
	}
	// a database that cannot be read is said — the reason goes up to Odea instead of a
	// measurement simply absent.
	if failure != "" {
		return &contract.Context{Nature: contract.NatureFill,
			State: contract.FailureState, Reason: failure}, nil
	}
	return nil, nil
}
func (z *ZCode) ReadContextCondition(*contract.LocalSession) string { return z.baseCondition() }

func (z *ZCode) ReadModel(s *contract.LocalSession) (string, error) {
	m, _ := z.metric(s)
	return m.Model, nil
}
func (z *ZCode) ReadModelCondition(*contract.LocalSession) string { return z.baseCondition() }

// ReadReasoning: contract.ReadsReasoning.
func (z *ZCode) ReadReasoning(s *contract.LocalSession) string {
	m, _ := z.metric(s)
	return m.Reasoning
}

func (z *ZCode) ReadTurnState(s *contract.LocalSession) (bool, bool, error) {
	m, _ := z.metric(s)
	return m.InTurn, m.WithTr, nil
}
func (z *ZCode) ReadTurnStateCondition(*contract.LocalSession) string { return z.baseCondition() }

// ExecutableName: contract.ExecutableName.
func (z *ZCode) ExecutableName() string { return "zcode" }
