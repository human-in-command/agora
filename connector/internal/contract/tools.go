// The tools: the Tool interface (mandatory, without capability) and the
// optional capabilities (two methods each: the operation, its precondition).
package contract

import (
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf16"

	"agora/connector/internal/pyjson"
)

// Tool: mandatory to be registered.
type Tool interface {
	Name() string      // "claude-code" (agent_type)
	ShortName() string // "claude"
	Label() string     // "Claude Code" — displayed (welcome sheet, summaries)
	DetectInstallation() (*Installation, error)
	LocalSession(ref SessionRef) (*LocalSession, *No)
	Version(s *LocalSession) string
}

// Delivers: agora/session.wake.push.
type Delivers interface {
	OpenDelivery(s *LocalSession, sig Signal) (Delivery, error)
	DeliverCondition(s *LocalSession) string
}

// ReadsContext: agora/session.context.read.
type ReadsContext interface {
	ReadContext(s *LocalSession) (*Context, error)
	ReadContextCondition(s *LocalSession) string
}

// ReadsModel: agora/session.model.read.
type ReadsModel interface {
	ReadModel(s *LocalSession) (string, error)
	ReadModelCondition(s *LocalSession) string
}

// ReadsReasoning: the reasoning level the session serves, read with its
// model (under agora/session.model.read, without a capability of its own);
// "": unknown. Optional: only ZCode holds it.
type ReadsReasoning interface {
	ReadReasoning(s *LocalSession) string
}

// SetsReasoning: agora/session.effort.set — change on the fly the
// reasoning level the living session serves; the effect shows at the next
// turn (the measurement only moves at the rendered turn). The condition says
// why it cannot (a session without the on-the-fly operation), "": nothing to
// say — it receives nil at the declaration of an installation (installation
// scope): the tool then knows no session yet. Errors of the operation:
// *Refusal, *Failure. Optional: only ZCode holds it.
type SetsReasoning interface {
	SetReasoning(s *LocalSession, level string) error
	SetReasoningCondition(s *LocalSession) string
}

// ReadsTurnState: agora/session.busy.read.
type ReadsTurnState interface {
	ReadTurnState(s *LocalSession) (inTurn bool, known bool, err error)
	ReadTurnStateCondition(s *LocalSession) string
}

// The states of a session's activity, distinct from its reachability: it is
// working (a turn in progress), it is waiting for someone (a permission, a
// question), it is doing nothing, or we do not know.
const (
	ActivityWorking = "working"
	ActivityWaiting = "waiting"
	ActivityIdle    = "idle"
	ActivityUnknown = "unknown"
)

// MaxActivityDetail: the bound of the detail, the same as the server route.
const MaxActivityDetail = 40

// MaxPermissionDescription: the bound of the description of a pending
// permission, the same as the server.
const MaxPermissionDescription = 500

// Activity: what the session is doing now. Detail: a short word, never
// content of the conversation; Since: when the state started (ISO), ""
// unknown. When the session is waiting for a permission, PermissionTool
// ("Bash") and PermissionDescription (the command) say what it is asking —
// content of the conversation, sent only for the owner's "For You" card; ""
// unknown.
type Activity struct {
	State                 string
	Detail                string
	Since                 string
	PermissionTool        string
	PermissionDescription string
}

// ReadsActivity: agora/session.activity.read. `connu` false: the tool cannot
// say it now (the connector sends "inconnu").
type ReadsActivity interface {
	ReadActivity(s *LocalSession) (a Activity, known bool, err error)
	ReadActivityCondition(s *LocalSession) string
}

// ReportsExhaustedPlan: a tool adapter that directly observes a 429 /
// exhausted plan can warn Agora immediately (`POST /api/v3/connector/out-of-credit`)
// without waiting for the periodic poll.
type ReportsExhaustedPlan interface {
	OnPlanExhausted(fn func(provider, window string, resume time.Time, detail string))
}

// Tokens: the tokens consumed by the session since its start, cumulated —
// input outside cache, output, cache read, cache written — and the requests
// to the model (WithRequests false: the tool does not count them). Never the
// content of the conversation: only its counters.
type Tokens struct {
	Input, Output, CacheRead, CacheWrite int64
	Requests                             int64
	WithRequests                         bool
}

