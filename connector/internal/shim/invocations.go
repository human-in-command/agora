package shim

// The detection of `agora` invocations in a Bash command, and the refusal of
// a write run by a sub-agent (extracted from bash.go — this file decides,
// the other analyzes the structure of the script).

import (
	"regexp"
	"strings"

	"agora/connector/internal/pyjson"
)

// SubagentReason: the reason for the refusal.
const SubagentReason = "Agora: refused — a subagent does not write on Agora: " +
	"\"agora %s\" would speak on behalf of the main agent. Report back to your " +
	"main agent, who will write itself; reading remains allowed (agora threads, thread, read, " +
	"requests, help…)."

const command = "agora"

var (
	rePython = regexp.MustCompile(`^python[0-9.]*$`)
	shells   = map[string]bool{"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true, "mksh": true, "ash": true}
)

var reFold = regexp.MustCompile(`(?:^|[\s;&|()])(?:[^\s;&|()]*/)?agora((?:[ \t]+[^\s;&|()<>]+)*)`)

func fallbackInvocations(text string) [][]string {
	var res [][]string
	for _, m := range reFold.FindAllStringSubmatch(text, -1) {
		res = append(res, strings.Fields(m[1]))
	}
	return res
}

// AgoraInvocations follows `invocations_agora`: the calls to the `agora`
// command in a Bash command, the list of their arguments.
func AgoraInvocations(cmd string, depth int) [][]string {
	if depth > 3 || !strings.Contains(cmd, "agora") {
		return nil
	}
	text := withoutHeredocBodies(cmd)
	text = strings.NewReplacer("\\\n", " ").Replace(text)
	text = strings.ReplaceAll(text, "\n", " ; ")
	text = strings.ReplaceAll(text, "$(", " ; ")
	text = strings.ReplaceAll(text, "`", " ; ")
	tokens, err := Shlex(text)
	if err != nil {
		return fallbackInvocations(text)
	}
	var res [][]string
	for _, words := range simpleCommands(tokens) {
		prog, rest, ok := program(words)
		if !ok {
			continue
		}
		name := basename(prog)
		switch {
		case name == command:
			res = append(res, rest)
		case rePython.MatchString(name):
			if script, args := pythonScript(rest); script != "" && basename(script) == command {
				res = append(res, args)
			}
		case shells[name]:
			if script, ok := shellScript(rest); ok && script != "" {
				res = append(res, AgoraInvocations(script, depth+1)...)
			}
		case name == "eval":
			res = append(res, AgoraInvocations(strings.Join(rest, " "), depth+1)...)
		}
	}
	return res
}

// AgoraSubcommand follows `sous_commande_agora`: the command of an `agora`
// call; "" for help or an unknown option.
func AgoraSubcommand(argv []string) string {
	for _, a := range argv {
		if a == "-h" || a == "--help" {
			return ""
		}
	}
	for i := 0; i < len(argv); {
		a := argv[i]
		if a == "-s" || a == "--session" {
			i += 2
			continue
		}
		if a == "--json" || strings.HasPrefix(a, "--session=") {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") {
			return ""
		}
		return a
	}
	return ""
}

// SubagentRefusal follows `refus_sous_agent`: the reason for the refusal if a
// SUB-AGENT (`agent_id` in the input) runs a writing `agora` command; ""
// otherwise. `isWrite(argv, nom)` judges the whole call (`agora bloc
// lire` reads, `agora bloc ajouter` writes).
func SubagentRefusal(data map[string]any, isWrite func(argv []string, name string) bool) string {
	if data == nil || !pyjson.Truthy(data["agent_id"]) {
		return ""
	}
	if s, _ := data["tool_name"].(string); s != "Bash" {
		return ""
	}
	input, _ := data["tool_input"].(map[string]any)
	cmd, _ := input["command"].(string)
	if cmd == "" || !strings.Contains(cmd, command) {
		return ""
	}
	for _, argv := range AgoraInvocations(cmd, 0) {
		if name := AgoraSubcommand(argv); name != "" && isWrite(argv, name) {
			return strings.Replace(SubagentReason, "%s", name, 1)
		}
	}
	return ""
}
