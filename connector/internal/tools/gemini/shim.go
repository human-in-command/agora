package gemini

// `agora cale gemini <event>`: the hook shim of Antigravity CLI (`agy`) to the
// machine's connector, for delivery in the middle of a turn and the guard of
// subagents (the human's decision: parity with Claude Code).
//
// Two events:
//   - `apres-invocation` (`PostInvocation`): called by agy after each model step.
//     For a conversation spawned by Agora (`AGORA_GEMINI_JOB`), asks the
//     connector for the messages waiting in its queue and injects them at once
//     into the current turn (`injectSteps: [{userMessage}]`,
//     `terminationBehavior: "force_continue"`). A subagent (`conversationId`
//     different from the main conversation) never consumes the parent's queue.
//   - `avant-outil` (`PreToolUse`, matcher `run_command`): first checks locally
//     whether the command contains an `agora` write; if so, asks the connector and
//     refuses (`decision: "deny"`) when it comes from a subagent. In `agy`,
//     `decision` is mandatory on `PreToolUse` (`{}` means refusal): an Agora
//     session (spawned in bypass) answers `{"decision": "allow"}`, a manual
//     session outside Agora answers `{"decision": "ask"}` (respects agy's "Always
//     Allow" cache).
//
// Always a valid JSON object on standard output and exit code 0.

import (
	"fmt"
	"io"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/shim"
)

// ShimSignal: the local signal sent by `agora cale gemini` to the connector.
const ShimSignal = contract.SignalGeminiShim

const shimTimeout = 3 * time.Second

// Events: contract.Shim.
func (*Agent) Events() []string {
	return []string{"pre-tool", "after-invocation", "avant-outil", "apres-invocation"}
}

// Run: contract.Shim.
func (a *Agent) Run(evt string, stdin []byte, environ []string, svc contract.ShimService, output, errs io.Writer) (code int) {
	env := shim.EnvMap(environ)
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(errs, "agora shim gemini %s : %T : %v\n", evt, r, r)
			if evt == "pre-tool" || evt == contract.GeminiBeforeTool {
				shim.Say(output, defaultDecisionBeforeTool(env))
			} else {
				shim.Say(output, "{}")
			}
			code = 0
		}
	}()
	data := shim.JSONInput(stdin)
	switch evt {
	case "pre-tool", "avant-outil":
		return shimBeforeTool(data, env, svc, output)
	case "after-invocation", "apres-invocation":
		return shimAfterInvocation(data, env, svc, output)
	}
	shim.Say(output, "{}")
	return 0
}

// geminiToolCommand: the shell line of an agy `run_command` call.
func geminiToolCommand(data map[string]any) string {
	tc, _ := data["toolCall"].(map[string]any)
	if tc == nil {
		return ""
	}
	if name := strings.TrimSpace(shim.String(tc["name"])); name != "" && name != "run_command" {
		return ""
	}
	args, _ := tc["args"].(map[string]any)
	if args == nil {
		return ""
	}
	if c := shim.String(args["CommandLine"]); c != "" {
		return c
	}
	return shim.String(args["command"])
}

// firstAgoraWrite: the first writing `agora` subcommand in `cmd`, or "" if
// none. Fails open if the grammar is unreadable.
func firstAgoraWrite(cmd string) string {
	if cmd == "" || !strings.Contains(cmd, "agora") {
		return ""
	}
	g, _ := grammar.Embedded()
	if g == nil {
		return ""
	}
	for _, argv := range shim.AgoraInvocations(cmd, 0) {
		if name := shim.AgoraSubcommand(argv); name != "" && g.Writing(name, argv) {
			return name
		}
	}
	return ""
}

// defaultDecisionBeforeTool: in agy 1.5+, `PreToolUse` requires a non-empty
// `decision` field (`{}` is treated as a refusal). Turns started by Agora go with
// `--dangerously-skip-permissions` (`"allow"`); outside Agora, `"ask"` keeps the
// permission request and the "Always Allow" cache.
func defaultDecisionBeforeTool(env map[string]string) string {
	if strings.TrimSpace(env["AGORA_GEMINI_JOB"]) != "" && env["AGORA_OFF"] != "1" {
		return `{"decision":"allow"}`
	}
	return `{"decision":"ask"}`
}

