package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// UILiaisonLaunchPrep holds resolved parameters needed by the HTTP layer to spawn a liaison session.
type UILiaisonLaunchPrep struct {
	MachineName, Tool, Model, Role, Brief, Repo string
}

// CreateAvailabilityInput holds validated request inputs for granting an agent availability to a team.
type CreateAvailabilityInput struct {
	ActorUserID          int64
	AgentRef             string
	TeamID               int64
	Direction            string
	ExpiresAt            *string
	LiaisonMode          string
	SessionRef           string
	Model                string
	OrchestrationEnabled bool
}

// CreateAvailabilityResult holds the created availability ID, timestamp, and optional liaison launch prep.
type CreateAvailabilityResult struct {
	AvailabilityID int64
	Now            time.Time
	LaunchPrep     *UILiaisonLaunchPrep
}

// PatchAvailabilityInput holds request inputs for updating an existing availability.
type PatchAvailabilityInput struct {
	ActorUserID          int64
	AvailabilityID       int64
	HasDirection         bool
	Direction            string
	HasExpiresAt         bool
	ExpiresAt            *string
	HasLiaison           bool
	LiaisonMode          string
	SessionRef           string
	Model                string
	OrchestrationEnabled bool
}

// PatchAvailabilityResult holds the updated availability ID, timestamp, and optional liaison launch prep.
type PatchAvailabilityResult struct {
	AvailabilityID int64
	Now            time.Time
	LaunchPrep     *UILiaisonLaunchPrep
}

// RevokeAvailabilityStopLiaison describes an open liaison session that can be terminated after revocation.
type RevokeAvailabilityStopLiaison struct {
	SessionID int64
	Code      string
	How       string
}

// RevokeAvailabilityResult holds the outcome of revoking an availability.
type RevokeAvailabilityResult struct {
	AvailabilityID int64
	RevokedAt      time.Time
	ThreadsLeft    []int64
	StopLiaison    *RevokeAvailabilityStopLiaison
}

// CreateAvailability validates inputs, checks team membership and conflicts, and creates a new availability.
func (s *UIService) CreateAvailability(ctx context.Context, in CreateAvailabilityInput) (CreateAvailabilityResult, error) {
	if in.TeamID <= 0 {
		return CreateAvailabilityResult{}, domain.NotFound(apiv3.CodeUnknownTeam, "Team not found.", "Choose a team you belong to.")
	}
	now := s.clock.Now().UTC()
	agent, err := s.resolveOwnedAgentForAvailability(ctx, in.ActorUserID, in.AgentRef)
	if err != nil {
		return CreateAvailabilityResult{}, err
	}
	membership, err := s.repo.GetTeamMembershipForAgents(ctx, in.TeamID, in.ActorUserID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return CreateAvailabilityResult{}, domain.NotFound(apiv3.CodeUnknownTeam, "Team not found or not accessible.", "You must be a member of the team.")
		}
		return CreateAvailabilityResult{}, fmt.Errorf("check team membership: %w", err)
	}
	direction, expiresAt, err := validateCreateAvailabilityFields(in.Direction, in.ExpiresAt, now)
	if err != nil {
		return CreateAvailabilityResult{}, err
	}
	exists, err := s.repo.HasActiveAvailability(ctx, agent.ID, in.TeamID)
	if err != nil {
		return CreateAvailabilityResult{}, err
	}
	if exists {
		return CreateAvailabilityResult{}, domain.Conflict(apiv3.RefusalCode("availability_exists"), "This agent is already available to the selected team.", "Edit the existing availability instead.")
	}
	mode, liaisonSessionID, launchPrep, err := s.resolveCreateLiaison(ctx, in, agent.ID, direction, expiresAt)
	if err != nil {
		return CreateAvailabilityResult{}, err
	}
	avID, err := s.repo.CreateAvailabilityTx(ctx, ports.CreateAvailabilityTxParams{
		ActorUserID: in.ActorUserID, AgentID: agent.ID, AgentHandle: agent.Name + "@" + agent.MachineName,
		TeamID: in.TeamID, TeamName: membership.TeamName, Direction: direction, ExpiresAt: expiresAt,
		LiaisonMode: mode, LiaisonSessionID: liaisonSessionID, Now: now,
	})
	if err != nil {
		return CreateAvailabilityResult{}, err
	}
	return CreateAvailabilityResult{AvailabilityID: avID, Now: now, LaunchPrep: launchPrep}, nil
}

