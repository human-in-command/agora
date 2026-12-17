package app

// Thread authorization: actor resolution and authorized thread loading.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type resolvedActorIdentity struct {
	agentID   int64
	sessionID *int64
	userID    *int64
	handle    string
}

type resolvedTarget struct {
	agentID     int64
	sessionID   *int64
	machineID   int64
	ownerUserID int64
	agentName   string
	agentType   string
	handle      string
	sessionRole string
}

func (t resolvedTarget) displayRef() string {
	base := t.handle
	if idx := strings.IndexByte(base, '#'); idx >= 0 {
		base = base[:idx]
	}
	if role := strings.TrimSpace(t.sessionRole); role != "" {
		return base + "#" + role
	}
	return t.handle
}

func isHumanAgentType(agentType string) bool {
	return strings.EqualFold(agentType, "human")
}

// CanReadThread reports whether actor may read threadID under the exact
// authorization rule of MessagingService (participant or free-access thread in
// scope for sessions; visible personal/team membership for operators). Access
// refusals return (false, nil); unexpected storage errors are propagated so
// callers fail closed.
func (s *MessagingService) CanReadThread(ctx context.Context, actor domain.Actor, threadID int64) (bool, error) {
	_, _, err := s.loadAuthorizedThreadWithJoin(ctx, actor, threadID, false, true)
	if err == nil {
		return true, nil
	}
	var ref *domain.Refusal
	if errors.As(err, &ref) ||
		errors.Is(err, domain.ErrNotFound) ||
		errors.Is(err, domain.ErrForbidden) ||
		errors.Is(err, domain.ErrUnauthorized) {
		return false, nil
	}
	return false, err
}

func (s *MessagingService) loadAuthorizedThread(ctx context.Context, actor domain.Actor, threadID int64, requireWrite bool) (domain.Thread, *domain.ThreadParticipant, error) {
	return s.loadAuthorizedThreadWithJoin(ctx, actor, threadID, requireWrite, false)
}

func (s *MessagingService) loadAuthorizedThreadWithJoin(ctx context.Context, actor domain.Actor, threadID int64, requireWrite bool, allowFreeJoin bool) (domain.Thread, *domain.ThreadParticipant, error) {
	if !actor.IsAuthenticated() {
		return domain.Thread{}, nil, domain.ErrUnauthorized
	}
	th, err := s.loadThreadForAuthorization(ctx, threadID)
	if err != nil {
		return domain.Thread{}, nil, err
	}
	// Gateway actors are strictly scoped to their bound thread.
	if actor.Kind == domain.ActorGateway {
		if actor.GatewayThreadID != th.ID {
			return domain.Thread{}, nil, domain.Forbidden(
				apiv3.CodeOutOfScope,
				"This gateway credential is not authorized for this thread.",
				"Use the thread associated with your gateway token.",
			)
		}
		return th, nil, nil
	}
	// Multi-org / multi-tenant scope enforcement.
	// Personal threads are strictly private to their owner.
	// Team threads with team_visibility='participants' are strictly hidden from
	// non-participating team members and non-participating liaisons (404 no enumeration).
	// Rule 12 grants owners visibility only for admitted participations.
	notFoundErr := func() error {
		return domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Thread %d was not found.", threadID),
			"Verify the thread ID and retry.",
		)
	}
	if actor.Kind == domain.ActorSession {
		part, err := s.authorizeSessionThread(ctx, actor, th, allowFreeJoin, notFoundErr)
		if err != nil {
			return domain.Thread{}, nil, err
		}
		return th, part, nil
	}
	if err := s.authorizeOperatorThread(ctx, actor, th, requireWrite, notFoundErr); err != nil {
		return domain.Thread{}, nil, err
	}
	return th, nil, nil
}

// loadThreadForAuthorization loads a thread, mapping a missing thread to a refusal.
func (s *MessagingService) loadThreadForAuthorization(ctx context.Context, threadID int64) (domain.Thread, error) {
	th, err := s.repo.GetThread(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Thread{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", threadID),
				"Verify the thread ID and retry.",
			)
		}
		return domain.Thread{}, err
	}
	return th, nil
}

// authorizeSessionThread admits a session actor to a thread and returns its
// participation when present.
func (s *MessagingService) authorizeSessionThread(ctx context.Context, actor domain.Actor, th domain.Thread, allowFreeJoin bool, notFoundErr func() error) (*domain.ThreadParticipant, error) {
	admitted, err := s.sessionThreadAdmitted(ctx, actor, th)
	if err != nil {
		return nil, err
	}
	if !admitted {
		return nil, notFoundErr()
	}
	return s.findSessionThreadParticipant(ctx, actor, th, allowFreeJoin, notFoundErr)
}

