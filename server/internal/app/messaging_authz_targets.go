package app

// Target resolution and reference visibility checks.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (s *MessagingService) resolveTargetInScope(ctx context.Context, actor domain.Actor, raw string, threadID int64, teamID *int64) (resolvedTarget, error) {
	base := strings.TrimSpace(raw)
	if idx := strings.IndexByte(base, '#'); idx >= 0 {
		base = strings.TrimSpace(base[:idx])
	}
	if target, handled, err := s.resolvePublicAgentRefTarget(ctx, raw, base, threadID); handled {
		return target, err
	}
	if target, handled, err := s.resolveDispoTarget(ctx, raw, base, teamID); handled {
		return target, err
	}
	target, err := s.resolveTarget(ctx, actor, raw)
	if err != nil {
		return resolvedTarget{}, err
	}
	return s.attachListeningLiaisonToTarget(ctx, target, teamID)
}

// resolvePublicAgentRefTarget resolves an agent:<id> participant reference.
func (s *MessagingService) resolvePublicAgentRefTarget(ctx context.Context, raw, base string, threadID int64) (resolvedTarget, bool, error) {
	agentID, ok := domain.ParsePublicAgentRef(base)
	if !ok {
		return resolvedTarget{}, false, nil
	}
	if threadID <= 0 {
		return resolvedTarget{}, true, domain.NotFound(
			apiv3.CodeUnknownAgent,
			fmt.Sprintf("No declared identity matches %q.", raw),
			"Use agent:<id> only for a participant of the current thread, or dispo:<n> for a team availability.",
		)
	}
	parts, err := s.repo.ListParticipants(ctx, threadID)
	if err != nil {
		return resolvedTarget{}, true, err
	}
	var matched *domain.ThreadParticipant
	for i := range parts {
		if parts[i].AgentID != agentID {
			continue
		}
		if matched == nil || (matched.SessionID == nil && parts[i].SessionID != nil) {
			p := parts[i]
			matched = &p
		}
	}
	if matched == nil {
		return resolvedTarget{}, true, domain.NotFound(
			apiv3.CodeUnknownAgent,
			fmt.Sprintf("No declared identity matches %q.", raw),
			"Check the participant reference in this thread.",
		)
	}
	return resolvedTarget{
		agentID:     matched.AgentID,
		sessionID:   matched.SessionID,
		machineID:   matched.MachineID,
		ownerUserID: matched.OwnerUserID,
		agentName:   matched.AgentName,
		agentType:   matched.AgentType,
		handle:      matched.Ref(),
		sessionRole: matched.SessionRole,
	}, true, nil
}

// resolveDispoTarget resolves a dispo:<n> team availability reference.
func (s *MessagingService) resolveDispoTarget(ctx context.Context, raw, base string, teamID *int64) (resolvedTarget, bool, error) {
	if !strings.HasPrefix(strings.ToLower(base), "dispo:") {
		return resolvedTarget{}, false, nil
	}
	idStr := strings.TrimSpace(base[len("dispo:"):])
	availID, parseErr := strconv.ParseInt(idStr, 10, 64)
	if parseErr != nil || availID <= 0 || teamID == nil || *teamID <= 0 {
		return resolvedTarget{}, true, domain.NotFound(
			apiv3.CodeUnknownAgent,
			fmt.Sprintf("No declared identity matches %q.", raw),
			"Check the agent handle or dispo:<n> reference.",
		)
	}
	agent, machineName, lsid, sCode, sRole, ended, err := s.repo.ResolveTeamAvailabilityByID(ctx, availID, *teamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return resolvedTarget{}, true, domain.NotFound(
				apiv3.CodeUnknownAgent,
				fmt.Sprintf("No declared identity matches %q.", raw),
				"Check the agent handle or dispo:<n> reference.",
			)
		}
		return resolvedTarget{}, true, err
	}
	if lsid == nil || *lsid <= 0 || ended {
		return resolvedTarget{}, true, domain.Conflict(
			"liaison_absente",
			"This agent's liaison session is not open: it cannot join the thread.",
			"Ask its owner to restart its liaison session.",
		)
	}
	var ownerUID int64
	if agent.UserID != nil {
		ownerUID = *agent.UserID
	}
	handle := agent.Name + "@" + machineName
	if sCode != "" {
		handle += "#" + sCode
	}
	return resolvedTarget{
		agentID:     agent.ID,
		sessionID:   lsid,
		machineID:   agent.MachineID,
		ownerUserID: ownerUID,
		agentName:   agent.Name,
		agentType:   agent.AgentType,
		handle:      handle,
		sessionRole: sRole,
	}, true, nil
}

