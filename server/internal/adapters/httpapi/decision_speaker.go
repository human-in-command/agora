package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// threadParticipantsForDecision splits the live participants of a thread into
// its humans and the handles of everyone else.
type threadParticipantsForDecision struct {
	humans       []decisionHumanSpeaker
	otherHandles map[string]struct{}
}

func (p threadParticipantsForDecision) humanHandles() []string {
	handles := make([]string, 0, len(p.humans))
	for _, h := range p.humans {
		handles = append(handles, h.Handle)
	}
	return handles
}

// resolveDecisionSpeaker finds the human a decision is attributed to. Only the
// mandate holder or an operator may record what a human said.
func (rt *Router) resolveDecisionSpeaker(ctx context.Context, actor domain.Actor, threadID, actorAgentID int64, actorSessionID *int64, rawSaidBy string) (*decisionHumanSpeaker, error) {
	var (
		mandateHolder  *int64
		mandateSession *int64
		ownerUserID    *int64
	)
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT mandate_holder, mandate_session, owner_user_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&mandateHolder, &mandateSession, &ownerUserID); err != nil {
		return nil, fmt.Errorf("load thread mandate %d: %w", threadID, err)
	}
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		isHolder := mandateHolder != nil && *mandateHolder == actorAgentID &&
			(mandateSession == nil || (actorSessionID != nil && *mandateSession == *actorSessionID))
		if !isHolder {
			return nil, domain.Forbidden(
				apiv3.CodeNotMandateHolder,
				fmt.Sprintf("Only the mandate holder of thread %d records what the human said.", threadID),
				"Record the decision without said_by_human, or take the mandate first.",
			).WithDetails(map[string]any{"thread_id": threadID})
		}
	}
	participants, err := rt.listParticipantsForDecision(ctx, threadID)
	if err != nil {
		return nil, err
	}
	if rawSaidBy != "" {
		return namedDecisionSpeaker(participants, rawSaidBy, threadID)
	}
	return rt.impliedDecisionSpeaker(ctx, participants, ownerUserID, threadID)
}

func (rt *Router) listParticipantsForDecision(ctx context.Context, threadID int64) (threadParticipantsForDecision, error) {
	out := threadParticipantsForDecision{otherHandles: make(map[string]struct{})}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT a.id, a.name, a.agent_type, COALESCE(m.name, '')
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = tp.session_id
		WHERE tp.thread_id = $1
		  AND (tp.session_id IS NULL OR s.ended_at IS NULL)
		ORDER BY a.id ASC
	`, threadID)
	if err != nil {
		return out, fmt.Errorf("list thread participants for decision: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var aid int64
		var aName, aType, mName string
		if err := rows.Scan(&aid, &aName, &aType, &mName); err != nil {
			return out, fmt.Errorf("scan participant for decision: %w", err)
		}
		if aType == "human" || aType == "humain" {
			out.humans = append(out.humans, decisionHumanSpeaker{
				ID:     aid,
				Name:   aName,
				Handle: strings.ToLower(aName) + "@agora",
			})
			continue
		}
		h := strings.ToLower(aName)
		if mName != "" {
			h += "@" + strings.ToLower(mName)
		} else {
			h += "@agora"
		}
		out.otherHandles[h] = struct{}{}
		out.otherHandles[strings.ToLower(aName)+"@agora"] = struct{}{}
	}
	return out, nil
}

// namedDecisionSpeaker matches a said_by address against the thread's humans.
func namedDecisionSpeaker(p threadParticipantsForDecision, rawSaidBy string, threadID int64) (*decisionHumanSpeaker, error) {
	wanted := strings.ToLower(strings.TrimSpace(rawSaidBy))
	if !strings.Contains(wanted, "@") {
		wanted += "@agora"
	}
	for i := range p.humans {
		if p.humans[i].Handle == wanted {
			h := p.humans[i]
			return &h, nil
		}
	}
	if _, isNonHuman := p.otherHandles[wanted]; isNonHuman {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("`%s` is not a human: \"said_by\" names a human participant of the thread.", rawSaidBy),
			"Name a human participant of the thread (`name@agora`), or omit `said_by`.",
			apiv3.FieldProblem{Name: "said_by", Problem: "not a human"},
		)
	}
	return nil, domain.NewRefusal(
		http.StatusUnprocessableEntity,
		apiv3.CodeHumanNotParticipant,
		fmt.Sprintf("`%s` is not a human participant of thread %d.", rawSaidBy, threadID),
		"Name a human participant of the thread, or invite them first.",
	).WithDetails(map[string]any{"thread_id": threadID, "humans": p.humanHandles()})
}

// impliedDecisionSpeaker picks the only human of the thread, or else the only
// human of the thread's owner; anything else cannot be guessed.
func (rt *Router) impliedDecisionSpeaker(ctx context.Context, p threadParticipantsForDecision, ownerUserID *int64, threadID int64) (*decisionHumanSpeaker, error) {
	switch {
	case len(p.humans) == 1:
		h := p.humans[0]
		return &h, nil
	case len(p.humans) > 1:
		handles := p.humanHandles()
		return nil, domain.NewRefusal(
			http.StatusUnprocessableEntity,
			apiv3.CodeHumanRequired,
			fmt.Sprintf("Thread %d has several humans (%s): which one said this decision cannot be guessed.", threadID, strings.Join(handles, ", ")),
			"Name them explicitly via `said_by` (`name@agora`).",
		).WithDetails(map[string]any{"thread_id": threadID, "humans": handles})
	}
	if ownerUserID != nil && *ownerUserID > 0 {
		if owners := rt.listOwnerHumans(ctx, *ownerUserID); len(owners) == 1 {
			return &owners[0], nil
		}
	}
	return nil, domain.NewRefusal(
		http.StatusUnprocessableEntity,
		apiv3.CodeHumanRequired,
		fmt.Sprintf("Cannot identify which human said this decision in thread %d.", threadID),
		"Invite a human participant or specify `said_by` (`name@agora`).",
	).WithDetails(map[string]any{"thread_id": threadID, "humans": []string{}})
}

// listOwnerHumans lists the human agents of a user; a failed query reads as
// no humans.
func (rt *Router) listOwnerHumans(ctx context.Context, ownerUserID int64) []decisionHumanSpeaker {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT a.id, a.name
		FROM agents a
		LEFT JOIN machines m ON m.id = a.machine_id
		WHERE a.agent_type IN ('human', 'humain')
		  AND COALESCE(a.user_id, m.owner_user_id) = $1
		ORDER BY a.id ASC
	`, ownerUserID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []decisionHumanSpeaker
	for rows.Next() {
		var aid int64
		var aName string
		if rows.Scan(&aid, &aName) == nil {
			out = append(out, decisionHumanSpeaker{ID: aid, Name: aName, Handle: strings.ToLower(aName) + "@agora"})
		}
	}
	return out
}
