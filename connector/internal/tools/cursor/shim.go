package cursor

// `agora cale cursor-ide <event>`: the IDE's hooks (hooks.go).
//
//   - demarrer (sessionStart): the conversation handed to the service, which
//     declares it and delivers it; its welcome sheet goes into the box, at the
//     head of the first turn (the sessionStart response is untested);
//   - invite (beforeSubmitPrompt), apres-outil (postToolUse): the box collected
//     as `additional_context`;
//   - stop: the box collected as `followup_message`, which restarts a turn.
//
// Exception: the sessionStart of a cursor-agent spawned by the connector
// (AGORA_CURSOR_JOB) declares nothing — the connector did it before the turn —
// and only notes its conversation (attachment.go).
//
// Identity comes only from the input's `conversation_id`: never from an inherited
// AGORA_SESSION_* (a Cursor started from a Claude Code session passes them on to
// its hooks, measured), nor from an inherited AGORA_REPO or AGORA_ROLE. The
// working directory comes from `workspace_roots`: the hook's current directory is
// `~/.cursor`. Always exit code 0 and a JSON object on the output (at worst
// `{}`): a hook never blocks Cursor on an Agora error.

import (
	"fmt"
	"io"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/shim"
)

// startTimeout: declaration, welcome sheet and delivery take-up, service side.
const startTimeout = 45 * time.Second

// maxRestarts: beyond this number of turns chained by followup_message, stop no
// longer restarts (the box waits for the next turn).
const maxRestarts = 5

// Events: contract.Shim.
func (*IDE) Events() []string {
	return []string{"start", "prompt", "after-tool", "stop", "demarrer", "invite", "apres-outil"}
}

// Run: contract.Shim.
func (i *IDE) Run(evt string, stdin []byte, environ []string, svc contract.ShimService, output, errs io.Writer) (code int) {
	rendered := pyjson.New()
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(errs, "agora shim %s %s : %T : %v\n", IDETool, evt, r, r)
			rendered, code = pyjson.New(), 0
		}
		shim.Say(output, pyjson.Dumps(rendered, -1))
	}()
	env := shim.EnvMap(environ)
	data := shim.JSONInput(stdin)
	switch evt {
	case "start", "demarrer":
		i.shimStart(data, env, svc)
	case "prompt", "invite":
		if t := i.letters(data, env, svc); t != "" {
			rendered = pyjson.O("continue", true, "additional_context", t)
		}
	case "after-tool", "apres-outil":
		if t := i.letters(data, env, svc); t != "" {
			rendered = pyjson.O("additional_context", t)
		}
	case "stop":
		// An interrupted turn (status ≠ completed) or a series of restarts
		// (loop_count): the box waits for the next turn, never a restart forced on the
		// user.
		if st := shim.String(data["status"]); st != "" && st != "completed" {
			break
		}
		if n, ok := pyjson.Int(data["loop_count"]); ok && n >= maxRestarts {
			break
		}
		if t := i.letters(data, env, svc); t != "" {
			rendered = pyjson.O("followup_message", t)
		}
	}
	return 0
}

// conversationOf: the input's `conversation_id`, if readable.
func conversationOf(data map[string]any) string {
	c := strings.TrimSpace(shim.String(data["conversation_id"]))
	if !ConversationRe.MatchString(c) {
		return ""
	}
	return c
}

func (i *IDE) shimStart(data map[string]any, env map[string]string, svc contract.ShimService) {
	ignore := func(reason string) { svc.Log("hook ignored: " + reason) }
	if len(data) == 0 {
		ignore("Cursor hook input empty or unreadable (expected JSON object with conversation_id)")
		return
	}
	conv := conversationOf(data)
	if conv == "" {
		ignore("Cursor input missing readable conversation_id: identity comes only from it, never from inherited AGORA_SESSION_*")
		return
	}
	if v := shim.String(data["cursor_version"]); IsCLIVersion(v) || env["CURSOR_INVOKED_AS"] != "" {
		// a turn started by the connector, already declared under its job; its
		// conversation is noted for resumes.
		if job := strings.TrimSpace(env["AGORA_CURSOR_JOB"]); jobRe.MatchString(job) {
			note, err := noteAttachment(i.attachments, job, conv)
			switch {
			case err != nil:
				ignore("spawn " + job + ": conversation not recorded (" + err.Error() + ")")
			case !note:
				ignore("spawn " + job + " already attached to a conversation (cursor-agent started inside its own turn?)")
			default:
				svc.Log("cursor-agent: launch " + job + ", conversation " + contract.Prefix(conv, 8) +
					"… recorded for resumes")
			}
			return
		}
		ignore("interactive cursor-agent (" + v + "): not declared — no turn hook fires there, nothing could " +
			"be delivered to it; the connector declares cursor-agent sessions it spawns itself")
		return
	}
	if pyjson.Truthy(data["is_background_agent"]) {
		ignore("Cursor background agent (" + contract.Prefix(conv, 8) + "…)")
		return
	}
	if env["AGORA_OFF"] == "1" {
		ignore("AGORA_OFF=1")
		return
	}
	if svc.Unsubscribed(conv) {
		ignore("unsubscribed (agora off) for conversation " + contract.Prefix(conv, 8) + "…")
		return
	}
	root := HookRoot(data, env, i.machine.Name())
	if root == "" {
		ignore("neither workspace_roots nor CURSOR_PROJECT_DIR: unknown conversation folder (hook's current directory " +
			"~/.cursor is not its own)")
		return
	}
	pid := pidCursor(i.machine, i.parent())
	if pid == 0 {
		ignore("Cursor process not found in shim ancestry")
		return
	}
	sig := contract.Signal{Tool: IDETool, Key: conv, PID: pid, WithPID: true, Cwd: root, Source: "startup"}
	resp := local.Response(svc.Send(contract.SignalStart, sig, startTimeout, true))
	if resp == nil {
		ignore("connector unreachable (" + i.machine.LogHint() + ")")
		return
	}
	if r := shim.String(resp["refusal"]); r != "" {
		ignore("refused by machine service (" + r + ")")
	}
	if s := strings.TrimSpace(resp.Output()); s != "" {
		if err := deposit(mailboxOf(i.mailboxes, conv), "", s); err != nil {
			svc.Log(fmt.Sprintf("cursor-ide: welcome sheet not deposited for %s… (%v)", contract.Prefix(conv, 8), err))
		}
	}
}

// letters: what the conversation's box is waiting for, collected (empty:
// nothing, or the conversation is not on Agora). Neither network nor service: only
// files, a turn hook must be brief.
func (i *IDE) letters(data map[string]any, env map[string]string, svc contract.ShimService) string {
	conv := conversationOf(data)
	if conv == "" || env["AGORA_OFF"] == "1" || svc.Unsubscribed(conv) {
		return ""
	}
	b := mailboxOf(i.mailboxes, conv)
	l := collect(b)
	if len(l) == 0 {
		return ""
	}
	t := strings.Join(l, "\n\n")
	if name := readSession(b); name != "" {
		t = "Agora — for this conversation (reply with agora -s " + name + " …):\n\n" + t
	}
	return t
}
