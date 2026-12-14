package domain

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// legacyCLICmdRe matches CLI command invocations of `odea` followed by a known
// subcommand or CLI flag (e.g. `odea write`, `odea -s abc`, `odea help`).
// Preceded only by start-of-string or a non-path, non-identifier delimiter so
// paths (`~/.odea`, `/odea/write`), URLs (`https://odea.example.com`), and the
// capitalized brand (`Odea`) are never altered.
var legacyCLICmdRe = regexp.MustCompile(
	`(^|[\s"'` + "`" + `(\[;:—–«])odea(\s+(?:` +
		`write|read|ask|reply|react|doc|docs|document|documents|deck|block|file|` +
		`attachment|attachments|piece|pieces|open|join|request-join|leave|invite|` +
		`close|reopen|request|requests|show-request|status|spawn|handoff|terminate|` +
		`wake|wakes|wake-remove|pulse|projects|who-handles|threads|whoami|role|me|` +
		`off|on|install|installer|uninstall|desinstaller|state|etat|connector|` +
		`connecteur|shim|cale|help|aide|version|update|mettre-a-jour|wait|attendre|` +
		`deliver|deposit|display|secret|machines|model|models|efforts|effort|levels|` +
		`usage|quotas|check|ping|restart|stop|start|logs|config|enroll|enroler|` +
		`repair|reparer|verify|verifier|doctor|upgrade|self-update|goal|presence|` +
		`breadcrumbs|hide|unhide|mandate|access|gateway|attach|delete-file|` +
		`archive-file|restore-file|archive-document|restore-document|pin-document|` +
		`unpin-document|travail|assemblage|proposal|context|feedback|welcome|take|` +
		`question|<command>|<cmd>|-(?:s|h|v|-help|-version|-session|-json)\b` +
		`))`,
)

// legacyCLIBacktickRe matches a bare backticked command name “ `odea` “.
var legacyCLIBacktickRe = regexp.MustCompile("`odea`")

// AdaptLegacyCLIText rewrites `odea <verb>` CLI invocations to `agora <verb>`
// for workstations still running a pre-0.4.0 connector during a rolling
// machine-by-machine cutover. The brand ("Odea"), filesystem paths, and URLs
// are never modified.
func AdaptLegacyCLIText(text string) string {
	if !strings.Contains(text, "odea") {
		return text
	}
	out := legacyCLICmdRe.ReplaceAllString(text, "${1}agora${2}")
	out = legacyCLIBacktickRe.ReplaceAllString(out, "`agora`")
	return out
}

// legacyCLIServerTextKeys lists JSON object keys that carry server-generated
// agent instructions, refusals, reminders, or welcome-sheet text. User- and
// agent-authored message content keys (`content`, `body`, `title`, `subject`)
// are intentionally excluded unless the enclosing object is explicitly a
// system-generated record.
var legacyCLIServerTextKeys = map[string]bool{
	"why":               true,
	"what_to_do":        true,
	"hint":              true,
	"text":              true,
	"welcome":           true,
	"rules":             true,
	"base_rules":        true,
	"commands":          true,
	"news":              true,
	"reminders":         true,
	"conduct_reminders": true,
	"line":              true,
	"prompt":            true,
	"instructions":      true,
	"command":           true,
	"describe":          true,
	"edit":              true,
	"verify":            true,
	"question":          true,
	"handoff_prompt":    true,
	"system_note":       true,
}

// AdaptLegacyCLIJSON rewrites `odea <verb>` command invocations inside
// server-generated JSON fields for pre-0.4.0 connectors. Human and agent
// authored messages are left untouched. Returns (raw, false) when nothing
// changed.
func AdaptLegacyCLIJSON(raw []byte) ([]byte, bool) {
	if !bytes.Contains(raw, []byte("odea")) {
		return raw, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return raw, false
	}
	adapted, changed := adaptLegacyJSONValue(doc, false)
	if !changed {
		return raw, false
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(adapted); err != nil {
		return raw, false
	}
	return buf.Bytes(), true
}

func isSystemRecord(obj map[string]any) bool {
	if k, _ := obj["kind"].(string); k == "system" {
		return true
	}
	if at, _ := obj["author_type"].(string); at == "system" {
		return true
	}
	if author, ok := obj["author"].(map[string]any); ok {
		if at, _ := author["agent_type"].(string); at == "system" {
			return true
		}
	}
	return false
}

func adaptLegacyJSONValue(v any, rewriteStrings bool) (any, bool) {
	switch x := v.(type) {
	case string:
		if !rewriteStrings {
			return x, false
		}
		out := AdaptLegacyCLIText(x)
		return out, out != x
	case []any:
		return adaptLegacyJSONSlice(x, rewriteStrings)
	case map[string]any:
		return adaptLegacyJSONMap(x, rewriteStrings)
	default:
		return v, false
	}
}

func adaptLegacyJSONSlice(items []any, rewriteStrings bool) ([]any, bool) {
	changed := false
	for i, item := range items {
		nv, ch := adaptLegacyJSONValue(item, rewriteStrings)
		if ch {
			items[i] = nv
			changed = true
		}
	}
	return items, changed
}

func adaptLegacyJSONMap(obj map[string]any, rewriteStrings bool) (map[string]any, bool) {
	changed := false
	sys := isSystemRecord(obj)
	for k, val := range obj {
		nv, ch := adaptLegacyJSONValue(val, shouldRewriteLegacyField(k, val, rewriteStrings, sys))
		if ch {
			obj[k] = nv
			changed = true
		}
	}
	return obj, changed
}

func shouldRewriteLegacyField(key string, val any, parentRewrite, isSystem bool) bool {
	if parentRewrite || legacyCLIServerTextKeys[key] {
		return true
	}
	if isSystem && (key == "content" || key == "body") {
		return true
	}
	if key == "brief" {
		s, ok := val.(string)
		return ok && strings.HasPrefix(s, "Spawned by ")
	}
	return false
}
