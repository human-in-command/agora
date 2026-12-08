// Reading the registry and the transcript of a session: context, model, turn
// state, and whether the PreCompact hook is set.
package claude

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

type reading struct {
	transcript string
	de         string
	seen       [2]int64
	hasSeen    bool
	usage      *usage
	account    *tokenCount
	// the requested permission, read for this (size, date) of the transcript.
	seenPerm                  [2]int64
	permTool, permDescription string
}

type usage struct {
	model string
	total int64
	at    string // when the value was taken (ISO)
}

// TranscriptUsage follows `usage_du_transcript`: (model, context, date) of
// the LAST assistant message of a transcript tail; ok false otherwise.
func TranscriptUsage(text string) (string, int64, string, bool) {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimRight(lines[i], "\r")
		if !strings.Contains(l, `"assistant"`) || !strings.Contains(l, `"usage"`) {
			continue
		}
		v, err := pyjson.Load([]byte(l))
		if err != nil {
			continue
		}
		d := pyjson.Obj(v)
		if t, _ := d.Get("type").(string); d == nil || t != "assistant" || pyjson.Truthy(d.Get("isSidechain")) {
			continue
		}
		m := pyjson.Obj(d.Get("message"))
		u := pyjson.Obj(m.Get("usage"))
		model, ok := m.Get("model").(string)
		if !ok || strings.HasPrefix(model, "<") || u.Len() == 0 {
			continue
		}
		var total int64
		good := true
		for _, k := range []string{"input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"} {
			x := u.Get(k)
			if !pyjson.Truthy(x) {
				continue
			}
			n, ok := pyInt(x)
			if !ok {
				good = false
				break
			}
			total += n
		}
		if !good {
			continue
		}
		// the value is that of THIS message — its timestamp is its own (after a
		// compaction, it is what dates the figure).
		at, _ := d.Get("timestamp").(string)
		return model, total, at, true
	}
	return "", 0, "", false
}

