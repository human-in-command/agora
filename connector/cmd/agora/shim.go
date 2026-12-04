package main

// `agora shim <tool> <event>`: the generic dispatch to the tool's hook shim
// (both hook shims — Claude Code and ZCode — used to be hardcoded in this
// file; they now live in `tools/claude` and `tools/zcode`, behind
// `contract.Shim`). It reads no token and never calls Agora: it talks to the
// service through its local socket, and only the service declares the
// session, reads the welcome sheet and delivers it. Always exit 0 (a code 2
// would block the tool under PreToolUse); an error is a line on the error
// output.
//
// Adding a tool: a `tools/<tool>` package that implements contract.Shim, a
// line in `tools.All` — nothing to touch here.

import (
	"fmt"
	"io"
	"os"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/shim"
	"agora/connector/internal/tools"
)

const shimHelp = `agora shim <tool> <event> — the tools' shim towards the machine's service

agora shim claude demarrer     SessionStart hook of Claude Code (start, resume,
/clear, compaction): the session is entrusted to the service
agora shim claude pause       PreCompact hook: the push suspended during the compact
agora shim claude avant-outil PreToolUse (Bash) hook: refuses the agora writes
of a sub-agent
agora shim zcode demarrer     SessionStart hook of ZCode
agora shim zcode invite       UserPromptSubmit hook of ZCode: gives back the deliverer
and the watch of a resumed conversation if they are missing
agora shim zcode stop         Stop hook of ZCode: gives back the watch command if it
is not running
agora shim cursor-ide demarrer     sessionStart hook of Cursor: the conversation entrusted
to the service (identity: its conversation_id)
agora shim cursor-ide invite       beforeSubmitPrompt hook: the pending messages,
as additional_context
agora shim cursor-ide apres-outil  postToolUse hook: the same, in the middle of a turn
agora shim cursor-ide stop         stop hook: the pending messages, as
followup_message (one more turn)
agora shim gemini avant-outil      PreToolUse (run_command) hook of agy: refuses the agora
writes of a sub-agent
agora shim gemini apres-invocation PostInvocation hook of agy: delivers the pending messages
in the middle of a turn (injectSteps)

The hook's input (JSON) is read on the standard input. No token is read.
`

// localAddress, envoyerSignal: delegated to `internal/shim` (shared with
// `agora wait`, `agora off`, `agora state`, `command`).
func localAddress(m contract.Machine) string { return shim.LocalAddress(m) }

func envoyerSignal(m contract.Machine, name string, sig map[string]any, timeout time.Duration, restart bool) local.Response {
	rep := shim.SendSignal(m, name, sig, timeout, restart)
	if rep == nil {
		return nil
	}
	return local.Response(rep)
}

// toolByName: the adapter whose ShortName() is `name` ("claude", "zcode"…).
func toolByName(m contract.Machine, name string) contract.Tool {
	for _, o := range tools.All(m, pyjson.New(), nil) {
		if o.ShortName() == name {
			return o
		}
	}
	return nil
}

func runShim(m contract.Machine, argv []string, entry io.Reader, output, errs io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil { // never block: neither the session nor the tool
			fmt.Fprintf(errs, "agora shim: %T: %v\n", r, r)
			code = 0
		}
	}()
	for _, a := range argv {
		if a == "--help" || a == "-h" {
			io.WriteString(output, shimHelp)
			return grammar.OK
		}
	}
	if len(argv) != 2 {
		fmt.Fprint(output, "usage: agora shim claude demarrer|pause|avant-outil, or agora shim zcode demarrer|invite|stop → agora shim --help\n")
		return grammar.USAGE
	}
	o := toolByName(m, argv[0])
	c, ok := o.(contract.Shim)
	if !ok || !contract.Contains(c.Events(), argv[1]) {
		fmt.Fprintf(output, "usage: unknown event \"%s %s\" → agora shim --help\n", argv[0], argv[1])
		return grammar.USAGE
	}
	raw, _ := io.ReadAll(entry)
	return c.Run(argv[1], raw, os.Environ(), shim.NewService(m), output, errs)
}