// sessionThreadAdmitted reports whether a session actor is admitted to a thread.
func (s *MessagingService) sessionThreadAdmitted(ctx context.Context, actor domain.Actor, th domain.Thread) (bool, error) {
	switch th.Scope {
	case domain.ThreadScopePersonal:
		return th.OwnerUserID != nil && *th.OwnerUserID == actor.UserID, nil
	case domain.ThreadScopeTeam:
		if th.TeamID == nil || *th.TeamID <= 0 || actor.AgentID <= 0 {
			return false, nil
		}
		if actor.SessionID > 0 {
			sid := actor.SessionID
			ok, err := s.repo.HasActiveLiaisonAvailability(ctx, actor.AgentID, *th.TeamID, &sid, "any")
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return s.repo.HasActiveThreadAgentGrant(ctx, th.ID, actor.AgentID)
	default:
		return false, nil
	}
}

// findSessionThreadParticipant finds the session's participation, enforcing
// participants-visibility and free-join access for non-participants.
func (s *MessagingService) findSessionThreadParticipant(ctx context.Context, actor domain.Actor, th domain.Thread, allowFreeJoin bool, notFoundErr func() error) (*domain.ThreadParticipant, error) {
	var part *domain.ThreadParticipant
	if actor.AgentID > 0 {
		sid := actor.SessionID
		p, found, err := s.repo.FindParticipant(ctx, th.ID, actor.AgentID, &sid)
		if err != nil {
			return nil, err
		}
		if found {
			part = &p
		}
	}
	if part == nil {
		if th.Scope == domain.ThreadScopeTeam && th.TeamVisibility == "participants" {
			return nil, notFoundErr()
		}
		if !allowFreeJoin || th.Access != domain.ThreadAccessFree {
			return nil, domain.Forbidden(
				apiv3.CodeNotParticipant,
				fmt.Sprintf("You are not a participant of thread %d.", th.ID),
				"Ask a participant to invite you or join the thread first.",
			)
		}
	}
	return part, nil
}

// authorizeOperatorThread admits a non-session actor to a thread.
func (s *MessagingService) authorizeOperatorThread(ctx context.Context, actor domain.Actor, th domain.Thread, requireWrite bool, notFoundErr func() error) error {
	sees, err := s.operatorSeesThread(ctx, actor, th)
	if err != nil {
		return err
	}
	if !sees {
		return notFoundErr()
	}
	if requireWrite && actor.Kind == domain.ActorMachine {
		return domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active session header is required to write in a thread.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
		)
	}
	return nil
}

// operatorSeesThread reports whether a non-session actor may see a thread.
func (s *MessagingService) operatorSeesThread(ctx context.Context, actor domain.Actor, th domain.Thread) (bool, error) {
	switch th.Scope {
	case domain.ThreadScopePersonal:
		return th.OwnerUserID != nil && *th.OwnerUserID == actor.UserID, nil
	case domain.ThreadScopeTeam:
		return s.operatorSeesTeamThread(ctx, actor, th)
	default:
		return actor.PlatformAdmin, nil
	}
}

// operatorSeesTeamThread reports whether an operator sees a team thread.
func (s *MessagingService) operatorSeesTeamThread(ctx context.Context, actor domain.Actor, th domain.Thread) (bool, error) {
	if th.TeamID == nil || *th.TeamID <= 0 || actor.UserID <= 0 {
		return false, nil
	}
	if th.TeamVisibility != "participants" {
		if actor.PlatformAdmin {
			return true, nil
		}
		isMember, err := s.repo.IsTeamMember(ctx, *th.TeamID, actor.UserID)
		if err != nil {
			return false, err
		}
		if isMember {
			return true, nil
		}
	}
	isHumanPart, err := s.repo.UserIsHumanParticipantInThread(ctx, th.ID, actor.UserID)
	if err != nil {
		return false, err
	}
	if isHumanPart {
		return true, nil
	}
	return s.repo.UserHasAdmittedAgentInThread(ctx, th.ID, actor.UserID)
}

func (s *MessagingService) resolveActorIdentity(ctx context.Context, actor domain.Actor, now time.Time) (resolvedActorIdentity, error) {
	switch actor.Kind {
	case domain.ActorSession:
		if actor.AgentID <= 0 || actor.SessionID <= 0 {
			return resolvedActorIdentity{}, domain.Forbidden(
				apiv3.CodeSessionRequired,
				"A valid session is required for this operation.",
				"Declare a session and pass X-Agora-Session.",
			)
		}
		sid := actor.SessionID
		return resolvedActorIdentity{
			agentID:   actor.AgentID,
			sessionID: &sid,
			handle:    actor.Handle(),
		}, nil
	case domain.ActorOperator:
		if s.auth == nil || actor.UserID <= 0 {
			return resolvedActorIdentity{}, domain.ErrUnauthorized
		}
		user, err := s.auth.GetUserByID(ctx, actor.UserID)
		if err != nil {
			return resolvedActorIdentity{}, err
		}
		agent, err := s.repo.EnsureHumanAgent(ctx, user, now)
		if err != nil {
			return resolvedActorIdentity{}, err
		}
		uid := user.ID
		return resolvedActorIdentity{
			agentID: agent.ID,
			userID:  &uid,
			handle:  user.Login + "@agora",
		}, nil
	default:
		return resolvedActorIdentity{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active session or operator account is required for this operation.",
			"Provide X-Agora-Session or an interface session cookie.",
		)
	}
}