// ReadsTokens: agora/session.tokens.read. nil: nothing counted yet.
type ReadsTokens interface {
	ReadTokens(s *LocalSession) (*Tokens, error)
	ReadTokensCondition(s *LocalSession) string
}

// AnswersPermission: agora/session.permission.answer. The tool calls the hook
// shim at each permission it asks; the hook shim declares it to Agora
// through the machine's service (PermissionService), waits for the human's
// answer, and hands it to the tool through AnswerPermission. The connector
// never decides: without an answer from Agora (cut, silent, expired),
// nothing is returned and the tool's dialog stays.
type AnswersPermission interface {
	// AnswerPermission: what the hook shim writes to the tool for this
	// decision (allow: this time only; deny: with the reason). nil: nothing
	// to write.
	AnswerPermission(allow bool, pattern string) []byte
	AnswerPermissionCondition(s *LocalSession) string
}

// Compacts: agora/session.compact.trigger.
type Compacts interface {
	Compact(s *LocalSession) error
	CompactCondition(s *LocalSession) string
}

// Launches: agora/host.session.spawn. Errors: *Refusal, *Failure.
type Launches interface {
	Launch(l Launch) (*LaunchedSession, error)
	LaunchCondition(inst *Installation) string
}

// Terminates: agora/session.terminate. `lancee`: `job`, `binaire`.
type Terminates interface {
	Terminate(launched map[string]any) (string, error)
	TerminateCondition(inst *Installation) string
}

// The sub-capabilities of agora/session.terminate: the machine finds a
// session it did not spawn again by its tool key, or by its process.
const (
	ModeKey = "cle"
	ModePID = "pid"
)

// EndOutsideLaunch: an agora/session.terminate action for a session the
// machine did not spawn (`parametres.mode` = "hors_lancement", contract in
// Agora's README, spawn and terminate section). Zero: unknown.
type EndOutsideLaunch struct {
	By         string // ModeKey or ModePID
	SessionKey string
	PID        int
	Cwd        string
	SessionID  int64 // the Agora number of the session
	Code       string
}

// ReportedEnd: what TerminateOutsideLaunch did. Key: the key of the stopped
// session (read in the registry if the action did not carry it), to free its
// delivery.
type ReportedEnd struct {
	Key    string
	Detail string
}

// TerminatesOutsideLaunch: optional, the termination of a session the machine
// did not spawn. The modes it holds are declared through SubCapabilities (on
// agora/session.terminate); the connector only calls with a declared mode.
// Errors: *Refusal (nothing was stopped), *Failure.
type TerminatesOutsideLaunch interface {
	TerminateOutsideLaunch(f EndOutsideLaunch) (*ReportedEnd, error)
}

// SubCapabilities: optional, the sub-capabilities (`modes`) an adapter holds
// for a present capability, in its context; nil: none.
type SubCapabilities interface {
	Modes(id string, ctx any) []string
}

// ModelCatalog: optional, without capability: the models the tool
// accepts at the spawn of a session (`--model` for Claude Code, the `model`
// field of session/create for ZCode), MaxModels at most, identifiers in the
// tool's dialect — what the connector declares (field `modeles` of the
// installation) and checks again at spawn. Dynamic when the tool allows it,
// static fallback otherwise.
type ModelCatalog interface {
	CatalogModels() []CatalogModel
}

// AccountProvider: optional, without capability: the provider of the single
// subscription account this tool's installation draws on ("": none known, or
// several accounts). The connector wires it before reading the catalogue, so
// a tool that serves several providers lists the models of the account
// actually configured on this machine. Rules that depend on the account
// (zero-cost and the like) stay keyed by the account's provider.
type AccountProvider interface {
	WireAccountProvider(provider string)
}

// MultiAccountCatalog: optional, without capability: returns the model catalog
// for a specific provider (for example "opencode", "openrouter", or a local
// OpenAI-compatible provider) without mutating a single shared provider slot on
// the adapter.
type MultiAccountCatalog interface {
	CatalogModelsFor(provider string) []CatalogModel
}

