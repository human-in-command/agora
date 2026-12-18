package vibe

// A Mistral Vibe turn:
//
//	vibe --prompt <text> --output streaming --auto-approve --trust --workdir <repo>
//	     [--resume <uuid> | --model <alias> [--thinking <level>]]
//	     [--output-dir <dir>] [--max-price <dollars>] [extra args...]
//
// In Vibe 3.1.x, `--output streaming` writes one LLMMessage JSON object per
// line on stdout, and `--output-dir <dir>` writes `<dir>/export.json` (outcome,
// stop_reason, error, session_id, usage, cost_usd, steps, config) plus a copy
// of the session journal in `<dir>/session/` (`meta.json` with
// `stats.context_tokens`, the fill level after the last LLM call).
//
// When running against Vibe 2.22.x (where `--output-dir`, `--model`, and
// `--thinking` are absent), the adapter omits those flags, passes the model via
// `VIBE_ACTIVE_MODEL`, and reads session metadata from
// `$VIBE_HOME/logs/session/*/meta.json`.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"agora/connector/internal/tools/turnspine"
)

// Turn: what a turn asks of the `vibe` CLI.
type Turn struct {
	Invite               string
	Folder               string
	Resumption           string // Vibe session UUID to resume; "": new session
	Args                 []string
	Model                string
	Thinking             string // reasoning/thinking level (`low`, `medium`, `high`, ...)
	OutputDir            string // per-turn export directory (Vibe 3.x `--output-dir`)
	MaxPrice             string // optional `--max-price` cap from machine config
	SupportsModelFlag    bool
	SupportsOutputDir    bool
	SupportsThinkingFlag bool
}

// placedOptions: options set by the connector on each turn; stripped if also
// present in machine `args`.
var placedOptions = []string{
	"--prompt", "-p", "--prompt-file", "--output", "--output-dir",
	"--auto-approve", "--yolo", "--trust", "--workdir",
	"--resume", "-c", "--continue", "--model", "--thinking", "--worktree",
}

