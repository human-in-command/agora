package pi

// Mid-turn delivery: a turn runs `pi --mode rpc` behind a detached relay
// (zcode.RelayMain, the same relay the other stdio engines use), so a message
// posted during the turn is handed to the engine with the RPC command `steer`
// — delivered before Pi's next model call. The relay holds Pi's stdin, so the
// turn survives a restart of the connector, and the new connector plugs back
// into the relay. This file: the pure parts — command lines, markers, and what
// the event stream says about them.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// steerConfirmWait: how long a handed batch waits to be seen in the turn's events
// before the queue takes it back (the turn's end takes it back sooner).
const steerConfirmWait = 30 * time.Minute

// promptLine (pure): the RPC command that starts the turn.
func promptLine(invite string) string {
	b, _ := json.Marshal(map[string]string{"id": "odea-prompt", "type": "prompt", "message": cleanPrompt(invite)})
	return string(b)
}

// launchMarker (pure): a marker at the head of the launch prompt naming the brief
// message the prompt already carries, so that the turn's events show it entered
// and the queue never steers it a second time ("" outside relay mode).
func launchMarker(brief int64, relay bool) string {
	if !relay || brief <= 0 {
		return ""
	}
	return handMarker("launch", []string{strconv.FormatInt(brief, 10)}) + "\n\n"
}

// steerLine (pure): the RPC command that inserts a message into the running turn.
func steerLine(hand, text string) string {
	b, _ := json.Marshal(map[string]string{"id": "odea-steer-" + hand, "type": "steer", "message": text})
	return string(b)
}

// steerText (pure): the text handed to the running turn — a marker the event
// stream echoes (it is how a message is known to have entered), then the
// batch header and the messages. `ids` are the Odea message numbers.
func steerText(hand, header string, ids, texts []string) string {
	parts := []string{handMarker(hand, ids), header}
	return strings.Join(append(parts, texts...), "\n\n")
}

// handMarker (pure): `[odea-hand:<hand> msgs:<id,id>]`.
func handMarker(hand string, ids []string) string {
	return "[odea-hand:" + hand + " msgs:" + strings.Join(ids, ",") + "]"
}

var markerRe = regexp.MustCompile(`\[odea-hand:([0-9A-Za-z_-]+) msgs:([0-9A-Za-z_,.-]*)\]`)

// markersIn (pure): the hands (name → message ids) whose marker the text
// carries, in the order met.
func markersIn(s string) []handSeen {
	var out []handSeen
	for _, m := range markerRe.FindAllStringSubmatch(s, -1) {
		h := handSeen{Hand: m[1]}
		if m[2] != "" {
			h.IDs = strings.Split(m[2], ",")
		}
		out = append(out, h)
	}
	return out
}

// handSeen: a marker found in the turn's events.
type handSeen struct {
	Hand string
	IDs  []string
}

// enteredIDs (pure): the message ids whose marker appears in the user messages of
// a turn's recorded event stream — what the session has really received.
func enteredIDs(output string) map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		if !userMessageLine(line) {
			continue
		}
		for _, h := range markersIn(line) {
			for _, id := range h.IDs {
				out[id] = true
			}
		}
	}
	return out
}

// userMessageLine (pure): an event line that carries a user message
// (message_start or message_end, role user).
func userMessageLine(line string) bool {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") {
		return false
	}
	var ev struct {
		Type    string `json:"type"`
		Message *struct {
			Role string `json:"role"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil {
		return false
	}
	return (ev.Type == "message_start" || ev.Type == "message_end") && ev.Message != nil && ev.Message.Role == "user"
}

// settledLine (pure): the event that says Pi will not continue by itself.
func settledLine(line string) bool {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, `{`) || !strings.Contains(line, "agent_settled") {
		return false
	}
	var ev struct {
		Type string `json:"type"`
	}
	return json.Unmarshal([]byte(line), &ev) == nil && ev.Type == "agent_settled"
}

// rpcArgs (pure): the engine's arguments in RPC mode — the turn arguments with
// `--mode rpc` in place of `--mode json`, and no prompt (sent as a command).
func rpcArgs(t Turn) []string {
	a := turnArgs(t)
	for i := 0; i+1 < len(a); i++ {
		if a[i] == "--mode" {
			a[i+1] = "rpc"
		}
	}
	return a
}

// Placeholders of the relay's own files: the unit (hence the output files) is
// named when the shared base launches the process, so the paths are filled in
// by the launch hook (fillRelayPaths) from the error file it is given.
const (
	phSocket  = "{relay-socket}"
	phErrors  = "{relay-errors}"
	phJournal = "{relay-journal}"
)

// relayArgv (pure): the detached relay's command line around the engine; its
// files are placeholders, `firstLine` the file holding the prompt command.
func relayArgv(self, firstLine string, engine []string) []string {
	argv := []string{self, "__relais-pi", "--socket", phSocket, "--erreurs", phErrors, "--journal", phJournal,
		"--first-line", firstLine, "--"}
	return append(argv, engine...)
}

// isRelayLaunch (pure): the command starts a Pi relay.
func isRelayLaunch(argv []string) bool {
	for _, a := range argv {
		if a == "__relais-pi" {
			return true
		}
	}
	return false
}

// fillRelayPaths (pure): the relay command with its files — socket, errors,
// journal — derived from the turn's error file; returns the socket path. The
// socket gets a short hash name (a Unix socket address is bounded).
func fillRelayPaths(argv []string, errs string) ([]string, string) {
	sum := sha256.Sum256([]byte(errs))
	socket := filepath.Join(filepath.Dir(errs), hex.EncodeToString(sum[:])[:16]+".sock")
	journal := strings.TrimSuffix(errs, ".err") + ".relais.log"
	out := make([]string, len(argv))
	for i, a := range argv {
		switch a {
		case phSocket:
			a = socket
		case phErrors:
			a = errs
		case phJournal:
			a = journal
		}
		out[i] = a
	}
	return out, socket
}

// handsIn (pure): the hands whose marker appears in the user messages of a
// recorded event stream.
func handsIn(output string) map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		if !userMessageLine(line) {
			continue
		}
		for _, h := range markersIn(line) {
			out[h.Hand] = true
		}
	}
	return out
}

// promptRejected (pure): Pi refused the turn's prompt command — no run starts,
// so no `agent_settled` will ever come: the turn is over.
func promptRejected(line string) bool {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") || !strings.Contains(line, `"odea-prompt"`) {
		return false
	}
	var ev struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Success *bool  `json:"success"`
		Data    struct {
			Disposition string `json:"disposition"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil || ev.ID != "odea-prompt" || ev.Type != "response" {
		return false
	}
	return (ev.Success != nil && !*ev.Success) || ev.Data.Disposition == "handled"
}