// ParallelAccounts: optional, without capability: declares whether the tool
// adapter can run sessions against multiple distinct accounts in parallel on
// the same machine installation without cross-account interference.
type ParallelAccounts interface {
	SupportsParallelAccounts() bool
}

// ToolSupportsParallelAccounts reports whether t declares support for running
// multiple distinct accounts in parallel on the same machine installation.
func ToolSupportsParallelAccounts(t Tool) bool {
	if p, ok := t.(ParallelAccounts); ok {
		return p.SupportsParallelAccounts()
	}
	return false
}

// MaxModelWindow: the bound of the declared window, the same as the server
// route (`FENETRE_MODELE_MAX` of `domain/lancement.py`) — beyond it, the
// whole declaration would be refused with a 422.
const MaxModelWindow = 100_000_000

// ConfModels: the catalogue set in the machine's configuration (the
// tool's section, key "modeles") — the static fallback wanted by the user
// ("at worst we will set it statically"): a bare string or a described entry
// `{id, libelle?, defaut?, fenetre?}`, like the declaration on the server
// side (the window of the fallback can be set by hand). nil: nothing set
// (the dynamic catalogue serves).
func ConfModels(conf *pyjson.Object) []CatalogModel {
	l := pyjson.List(conf.Get("modeles"))
	if len(l) == 0 {
		return nil
	}
	var out []CatalogModel
	for _, x := range l {
		if o := pyjson.Obj(x); o != nil {
			if id := cleanModel(pyjson.Str(o.Get("id"))); id != "" {
				window := 0
				if n, ok := pyjson.Int(o.Get("fenetre")); ok && n >= 1 && n <= MaxModelWindow {
					window = int(n)
				}
				out = append(out, CatalogModel{ID: id,
					Label:   strings.TrimSpace(Truncate(pyjson.Str(o.Get("libelle")), MaxModelLabel)),
					Default: pyjson.Truthy(o.Get("defaut")), Window: window})
			}
			continue
		}
		if id := cleanModel(pyjson.Str(x)); id != "" {
			out = append(out, CatalogModel{ID: id})
		}
	}
	return out
}

// cleanModel: an identifier in the dialect of the server route (1 to 100
// characters, bounds of `ModeleIn` / `sessions.modele`).
func cleanModel(s string) string {
	return Truncate(strings.TrimSpace(s), 100)
}

// ListsSessions: agora/host.sessions.list.
type ListsSessions interface {
	ListSessions() ([]LocalSession, error)
	ListSessionsCondition(inst *Installation) string
}

// TurnsInFlight: optional, without capability — the turns the tool has in
// flight for the connector (ZCode: a held conversation in the middle of a
// turn in its engine), one label per turn; empty: none. The connector's
// update waits until there are none before restarting it (a restart kills
// the engines of the control group and loses the turn in flight).
// cursor-agent: the turns that would die with the service (Windows, macOS,
// Linux without scope). A turn already out of the group does not appear
// there: the restarted connector readopts it.
type TurnsInFlight interface {
	TurnsInFlight() []string
}

// ResumesTurns: optional, without capability. At the connector's startup,
// the tool takes back the turns that survived it.
type ResumesTurns interface {
	ResumeTurns()
}

// AdapterName: optional, the adapter name sent to Agora in the declaration
// body (`adapter`), if it differs from Name() (ZCode: "zcode-boite"; without
// this capability, Name() serves as the adapter).
type AdapterName interface {
	Adapter() string
}

// CredentialsPath: optional, the tool's credentials file that a provider
// reads (ZCode: ~/.zcode/v2/credentials.json, read by Z.ai) — resolved by
// the connector, which already builds both (it replaces a direct import of
// the adapter by `internal/providers`, which pulled all of ZCode, SQLite
// included, for this single constant).
type CredentialsPath interface {
	CredentialsPath() string
}

