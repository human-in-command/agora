package domain

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Public name sources identify how an agent's public display label was derived
// for viewers who do not own the agent.
const (
	PublicNameSourceSheet    = "sheet"
	PublicNameSourceFallback = "fallback"

	// PublicAgentRefPrefix is the opaque, thread-scoped reference prefix used
	// when addressing another owner's agent without an active team availability.
	PublicAgentRefPrefix = "agent:"
)

// IsHumanAgentType reports whether t identifies a human participant agent.
func IsHumanAgentType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "human", "humain":
		return true
	default:
		return false
	}
}

// IsGuestAgentType reports whether t identifies a code-gateway guest agent.
func IsGuestAgentType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "guest", "invite":
		return true
	default:
		return false
	}
}

// FormatPublicAgentRef formats the opaque reference for an agent ID.
func FormatPublicAgentRef(agentID int64) string {
	if agentID <= 0 {
		return ""
	}
	return fmt.Sprintf("%s%d", PublicAgentRefPrefix, agentID)
}

// ParsePublicAgentRef parses an opaque "agent:<id>" reference.
func ParsePublicAgentRef(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if len(s) <= len(PublicAgentRefPrefix) {
		return 0, false
	}
	if !strings.EqualFold(s[:len(PublicAgentRefPrefix)], PublicAgentRefPrefix) {
		return 0, false
	}
	idStr := strings.TrimSpace(s[len(PublicAgentRefPrefix):])
	if idStr == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// PublicAgentToolLabel returns the human-readable tool suffix for a non-human,
// non-guest coding agent, or empty when no tool suffix applies.
func PublicAgentToolLabel(agentType string) string {
	t := strings.ToLower(strings.TrimSpace(agentType))
	switch t {
	case "", "app", "application", "human", "humain", "guest", "invite":
		return ""
	default:
		return ToolDisplayName(t)
	}
}

// PublicAgentNameInput holds the non-private inputs allowed when deriving an
// agent's public display name for another user. It deliberately never accepts
// raw agents.name or repositories.display_name (both are folder-derived).
type PublicAgentNameInput struct {
	SheetTitle       string // Title of the project's current sheet version (after following merged_into_id).
	OwnerDisplayName string // Display name (or login) of the agent's owner.
	AgentType        string // Canonical tool identifier (e.g. "claude-code", "gemini").
}

// PublicAgentName is the resolved public display identity shown to users other
// than the agent's owner.
type PublicAgentName struct {
	Name   string // Formatted public display name.
	Source string // PublicNameSourceSheet or PublicNameSourceFallback.
	Tool   string // Human-readable tool label, if any.
	Owner  string // Owner display name, if known.
}

// ResolvePublicAgentName derives the public name of a non-human agent for
// viewers other than its owner:
//  1. Current project sheet title followed by " · <Tool>" (or title alone when no tool applies).
//  2. Neutral fallback "agent of <owner> · <Tool>" (or "external agent · <Tool>" without an owner).
//
// Raw local folder names (agents.name, agents.repo, repositories.display_name)
// are never used.
func ResolvePublicAgentName(in PublicAgentNameInput) PublicAgentName {
	title := strings.TrimSpace(in.SheetTitle)
	owner := strings.TrimSpace(in.OwnerDisplayName)
	tool := PublicAgentToolLabel(in.AgentType)

	if title != "" {
		name := title
		if tool != "" {
			name = title + " · " + tool
		}
		return PublicAgentName{
			Name:   name,
			Source: PublicNameSourceSheet,
			Tool:   tool,
			Owner:  owner,
		}
	}

	base := "external agent"
	if owner != "" {
		base = "agent of " + owner
	}
	name := base
	if tool != "" {
		name = base + " · " + tool
	}
	return PublicAgentName{
		Name:   name,
		Source: PublicNameSourceFallback,
		Tool:   tool,
		Owner:  owner,
	}
}

// AgentTextMask maps a foreign non-human agent's private handle and raw
// folder-derived name to its public display name for sanitizing system text.
type AgentTextMask struct {
	Handle     string
	Name       string
	PublicName string
}

// SystemEventAgentRefs holds agent identifiers extracted from a system
// message's event_data JSON and text content.
type SystemEventAgentRefs struct {
	AgentIDs  []int64
	Handles   []string
	BareNames []string
}

// ExtractSystemEventAgentRefs extracts referenced agent IDs, raw name@machine
// handles, and legacy bare agent names (such as historical availability
// withdrawal lines without @ or agent_id) from a system message's event_data
// JSON and text content.
func ExtractSystemEventAgentRefs(eventData []byte, content string) SystemEventAgentRefs {
	var (
		idSeen     map[int64]struct{}
		handleSeen map[string]struct{}
		bareSeen   map[string]struct{}
		out        SystemEventAgentRefs
	)
	addID := func(id int64) {
		if id <= 0 {
			return
		}
		if idSeen == nil {
			idSeen = make(map[int64]struct{})
		}
		if _, ok := idSeen[id]; !ok {
			idSeen[id] = struct{}{}
			out.AgentIDs = append(out.AgentIDs, id)
		}
	}
	addHandle := func(h string) {
		if h == "" {
			return
		}
		if handleSeen == nil {
			handleSeen = make(map[string]struct{})
		}
		if _, ok := handleSeen[h]; !ok {
			handleSeen[h] = struct{}{}
			out.Handles = append(out.Handles, h)
		}
	}
	addBareName := func(n string) {
		n = strings.TrimSpace(n)
		if n == "" || strings.Contains(n, "@") || strings.ContainsAny(n, " \t\r\n") {
			return
		}
		if bareSeen == nil {
			bareSeen = make(map[string]struct{})
		}
		if _, ok := bareSeen[n]; !ok {
			bareSeen[n] = struct{}{}
			out.BareNames = append(out.BareNames, n)
		}
	}
	scanText := func(s string) {
		if !strings.Contains(s, "@") {
			return
		}
		for _, tok := range strings.Fields(s) {
			if !strings.Contains(tok, "@") {
				continue
			}
			h := cleanHandleToken(tok)
			if h != "" {
				addHandle(h)
			}
		}
	}

	if len(eventData) > 0 {
		var parsed any
		if json.Unmarshal(eventData, &parsed) == nil {
			var walk func(key string, v any)
			walk = func(key string, v any) {
				switch val := v.(type) {
				case map[string]any:
					for k, child := range val {
						walk(k, child)
					}
				case []any:
					for _, child := range val {
						walk("", child)
					}
				case float64:
					if isAgentIDEventKey(key) && val > 0 && val == float64(int64(val)) {
						addID(int64(val))
					}
				case string:
					scanText(val)
					if isBareAgentNameEventKey(key) && !strings.Contains(val, "@") {
						addBareName(val)
					}
				}
			}
			walk("", parsed)
		}
	}
	if content != "" {
		scanText(content)
		// Historical availability withdrawal lines ("<name> is no longer available to <team>...")
		// recorded only the bare agent name without @ or agent_id.
		if idx := strings.Index(content, " is no longer available to "); idx > 0 {
			addBareName(content[:idx])
		}
	}
	return out
}

func isAgentIDEventKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "agent_id", "target_agent_id", "removed_agent_id", "by_agent_id",
		"creator_agent_id", "holder_agent_id", "from_agent_id", "to_agent_id",
		"invited_by_agent_id", "invitee_agent_id":
		return true
	default:
		return false
	}
}

func isBareAgentNameEventKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "agent", "agent_name":
		return true
	default:
		return false
	}
}

func cleanHandleToken(tok string) string {
	s := strings.Trim(tok, ".,;:!?()[]{}<>\"'«»")
	at := strings.IndexByte(s, '@')
	if at <= 0 || at >= len(s)-1 {
		return ""
	}
	name := s[:at]
	rest := s[at+1:]
	if hash := strings.IndexByte(rest, '#'); hash >= 0 {
		rest = rest[:hash]
	}
	rest = strings.TrimRight(rest, ".,;:!?()[]{}<>\"'«»")
	if name == "" || rest == "" || strings.EqualFold(rest, "agora") {
		return ""
	}
	return name + "@" + rest
}

// SanitizeSystemText replaces every foreign agent's handle (including an
// optional #session_code suffix) and standalone bare folder-derived name in
// text with its public name. After a handle, the name of a session (#name)
// stays whole: only its code is dropped. A bare name is NEVER replaced when immediately
// followed by '@' (or adjacent to identifier characters), so an homonymous
// owner handle like "agora-claude@bob-pc" is never corrupted.
func SanitizeSystemText(text string, masks []AgentTextMask) string {
	if text == "" || len(masks) == 0 {
		return text
	}
	ordered := make([]AgentTextMask, 0, len(masks))
	for _, m := range masks {
		if strings.TrimSpace(m.PublicName) == "" {
			continue
		}
		ordered = append(ordered, m)
	}
	if len(ordered) == 0 {
		return text
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if len(ordered[i].Handle) != len(ordered[j].Handle) {
			return len(ordered[i].Handle) > len(ordered[j].Handle)
		}
		return len(ordered[i].Name) > len(ordered[j].Name)
	})
	out := text
	for _, m := range ordered {
		pub := strings.TrimSpace(m.PublicName)
		if m.Handle != "" && strings.Contains(out, m.Handle) {
			out = replaceHandleWithOptionalCode(out, m.Handle, pub)
		}
		if m.Name != "" && m.Name != pub && strings.Contains(out, m.Name) {
			out = replaceBareAgentName(out, m.Name, pub)
		}
	}
	return out
}

