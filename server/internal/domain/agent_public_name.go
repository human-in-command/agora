package domain

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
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

// ExtractSystemEventAgentRefs extracts referenced agent IDs and raw
// name@machine handles from a system message's event_data JSON and text
// content. It enables masking agents that have already left a thread, been
// removed, or belong to an expired offline invitation.
func ExtractSystemEventAgentRefs(eventData []byte, content string) ([]int64, []string) {
	var (
		idSeen     map[int64]struct{}
		handleSeen map[string]struct{}
		ids        []int64
		handles    []string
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
			ids = append(ids, id)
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
			handles = append(handles, h)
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
				}
			}
			walk("", parsed)
		}
	}
	if content != "" {
		scanText(content)
	}
	return ids, handles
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
// optional #session_code suffix) and raw folder-derived name in text with its
// public name. Longer handles/names are applied first.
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
			out = strings.ReplaceAll(out, m.Name, pub)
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
			j := end + 1
			for j < len(text) && isSessionCodeByte(text[j]) {
				j++
			}
			if j > end+1 {
				end = j
			}
		}
		i = end
	}
	return b.String()
}

func isSessionCodeByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}