// SessionQuotas: optional, plan quotas observed by a tool adapter in session
// (Codex daemon `account/rateLimits/updated`), read by its provider adapter
// (`OpenAI`). Resolved by the connector so `internal/providers` does not
// import a tool adapter directly.
type SessionQuotas interface {
	Providers() []string
	ReadSessionQuotas() *Quotas
}

// ToolFields: the fields a tool adds to the declaration body (POST
// /api/v3/sessions, outside pause), named rather than set by side effect on a
// JSON object. `Shell` is already formatted by the tool (base name,
// truncated, without `.exe`); "": nothing to add. The system
// (os/kernel/arch/wsl/version) is not repeated here: the caller
// (`delivery`) already has it, it is the one that merges with `Shell` in
// the `systeme` sub-object. `PID` 0: no pid (Agora refuses a zero pid).
type ToolFields struct {
	PID   int
	Shell string
}

// DeclarationFields: optional, the fields the tool itself adds to the
// declaration body (POST /api/v3/sessions, outside pause) beyond the common
// fields (Claude Code: the pid and its system; ZCode adds none — one ZCode
// process carries several sessions, the pid does not designate its own).
type DeclarationFields interface {
	AddFields(sig Signal) ToolFields
}

// SignalFix: optional, the tool corrects an already validated hook shim
// signal, before it serves (declaration, pause, liaison) — Claude Code: the
// role of a session served by its daemon does not come from its environment,
// inherited from the daemon, but from the table of spawns.
type SignalFix interface {
	FixSignal(sig Signal) Signal
}

// ExtraSource: optional, a welcome source (SessionStart hook…)
// specific to the tool, besides the common sources (ZCode: "invite", the
// UserPromptSubmit hook shim that gives deliverer and watch again).
type ExtraSource interface {
	ValidSource(source string) bool
}

// ChecksProcess: optional, the tool can say whether a command line really
// is one of its processes (ZCode: its `zcode.cjs` CLI, or the application's
// `zcode-cli` process) — used to check that the pid passed by a hook shim
// signal is plausible.
type ChecksProcess interface {
	IsProcess(argv []string) bool
}

// IdentificationHints: optional, the environment variables by which a
// session of the tool can be designated explicitly (besides
// AGORA_SESSION_ID/CODE and process ancestry): Claude Code →
// CLAUDE_CODE_SESSION_ID, ZCode → ZCODE_SESSION_ID, Codex → CODEX_THREAD_ID.
// Each one must also be in the hints of the grammar (connector/grammaire.json):
// the `agora` command forwards only those (tools' tests check it).
type IdentificationHints interface {
	IdentificationVariables() []string
}

// Watch: optional, the tool's idle watch, held by the session itself
// between two turns (ZCode: `agora attendre`, which holds a connection on
// the service socket to stay "listening").
type Watch interface {
	Wait(argv []string, output io.Writer) int
}

// CustomWelcome: optional, the tool composes itself the welcome sent
// by its hook shim, instead of the generic template of `Welcome.Start`
// (CLAUDE_ENV_FILE, textual welcome sheet specific to Claude Code): ZCode
// has neither — its own welcome sheet, without a token on the hook shim
// side, and its idle watch. `ctx`: WelcomeContext, what the tool reads of
// the generic welcome that calls it (`*livraison.Welcome` today, which
// satisfies it by its shape) — it replaces `ctx any` and the unchecked
// assertion the tool had to do itself (risk of panic).
type CustomWelcome interface {
	StartWelcome(ctx WelcomeContext, sig Signal, peerPID int, aPID bool, liveWatch bool) RenderedWelcome
}