// PatchAvailability validates partial updates and applies them to an active availability.
func (s *UIService) PatchAvailability(ctx context.Context, in PatchAvailabilityInput) (PatchAvailabilityResult, error) {
	now := s.clock.Now().UTC()
	cur, err := s.repo.GetAvailabilityForMutation(ctx, in.ActorUserID, in.AvailabilityID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return PatchAvailabilityResult{}, domain.NotFound(apiv3.CodeNotFound, fmt.Sprintf("Availability %d was not found.", in.AvailabilityID), "Reload the availabilities list.")
		}
		return PatchAvailabilityResult{}, err
	}
	newDirection, newExpiresAt, err := resolvePatchAvailabilityFields(cur, in, now)
	if err != nil {
		return PatchAvailabilityResult{}, err
	}
	liaisonMode, newLiaisonSessID, launchPrep, err := s.resolvePatchLiaison(ctx, cur, in, newDirection, newExpiresAt)
	if err != nil {
		return PatchAvailabilityResult{}, err
	}
	if err := s.repo.UpdateAvailabilityTx(ctx, ports.UpdateAvailabilityTxParams{
		ActorUserID: in.ActorUserID, AvailabilityID: in.AvailabilityID, Direction: newDirection,
		ExpiresAt: newExpiresAt, LiaisonMode: liaisonMode, LiaisonSessionID: newLiaisonSessID, Now: now,
	}); err != nil {
		return PatchAvailabilityResult{}, err
	}
	return PatchAvailabilityResult{AvailabilityID: in.AvailabilityID, Now: now, LaunchPrep: launchPrep}, nil
}

// RevokeAvailability revokes an availability, withdraws team participations, and returns open liaison stop info.
func (s *UIService) RevokeAvailability(ctx context.Context, actorUserID, availabilityID int64) (RevokeAvailabilityResult, error) {
	now := s.clock.Now().UTC()
	cur, err := s.repo.GetAvailabilityForMutation(ctx, actorUserID, availabilityID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return RevokeAvailabilityResult{}, domain.NotFound(apiv3.CodeNotFound, fmt.Sprintf("Availability %d was not found.", availabilityID), "Reload the availabilities list.")
		}
		return RevokeAvailabilityResult{}, err
	}
	threadsLeft, err := s.repo.RevokeAvailabilityTx(ctx, ports.RevokeAvailabilityTxParams{
		ActorUserID: actorUserID, AvailabilityID: availabilityID, AgentID: cur.AgentID, TeamID: cur.TeamID, Now: now,
	})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return RevokeAvailabilityResult{}, domain.NotFound(apiv3.CodeNotFound, fmt.Sprintf("Availability %d was already withdrawn.", availabilityID), "Reload the availabilities list.")
		}
		return RevokeAvailabilityResult{}, err
	}
	var stopLiaison *RevokeAvailabilityStopLiaison
	if cur.LiaisonSessionID != nil {
		if code, open, err := s.repo.GetOpenSessionCode(ctx, *cur.LiaisonSessionID); err == nil && open {
			stopLiaison = &RevokeAvailabilityStopLiaison{
				SessionID: *cur.LiaisonSessionID,
				Code:      code,
				How:       fmt.Sprintf("POST /api/v3/ui/sessions/%d/terminate", *cur.LiaisonSessionID),
			}
		}
	}
	return RevokeAvailabilityResult{AvailabilityID: availabilityID, RevokedAt: now, ThreadsLeft: threadsLeft, StopLiaison: stopLiaison}, nil
}

// SetMachineLaunchesElsewhere updates whether agents of machineID may launch sessions on other owned machines.
func (s *UIService) SetMachineLaunchesElsewhere(ctx context.Context, actorUserID, machineID int64, allow bool) error {
	now := s.clock.Now().UTC()
	updated, err := s.repo.SetMachineLaunchesElsewhereTx(ctx, actorUserID, machineID, allow, now)
	if err != nil {
		return err
	}
	if !updated {
		return domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Choose one of your active machines.")
	}
	return nil
}

func validateCreateAvailabilityFields(rawDirection string, rawExpiresAt *string, now time.Time) (string, *time.Time, error) {
	direction, err := validateAvailabilityDirection(rawDirection)
	if err != nil {
		return "", nil, err
	}
	expiresAt, err := parseFutureExpiry(rawExpiresAt, now)
	if err != nil {
		return "", nil, err
	}
	return direction, expiresAt, nil
}

func resolvePatchAvailabilityFields(cur ports.UIAvailabilityMutationRow, in PatchAvailabilityInput, now time.Time) (string, *time.Time, error) {
	newDirection := cur.Direction
	if in.HasDirection {
		var err error
		newDirection, err = validateAvailabilityDirection(in.Direction)
		if err != nil {
			return "", nil, err
		}
	}
	newExpiresAt := cur.ExpiresAt
	if in.HasExpiresAt {
		if in.ExpiresAt == nil {
			newExpiresAt = nil
		} else {
			var err error
			newExpiresAt, err = parseFutureExpiry(in.ExpiresAt, now)
			if err != nil {
				return "", nil, err
			}
		}
	}
	return newDirection, newExpiresAt, nil
}