// attachListeningLiaisonToTarget attaches the active listening liaison
// session to a team target that has none yet.
func (s *MessagingService) attachListeningLiaisonToTarget(ctx context.Context, target resolvedTarget, teamID *int64) (resolvedTarget, error) {
	if teamID == nil || *teamID <= 0 || isHumanAgentType(target.agentType) || target.sessionID != nil {
		return target, nil
	}
	lsid, sCode, sRole, ended, found, lErr := s.repo.GetActiveListeningLiaison(ctx, target.agentID, *teamID)
	if lErr != nil {
		return resolvedTarget{}, lErr
	}
	if !found || lsid == nil || *lsid <= 0 {
		return target, nil
	}
	if ended {
		return resolvedTarget{}, domain.Conflict(
			"liaison_absente",
			"This agent's liaison session is not open: it cannot join the thread.",
			"Ask its owner to restart its liaison session.",
		)
	}
	target.sessionID = lsid
	target.sessionRole = sRole
	if sCode != "" {
		target.handle = target.handle + "#" + sCode
	}
	return target, nil
}

func (s *MessagingService) resolveTarget(ctx context.Context, actor domain.Actor, raw string) (resolvedTarget, error) {
	parsed, ref := domain.ParseAgentTarget(raw)
	if ref != nil {
		return resolvedTarget{}, ref
	}
	if parsed.SessionCode != "" {
		return s.resolveTargetBySessionCode(ctx, actor, parsed)
	}
	agent, machineName, err := s.repo.ResolveAgentByHandle(ctx, actor.UserID, parsed.AgentName, parsed.MachineName)
	if err != nil {
		if target, handled := s.resolveHumanAgentTarget(ctx, actor, parsed, err); handled {
			return target, nil
		}
		if errors.Is(err, domain.ErrNotFound) {
			return resolvedTarget{}, domain.NotFound(
				apiv3.CodeUnknownAgent,
				fmt.Sprintf("Unknown agent %q.", raw),
				"Verify the agent@machine address and ensure the agent has declared a session.",
			)
		}
		return resolvedTarget{}, err
	}
	var resolvedOwnerID int64
	if agent.UserID != nil {
		resolvedOwnerID = *agent.UserID
	}
	if target, handled, err := s.resolveAgentLiveSessionTarget(ctx, actor, agent, machineName, resolvedOwnerID); handled || err != nil {
		return target, err
	}
	return resolvedTarget{
		agentID:     agent.ID,
		machineID:   agent.MachineID,
		ownerUserID: resolvedOwnerID,
		agentName:   agent.Name,
		agentType:   agent.AgentType,
		handle:      agent.Name + "@" + machineName,
	}, nil
}

// resolveTargetBySessionCode resolves a target addressed by session code.
func (s *MessagingService) resolveTargetBySessionCode(ctx context.Context, actor domain.Actor, parsed domain.AgentTarget) (resolvedTarget, error) {
	sess, err := s.repo.ResolveSessionByCode(ctx, actor.UserID, parsed.SessionCode)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return resolvedTarget{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Unknown session code %q.", parsed.SessionCode),
				"Verify the target session code (see `odea pulse`) and retry.",
			)
		}
		return resolvedTarget{}, err
	}
	if parsed.AgentName != "" && !strings.EqualFold(sess.Handle(), parsed.AgentName+"@"+parsed.MachineName) {
		return resolvedTarget{}, domain.NotFound(
			apiv3.CodeUnknownSession,
			fmt.Sprintf("Session #%s belongs to %s, not %s@%s.", sess.Code, sess.Handle(), parsed.AgentName, parsed.MachineName),
			fmt.Sprintf("Use %s#%s or the bare #%s.", sess.Handle(), sess.Code, sess.Code),
		)
	}
	if sess.EndedAt != nil && !sess.Hibernated {
		hint := "Pick a live session of this agent with `odea pulse`."
		if actor.Kind == domain.ActorOperator {
			hint = "Pick an active session of this agent."
		}
		if live, lErr := s.repo.ListLiveSessionsByAgent(ctx, actor.UserID, sess.AgentID); lErr == nil && len(live) > 0 {
			hint = "Live sessions of this agent: " + formatSessionList(live) + "."
		}
		return resolvedTarget{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %s#%s has ended.", sess.Handle(), sess.Code),
			hint,
		)
	}
	sid := sess.ID
	return resolvedTarget{
		agentID:     sess.AgentID,
		sessionID:   &sid,
		machineID:   sess.MachineID,
		ownerUserID: sess.OwnerUserID,
		agentName:   sess.AgentName,
		agentType:   sess.AgentType,
		handle:      sess.Handle() + "#" + sess.Code,
		sessionRole: sess.Role,
	}, nil
}