// WelcomeContext: what an CustomWelcome reads of the generic welcome
// that calls it. Each method is named apart from the field it reads on the
// `livraison.Welcome` side (Root, Call, URL, Binary, Deliverer): a type
// cannot carry a field and a method of the same name.
type WelcomeContext interface {
	// RootOf: the repository root of this working folder (GitRoot by
	// default), to resolve the repository of a signal without its root
	// already done (formerly machine.EffectiveRepository).
	RootOf(cwd string) string
	// Declare: POST /api/v3/sessions with the machine's token.
	Declare(sig Signal, repo string) (any, error)
	// Do: a direct call to Agora (welcome sheet, status…).
	Do(method, path string, body any, timeout time.Duration, session int64) (any, error)
	// WelcomeSheetPath: the path of the welcome sheet, the same for all tools
	// (`livraison.WelcomeSheetPath`: the `commande` sheet, short outside
	// startup). ZCode asked for the `api` sheet (55,000 characters with the
	// spec), which its hook cut: it received nothing.
	WelcomeSheetPath(sid int64, source string) string
	// IdentityLine: the displayed label of the declared identity.
	IdentityLine(ident *pyjson.Object, sid int64, code, role string) string
	// Record: the log of the welcome.
	Record(message string)
	// ValidateSignal: validates again an already built Signal, like a signal
	// read from a hook shim (ReadSignal).
	ValidateSignal(sig Signal) (Signal, error)
	// AgoraAddress, BinaryPath: what the custom welcome quotes (its error
	// messages, its watch command).
	AgoraAddress() string
	BinaryPath() string
	// DelivererOf: the machine's deliverer (nil: "livraison": false).
	DelivererOf() DelivererWelcome
	// BoundWelcome: joins `avant`, `fiche` and `apres` into one welcome,
	// bounded to the tool's cap (WelcomeCap): beyond it, the short
	// welcome sheet asked again from Agora (at startup only: elsewhere, it
	// already is); beyond it still, a line in its place. Returns the text
	// and `courte` (true if the sheet was replaced for lack of room); each
	// fallback is written in the machine's log. `identite`: the connector's
	// identity line, which precedes the line put in place of the sheet (the
	// server's one leaves with the sheet).
	BoundWelcome(tool, source string, sid int64, identity string, before []string, sheet string, after []string) (string, bool)
	// WakeupLines: the "Réveil" line of session `sid` (delivered, or not
	// for `raison`), then that of its permissions if the mode is known — the
	// text of all tools (contract/wakeup.go).
	WakeupLines(sig Signal, sid int64, delivered bool, reason string) []string
}

// WelcomeCap: optional, what the tool's welcome channel (the output of
// its startup hook) carries: `caracteres` (counted as JavaScript does, in
// UTF-16 units: MeasureWelcome) and `octets` (the text as a JSON string); 0:
// no known cap. Beyond it, the connector serves the short welcome sheet
// (BoundWelcome).
type WelcomeCap interface {
	WelcomeCap() (characters, bytesRead int)
}

// MeasureWelcome: the measure of a welcome against a WelcomeCap — the
// characters in UTF-16 units (the length of a JavaScript string, the one
// Claude Code and ZCode compare), the bytes of the text as a JSON string
// (UTF-8, escapes and quotes included: what a hook that answers in JSON
// carries).
func MeasureWelcome(text string) (characters, bytesRead int) {
	for _, r := range text {
		characters += utf16.RuneLen(r)
	}
	return characters, len(pyjson.Dumps(text, -1))
}

// DelivererWelcome: optional for WelcomeContext (nil if "livraison": false),
// what a custom welcome reads of the deliverer to hand over its session
// without going through the generic template (`delivery.Deliverer` today,
// which satisfies it by its shape).
type DelivererWelcome interface {
	// ServeSignal: hands over an already built signal (ValidateSignal),
	// without going through the rules specific to Claude Code (wake_mode,
	// messaging socket).
	ServeSignal(sig Signal, peerPID int, aPID bool, resume bool) (string, error)
}

// RenderedWelcome: the response of a custom welcome, same shape as the generic
// response of `livraison.Welcome.Start` — named rather than set by hand
// in a `*pyjson.Object`; the edge (`delivery`) serializes it. SessionID:
// known only if WithSessionID (early returns, before the declaration, have
// none).
type RenderedWelcome struct {
	Code          int
	Output        string
	Served        bool
	SessionID     int64
	WithSessionID bool
	// Short: the welcome sheet was replaced for lack of room
	// (BoundWelcome) — the served welcome pushed to Agora says so.
	Short bool
}

// Means: by what and with which reliability a held capability is held.
type Means struct {
	Via         string
	Reliability string
}