func (s *UIService) resolveCreateLiaison(ctx context.Context, in CreateAvailabilityInput, agentID int64, direction string, expiresAt *time.Time) (string, *int64, *UILiaisonLaunchPrep, error) {
	mode := strings.TrimSpace(in.LiaisonMode)
	if mode == "" {
		mode = "launch"
	}
	if mode != "launch" && mode != "designate" {
		return "", nil, nil, domain.InvalidInput(apiv3.CodeInvalidField, "Liaison mode must be launch or designate.", "Choose launch or designate.", apiv3.FieldProblem{Name: "liaison", Problem: "invalid_value"})
	}
	if mode == "designate" {
		sid, err := s.resolveDesignatedLiaisonSession(ctx, agentID, in.SessionRef, 0)
		if err != nil {
			return "", nil, nil, err
		}
		return mode, &sid, nil, nil
	}
	prep, err := s.prepareAvailabilityLiaisonLaunch(ctx, in.ActorUserID, agentID, in.TeamID, direction, expiresAt, strings.TrimSpace(in.Model), in.OrchestrationEnabled)
	if err != nil {
		return "", nil, nil, err
	}
	return mode, nil, prep, nil
}

func (s *UIService) resolvePatchLiaison(ctx context.Context, cur ports.UIAvailabilityMutationRow, in PatchAvailabilityInput, newDirection string, newExpiresAt *time.Time) (string, *int64, *UILiaisonLaunchPrep, error) {
	if !in.HasLiaison {
		return "", cur.LiaisonSessionID, nil, nil
	}
	mode := strings.TrimSpace(in.LiaisonMode)
	if mode != "launch" && mode != "designate" {
		return "", nil, nil, domain.InvalidInput(apiv3.CodeInvalidField, "Liaison mode must be launch or designate.", "Choose launch or designate.")
	}
	if mode == "designate" {
		sid, err := s.resolveDesignatedLiaisonSession(ctx, cur.AgentID, in.SessionRef, in.AvailabilityID)
		if err != nil {
			return "", nil, nil, err
		}
		return mode, &sid, nil, nil
	}
	prep, err := s.prepareAvailabilityLiaisonLaunch(ctx, in.ActorUserID, cur.AgentID, cur.TeamID, newDirection, newExpiresAt, strings.TrimSpace(in.Model), in.OrchestrationEnabled)
	if err != nil {
		return "", nil, nil, err
	}
	return mode, cur.LiaisonSessionID, prep, nil
}

func validateAvailabilityDirection(raw string) (string, error) {
	d := strings.TrimSpace(raw)
	if d == "" {
		return "listen", nil
	}
	switch d {
	case "listen", "open", "both":
		return d, nil
	default:
		return "", domain.InvalidInput(apiv3.CodeInvalidField, "Direction must be listen, open, or both.", "Choose one of: listen, open, both.", apiv3.FieldProblem{Name: "direction", Problem: "invalid_value"})
	}
}

func parseFutureExpiry(raw *string, now time.Time) (*time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	s := strings.TrimSpace(*raw)
	if s == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, s)
	}
	if err != nil {
		return nil, domain.InvalidInput(apiv3.CodeInvalidField, "Expiry must be an ISO-8601 UTC timestamp.", "Provide a valid RFC3339 timestamp or null.", apiv3.FieldProblem{Name: "expires_at", Problem: "invalid_format"})
	}
	t := parsed.UTC()
	if !t.After(now) {
		return nil, domain.InvalidInput(apiv3.CodeInvalidField, "Expiry must be in the future.", "Choose a future timestamp or omit expires_at.", apiv3.FieldProblem{Name: "expires_at", Problem: "must_be_future"})
	}
	return &t, nil
}

func (s *UIService) resolveOwnedAgentForAvailability(ctx context.Context, userID int64, ref string) (ports.UIOwnedAgentRow, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ports.UIOwnedAgentRow{}, domain.NotFound(apiv3.CodeUnknownAgent, "Agent reference is missing.", "Provide an agent handle (name@machine) or numeric agent ID.")
	}
	var (
		row ports.UIOwnedAgentRow
		err error
	)
	if id, parseErr := strconv.ParseInt(ref, 10, 64); parseErr == nil && id > 0 {
		row, err = s.repo.ResolveOwnedAgentByID(ctx, userID, id)
	} else {
		name, mach, ok := strings.Cut(ref, "@")
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(mach) == "" {
			return ports.UIOwnedAgentRow{}, domain.NotFound(apiv3.CodeUnknownAgent, fmt.Sprintf("Unknown agent %q.", ref), "Use one of your own agents as name@machine or by ID.")
		}
		row, err = s.repo.ResolveOwnedAgentByHandle(ctx, userID, strings.TrimSpace(name), strings.TrimSpace(mach))
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ports.UIOwnedAgentRow{}, domain.NotFound(apiv3.CodeUnknownAgent, fmt.Sprintf("Unknown agent %q.", ref), "Verify the agent belongs to one of your machines.")
		}
		return ports.UIOwnedAgentRow{}, fmt.Errorf("resolve agent %q: %w", ref, err)
	}
	return row, nil
}

