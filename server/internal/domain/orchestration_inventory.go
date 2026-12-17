package domain

import (
	"strings"
	"time"
)

// Repository inventory choices and session termination lineage.

// Session termination mode identifiers.
const (
	TerminateModeProcess   = "process"
	TerminateModeAgoraOnly = "agora_seul"
	TerminateModeNone      = "none"

	// DeadSessionInactiveAfter is the silence threshold beyond which an
	// unblocked session without declared wakeup capability is treated as dead
	// and eligible for Odea-only closure.
	DeadSessionInactiveAfter = 15 * time.Minute
)

func normalizeInventoryKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "depot", "repository":
		return "repository"
	case "racine", "root":
		return "root"
	case "racine_confiance", "trusted_root":
		return "trusted_root"
	case "outil", "tool":
		return "tool"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func normalizeInventoryState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "confirme", "confirmed":
		return "confirmed"
	case "exclu", "excluded":
		return "excluded"
	case "detecte", "detected":
		return "detected"
	default:
		return strings.ToLower(strings.TrimSpace(state))
	}
}

// ToolDecisions is what the owner decided for the tools of one machine.
type ToolDecisions map[string]string

// ToolDecisionsOf reads the tool choices of one machine, under each tool's own name and
// its canonical one.
func ToolDecisionsOf(choices []InventoryChoice) ToolDecisions {
	out := ToolDecisions{}
	for _, c := range choices {
		if normalizeInventoryKind(c.Kind) != "tool" {
			continue
		}
		state := normalizeInventoryState(c.State)
		for _, name := range []string{c.Key, NormalizeToolAlias(c.Key)} {
			if k := strings.ToLower(strings.TrimSpace(name)); k != "" {
				out[k] = state
			}
		}
	}
	return out
}

// StateOf returns the state of a tool: the recorded decision, or "detected" for a tool
// found on a machine where the owner already decided for others: it waits for their
// decision and the connector refuses to launch it. Without any decision on the machine the
// state is unknown (""): the connector answers.
func (d ToolDecisions) StateOf(tool string) string {
	for _, name := range []string{tool, NormalizeToolAlias(tool)} {
		if st, ok := d[strings.ToLower(strings.TrimSpace(name))]; ok {
			return st
		}
	}
	if len(d) == 0 {
		return ""
	}
	return "detected"
}

// CheckRepositoryApproval checks whether repoKey (normalized absolute path) is
// approved on a machine given its inventory choices. An explicit repository
// choice ("confirmed" or "excluded") is authoritative; otherwise a confirmed
// root paired with a confirmed trusted_root approves all repositories under it.
func CheckRepositoryApproval(repoKey string, choices []InventoryChoice) (bool, string) {
	key := cleanRepoPathKey(repoKey)
	if key == "" {
		return false, ""
	}
	switch inventoryChoiceState(key, choices) {
	case "confirmed":
		return true, ""
	case "excluded":
		return false, ""
	}
	return trustedRootCover(key, choices)
}

// inventoryChoiceState reports the confirmed or excluded state recorded for the
// repository key itself, "" when untouched.
func inventoryChoiceState(key string, choices []InventoryChoice) string {
	for _, c := range CollapseChoiceSpellings(choices) {
		if normalizeInventoryKind(c.Kind) != "repository" {
			continue
		}
		ck := cleanRepoPathKey(c.Key)
		if ck != key {
			continue
		}
		switch normalizeInventoryState(c.State) {
		case "confirmed":
			return "confirmed"
		case "excluded":
			return "excluded"
		}
	}
	return ""
}