// AllMeans: optional, the via and the reliability of each held capability.
type AllMeans interface{ AllMeans() map[string]Means }

// Details: optional, a measured precision (without secret) per
// capability.
type Details interface {
	Detail(id string, ctx any) string
}

// WhyNot: optional, the continuation of "n'implémente pas …" per
// capability.
type WhyNot interface{ WhyNot() map[string]string }

// ShimService: what a hook shim event can ask of the machine's service (the
// local socket), without knowing its protocol: talk to it (with a restart if
// it is stopped), or wait for it. Given by `cmd/agora` to `Shim.Run`
// (the hook shim no longer builds the signal by hand for each tool, but it
// keeps the choice of sending it or not, and the formatting of what it
// receives).
type ShimService interface {
	// Send: exchanges `sig` with the service under the command name
	// `commande`; `relancer`: starts the service once if unreachable. nil:
	// service unavailable.
	Send(command string, sig Signal, timeout time.Duration, relaunch bool) map[string]any
	// Unsubscribed: did `agora off` remember an unsubscription for this session
	// key (a hook shim asks the service rather than importing the
	// `delivery` core to read it itself).
	Unsubscribed(key string) bool
	// Log: a line in the machine's log (~/.agora/journal/agora.log)
	// — a hook shim that declares nothing says so ("hook ignoré :
	// <reason>"), even replayed by hand.
	Log(row string)
}

// PermissionService: the hook shim asks the machine's service to declare a
// permission to Agora and wait for its answer, at most `delai`. Returns the
// service's response (`decision`: "autoriser", "refuser" or absent; `motif`;
// `entree_sha256`), nil if it is unavailable. Optional: a service that does
// not offer it relays nothing.
type PermissionService interface {
	RequestPermission(d PermissionRequest, timeout time.Duration) map[string]any
}

// RepositoryChecker: what the connector can say about the repository of a
// conversation for a hook shim (ZCode: the repositories confirmed by the
// user in the Machines view). Injected rather than imported: the ZCode hook
// shim only knows this contract, not `internal/connector`.
type RepositoryChecker interface {
	RepositoryAllowed(tool, repo, cwd string) (allowed, known bool)
}

// SignalFunc: the shape of a hook shim signal the service processes (that of
// `operations.Signal`, taken here without importing `operations` — `contract` is
// below it in the import chain).
type SignalFunc func(signal any, pid int, aPID bool) (*pyjson.Object, error)

// ExtraSignals: optional, the signals the tool itself adds to the
// machine's service (ZCode: "zcode_depot", which its hook shim asks to know
// whether the conversation's repository is allowed) — it replaces the tool
// name hardwired in the core, which now iterates generically over
// `outils.All`. `v`: the connector (RepositoryChecker is enough); `tools`:
// its full registry, for the needs that look at the other tools (ZCode:
// recognize a conversation the connector itself spawned).
type ExtraSignals interface {
	Signals(v RepositoryChecker, tools []Tool) map[string]SignalFunc
}

// Shim: optional, without capability: the tool's hook events (formerly
// `agora-hook`, `agora-hook-zcode`). `Run` reads the hook input (JSON
// on standard input) and the environment of the calling process for the
// given event, acts (it talks to the service itself through `svc` when
// needed — some events, like the refusal of an `agora` write by a sub-agent,
// never talk to the service), and writes on output and error. Always returns
// 0: a hook never blocks the session nor the tool on an Agora error.
//
// It replaces the original declaration (separate `Signal`/`Output`): it
// assumed that every event goes through a uniform socket round trip, which
// is not the case (`avant-outil`, `stop`: local decision, never a socket) —
// replaced here by what the hook shim really does.
type Shim interface {
	Events() []string
	Run(evt string, stdin []byte, environ []string, svc ShimService, output, errs io.Writer) int
}

// ApprovalJudge: optional, what the tool can say about the approval of a
// folder ("trust"): a path → bool function, or nil.
type ApprovalJudge interface {
	ApprovalJudge() func(path string) bool
}