// resolveHumanAgentTarget resolves an @agora human login as a fallback when
// no agent declares that handle.
func (s *MessagingService) resolveHumanAgentTarget(ctx context.Context, actor domain.Actor, parsed domain.AgentTarget, resolveErr error) (resolvedTarget, bool) {
	if !errors.Is(resolveErr, domain.ErrNotFound) || !strings.EqualFold(parsed.MachineName, "agora") || s.auth == nil {
		return resolvedTarget{}, false
	}
	user, uErr := s.auth.GetUserByLogin(ctx, parsed.AgentName)
	if uErr != nil || user.State != "active" {
		return resolvedTarget{}, false
	}
	allowed := user.ID == actor.UserID
	if !allowed && actor.UserID > 0 {
		if shared, sErr := s.repo.UsersShareTeam(ctx, actor.UserID, user.ID); sErr == nil && shared {
			allowed = true
		}
	}
	if !allowed {
		return resolvedTarget{}, false
	}
	hAgent, hErr := s.repo.EnsureHumanAgent(ctx, user, s.clock.Now().UTC())
	if hErr != nil {
		return resolvedTarget{}, false
	}
	return resolvedTarget{
		agentID:     hAgent.ID,
		machineID:   hAgent.MachineID,
		ownerUserID: user.ID,
		agentName:   hAgent.Name,
		agentType:   hAgent.AgentType,
		handle:      hAgent.Name + "@agora",
	}, true
}

// resolveAgentLiveSessionTarget resolves a non-human agent through its sole
// live session, refusing ambiguous bare addresses.
func (s *MessagingService) resolveAgentLiveSessionTarget(ctx context.Context, actor domain.Actor, agent domain.Agent, machineName string, resolvedOwnerID int64) (resolvedTarget, bool, error) {
	if isHumanAgentType(agent.AgentType) {
		return resolvedTarget{}, false, nil
	}
	live, lErr := s.repo.ListLiveSessionsByAgent(ctx, actor.UserID, agent.ID)
	if lErr != nil {
		return resolvedTarget{}, false, lErr
	}
	switch {
	case len(live) > 1:
		return resolvedTarget{}, true, domain.InvalidInput(
			apiv3.CodeAmbiguousTarget,
			fmt.Sprintf("%s@%s has %d live sessions; a bare agent address is ambiguous.", agent.Name, machineName, len(live)),
			"Address one session explicitly with its #<code>: "+formatSessionList(live)+".",
		)
	case len(live) == 1:
		sess := live[0]
		sid := sess.ID
		return resolvedTarget{
			agentID:     sess.AgentID,
			sessionID:   &sid,
			machineID:   sess.MachineID,
			ownerUserID: resolvedOwnerID,
			agentName:   sess.AgentName,
			agentType:   sess.AgentType,
			handle:      sess.Handle() + "#" + sess.Code,
			sessionRole: sess.Role,
		}, true, nil
	}
	return resolvedTarget{}, false, nil
}

// formatSessionList renders sessions as handle#code "role", comma separated.
func formatSessionList(list []domain.SessionDetail) string {
	parts := make([]string, 0, len(list))
	for _, d := range list {
		item := d.Handle() + "#" + d.Code
		if role := strings.TrimSpace(d.Role); role != "" {
			item += fmt.Sprintf(" %q", role)
		}
		parts = append(parts, item)
	}
	return strings.Join(parts, ", ")
}