func shimBeforeTool(data map[string]any, env map[string]string, svc contract.ShimService, output io.Writer) int {
	fallback := defaultDecisionBeforeTool(env)
	job := strings.TrimSpace(env["AGORA_GEMINI_JOB"])
	if job == "" || env["AGORA_OFF"] == "1" {
		shim.Say(output, fallback)
		return 0
	}
	name := firstAgoraWrite(geminiToolCommand(data))
	if name == "" {
		shim.Say(output, fallback)
		return 0
	}
	conv := strings.TrimSpace(shim.String(data["conversationId"]))
	if !ConversationRe.MatchString(conv) {
		shim.Say(output, fallback)
		return 0
	}
	resp := svc.Send(ShimSignal, contract.Signal{Tool: Tool, Key: job, Name: contract.GeminiBeforeTool, Source: conv}, shimTimeout, false)
	if resp != nil && pyjson.Truthy(resp["subagent"]) {
		reason := strings.Replace(shim.SubagentReason, "%s", name, 1)
		shim.Say(output, pyjson.Dumps(pyjson.O("decision", "deny", "reason", reason), -1))
		return 0
	}
	shim.Say(output, fallback)
	return 0
}

func shimAfterInvocation(data map[string]any, env map[string]string, svc contract.ShimService, output io.Writer) int {
	job := strings.TrimSpace(env["AGORA_GEMINI_JOB"])
	if job == "" || env["AGORA_OFF"] == "1" {
		shim.Say(output, "{}")
		return 0
	}
	conv := strings.TrimSpace(shim.String(data["conversationId"]))
	if !ConversationRe.MatchString(conv) {
		shim.Say(output, "{}")
		return 0
	}
	resp := svc.Send(ShimSignal, contract.Signal{Tool: Tool, Key: job, Name: contract.GeminiAfterInvocation, Source: conv}, shimTimeout, false)
	if resp == nil {
		shim.Say(output, "{}")
		return 0
	}
	msg := strings.TrimSpace(shim.String(resp["messages"]))
	if msg == "" {
		shim.Say(output, "{}")
		return 0
	}
	shim.Say(output, pyjson.Dumps(pyjson.O(
		"injectSteps", []any{pyjson.O("userMessage", msg)},
		"terminationBehavior", "force_continue",
	), -1))
	return 0
}

// Signals: contract.ExtraSignals — the local signal of the Gemini hook
// shim.
func (a *Agent) Signals(_ contract.RepositoryChecker, _ []contract.Tool) map[string]contract.SignalFunc {
	return map[string]contract.SignalFunc{
		ShimSignal: a.shimSignal,
	}
}

func (a *Agent) shimSignal(raw any, _ int, _ bool) (*pyjson.Object, error) {
	m, _ := raw.(map[string]any)
	key := strings.TrimSpace(pyjson.Str(m["key"]))
	evt := strings.TrimSpace(pyjson.Str(m["name"]))
	conv := strings.TrimSpace(pyjson.Str(m["source"]))
	if key == "" || !ConversationRe.MatchString(conv) {
		return pyjson.O("code", grammar.OK, "output", ""), nil
	}
	a.mu.Lock()
	c := a.byJob[key]
	if c == nil {
		c = a.convs[key]
	}
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return pyjson.O("code", grammar.OK, "output", ""), nil
	}
	currentOne := c.Conversation
	var turnIDs []string
	if len(c.acpMessages) > 0 {
		turnIDs = append([]string(nil), c.acpMessages...)
	}
	a.mu.Unlock()

	if currentOne == "" {
		a.attach(c, conv, "first turn hook")
		currentOne = conv
	}

	subagent := currentOne != "" && conv != currentOne
	if evt == contract.GeminiBeforeTool {
		return pyjson.O("code", grammar.OK, "output", "", "subagent", subagent), nil
	}
	if evt != contract.GeminiAfterInvocation || subagent {
		return pyjson.O("code", grammar.OK, "output", "", "subagent", subagent), nil
	}

	la, _ := a.deliveries.ByKey(c.Key).(*agentDelivery)
	if la == nil {
		return pyjson.O("code", grammar.OK, "output", ""), nil
	}
	// From the first PostInvocation of a resume turn, the initial prompt of the turn
	// has already entered and been processed by the model: it is acknowledged without
	// waiting for the end of the turn.
	if len(turnIDs) > 0 {
		la.markEntered(turnIDs)
	}
	msg := la.takeInTurn(c)
	return pyjson.O("code", grammar.OK, "output", "", "messages", msg), nil
}

var (
	_ contract.Shim         = (*Agent)(nil)
	_ contract.ExtraSignals = (*Agent)(nil)
)