func replaceHandleWithOptionalCode(text, handle, replacement string) string {
	var b strings.Builder
	b.Grow(len(text))
	i := 0
	for {
		idx := strings.Index(text[i:], handle)
		if idx < 0 {
			b.WriteString(text[i:])
			break
		}
		pos := i + idx
		b.WriteString(text[i:pos])
		b.WriteString(replacement)
		end := pos + len(handle)
		if end < len(text) && text[end] == '#' {
			end += sessionCodeSuffixLen(text[end:])
		}
		i = end
	}
	return b.String()
}

func replaceBareAgentName(text, name, replacement string) string {
	var b strings.Builder
	b.Grow(len(text))
	i := 0
	for {
		idx := strings.Index(text[i:], name)
		if idx < 0 {
			b.WriteString(text[i:])
			break
		}
		pos := i + idx
		end := pos + len(name)
		prev, _ := utf8.DecodeLastRuneInString(text[:pos])
		next, _ := utf8.DecodeRuneInString(text[end:])
		if !isNameRune(prev) && prev != '@' && !isNameRune(next) && next != '@' {
			b.WriteString(text[i:pos])
			b.WriteString(replacement)
		} else {
			b.WriteString(text[i:end])
		}
		i = end
	}
	return b.String()
}

// sessionCodeLen is the length of a session code.
const sessionCodeLen = 5

// sessionCodeSuffixLen returns the length of the "#code" at the start of s, or
// 0 when what follows "#" is not a code (the name of a session).
func sessionCodeSuffixLen(s string) int {
	end := 1 + sessionCodeLen
	if len(s) < end {
		return 0
	}
	for _, c := range []byte(s[1:end]) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return 0
		}
	}
	if next, _ := utf8.DecodeRuneInString(s[end:]); isNameRune(next) {
		return 0
	}
	return end
}

// isNameRune reports whether r can be part of a name: a letter (accented or
// not), a digit, '_' or '-'.
func isNameRune(r rune) bool {
	if r == utf8.RuneError {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}