// pyInt: `int(v)` on a JSON value (integer, truncated float, text).
func pyInt(v any) (int64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case json.Number:
		if n, err := strconv.ParseInt(string(x), 10, 64); err == nil {
			return n, true
		}
		if f, err := x.Float64(); err == nil {
			return int64(f), true
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

// pyIntValue: like pyInt, narrowed to platform int via strconv.Atoi.
func pyIntValue(v any) (int, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case json.Number:
		if n, err := strconv.Atoi(string(x)); err == nil {
			return n, true
		}
		if f, err := x.Float64(); err == nil {
			return int(f), true
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n, true
		}
	}
	return 0, false
}

// RegistryInTurn follows `en_tour_du_registre`: busy → true; idle, waiting
// (the session waits for someone) and shell → false, otherwise unknown. Claude
// Code also writes `shell` and `waiting`. `shell` is not a turn — the turn is
// over, a job runs in the background (a foreground command leaves `busy`,
// checked).
func RegistryInTurn(e *pyjson.Object) (bool, bool) {
	st, _ := e.Get("status").(string)
	switch st {
	case "busy":
		return true, true
	case "idle", "waiting", "shell":
		return false, true
	}
	return false, false
}

// waitingRe: a `waitingFor` that is repeated as is ("dialog open", "input
// needed", "sandbox request"); anything else — a tool name, a command — does not
// leave the machine.
var waitingRe = regexp.MustCompile(`^[a-z][a-z ]{0,38}[a-z]$`)

// RegistryActivity: the activity of a registry entry. busy → working
// ("tour"), shell → inactive ("job de fond": turn over, a job runs in the
// background), waiting → waiting (its `waitingFor` if it is a plain label), idle
// → inactive; otherwise unknown. Since: `statusUpdatedAt`, in milliseconds.
func RegistryActivity(e *pyjson.Object) (contract.Activity, bool) {
	st, _ := e.Get("status").(string)
	var a contract.Activity
	switch st {
	case "busy":
		a = contract.Activity{State: contract.ActivityWorking, Detail: "tour"}
	case "shell":
		a = contract.Activity{State: contract.ActivityIdle, Detail: "job de fond"}
	case "waiting":
		a = contract.Activity{State: contract.ActivityWaiting}
		if w, _ := e.Get("waitingFor").(string); waitingRe.MatchString(w) {
			a.Detail = w
		}
	case "idle":
		a = contract.Activity{State: contract.ActivityIdle}
	default:
		return contract.Activity{}, false
	}
	if ms, ok := pyInt(e.Get("statusUpdatedAt")); ok && ms > 0 {
		a.Since = ISODate(time.UnixMilli(ms))
	}
	return a, true
}

func endOfFile(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if _, err := f.Seek(max(0, st.Size()-size), 0); err != nil {
		return "", err
	}
	var b bytes.Buffer
	if _, err := b.ReadFrom(f); err != nil {
		return "", err
	}
	return strings.ToValidUTF8(b.String(), "�"), nil
}

// placedPauseRe: the Go hook shim of PreCompact, `…/agora cale claude pause`, or
// on Windows `…/agora.exe cale claude pause` (quotes possible).
var placedPauseRe = regexp.MustCompile(`agora(\.exe)?["']? (cale|shim) claude pause`)

// PrecompactPlaced follows `precompact_pose`: is Agora's PreCompact hook set in
// `<root>/settings.json`? Recognized: `agora cale claude pause`.
func PrecompactPlaced(root string) bool { return placedHook(root, "PreCompact", placedPauseRe) }

// placedHook: is a hook of the event `evt` whose command matches `re` set in
// `<root>/settings.json`?
func placedHook(root, evt string, re *regexp.Regexp) bool {
	b, err := os.ReadFile(filepath.Join(root, "settings.json"))
	if err != nil {
		return false
	}
	v, err := pyjson.Load(b)
	if err != nil {
		return false
	}
	for _, g := range pyjson.List(pyjson.Obj(pyjson.Obj(v).Get("hooks")).Get(evt)) {
		for _, h := range pyjson.List(pyjson.Obj(g).Get("hooks")) {
			cmd, ok := pyjson.Obj(h).Get("command").(string)
			if !ok {
				continue
			}
			if re.MatchString(cmd) {
				return true
			}
		}
	}
	return false
}

// Projects follows `projets`: `~/.claude.json` `projects` key, only READ.
func Projects(path string) *pyjson.Object {
	b, err := os.ReadFile(path)
	if err != nil {
		return pyjson.New()
	}
	v, err := pyjson.Load(b)
	if err != nil {
		return pyjson.New()
	}
	p := pyjson.Obj(pyjson.Obj(v).Get("projects"))
	if p == nil {
		return pyjson.New()
	}
	return p
}

// IsApproved: the directory ITSELF has `hasTrustDialogAccepted: true` in
// `projects`. Claude Code's trust does not propagate to subdirectories
// (`claude --bg` refused with "Workspace not trusted" in a repository of
// ~/projects while ~/projects is approved) — no more inheritance from an
// ancestor. The path is compared as is, cleaned (trailing separator), and with
// forward slashes (Claude Code's keys on Windows: "C:/Users/…").
func IsApproved(path string, projects *pyjson.Object) bool {
	if path == "" {
		return false
	}
	clean := filepath.Clean(path)
	for _, d := range []string{path, clean, filepath.ToSlash(clean)} {
		if b, ok := pyjson.Obj(projects.Get(d)).Get("hasTrustDialogAccepted").(bool); ok && b {
			return true
		}
	}
	return false
}

func readKey(s *contract.LocalSession) string { return contract.KeptKey(s, true) }

func (c *Claude) reading(s *contract.LocalSession) *reading {
	k := readKey(s)
	l := c.readings[k]
	if l == nil {
		l = &reading{}
		c.readings[k] = l
	}
	return l
}

// Forget: the reads of the sessions that are no longer followed.
func (c *Claude) Forget(keptList map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.readings {
		if !keptList[k] {
			delete(c.readings, k)
		}
	}
}

func (c *Claude) transcript(s *contract.LocalSession) string {
	l := c.reading(s)
	if l.de == s.Key && l.transcript != "" && exists(l.transcript) {
		return l.transcript
	}
	var foundSet []string
	if s.Key != "" {
		foundSet, _ = filepath.Glob(filepath.Join(escapedGlob(c.root, c.machine.Name()), "projects", "*", escapedGlob(s.Key, c.machine.Name())+".jsonl"))
		sort.Strings(foundSet)
	}
	l.transcript, l.de = "", s.Key
	if len(foundSet) > 0 {
		l.transcript = foundSet[0]
	}
	l.hasSeen, l.usage, l.account = false, nil, nil
	return l.transcript
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// ISODate: an instant in ISO 8601 UTC, the form Agora reads back (the fallback
// for a transcript without a timestamp: its modification date).
func ISODate(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000Z")
}

func (c *Claude) usage(s *contract.LocalSession) *usage {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.transcript(s)
	l := c.reading(s)
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return l.usage
	}
	key := [2]int64{st.Size(), st.ModTime().UnixNano()}
	if !l.hasSeen || key != l.seen {
		var u *usage
		for _, end := range endTranscript {
			text, err := endOfFile(path, end)
			if err != nil {
				return l.usage
			}
			if m, t, at, ok := TranscriptUsage(text); ok {
				// no timestamp in the line — the transcript has just been written, its
				// modification date is the freshness.
				if at == "" {
					at = ISODate(st.ModTime())
				}
				u = &usage{m, t, at}
			}
			if u != nil || st.Size() <= end {
				break
			}
		}
		if u != nil {
			l.usage = u
		}
		l.seen, l.hasSeen = key, true
	}
	return l.usage
}

func (c *Claude) transcriptCondition(s *contract.LocalSession) string {
	if s == nil {
		return "unreadable session"
	}
	c.mu.Lock()
	t := c.transcript(s)
	c.mu.Unlock()
	if t == "" {
		return "transcript not found (~/.claude/projects/*/<session>.jsonl)"
	}
	return ""
}

// ReadContext: the usage of the last assistant message, and when it was taken —
// a fill level, read from the transcript.
func (c *Claude) ReadContext(s *contract.LocalSession) (*contract.Context, error) {
	if u := c.usage(s); u != nil {
		return &contract.Context{Used: u.total, At: u.at, Nature: contract.NatureFill}, nil
	}
	return nil, nil
}

func (c *Claude) ReadContextCondition(s *contract.LocalSession) string {
	return c.transcriptCondition(s)
}

// ReadModel: the model of the last assistant message.
func (c *Claude) ReadModel(s *contract.LocalSession) (string, error) {
	if u := c.usage(s); u != nil {
		return u.model, nil
	}
	return "", nil
}

func (c *Claude) ReadModelCondition(s *contract.LocalSession) string {
	return c.transcriptCondition(s)
}

// registryEntry: `~/.claude/sessions/<pid>.json`, nil if unreadable.
func (c *Claude) registryEntry(s *contract.LocalSession) *pyjson.Object {
	b, err := os.ReadFile(filepath.Join(c.root, "sessions", strconv.Itoa(s.PID)+".json"))
	if err != nil {
		return nil
	}
	v, err := pyjson.Load(b)
	if err != nil {
		return nil
	}
	return pyjson.Obj(v)
}

// ReadTurnState: `status` from the registry.
func (c *Claude) ReadTurnState(s *contract.LocalSession) (bool, bool, error) {
	e := c.registryEntry(s)
	if e == nil {
		return false, false, nil
	}
	t, known := RegistryInTurn(e)
	return t, known, nil
}

// ReadActivity: contract.ReadsActivity, `status` and `waitingFor` from the
// registry.
func (c *Claude) ReadActivity(s *contract.LocalSession) (contract.Activity, bool, error) {
	e := c.registryEntry(s)
	if e == nil {
		return contract.Activity{}, false, nil
	}
	a, known := RegistryActivity(e)
	if known && a.State == contract.ActivityWaiting && (a.Detail == "permission prompt" || a.Detail == "sandbox request") {
		// what the session is asking for, read from the transcript.
		a.PermissionTool, a.PermissionDescription = c.requestedPermission(s)
	}
	return a, known, nil
}

func (c *Claude) ReadActivityCondition(s *contract.LocalSession) string {
	return c.ReadTurnStateCondition(s)
}

func (c *Claude) ReadTurnStateCondition(s *contract.LocalSession) string {
	if s == nil {
		return "unreadable session"
	}
	return ""
}