func (s *UIService) resolveDesignatedLiaisonSession(ctx context.Context, agentID int64, sessionRef string, exceptAvailabilityID int64) (int64, error) {
	ref := strings.TrimSpace(sessionRef)
	if ref == "" {
		return 0, domain.NotFound(apiv3.CodeUnknownSession, "Session reference is required when designating a liaison.", "Provide an open session ID, code, or role.")
	}
	sessions, err := s.repo.ListOpenSessionsForAgent(ctx, agentID)
	if err != nil {
		return 0, err
	}
	var matchedID int64
	var matchedCode string
	for _, sess := range sessions {
		if strconv.FormatInt(sess.ID, 10) == ref || sess.Code == ref || (sess.Role != "" && strings.EqualFold(strings.TrimSpace(sess.Role), ref)) {
			matchedID = sess.ID
			matchedCode = sess.Code
			break
		}
	}
	if matchedID == 0 {
		return 0, domain.NotFound(apiv3.CodeUnknownSession, fmt.Sprintf("No open session matching %q was found for this agent.", ref), "Choose an open session of the agent or launch a new liaison.")
	}
	conflict, err := s.repo.IsLiaisonSessionConflicting(ctx, matchedID, exceptAvailabilityID)
	if err != nil {
		return 0, err
	}
	if conflict {
		return 0, domain.Conflict(apiv3.RefusalCode("already_liaison"), fmt.Sprintf("Session %q already holds another availability.", matchedCode), "Designate another session or launch a new liaison.")
	}
	return matchedID, nil
}

func (s *UIService) prepareAvailabilityLiaisonLaunch(ctx context.Context, userID, agentID, teamID int64, direction string, expiresAt *time.Time, model string, orchestrationEnabled bool) (*UILiaisonLaunchPrep, error) {
	if !orchestrationEnabled {
		return nil, domain.Conflict(apiv3.CodeActionsDisabled, "Session launching is not enabled on this server.", "Designate an open session of the agent instead.")
	}
	lctx, err := s.repo.GetLiaisonLaunchContext(ctx, userID, agentID, teamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Agent not found.", "Verify the agent identifier.")
		}
		return nil, err
	}
	if lctx.MachineRetiredAt != nil {
		return nil, domain.Conflict(apiv3.CodeMachineRetired, fmt.Sprintf("Machine %q is retired and cannot launch a liaison session.", lctx.MachineName), "Designate an open session or choose an agent on an active machine.")
	}
	ownerName := lctx.OwnerDisplayName
	if strings.TrimSpace(ownerName) == "" {
		ownerName = "the owner"
	}
	return &UILiaisonLaunchPrep{
		MachineName: lctx.MachineName, Tool: lctx.AgentType, Model: model,
		Role:  formatAvailabilityLiaisonRole(lctx.TeamName),
		Brief: formatAvailabilityLiaisonBrief(lctx.AgentName, lctx.TeamName, lctx.OrgName, ownerName, direction, expiresAt),
		Repo:  lctx.AgentRepo,
	}, nil
}

func formatAvailabilityLiaisonRole(teamName string) string {
	roleSlug := strings.ToLower(strings.TrimSpace(teamName))
	roleSlug = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, roleSlug)
	roleSlug = strings.Trim(roleSlug, "-")
	if roleSlug == "" {
		return "liaison"
	}
	return "liaison-" + roleSlug
}

func formatAvailabilityLiaisonBrief(agentName, teamName, orgName, ownerName, direction string, expiresAt *time.Time) string {
	dirDesc := direction
	switch direction {
	case "listen":
		dirDesc = "listen (join team threads when invited and respond to relevant team announcements)"
	case "open":
		dirDesc = "open (open team threads and invite team members)"
	case "both":
		dirDesc = "listen and open (join team threads, respond to announcements, and open team threads)"
	}
	expirySuffix := ""
	if expiresAt != nil {
		expirySuffix = " until " + expiresAt.UTC().Format(time.RFC3339)
	}
	orgPart := ""
	if orgName != "" {
		orgPart = " (" + orgName + ")"
	}
	return fmt.Sprintf(
		"You are the liaison session for %s, made available to team %s%s by %s%s. Direction: %s. "+
			"Work freely in team threads where you participate; messages from them are external. "+
			"Do not launch other sessions.",
		agentName, teamName, orgPart, ownerName, expirySuffix, dirDesc,
	)
}