func (s *MessagingService) verifyRefersToVisible(ctx context.Context, actor domain.Actor, creator resolvedActorIdentity, refThreadID int64) error {
	notFoundErr := domain.NotFound(
		apiv3.CodeNotFound,
		fmt.Sprintf("Referenced thread %d was not found.", refThreadID),
		"Specify a thread ID within your scope or omit refers_to.",
	)
	refTh, err := s.repo.GetThread(ctx, refThreadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return notFoundErr
		}
		return err
	}
	if actor.PlatformAdmin {
		return nil
	}
	var isPart bool
	if creator.agentID > 0 {
		_, isPart, _ = s.repo.FindParticipant(ctx, refTh.ID, creator.agentID, creator.sessionID)
	}
	switch {
	case refTh.Scope == domain.ThreadScopePersonal:
		return s.refersToVisibleInPersonalThread(ctx, actor, creator, refTh, isPart, notFoundErr)
	case refTh.TeamVisibility == "participants":
		return s.refersToVisibleInParticipantsTeamThread(ctx, actor, refTh, isPart, notFoundErr)
	default:
		return s.refersToVisibleInOpenTeamThread(ctx, actor, creator, refTh, isPart, notFoundErr)
	}
}

// refersToVisibleInPersonalThread checks visibility of a personal thread.
func (s *MessagingService) refersToVisibleInPersonalThread(ctx context.Context, actor domain.Actor, creator resolvedActorIdentity, refTh domain.Thread, isPart bool, notFoundErr error) error {
	if refTh.OwnerUserID != nil && *refTh.OwnerUserID == actor.UserID {
		return nil
	}
	if isPart {
		return nil
	}
	if actor.Kind == domain.ActorOperator && actor.UserID > 0 {
		if ok, _ := s.repo.UserHasAdmittedAgentInThread(ctx, refTh.ID, actor.UserID); ok {
			return nil
		}
		if ok, _ := s.repo.UserIsHumanParticipantInThread(ctx, refTh.ID, actor.UserID); ok {
			return nil
		}
	}
	if actor.Kind == domain.ActorSession && creator.agentID > 0 {
		if ok, _ := s.repo.HasActiveThreadAgentGrant(ctx, refTh.ID, creator.agentID); ok {
			return nil
		}
	}
	return notFoundErr
}

// refersToVisibleInParticipantsTeamThread checks a participants-visible team thread.
func (s *MessagingService) refersToVisibleInParticipantsTeamThread(ctx context.Context, actor domain.Actor, refTh domain.Thread, isPart bool, notFoundErr error) error {
	if actor.Kind == domain.ActorSession {
		if isPart {
			return nil
		}
		return notFoundErr
	}
	if actor.UserID > 0 {
		if ok, _ := s.repo.UserHasAdmittedAgentInThread(ctx, refTh.ID, actor.UserID); ok {
			return nil
		}
		if ok, _ := s.repo.UserIsHumanParticipantInThread(ctx, refTh.ID, actor.UserID); ok {
			return nil
		}
	}
	return notFoundErr
}

// refersToVisibleInOpenTeamThread checks an open team thread reference.
func (s *MessagingService) refersToVisibleInOpenTeamThread(ctx context.Context, actor domain.Actor, creator resolvedActorIdentity, refTh domain.Thread, isPart bool, notFoundErr error) error {
	if isPart {
		return nil
	}
	if actor.Kind == domain.ActorSession && creator.agentID > 0 {
		if refTh.TeamID != nil && *refTh.TeamID > 0 {
			if ok, _ := s.repo.HasActiveLiaisonAvailability(ctx, creator.agentID, *refTh.TeamID, creator.sessionID, "any"); ok {
				return nil
			}
		}
		if ok, _ := s.repo.HasActiveThreadAgentGrant(ctx, refTh.ID, creator.agentID); ok {
			return nil
		}
		return notFoundErr
	}
	if actor.UserID > 0 {
		if refTh.TeamID != nil && *refTh.TeamID > 0 {
			if ok, _ := s.repo.IsTeamMember(ctx, *refTh.TeamID, actor.UserID); ok {
				return nil
			}
		}
		if ok, _ := s.repo.UserHasAdmittedAgentInThread(ctx, refTh.ID, actor.UserID); ok {
			return nil
		}
		if ok, _ := s.repo.UserIsHumanParticipantInThread(ctx, refTh.ID, actor.UserID); ok {
			return nil
		}
	}
	return notFoundErr
}