// ProcessSessions: optional, the tool's processes that carry a living
// session on this machine, pid → session key (Claude Code's registry); used
// for identification by ancestry.
type ProcessSessions interface {
	ProcessSessions() map[int]string
}

// ConnectorWakeup: optional, the connector wakes this session itself (a
// ZCode conversation it spawned, restarted by `zcode --resume`): it needs no
// idle watch, and it listens.
type ConnectorWakeup interface {
	WokenByConnector(key string) bool
}

// Forgetter: optional, forgets the readings of sessions that are no longer
// followed (`oublier(gardees)`); the keys: `pid|cle` for Claude, `cle`
// otherwise (see KeptKey, CompositeKey).
type Forgetter interface {
	Forget(kept map[string]bool)
}

// CompositeKey: optional, the key kept by Forget includes the tool's pid
// (Claude Code: one process carries a single session, `pid|cle`; by default,
// without this capability, only the key — a ZCode process carries several
// sessions, the pid does not designate it).
type CompositeKey interface {
	KeyWithPID() bool
}

// KeptKey: the key of a followed session for Forget.
func KeptKey(s *LocalSession, withPID bool) string {
	if withPID {
		return fmt.Sprintf("%d|%s", s.PID, s.Key)
	}
	return s.Key
}

// Registry: the local snapshot of a tool (Claude Code: the JSON registry of
// its sessions). Opaque to `contract` — each tool knows its own shape and
// retypes it itself (like CustomWelcome.ctx); named rather than a bare
// generic type, to document the intent at the call.
type Registry interface{}

// OpenableRegistry: optional, a snapshot of the tool's local state (Claude
// Code: the JSON registry of its sessions), read only once per round of
// sessions and then passed to each resolution to avoid reading it again for
// each session (it replaces the connector's type assertion
// `o.(*claude.Claude)`). `registre`: the value returned by OpenRegistry,
// or nil (not opened yet: to be read).
type OpenableRegistry interface {
	OpenRegistry() Registry
	LocalSessionWithRegistry(ref SessionRef, registry Registry) (*LocalSession, *No)
}

// Hooks: optional, without capability: the tool's pointer 2 (its hooks set
// in the tool's settings). Install and Remove return, with the error, the
// summary line to display (`agora installer`).
type Hooks interface {
	Install(binary string) (string, error)
	Verify() (string, error)
	Remove() (string, error)
}

// Joins: optional, without capability — what the tool does at the
// connector's startup, once the tool is detected and not excluded
// (RepairHooks), and nowhere else: a status command does not call it. Codex
// starts there, in the background, the client of its daemon (when it joins,
// our still unapproved hooks get approved). Does not block.
type Joins interface {
	Join()
}

// InstallationCleanup: optional, what the tool itself removes at
// installation (for example a legacy skill replaced by the welcome sheet and
// `agora help`); one line per removal, empty slice: nothing to do.
type InstallationCleanup interface {
	CleanInstallation() ([]string, error)
}

// AgoraSkill: optional, without capability: the folder of the tool's `agora`
// skill (Claude Code: `~/.claude/skills/agora`). That is where a v1 skill
// may have stayed, and where the installer removes the minimal skill it used
// to set (no skill is installed any more, the welcome sheet refers to `agora
// aide`). ZCode has none (its skills come from plugins, and Agora never set
// one for it).
type AgoraSkill interface {
	AgoraSkillDir() string
}

// SkillsRead: optional, without capability: the folders where the tool reads
// skills, each in the format `<folder>/<name>/SKILL.md`. The connector looks
// there, read only, for those that describe the old Agora (perimes.Skills)
// to report them; it never writes there.
type SkillsRead interface {
	SkillDirs() []string
}

// ToolGaps: optional, without capability: the general instructions of the
// tool that contradict Agora, and what Agora says about them. The connector
// declares them with the installation (`ecarts` of PUT
// /api/v3/connector/installations); the welcome sheet of a session of the tool shows
// them ("Ce que <outil> te dit autrement"). The texts live here, in the
// adapter, next to the code that knows the tool; the server has none. Agora
// never lifts a limit of the tool there (permissions, sandbox, guards): it
// says how to read its general instructions.
type ToolGaps interface {
	Gaps() []Gap
}

