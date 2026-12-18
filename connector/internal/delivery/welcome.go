// The welcome of a session: what the hook shims send to the service (local
// socket). Claude Code: `demarrer` (SessionStart),
// taken as is from `Welcome` (agora_livraison.py). ZCode: `demarrer`
// (SessionStart, and UserPromptSubmit when the deliverer is missing): what
// `agora-hook-zcode` did itself over HTTP with the token, done here with the
// machine's token; the hook shim reads no token any more.
//
// Split by responsibility: this file carries the Welcome type and its
// construction. See pure.go (reading the raw signal, formatting, pure
// functions), operations.go (demarrer, declarer, livrer) and loop.go
// (retrying, the loop).
package delivery

import (
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// Settings of the welcome.
var (
	Sources         = []string{"startup", "resume", "clear", "compact", "fork"}
	permissionModes = []string{"default", "plan", "acceptEdits", "auto", "dontAsk", "bypassPermissions"}
	welcomeWaitMu   = 24 * 3600.0 // a declaration waiting for Odea, at most
)

// Welcome: what the hook shims send to the service.
type Welcome struct {
	Call      Call
	Machine   contract.Machine
	Deliverer *Deliverer // nil: "livraison": false
	// Tools: the registry of adapters, available even without delivery
	// ("livraison": false: Deliverer is nil, but the declaration of sessions
	// goes on). If empty, falls back on the Deliverer's.
	Tools     []contract.Tool
	ToolState func(string) string
	Journal   func(string)
	Clock     func() float64
	Root      func(string) string
	// Project: the declared project root of a folder (git root, or an approved
	// plain folder); nil: Root.
	Project func(string) string
	Remote  func(string) string
	Head    func(string) (string, string)
	Merged  func(cwd, branch, sha string) (bool, string, int)
	// URL: what the ZCode welcome quotes (its error messages).
	URL string
	// Binary: the path of `odea`, for the ZCode watch command.
	Binary string
	// PushServed: push to Odea the welcome served to each session
	// (served.go); the connector sets it, trials do not.
	PushServed bool
	// LaunchPermission: the permission mode with which the connector
	// spawns the sessions of the tool (`tools.<outil>.permission`); nil:
	// unknown (the permissions line stays silent).
	LaunchPermission func(tool string) string
	// OnDeclaration: notifies SessionsLoop as soon as a session is
	// declared.
	OnDeclaration func()

	mu            sync.Mutex
	Stop          *Event
	pending       []*waiting
	modes         map[int64]saidMode // the mode told to the welcome, per session
	baselines     map[int64]*sessionBaseline
	baselineByKey map[string]int64
}

// tool: the adapter `nom` (agent_type), or nil (formerly outilZCode).
func (a *Welcome) tool(name string) contract.Tool {
	for _, o := range a.Tools {
		if o.Name() == name {
			return o
		}
	}
	if a.Deliverer != nil {
		return a.Deliverer.Tools[name]
	}
	return nil
}

type waiting struct {
	sig   contract.Signal
	repo  string
	since float64
}

// NewWelcome: with the defaults.
func NewWelcome(call Call, m contract.Machine, l *Deliverer) *Welcome {
	start := time.Now()
	return &Welcome{
		Call: call, Machine: m, Deliverer: l,
		Root: machine.GitRoot, Remote: machine.PrimaryRemote,
		Head: machine.MainBranchHead, Merged: machine.MainBranchMerged,
		Stop:  NewEvent(),
		Clock: func() float64 { return time.Since(start).Seconds() },
	}
}

func (a *Welcome) journal(m string) {
	if a.Journal != nil {
		a.Journal(m)
	}
}

// Record: the log of the welcome, for the tool capabilities
// (contract.CustomWelcome) that compose their own welcome outside this
// package.
func (a *Welcome) Record(m string) { a.journal(m) }

func (a *Welcome) toolState(n string) string {
	if a.ToolState == nil {
		return ""
	}
	return a.ToolState(n)
}

// -- contract.WelcomeContext -------------------------------------------
//
// What a tool with a custom welcome (contract.CustomWelcome) reads of
// the generic welcome that calls it, typed — it replaces the unchecked
// assertion to `*Welcome` that `ctx any` imposed on the tool (an `*Welcome`
// satisfies the interface by its shape, with no cast here either).

// RootOf: contract.WelcomeContext — the repository root of `cwd` (the
// Root field, named so as not to clash with it).
func (a *Welcome) RootOf(cwd string) string { return a.projectRoot(cwd) }

// projectRoot: the root of the project a session declares itself in — the
// approved folder outside git (Project, wired by the connector), otherwise
// the git root. "" when the folder is in no project.
func (a *Welcome) projectRoot(cwd string) string {
	if a.Project != nil {
		return a.Project(cwd)
	}
	return a.Root(cwd)
}

// Do: contract.WelcomeContext — a call to Odea (the Call field).
func (a *Welcome) Do(method, path string, body any, timeout time.Duration, session int64) (any, error) {
	return a.Call(method, path, body, timeout, session)
}

// WelcomeSheetPath: contract.WelcomeContext — the path of the welcome sheet, the
// one of all tools (WelcomeSheetPath, pure.go).
func (a *Welcome) WelcomeSheetPath(sid int64, source string) string {
	return WelcomeSheetPath(sid, source)
}

// AgoraAddress: contract.WelcomeContext — the URL field.
func (a *Welcome) AgoraAddress() string { return a.URL }

// BinaryPath: contract.WelcomeContext — the Binary field.
func (a *Welcome) BinaryPath() string { return a.Binary }

// ValidateSignal: contract.WelcomeContext — validates again an already built
// contrat.Signal (ReadSignal, signal.go), as for a signal coming from a hook
// shim.
func (a *Welcome) ValidateSignal(sig contract.Signal) (contract.Signal, error) {
	return ReadSignal(sig)
}

// DelivererOf: contract.WelcomeContext — the deliverer (nil: "livraison":
// false), typed without exposing *Deliverer.
func (a *Welcome) DelivererOf() contract.DelivererWelcome {
	if a.Deliverer == nil {
		return nil
	}
	return a.Deliverer
}
