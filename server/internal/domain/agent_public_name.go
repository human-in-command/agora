package domain

import (
	"fmt"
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
