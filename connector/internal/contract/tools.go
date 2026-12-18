// The tools: the Tool interface (mandatory, without capability) and the
// optional capabilities (two methods each: the operation, its precondition).
package contract

import (
	"strings"
	"time"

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
// exhausted plan can warn Odea immediately (`POST /api/v3/connector/out-of-credit`)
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
// shim at each permission it asks; the hook shim declares it to Odea
// through the machine's service (PermissionService), waits for the human's
// answer, and hands it to the tool through AnswerPermission. The connector
// never decides: without an answer from Odea (cut, silent, expired),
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
// Odea's README, spawn and terminate section). Zero: unknown.
type EndOutsideLaunch struct {
	By         string // ModeKey or ModePID
	SessionKey string
	PID        int
	Cwd        string
	SessionID  int64 // the Odea number of the session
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

// AdapterName: optional, the adapter name sent to Odea in the declaration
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
// the `systeme` sub-object. `PID` 0: no pid (Odea refuses a zero pid).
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
// ODEA_SESSION_ID/CODE and process ancestry): Claude Code →
// CLAUDE_CODE_SESSION_ID, ZCode → ZCODE_SESSION_ID, Codex → CODEX_THREAD_ID.
// Each one must also be in the hints of the grammar (connector/grammaire.json):
// the `odea` command forwards only those (tools' tests check it).
type IdentificationHints interface {
	IdentificationVariables() []string
}
