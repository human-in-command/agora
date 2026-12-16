package domain

import (
	"fmt"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Project governance guards, ignore rules and machine liveness.

// -- Access guards -----------------------------------------------------------

// NeutralProjectNotFound returns an identical 404 for nonexistent and out-of-scope projects.
func NeutralProjectNotFound(identifier any) *Refusal {
	return NotFound(
		apiv3.CodeNotFound,
		fmt.Sprintf("No project `%v`.", identifier),
		"List visible projects with GET /api/v3/projects.",
	).WithResource("repository", fmt.Sprintf("%v", identifier))
}

// CheckCollectorOnly enforces that collector endpoints are called with a machine token
// alone (never an agent session, operator, or gateway).
func CheckCollectorOnly(actor Actor) *Refusal {
	if actor.Kind != ActorMachine {
		return Forbidden(
			apiv3.CodeCollectorOnly,
			"This endpoint is reserved for the machine collector and cannot be called by an agent session.",
			"Authenticate with the machine token alone (without X-Agora-Session).",
		)
	}
	return nil
}

// CheckHumanOperatorOnly enforces that sensitive actions (publishing services,
// managing repository mandates) are strictly reserved for the authenticated human
// operator via the web interface, rejecting agents and machines with 403.
func CheckHumanOperatorOnly(actor Actor, code apiv3.RefusalCode, why, whatToDo string) *Refusal {
	if actor.Kind != ActorOperator || actor.UserID <= 0 {
		return Forbidden(code, why, whatToDo)
	}
	return nil
}

// IsRepositoryIgnored reports whether a session's repository matches a machine's
// ignored-repositories list. Keys containing a slash are filesystem paths that match
// the repository root or working directory (or anything below them); bare keys match
// folder names case-insensitively.
func IsRepositoryIgnored(ignoredKeys []string, repoRoot, cwd, repoName string) bool {
	normRoot := normalizeFSPath(repoRoot)
	normCWD := normalizeFSPath(cwd)
	base := func(p string) string {
		if idx := strings.LastIndex(p, "/"); idx >= 0 {
			return p[idx+1:]
		}
		return p
	}
	names := map[string]bool{}
	for _, n := range []string{repoName, base(normRoot), base(normCWD)} {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" || n == "aucun" || n == "none" {
			continue
		}
		names[n] = true
	}
	for _, raw := range ignoredKeys {
		key := normalizeFSPath(raw)
		if key == "" {
			continue
		}
		if strings.Contains(key, "/") {
			kLow := strings.ToLower(key)
			for _, cand := range []string{normRoot, normCWD} {
				if cand == "" {
					continue
				}
				cLow := strings.ToLower(cand)
				if cLow == kLow || strings.HasPrefix(cLow, kLow+"/") {
					return true
				}
			}
		} else if names[strings.ToLower(key)] {
			return true
		}
	}
	return false
}

// ValidServiceStates lists the lifecycle states of a published service.
var ValidServiceStates = map[string]bool{"draft": true, "published": true, "withdrawn": true}

// TeamInfo identifies a team by id and name.
type TeamInfo struct {
	ID   int64
	Name string
}

// MachineLiveness holds the latest connector measurement and open-session heartbeat of a machine.
type MachineLiveness struct {
	ConnectorSeenAt *time.Time
	SessionSeenAt   *time.Time
}

// IsMachineOnline reports whether a machine's connector or one of its open sessions reported
// within its live window.
func IsMachineOnline(l MachineLiveness, now time.Time, connectorWindow, sessionWindow time.Duration) bool {
	if l.ConnectorSeenAt != nil && now.Sub(*l.ConnectorSeenAt) <= connectorWindow {
		return true
	}
	if l.SessionSeenAt != nil && now.Sub(*l.SessionSeenAt) <= sessionWindow {
		return true
	}
	return false
}

// AgentThreadRow is a thread joined by an agent, used for per-repository activity scoring.
type AgentThreadRow struct {
	AgentID        int64
	ThreadID       int64
	State          string
	LastActivityAt time.Time
}

// Default liveness windows for IsMachineOnline.
const (
	MachineConnectorWindow = 90 * time.Second
	MachineSessionWindow   = 180 * time.Second
)

// AgentThreadRow is a thread joined by an agent, used for per-repository activity scoring.
