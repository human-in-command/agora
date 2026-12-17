// Package claude is the Claude Code adapter (formerly `agora_outil_claude.py`,
// ported as is). Code specific to Claude Code exists only here.
//
// What it reads, read-only:
//   - the registry of live sessions `~/.claude/sessions/<pid>.json`
//     (`sessionId`, `status` busy/idle, `messagingSocketPath`, `version`,
//     `procStart`);
//   - the end of the transcript `~/.claude/projects/*/<sessionId>.jsonl` (model
//     and context of the last assistant message);
//   - `~/.claude/settings.json` (is Odea's PermissionRequest hook set?) and
//     `~/.claude.json` (`projects`: an approved directory). Modified in a single
//     case, when spawning a session in a validated directory that is not yet
//     approved (approval.go).
//
// What it does on Odea's request: spawn a session (`claude --bg`, with
// `--remote-control <name>` if the machine asks for it) and end it
// (`claude stop <job>`); end a session it did not spawn (termination.go).
//
// Delivery (messaging socket, attestation envelope): delivery.go and
// attestation.go (the attested mode, where it comes from, and the refusal to
// deliver without it). Wake-up of dead conversations
// (`claude --resume <key> -p`): conversations.go (the persisted table),
// link.go (feeding it through a hook shim), commands.go (the resume command
// line, pure) and wake.go (the wake-up); wake-up as a background session
// (wake_bg.go), and every claude process started outside the connector's group
// (machine.OutsideService).
//
// Split by responsibility: this file holds the Claude type and its construction.
// See capabilities.go (the adapter's identity and capability methods), version.go
// (version comparison), transcript.go (reading the registry and the transcript of
// a session), registry.go (detection and matching with a session) and
// launch.go (spawn, end, list).
package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

const (
	Tool             = "claude-code"
	MessagingVersion = "2.1.224"
	Envelope         = "cross-session-message"

	// Credentials, ConfigJSON: the paths read by the Anthropic provider
	// (`internal/providers`) — moved from `fournisseurs.go`: they live with the
	// tool, not with the provider.
	Credentials = "~/.claude/.credentials.json"
	ConfigJSON  = "~/.claude.json"
)

var (
	// VersionRe: a version as Claude Code returns it ("2.1.286").
	VersionRe     = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]{0,39}$`)
	bgJobRe       = regexp.MustCompile(`backgrounded\s*·\s*([0-9a-f]{6,16})`)
	jobRe         = regexp.MustCompile(`^[0-9a-f]{6,16}$`)
	endTranscript = []int64{256 * 1024, 2 * 1024 * 1024}
	Permissions   = []string{"bypassPermissions", "acceptEdits", "default", "plan", "auto", "dontAsk"}
	// discardedEnv: what must not leak from the connector into a spawned session.
	discardedEnv = []string{"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "ODEA_SESSION_", "ODEA_OFF"}
)

// Claude: the adapter.
type Claude struct {
	contract.TurnReporter

	machine contract.Machine
	// gitRoot: the git root of a directory ("": none); nil: machine.GitRoot.
	// Replaceable by tests.
	gitRoot func(string) string
	// The repository's tick box in Odea (contract.RepositoryApproval); nil: no
	// repository ticked.
	cmu      sync.Mutex
	checked  func(repo string) bool
	conf     *pyjson.Object
	root     string
	stateDir string

	mu       sync.Mutex
	readings map[string]*reading
	// the sessions the connector serves, by key
	deliveries deliveries.Deliveries

	// The conversations the connector knows (spawned by it, or linked by a hook
	// shim), by job (lmu), and the detached start of a resume turn (replaceable by
	// tests).
	lmu          sync.Mutex
	launchedList map[string]*launchedConversation
	start        func(cmd []string, folder string, env []string, output, errs string) (int, error)
	// By key, the messages that went from waiting into the conversation and have not
	// been collected yet (inputs.go).
	emu     sync.Mutex
	entered map[string][]string
	// The CLI run while waiting for it to finish (spawn, background wake-up, stop/rm
	// of a copy; nil: executer) and the exit from the connector's group (nil: the
	// command as is — New sets machine.OutsideService). Replaceable by tests.
	runCmd     func(cmd []string, folder string, env []string, timeout time.Duration) (int, string, string, error)
	offService func(cmd []string, unit string) []string
	// The ends decided by Odea for conversations outside the table (lmu), and the
	// stopping of a process (nil: machine.Stop; replaceable by tests).
	decidedEnds map[string]bool
	stopProc    func(pid int, start string) (machine.Shutdown, error)
	// (C): Claude's logout on the machine (lmu, logout.go) — the last wake-up
	// blocked on the login, the start of the observed logout, the last trial wake-up.
	loginFailedAt  time.Time
	loggedOutSince time.Time
	probedAt       time.Time
	// (A): the last reading of `claude auth status` (lmu) — when, an explicit "not
	// logged in", the login expiry; and its reader (nil: the CLI; replaceable by
	// tests).
	authReadAt      time.Time
	authNotLoggedIn bool
	authExpiresAt   time.Time
	readAuth        func() (*authStatus, error)
	// immediately reports a 429 / exhausted plan to the server.
	onPlan func(provider, window string, resumed time.Time, detail string)

	// The model catalog cache (the last success and the time of the last attempt),
	// and its injectable reader (tests; the default reads the Anthropic account with
	// the subscription token).
	mmu           sync.Mutex
	modelsRead    []contract.CatalogModel
	modelsTriedAt time.Time
	readAPIModels func() ([]contract.CatalogModel, error)

	// Journal: the service log, injected (New; nil: silent).
	Journal func(string)

	// Background login-watch goroutines started by Launch (logout.go).
	watchMu   sync.Mutex
	watchStop chan struct{}
	watchWg   sync.WaitGroup
}

// ConfigFolder: Claude Code's configuration directory — the ONLY resolution
// point (`installation` and the adapter used to resolve it each on its own, and
// only `installation` respected $CLAUDE_CONFIG_DIR). Order: `claude_dir` from the
// machine configuration, otherwise $CLAUDE_CONFIG_DIR, otherwise ~/.claude.
// Returns an expanded path (~, absolute).
func ConfigFolder(conf *pyjson.Object) string {
	if conf != nil {
		if v := conf.Get("claude_dir"); pyjson.Truthy(v) {
			return machine.Expand(pyjson.Str(v))
		}
	}
	if cd := os.Getenv("CLAUDE_CONFIG_DIR"); cd != "" {
		return machine.Expand(cd)
	}
	return machine.Expand("~/.claude")
}

// New: `OutilClaudeCode(machine, conf)`. `conf`: the tool's section in the
// machine configuration (nil: defaults). `journal`: injected (nil: silent).
func New(m contract.Machine, conf *pyjson.Object, journal func(string)) *Claude {
	if conf == nil {
		conf = pyjson.New()
	}
	stateDir := state.StateDir()
	removeLaunchLeftovers(stateDir)
	c := &Claude{machine: m, conf: conf, root: ConfigFolder(conf),
		stateDir: stateDir,
		readings: map[string]*reading{}, start: startDetached, offService: machine.OutsideService, Journal: journal}
	c.readAPIModels = func() ([]contract.CatalogModel, error) {
		return AnthropicModels(filepath.Join(c.root, ".credentials.json"))
	}
	c.loadLaunched()
	return c
}

// journal: the service log, injected (c.Journal; nil: nothing).
func (c *Claude) journal(format string, a ...any) {
	if c.Journal != nil {
		c.Journal("claude : " + fmt.Sprintf(format, a...))
	}
}