// When a deviation applies (Gap.When).
const (
	GapAlways   = "always"   // any session of the tool
	GapLaunched = "launched" // a session spawned by Agora, or a successor
)

// Gap: an instruction of the tool that contradicts Agora. `Instruction`
// quotes it briefly, `Reading` says in one line what Agora says about it
// (300 characters at most each, the server's bound).
type Gap struct {
	Instruction string
	Reading     string
	When        string
}

// OldHooksCleaner: optional, without capability: the hooks of an earlier
// installation of Agora left in the tool's settings (command containing
// "agora", outside the Go binary's hook shim). `OldHooks` only reads
// (the file, and the commands found); `RemoveOldHooks` removes only
// those, with the user's consent, and returns the summary line.
type OldHooksCleaner interface {
	OldHooks() (file string, commands []string, err error)
	RemoveOldHooks() (string, error)
}

// ExecutableName: optional, without capability: the name of the tool's
// executable (`claude`, `zcode`), looked for at the known locations when the
// service's PATH does not find it.
type ExecutableName interface {
	ExecutableName() string
}

// Declared: what the declaration of a session by the connector itself
// returns — its Agora number and code, the welcome text (identity and
// welcome sheet) to give it at its first turn, and whether the deliverer
// serves it (Wakeup: the wake-up line, like the welcome sheet's).
type Declared struct {
	SessionID int64
	Code      string
	Welcome   string
	Served    bool
	Wakeup    string
}

// DeclaredByConnector: optional, without capability: the tool spawns
// sessions no hook declares (`cursor-agent -p` triggers none, as measured on
// a Windows machine); the connector gives it the means to declare them and
// hand them to the deliverer itself. The signal carries the tool, the
// session key (returned by the tool), its folder, its repository and its
// role — never an Agora identity inherited from the environment.
type DeclaredByConnector interface {
	WireDeclaration(declare func(sig Signal) (Declared, error))
}

// WelcomeSheetByConnector: optional, without capability: the tool serves the
// welcome of its sessions itself (cursor-agent: at the top of the first
// prompt, bounded); the connector gives it the means to read again the
// welcome sheet of a declared session, short or full (`GET
// /api/v3/sessions/{id}/welcome`).
type WelcomeSheetByConnector interface {
	WireWelcomeSheet(read func(sid int64, short bool) (string, error))
}

// TrustByConnector: optional, without capability (the owner's
// decision): the tool requires being told that a folder has the human's
// trust (cursor-agent: otherwise "Workspace Trust Required"). As for Claude
// Code, a folder under a root confirmed in Agora counts as consent; the
// connector gives this judge, the tool refuses any folder it does not
// validate.
type TrustByConnector interface {
	WireTrust(judge func(folder string) bool)
}

// RefusalRepositoryNotApproved: the refusal of a spawn, or of a resumption, in a
// repository the human has not ticked in Agora.
const RefusalRepositoryNotApproved = "project not approved: enable it (agora install --review, or the Machines view)"

// RepositoryApproval: optional, without capability (the owner's decision:
// "a checkbox […] repository by repository"): a tool whose trust the
// connector sets itself (claude-code, cursor-agent) only spawns, and only
// gives trust, in a repository ticked in Agora. The connector gives this
// judge (the git root of the folder → ticked?); without a judge, no
// repository is ticked. Discovery says "à approuver" based on it
// (ApprovalJudge).
type RepositoryApproval interface {
	WireApproval(checked func(repo string) bool)
}

// GlobalMCPPolicy: optional, without capability: a tool that cannot isolate
// its global user-level MCP configuration receives the machine's opt-in
// allowlist (`allowed_global_mcps` in config.json). A nil slice means the key
// is absent and global MCP auditing stays off; a non-nil slice (including an
// empty slice `[]string{}`) enables auditing so any active global MCP server
// outside the list causes a deterministic refusal at launch.
type GlobalMCPPolicy interface {
	WireAllowedGlobalMCPs(allowed []string)
}
