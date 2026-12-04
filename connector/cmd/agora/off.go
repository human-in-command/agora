package main

// `agora off` and `agora on` (formerly `agora-off`): unsubscribe from Agora
// for a session, and subscribe again. Local subcommands, outside the served
// grammar (they would change the welcome sheet).
//
//	agora off [--session-key KEY | --session-id N]
//	agora on  [--session-key KEY]
//
// `off`: the service stops delivering to the session (nothing is dropped off
// there), the unsubscription mark is set for its key (resumption or
// compaction does not resubscribe it), then the session is detached at
// Agora. Without option: the session of this shell (ancestry, like the
// commands). `on`: the mark is erased; the next start of the conversation
// resubscribes it. Idempotent. Codes: 0 done or nothing to do, 1 failure, 2
// usage.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools"
)

// envHintKey: the session key of the first identification variable of a
// tool (contract.IdentificationHints) set in the environment — ""
// otherwise. Serves as a fallback for `agora off`/`agora on` without
// --session-key (formerly `$CLAUDE_CODE_SESSION_ID` hardcoded).
func envHintKey(m contract.Machine) string {
	for _, o := range tools.All(m, pyjson.New(), nil) {
		io, ok := o.(contract.IdentificationHints)
		if !ok {
			continue
		}
		for _, v := range io.IdentificationVariables() {
			if c := strings.TrimSpace(os.Getenv(v)); c != "" {
				return c
			}
		}
	}
	return ""
}

type offOptions struct {
	key string
	sid int64
	on  bool
}

func readOffOptions(argv []string) (offOptions, string) {
	var o offOptions
	for i := 0; i < len(argv); i++ {
		name, val, with := strings.Cut(argv[i], "=")
		take := func() (string, bool) {
			if with {
				return val, true
			}
			if i+1 < len(argv) {
				i++
				return argv[i], true
			}
			return "", false
		}
		switch name {
		case "--on":
			o.on = true
		case "--session-key":
			v, ok := take()
			if !ok || v == "" {
				return o, "--session-key <key>"
			}
			o.key = v
		case "--session-id":
			v, ok := take()
			n, err := strconv.ParseInt(v, 10, 64)
			if !ok || err != nil || n <= 0 {
				return o, "--session-id <n> (the number on the welcome sheet)"
			}
			o.sid = n
		default:
			return o, "unknown option: " + argv[i]
		}
	}
	if o.key != "" && o.sid != 0 {
		return o, "--session-key or --session-id, not both"
	}
	return o, ""
}

const offHelp = `agora off [--session-key KEY | --session-id N]   unsubscribe (the session of this shell by default)
agora on  [--session-key KEY]                    subscribe again (the key: $CLAUDE_CODE_SESSION_ID by default)
`

// systemHelpText: the system subcommands (outside the served grammar, see
// the comment above) — absent from `agora help` without this reminder,
// although `agora off` refers to it ("back: agora on"). Detail of each:
// `agora <command> --help`.
const systemHelpText = `System (outside the sheet above; detail: agora <command> --help):
version, state, connector, shim, wait,
off, on, install, enroll, uninstall, update
`

func offUsage(output io.Writer, what string) int {
	fmt.Fprintf(output, "usage: %s → agora off --help\n", what)
	return grammar.USAGE
}

func runOn(m contract.Machine, argv []string, output io.Writer) int {
	return runOff(m, append([]string{"--on"}, argv...), output)
}

func runOff(m contract.Machine, argv []string, output io.Writer) int {
	for _, a := range argv {
		if a == "-h" || a == "--help" {
			io.WriteString(output, offHelp)
			return grammar.OK
		}
	}
	o, err := readOffOptions(argv)
	if err != "" {
		return offUsage(output, err)
	}
	key := o.key
	if key == "" && o.sid == 0 {
		key = envHintKey(m)
	}
	if o.on {
		if o.sid != 0 {
			return offUsage(output, "agora on acts on a session key: --session-key, not --session-id")
		}
		if key == "" {
			return offUsage(output, "agora on without --session-key nor $CLAUDE_CODE_SESSION_ID: which session to subscribe again?")
		}
		return removeMark(key, output)
	}
	sig := map[string]any{}
	switch {
	case o.sid != 0:
		sig["session_id"] = o.sid
	case key != "":
		sig["session_key"] = key
	default:
		ind := map[string]any{}
		if g, _ := grammar.Embedded(); g != nil {
			for _, k := range g.Hints {
				if v := os.Getenv(k); v != "" {
					ind[k] = v
				}
			}
		}
		sig["hints"] = ind
	}
	rep := envoyerSignal(m, contract.SignalOff, sig, 30*time.Second, false)
	if rep == nil {
		if key != "" {
			setMark(key, output)
		}
		fmt.Fprintln(output, "connector unreachable: the session is not detached — run agora off again when it is back.")
		return grammar.REFUSAL
	}
	line := func(k string) string { s, _ := rep[k].(string); return s }
	if _, ok := rep["delivery"]; !ok {
		if s := rep.Output(); s != "" {
			fmt.Fprintln(output, s)
		}
		return rep.Code(grammar.REFUSAL)
	}
	if l := line("delivery"); l != "" {
		fmt.Fprintln(output, l)
	}
	if k := line("session_key"); k != "" {
		setMark(k, output)
	} else {
		fmt.Fprintln(output, "unknown session key: the unsubscription is not recorded — if this "+
			"conversation resumes, it will subscribe again.")
	}
	if l := line("detachment"); l != "" {
		fmt.Fprintln(output, l)
	}
	if l := line("repository_question"); l != "" {
		fmt.Fprintln(output, "Project sheet: "+l)
	}
	return rep.Code(grammar.REFUSAL)
}

func setMark(key string, output io.Writer) {
	d := state.OffDir()
	p := filepath.Join(d, state.Safe(key))
	body := pyjson.DumpsAscii(pyjson.O("session_key", key, "by", "agora off",
		"when", time.Now().UTC().Format("2006-01-02T15:04:05Z")))
	err := os.MkdirAll(d, 0o700)
	if err == nil {
		err = os.WriteFile(p, []byte(body), 0o600)
	}
	if err != nil {
		fmt.Fprintf(output, "the unsubscription mark is not set (%s: %v): a resumption "+
			"or a compaction of the conversation would subscribe it again.\n", p, err)
		return
	}
	fmt.Fprintf(output, "unsubscription recorded for the key %s: the resumption or the "+
		"compaction of this conversation will not subscribe it again (back: agora on).\n", key)
}

func removeMark(key string, output io.Writer) int {
	p := filepath.Join(state.OffDir(), state.Safe(key))
	err := os.Remove(p)
	switch {
	case err != nil && !os.IsNotExist(err):
		fmt.Fprintf(output, "the unsubscription mark cannot be erased (%s: %v).\n", p, err)
		return grammar.REFUSAL
	case err == nil:
		fmt.Fprintf(output, "unsubscription mark erased for the key %s: at the next "+
			"start of this conversation (resumption, compaction), the hook "+
			"subscribes it again; a new conversation subscribes on its own.\n", key)
	default:
		fmt.Fprintf(output, "no unsubscription mark for the key %s: nothing to do.\n", key)
	}
	return grammar.OK
}