// thinkingRe: valid thinking level token (`off`, `low`, `medium`, `high`, `xhigh`, `max`).
var thinkingRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,19}$`)

func argsWithoutPlaced(args []string) []string {
	takesValue := map[string]bool{
		"--prompt": true, "-p": true, "--prompt-file": true, "--output": true,
		"--output-dir": true, "--workdir": true, "--resume": true,
		"--model": true, "--thinking": true, "--worktree": true,
	}
	var out []string
	for n := 0; n < len(args); n++ {
		a := args[n]
		name, _, equal := strings.Cut(a, "=")
		if slices.Contains(placedOptions, name) {
			if takesValue[name] && !equal && n+1 < len(args) && !strings.HasPrefix(args[n+1], "-") {
				n++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

func hasArg(args []string, flag string) bool {
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if name == flag {
			return true
		}
	}
	return false
}

// turnArgs: builds CLI arguments for a Vibe headless turn.
func turnArgs(t Turn) []string {
	a := []string{
		"--prompt", cleanPrompt(t.Invite),
		"--output", "streaming",
		"--auto-approve",
		"--trust",
		"--workdir", t.Folder,
	}
	if t.Resumption != "" {
		a = append(a, "--resume", t.Resumption)
	} else {
		if t.Model != "" && t.SupportsModelFlag {
			a = append(a, "--model", t.Model)
		}
		if t.Thinking != "" && t.SupportsThinkingFlag {
			a = append(a, "--thinking", t.Thinking)
		}
	}
	if t.OutputDir != "" && t.SupportsOutputDir {
		a = append(a, "--output-dir", t.OutputDir)
	}
	extra := argsWithoutPlaced(t.Args)
	if t.MaxPrice != "" && !hasArg(extra, "--max-price") {
		a = append(a, "--max-price", t.MaxPrice)
	}
	return append(a, extra...)
}

// VibeCommand (pure): validates and constructs the CLI argv for a turn.
func VibeCommand(goos, bin string, t Turn) ([]string, error) {
	if t.Model != "" {
		if err := ModelAllowed(t.Model); err != nil {
			return nil, err
		}
	}
	if t.Thinking != "" && !thinkingRe.MatchString(t.Thinking) {
		return nil, fmt.Errorf("unreadable thinking level %q for vibe", t.Thinking)
	}
	if t.Resumption != "" && !SessionRe.MatchString(t.Resumption) {
		return nil, fmt.Errorf("unreadable vibe session %q", t.Resumption)
	}
	if n, max := promptSize(t.Invite, goos), maxPrompt(goos); n > max {
		return nil, fmt.Errorf("prompt of %d %s exceeds limit of %d (%s): never truncated silently",
			n, promptUnit(goos), max, goos)
	}
	return append([]string{bin}, turnArgs(t)...), nil
}

// FindSessionInDir (pure filesystem scan): locates the Vibe session directory
// under `sessionsDir` (`$VIBE_HOME/logs/session`) created or updated by a turn
// in `folder` at or after `since`. Prefers an exact `message_id` match in
// `messages.jsonl` (collision-free across concurrent sessions in the same
// repository), falling back to the newest unclaimed matching session directory.
func FindSessionInDir(sessionsDir, folder string, since time.Time, messageIDs []string, claimed map[string]bool) Result {
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		return Result{}
	}
	cleanFolder := filepath.Clean(folder)
	cutoff := since.Add(-2 * time.Second)

	type candidate struct {
		dir   string
		mtime time.Time
		meta  Result
	}
	var cands []candidate
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(sessionsDir, e.Name())
		metaPath := filepath.Join(dir, "meta.json")
		st, err := os.Stat(metaPath)
		if err != nil {
			continue
		}
		if !since.IsZero() && st.ModTime().Before(cutoff) {
			continue
		}
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		if cleanFolder != "" && !metaMatchesFolder(raw, cleanFolder) {
			continue
		}
		m := ParseSessionMeta(raw)
		if m.Session == "" {
			continue
		}
		cands = append(cands, candidate{dir: dir, mtime: st.ModTime(), meta: m})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mtime.After(cands[j].mtime) })

	if len(messageIDs) > 0 {
		for _, c := range cands {
			if messagesFileContainsAny(filepath.Join(c.dir, "messages.jsonl"), messageIDs) {
				return c.meta
			}
		}
	}
	for _, c := range cands {
		if !claimed[c.meta.Session] {
			return c.meta
		}
	}
	return Result{}
}

func metaMatchesFolder(raw []byte, cleanFolder string) bool {
	var doc struct {
		Environment struct {
			WorkingDirectory string `json:"working_directory"`
		} `json:"environment"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Environment.WorkingDirectory == "" {
		return false
	}
	return filepath.Clean(doc.Environment.WorkingDirectory) == cleanFolder
}

func messagesFileContainsAny(path string, ids []string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	content := string(b)
	for _, id := range ids {
		if id != "" && strings.Contains(content, id) {
			return true
		}
	}
	return false
}

// -- the turn process and the small error helpers live in the shared spine ---

type currentTurn = turnspine.Turn

var outputsWait = turnspine.OutputsWait

func startTurn(argv []string, folder string, env []string) (currentTurn, error) {
	return turnspine.Start(argv, folder, env)
}

func startTurnOnFiles(argv []string, folder string, env []string, output, errs string) (currentTurn, error) {
	return turnspine.StartOnFiles(argv, folder, env, output, errs)
}

func readQueue(path string, max int) string   { return turnspine.ReadQueue(path, max) }
func summary(s, fallback string) string       { return turnspine.Summary(s, fallback) }
func endErrors(s string) string               { return turnspine.EndErrors(s) }
func exitCode(err error) string               { return turnspine.ExitCode(err) }
func withErrors(err error, errs string) error { return turnspine.WithErrors(err, errs) }
