package httpapi

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/domain"
)

// forYouDisconnectionJSON is a tool of the viewer's machines that lost its
// connection. Fields follow the sorted JSON names, the order the former map
// encoder used.
type forYouDisconnectionJSON struct {
	ID            string  `json:"id"`
	Machine       string  `json:"machine"`
	MachineID     int64   `json:"machine_id"`
	Reason        *string `json:"reason"`
	Reconnect     *string `json:"reconnect"`
	Reconnectable bool    `json:"reconnectable"`
	Since         *string `json:"since"`
	Tool          string  `json:"tool"`
	ToolName      string  `json:"tool_name"`
	Type          string  `json:"type"`
}

// forYouAgentInviteJSON is a team invitation waiting for the owner of the
// agent it targets.
type forYouAgentInviteJSON struct {
	forYouSpaces
	CreatedAt         string `json:"created_at"`
	ID                int64  `json:"id"`
	Reason            string `json:"reason"`
	RequesterHandle   string `json:"requester_handle"`
	TargetAgentID     int64  `json:"target_agent_id"`
	TargetAgentName   string `json:"target_agent_name"`
	TargetMachineName string `json:"target_machine_name"`
	TargetSessionID   *int64 `json:"target_session_id"`
	TeamID            int64  `json:"team_id"`
	TeamName          string `json:"team_name"`
	ThreadID          int64  `json:"thread_id"`
	ThreadSubject     string `json:"thread_subject"`
}

func (i *forYouAgentInviteJSON) threadID() int64 { return i.ThreadID }

// forYouGatewayProposalJSON is a guest gateway proposal waiting for an
// operator's decision.
type forYouGatewayProposalJSON struct {
	forYouSpaces
	Action          string `json:"action"`
	CreatedAt       string `json:"created_at"`
	DurationH       int    `json:"duration_h"`
	HistoryScope    string `json:"history_scope"`
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Permissions     string `json:"permissions"`
	ReadUpTo        *int64 `json:"read_up_to"`
	RequesterHandle string `json:"requester_handle"`
	TargetGatewayID *int64 `json:"target_gateway_id"`
	ThreadID        int64  `json:"thread_id"`
	ThreadSubject   string `json:"thread_subject"`
}

func (p *forYouGatewayProposalJSON) threadID() int64 { return p.ThreadID }

// forYouDisconnections lists the disconnected tools of the viewer's machines,
// the longest disconnected first.
func (rt *Router) forYouDisconnections(ctx context.Context, userID int64) []forYouDisconnectionJSON {
	out := make([]forYouDisconnectionJSON, 0)
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT tc.machine_id, m.name, tc.tool, COALESCE(tc.since, tc.updated_at), COALESCE(tc.reason, ''), tc.reconnect
		FROM tool_connections tc
		JOIN machines m ON m.id = tc.machine_id
		WHERE tc.state NOT IN ('connected', 'connecte', 'ok')
		  AND m.owner_user_id = $1
		ORDER BY COALESCE(tc.since, tc.updated_at) ASC, tc.machine_id ASC
		LIMIT 50
	`, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var d forYouDisconnectionJSON
		var since *time.Time
		var reason string
		if err := rows.Scan(&d.MachineID, &d.Machine, &d.Tool, &since, &reason, &d.Reconnectable); err != nil {
			continue
		}
		d.ID = fmt.Sprintf("%d:%s", d.MachineID, d.Tool)
		d.Type = "tool_disconnected"
		d.ToolName = providerDisplayLabel(d.Tool)
		d.Since = optionalTimeString(since)
		d.Reason = optionalString(reason)
		out = append(out, d)
	}
	return out
}

// forYouAgentInvites lists the pending team invitations that target agents the
// viewer owns.
func (rt *Router) forYouAgentInvites(ctx context.Context, userID int64) []forYouAgentInviteJSON {
	out := make([]forYouAgentInviteJSON, 0)
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT p.id, p.thread_id, th.subject, p.team_id, tm.name,
		       p.target_agent_id, a.name, m.name, p.target_session_id,
		       p.requester_handle, p.reason, p.created_at
		FROM pending_agent_invites p
		JOIN threads th ON th.id = p.thread_id
		JOIN teams tm ON tm.id = p.team_id
		JOIN agents a ON a.id = p.target_agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE p.owner_user_id = $1
		  AND p.state = 'pending'
		  AND th.state NOT IN ('archived', 'archive')
		ORDER BY p.created_at DESC, p.id DESC
		LIMIT 50
	`, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var i forYouAgentInviteJSON
		var createdAt time.Time
		if err := rows.Scan(
			&i.ID, &i.ThreadID, &i.ThreadSubject, &i.TeamID, &i.TeamName,
			&i.TargetAgentID, &i.TargetAgentName, &i.TargetMachineName, &i.TargetSessionID,
			&i.RequesterHandle, &i.Reason, &createdAt,
		); err != nil {
			continue
		}
		i.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
		out = append(out, i)
	}
	return out
}

// forYouGatewayProposals lists the guest gateway proposals of the threads the
// viewer sees that wait for a decision.
func (rt *Router) forYouGatewayProposals(ctx context.Context, userID int64) []forYouGatewayProposalJSON {
	out := make([]forYouGatewayProposalJSON, 0)
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT g.id, g.thread_id, th.subject, g.name, g.duration_h, g.include_history, g.permissions,
		       g.requester_handle, g.created_at, g.action, g.target_gateway_id, gw.read_up_to
		FROM gateway_proposals g
		JOIN threads th ON th.id = g.thread_id
		LEFT JOIN gateways gw ON gw.id = g.target_gateway_id
		WHERE g.state = 'pending'
		  AND th.state NOT IN ('archived', 'archive')
		  AND `+userSeesThreadSQL("th", "$1")+`
		ORDER BY g.created_at DESC, g.id DESC
		LIMIT 50
	`, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var p forYouGatewayProposalJSON
		var perms, action string
		var includeHistory bool
		var createdAt time.Time
		if err := rows.Scan(&p.ID, &p.ThreadID, &p.ThreadSubject, &p.Name, &p.DurationH, &includeHistory, &perms, &p.RequesterHandle, &createdAt, &action, &p.TargetGatewayID, &p.ReadUpTo); err != nil {
			continue
		}
		p.Action = domain.GatewayProposal{Action: action}.NormalizedAction()
		p.HistoryScope = domain.GatewayProposal{IncludeHistory: includeHistory}.HistoryScope()
		p.Permissions = domain.GatewayProposal{Permissions: perms}.NormalizedPermissions()
		p.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
		out = append(out, p)
	}
	return out
}
