package claude

// The Claude Desktop application (`claude-desktop`), detected separately from
// the CLI on the model of `cursor-ide`: a tool of the `claude` family, DETECTED
// only. It spawns nothing, delivers nothing, has no account of its own: its
// credentials (the application's storage) are never read, and a Desktop login
// does not repair the CLI (a real incident). The `claude-code` CLI remains the
// path for spawns.
//
// Locations: ASSUMED, untested (no Windows or macOS machine at hand at the time
// of writing). On Linux there is no official application: nothing is detected.
// The version is not read (starting the application would open a window).

import (
	"path/filepath"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// DesktopTool: the tool name (agent_type).
const DesktopTool = "claude-desktop"

// Desktop: the detection adapter.
type Desktop struct {
	conf       *pyjson.Object
	candidates func() []string
}

// NewDesktop: `conf` is its configuration section (nil: defaults);
// `binaire` forces the location there.
func NewDesktop(m contract.Machine, conf *pyjson.Object, localAppData, home string) *Desktop {
	if conf == nil {
		conf = pyjson.New()
	}
	b := &Desktop{conf: conf}
	b.candidates = func() []string { return desktopCandidates(m.Name(), localAppData, home) }
	return b
}

func (*Desktop) Name() string      { return DesktopTool }
func (*Desktop) ShortName() string { return DesktopTool }
func (*Desktop) Label() string     { return "Claude (application)" }

// desktopCandidates: where to look for the application, the user installation
// first. Pure.
func desktopCandidates(goos, localAppData, home string) []string {
	var out []string
	switch goos {
	case "windows":
		if localAppData != "" {
			out = append(out, filepath.Join(localAppData, "AnthropicClaude", "claude.exe"),
				filepath.Join(localAppData, "Programs", "Claude", "Claude.exe"))
		}
	case "darwin":
		out = append(out, "/Applications/Claude.app/Contents/MacOS/Claude")
		if home != "" {
			out = append(out, filepath.Join(home, "Applications", "Claude.app", "Contents", "MacOS", "Claude"))
		}
	}
	return out
}

// DetectInstallation: the application, otherwise nil without error.
func (b *Desktop) DetectInstallation() (*contract.Installation, error) {
	cands := b.candidates()
	if v := b.conf.Get("binaire"); pyjson.Truthy(v) {
		cands = []string{machine.Expand(pyjson.Str(v))}
	}
	for _, c := range cands {
		if c != "" && machine.IsRegularFile(c) {
			return &contract.Installation{Tool: DesktopTool, Binary: c}, nil
		}
	}
	return nil, nil
}

// LocalSession: the application declares no session to Agora.
func (*Desktop) LocalSession(contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return nil, &contract.No{Reason: "the Claude Desktop app is not connected to Agora (the claude-code CLI is)"}
}

func (*Desktop) Version(*contract.LocalSession) string { return "" }

// WhyNot: no capability, and the reason stated for each.
func (*Desktop) WhyNot() map[string]string {
	const r = "application detected only: the claude-code CLI handles spawns, and its identifiers are separate"
	return map[string]string{
		"agora/session.wake.push":        r,
		"agora/session.pause_on_compact": r,
		"agora/session.context.read":     r,
		"agora/session.model.read":       r,
		"agora/session.busy.read":        r,
		"agora/session.activity.read":    r,
		"agora/session.tokens.read":      r,
		"agora/host.session.spawn":       r,
		"agora/session.terminate":        r,
		"agora/host.sessions.list":       r,
	}
}