// trustedRootCover reports a confirmed-and-trusted root covering the key.
func trustedRootCover(key string, choices []InventoryChoice) (bool, string) {
	confirmedRoots := make(map[string]bool)
	trustedRoots := make(map[string]bool)
	for _, c := range CollapseChoiceSpellings(choices) {
		ck := cleanRepoPathKey(c.Key)
		if ck == "" {
			continue
		}
		st := normalizeInventoryState(c.State)
		if st != "confirmed" {
			continue
		}
		switch normalizeInventoryKind(c.Kind) {
		case "root":
			confirmedRoots[ck] = true
		case "trusted_root":
			trustedRoots[ck] = true
		}
	}
	for root := range confirmedRoots {
		if trustedRoots[root] && PathUnderRoot(key, root) {
			return true, root
		}
	}
	return false, ""
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// SessionTerminationState captures durable session fields required to decide
// whether termination dispatches a host process kill or closes in Odea only.
type SessionTerminationState struct {
	DeliveryBlocked string
	LastSeenAt      time.Time
	EndedAt         *time.Time
}

// CanTerminateSession reports whether actor is authorized to terminate
// targetSessionID, which runs on targetMachineID (ownership is verified
// separately). Operators are allowed, and a machine on its own sessions; agent
// sessions may only terminate themselves (or a session in their handoff
// lineage) or sessions whose handoff lineage was spawned by their lineage.
func CanTerminateSession(actor Actor, targetSessionID, targetMachineID int64, actorLineage []int64, targetLaunchRequesters []int64) bool {
	if actor.Kind == ActorOperator {
		return true
	}
	if actor.Kind == ActorMachine {
		return CheckSessionScope(actor, targetMachineID) == nil
	}
	if actor.Kind != ActorSession || actor.SessionID <= 0 {
		return false
	}
	inLineage := make(map[int64]bool, len(actorLineage)+1)
	inLineage[actor.SessionID] = true
	for _, id := range actorLineage {
		if id > 0 {
			inLineage[id] = true
		}
	}
	if inLineage[targetSessionID] {
		return true
	}
	for _, reqID := range targetLaunchRequesters {
		if reqID > 0 && inLineage[reqID] {
			return true
		}
	}
	return false
}

// SessionLineageMember describes a session inside a handoff lineage for
// resolving the currently active holder of a launch action.
type SessionLineageMember struct {
	ID      int64
	EndedAt *time.Time
}

// ResolveActiveLineageSession returns the active (non-ended) session currently
// holding the handoff lineage starting from originSessionID. If originSessionID
// itself is still active it is returned; otherwise the most recent active
// successor in the lineage is returned. Returns (0, false) when every session
// in the lineage has ended.
func ResolveActiveLineageSession(originSessionID int64, members []SessionLineageMember) (int64, bool) {
	var bestSuccessor int64
	var bestOther int64
	for _, m := range members {
		if m.ID <= 0 || m.EndedAt != nil {
			continue
		}
		if m.ID == originSessionID {
			return m.ID, true
		}
		if m.ID > originSessionID && m.ID > bestSuccessor {
			bestSuccessor = m.ID
		} else if m.ID > bestOther {
			bestOther = m.ID
		}
	}
	if bestSuccessor > 0 {
		return bestSuccessor, true
	}
	if bestOther > 0 {
		return bestOther, true
	}
	return 0, false
}

// IsSessionProcessDead reports whether a session's underlying process is dead
// or non-wakeable and should be closed in Odea only (agora_seul mode).
// A delivery-blocked session is unreachable rather than dead. A declared wake-up
// does not count: the declaration stays in the database after the connector
// stopped serving the session, while serving it keeps lastSeen recent.
func IsSessionProcessDead(
	st SessionTerminationState,
	presenceLastSeen *time.Time,
	pulseState string,
	now time.Time,
	inactiveAfter time.Duration,
) bool {
	if strings.TrimSpace(st.DeliveryBlocked) != "" {
		return false
	}
	ps := strings.ToLower(strings.TrimSpace(pulseState))
	if ps == "alive_idle" || ps == "alive_busy" {
		return false
	}
	if ps == "dead" || ps == "unreachable" || ps == "inactive" || ps == "injoignable" {
		return true
	}
	if inactiveAfter <= 0 {
		inactiveAfter = DeadSessionInactiveAfter
	}
	lastSeen := st.LastSeenAt
	if presenceLastSeen != nil && presenceLastSeen.After(lastSeen) {
		lastSeen = *presenceLastSeen
	}
	if lastSeen.IsZero() {
		return false
	}
	if now.Sub(lastSeen) >= inactiveAfter {
		return true
	}
	return false
}
