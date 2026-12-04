// The adapter's identity and capability methods (capabilities = methods of the
// adapter).
package claude

import (
	"agora/connector/internal/contract"
	"agora/shared/toolcompat"
)

func (*Claude) Name() string        { return Tool }
func (*Claude) ShortName() string   { return "claude" }
func (*Claude) Label() string       { return "Claude Code" }
func (*Claude) Providers() []string { return []string{"anthropic"} }

// TestedRange declares the inclusive SemVer range of Claude Code CLI versions
// tested with this adapter.
func (*Claude) TestedRange() toolcompat.VersionRange {
	return toolcompat.VersionRange{Min: MessagingVersion, Max: "2.9.999"}
}

// WelcomeCap: contract.WelcomeCap — 10,000 characters: beyond that,
// Claude Code only shows a 2 KB preview of the SessionStart hook output (see the
// header of `test_fiche_legere.py`). No known byte limit.
func (*Claude) WelcomeCap() (int, int) { return 10000, 0 }

// Listening, AckOnInput, ReplyFooter: contract.DeliveryProperties. Dropping a
// message proves the session is listening (its messaging); and each message
// carries the footer "Répondre dans le fil : agora ecrire …", as with the other
// tools: Claude Code's envelope pushes towards SendMessage. The acknowledgement
// waits for the real entry (inputs.go) — a message waiting on the machine stays
// "delivered, not read".
func (*Claude) Listening() bool   { return true }
func (*Claude) AckOnInput() bool  { return true }
func (*Claude) ReplyFooter() bool { return true }

// WhyNot: the rest of "does not implement compacter()".
func (*Claude) WhyNot() map[string]string {
	return map[string]string{"agora/session.compact.trigger": "Claude Code only compacts externally in -p/SDK mode, no path for " +
		"an interactive session"}
}

// AllMeans: the `@implementation` of each capability.
func (*Claude) AllMeans() map[string]contract.Means {
	o := contract.Observed
	return map[string]contract.Means{
		"agora/session.wake.push":         {Via: viaMessaging, Reliability: messagingReliability},
		"agora/session.pause_on_compact":  {Via: "PreCompact hook: agora cale claude pause", Reliability: o},
		"agora/session.context.read":      {Via: "session transcript: usage of the last assistant message (input + cache)", Reliability: o},
		"agora/session.model.read":        {Via: "session transcript: model of the last assistant message", Reliability: o},
		"agora/session.busy.read":         {Via: "registry ~/.claude/sessions/<pid>.json: status busy (in turn), idle/waiting/shell (idle; shell: a background job)", Reliability: o},
		"agora/session.activity.read":     {Via: "registry ~/.claude/sessions/<pid>.json: status busy → working, waiting → waiting (waitingFor; permission prompt: pending call read from transcript), idle → idle, shell → idle \"background job\"; since statusUpdatedAt", Reliability: o},
		"agora/session.tokens.read":       {Via: "session transcript: sum of message.usage, one count per message, excluding subagents", Reliability: o},
		"agora/session.permission.answer": {Via: "PermissionRequest hook: agora cale claude permission (human answer in Agora; without it, terminal dialog stays)", Reliability: o},
		"agora/host.session.spawn":        {Via: "claude --bg [--remote-control <name>]: background session (Remote Control only if configured: tools.claude-code.remote_control)", Reliability: o},
		"agora/session.terminate":         {Via: viaTerminate, Reliability: o},
		"agora/host.sessions.list":        {Via: "registry ~/.claude/sessions/<pid>.json (alive processes)", Reliability: o},
	}
}

// spawned: `claude stop`; not spawned by Agora, its process is found in the
// registry (termination.go).
const viaTerminate = "claude stop <job>; not spawned: process from ~/.claude/sessions registry " +
	"(key or pid, start verified), SIGTERM then SIGKILL"

// Detail: `precision_livrer` (an open delivery only).
func (c *Claude) Detail(id string, ctx any) string {
	s, _ := ctx.(*contract.LocalSession)
	if id != "agora/session.wake.push" || s == nil {
		return ""
	}
	if liv := c.deliveries.De(s); liv != nil {
		return liv.Detail()
	}
	return ""
}

// AnnounceCompaction: push is suspended during a compaction.
func (c *Claude) AnnounceCompaction(*contract.LocalSession) (bool, error) { return true, nil }

// AnnounceCompactionCondition: the PreCompact hook is set.
func (c *Claude) AnnounceCompactionCondition(*contract.LocalSession) string {
	if !PrecompactPlaced(c.root) {
		return "Agora PreCompact hook missing from ~/.claude/settings.json (re-run agora install)"
	}
	return ""
}
