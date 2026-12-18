package contract

import ()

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
// summary line to display (`odea installer`).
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
// `odea help`); one line per removal, empty slice: nothing to do.
type InstallationCleanup interface {
	CleanInstallation() ([]string, error)
}

// AgoraSkill: optional, without capability: the folder of the tool's `odea`
// skill (Claude Code: `~/.claude/skills/agora`). That is where a v1 skill
// may have stayed, and where the installer removes the minimal skill it used
// to set (no skill is installed any more, the welcome sheet refers to `agora
// aide`). ZCode has none (its skills come from plugins, and Odea never set
// one for it).
type AgoraSkill interface {
	AgoraSkillDir() string
}

// SkillsRead: optional, without capability: the folders where the tool reads
// skills, each in the format `<folder>/<name>/SKILL.md`. The connector looks
// there, read only, for those that describe the old Odea (perimes.Skills)
// to report them; it never writes there.
type SkillsRead interface {
	SkillDirs() []string
}

// ToolGaps: optional, without capability: the general instructions of the
// tool that contradict Odea, and what Odea says about them. The connector
// declares them with the installation (`ecarts` of PUT
// /api/v3/connector/installations); the welcome sheet of a session of the tool shows
// them ("Ce que <outil> te dit autrement"). The texts live here, in the
// adapter, next to the code that knows the tool; the server has none. Odea
// never lifts a limit of the tool there (permissions, sandbox, guards): it
// says how to read its general instructions.
type ToolGaps interface {
	Gaps() []Gap
}

// When a deviation applies (Gap.When).
const (
	GapAlways   = "always"   // any session of the tool
	GapLaunched = "launched" // a session spawned by Odea, or a successor
)

// Gap: an instruction of the tool that contradicts Odea. `Instruction`
// quotes it briefly, `Reading` says in one line what Odea says about it
// (300 characters at most each, the server's bound).
type Gap struct {
	Instruction string
	Reading     string
	When        string
}

// OldHooksCleaner: optional, without capability: the hooks of an earlier
// installation of Odea left in the tool's settings (command containing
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
// returns — its Odea number and code, the welcome text (identity and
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
// role — never an Odea identity inherited from the environment.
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
// Code, a folder under a root confirmed in Odea counts as consent; the
// connector gives this judge, the tool refuses any folder it does not
// validate.
type TrustByConnector interface {
	WireTrust(judge func(folder string) bool)
}

// RefusalRepositoryNotApproved: the refusal of a spawn, or of a resumption, in a
// repository the human has not ticked in Odea.
const RefusalRepositoryNotApproved = "project not approved: enable it (odea install --review, or the Machines view)"

// RepositoryApproval: optional, without capability (the owner's decision:
// "a checkbox […] repository by repository"): a tool whose trust the
// connector sets itself (claude-code, cursor-agent) only spawns, and only
// gives trust, in a repository ticked in Odea. The connector gives this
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
