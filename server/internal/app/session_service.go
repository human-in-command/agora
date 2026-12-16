package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	sessionCodeAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	presenceTTL         = 5 * time.Minute
)

// DeclareSessionInput holds parameters for POST /api/v3/sessions.
type DeclareSessionInput struct {
	AgentType  string
	Adapter    string
	Name       string
	Repo       string
	Role       string
	SessionKey string
	WakeMode   string
	PID        *int
	CWD        string
	Remote     string
	RepoRoot   string
	ActionID   *int64
}

// SpawnAttacher links a newly declared session to its originating spawn action.
type SpawnAttacher interface {
	AttachDeclaredSession(ctx context.Context, machineID int64, sess domain.SessionDetail, actionID *int64) error
}

// DeclareSessionResult is returned after creating, attaching, or resuming a session.
type DeclareSessionResult struct {
	Session        domain.SessionDetail
	Outcome        string // "created", "attached", or "resumed"
	RelaunchOf     *int64
	RelaunchOfCode string
	RepositoryID   *int64
	Ignored        []domain.SessionIgnoredField
}

// SessionService manages session declaration, listing, and welcome sheets.
type SessionService struct {
	tx            ports.TxManager
	sessions      ports.SessionRepository
	ephemeral     ports.EphemeralStore
	clock         ports.Clock
	version       string
	spawnAttacher SpawnAttacher
	location      *time.Location
}

// SetLocation sets the instance time zone of the times shown in the welcome
// sheet (default UTC).
func (s *SessionService) SetLocation(loc *time.Location) {
	s.location = loc
}

// SetSpawnAttacher attaches an optional SpawnAttacher invoked after session declaration.
func (s *SessionService) SetSpawnAttacher(attacher SpawnAttacher) {
	s.spawnAttacher = attacher
}

// NewSessionService wires a SessionService with its required ports.
func NewSessionService(
	tx ports.TxManager,
	sessions ports.SessionRepository,
	ephemeral ports.EphemeralStore,
	clk ports.Clock,
	version string,
) *SessionService {
	return &SessionService{
		tx:        tx,
		sessions:  sessions,
		ephemeral: ephemeral,
		clock:     clk,
		version:   version,
	}
}

// DeclareSession creates a new session (or resumes an active session matching
// session_key) on the authenticated machine.
func (s *SessionService) DeclareSession(ctx context.Context, actor domain.Actor, in DeclareSessionInput) (DeclareSessionResult, error) {
	idn, err := validateDeclareSessionInput(actor, in)
	if err != nil {
		return DeclareSessionResult{}, err
	}
	now := s.clock.Now().UTC()
	res, err := s.declareSessionTx(ctx, actor, in, idn, now)
	if err != nil {
		return DeclareSessionResult{}, err
	}
	s.recordDeclaredSessionPresence(ctx, res, now)
	if s.spawnAttacher != nil && (in.ActionID != nil || idn.sessionKey != "") {
		_ = s.spawnAttacher.AttachDeclaredSession(ctx, actor.MachineID, res.Session, in.ActionID)
		if refreshed, getErr := s.sessions.GetSessionByID(ctx, res.Session.ID); getErr == nil {
			res.Session = refreshed
		}
	}
	return res, nil
}

type declareSessionIdentity struct {
	agentType   string
	adapter     string
	repo        string
	name        string
	role        string
	rawRemote   string
	cleanRemote string
	cleanRoot   string
	cleanCWD    string
	sessionKey  string
	wakeMode    string
}

func validateDeclareSessionInput(actor domain.Actor, in DeclareSessionInput) (declareSessionIdentity, error) {
	if actor.MachineID <= 0 {
		return declareSessionIdentity{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"A machine token is required to declare a session.",
			"Authenticate with X-Agora-Token from an enrolled machine.",
		)
	}
	agentType := strings.TrimSpace(in.AgentType)
	if agentType == "" {
		agentType = strings.TrimSpace(in.Adapter)
	}
	if agentType == "" {
		agentType = "agent"
	}
	// A session is never a human: human-authored messages are what approve
	// high-impact actions (the max launch level), so a connector cannot
	// declare one.
	if domain.IsHumanAgentType(agentType) {
		return declareSessionIdentity{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A session cannot be declared with the human agent type.",
			"Declare the session with its tool's agent type (claude-code, codex, gemini, ...).",
			apiv3.FieldProblem{Name: "agent_type", Problem: "human is reserved for people"},
		)
	}
	adapter := strings.TrimSpace(in.Adapter)
	if adapter == "" {
		adapter = agentType
	}
	repo := domain.NormalizeRepositorySlug(in.Repo)
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if strings.EqualFold(agentType, "application") {
			return declareSessionIdentity{}, domain.InvalidInput(
				apiv3.CodeIncompleteIdentity,
				"An application session must declare an explicit name.",
				"Provide a non-empty 'name' between 2 and 63 characters.",
				apiv3.FieldProblem{Name: "name", Problem: "is required for application agents"},
			)
		}
		name = domain.DerivedAgentName(agentType, repo)
	}
	if len(name) < 2 || len(name) > 63 {
		return declareSessionIdentity{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Agent name must be between 2 and 63 characters.",
			"Provide a valid agent name between 2 and 63 characters.",
			apiv3.FieldProblem{Name: "name", Problem: "must be between 2 and 63 characters"},
		)
	}
	role := strings.TrimSpace(in.Role)
	if role != "" && (strings.ContainsAny(role, "\r\n") || utf8.RuneCountInString(role) > apiv3.RoleMaxLen) {
		return declareSessionIdentity{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Role must be a single line of at most %d characters.", apiv3.RoleMaxLen),
			"Provide a short single-line role.",
			apiv3.FieldProblem{Name: "role", Problem: fmt.Sprintf("must be single-line and <= %d characters", apiv3.RoleMaxLen)},
		)
	}
	rawRemote := strings.TrimSpace(in.Remote)
	return declareSessionIdentity{
		agentType:   agentType,
		adapter:     adapter,
		repo:        repo,
		name:        name,
		role:        role,
		rawRemote:   rawRemote,
		cleanRemote: domain.NormalizeRemote(rawRemote, nil),
		cleanRoot:   domain.TruncateRunes(strings.TrimSpace(in.RepoRoot), 1024),
		cleanCWD:    strings.TrimSpace(in.CWD),
		sessionKey:  strings.TrimSpace(in.SessionKey),
		wakeMode:    declareWakeMode(in.WakeMode, agentType, adapter),
	}, nil
}

func declareWakeMode(rawWakeMode, agentType, adapter string) string {
	switch strings.ToLower(strings.TrimSpace(rawWakeMode)) {
	case "poussee", "push":
		return "push"
	case "sondage", "poll":
		return "poll"
	default:
		if agentType == "application" || adapter == "poll" || adapter == "sondage" || adapter == "api" {
			return "poll"
		}
		return "push"
	}
}

func (s *SessionService) declareSessionTx(ctx context.Context, actor domain.Actor, in DeclareSessionInput, idn declareSessionIdentity, now time.Time) (DeclareSessionResult, error) {
	var res DeclareSessionResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		r, txErr := s.declareSessionInTx(txCtx, actor, in, idn, now)
		res = r
		return txErr
	})
	if err != nil {
		return DeclareSessionResult{}, err
	}
	return res, nil
}

func (s *SessionService) declareSessionInTx(txCtx context.Context, actor domain.Actor, in DeclareSessionInput, idn declareSessionIdentity, now time.Time) (DeclareSessionResult, error) {
	if res, handled, err := s.attachExistingDeclaredSessionInTx(txCtx, actor, in, idn, now); handled || err != nil {
		return res, err
	}
	return s.createDeclaredSessionInTx(txCtx, actor, in, idn, now)
}

func (s *SessionService) attachExistingDeclaredSessionInTx(txCtx context.Context, actor domain.Actor, in DeclareSessionInput, idn declareSessionIdentity, now time.Time) (DeclareSessionResult, bool, error) {
	if idn.sessionKey == "" {
		return DeclareSessionResult{}, false, nil
	}
	existing, err := s.sessions.FindActiveSessionByKey(txCtx, actor.MachineID, idn.sessionKey)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return DeclareSessionResult{}, false, nil
		}
		return DeclareSessionResult{}, false, err
	}
	var ignored []domain.SessionIgnoredField
	var fillRole *string
	if existing.Role == "" && idn.role != "" {
		holder, hErr := s.sessions.FindRoleHolder(txCtx, existing.AgentID, idn.role, existing.ID)
		if hErr != nil {
			return DeclareSessionResult{}, false, hErr
		}
		if holder != nil {
			ignored = append(ignored, domain.SessionIgnoredField{
				Field:     "role",
				Announced: idn.role,
				Applied:   existing.Role,
				HeldBy: map[string]any{
					"session_id": holder.ID,
					"code":       holder.Code,
					"role":       holder.Role,
				},
				Why: fmt.Sprintf("Role %q is already held by open session %q (#%d) of %s.", idn.role, holder.Code, holder.ID, existing.Handle()),
			})
		} else {
			rCopy := idn.role
			fillRole = &rCopy
		}
	}
	attached, err := s.sessions.UpdateSessionAttachment(txCtx, existing.ID, in.PID, idn.cleanCWD, idn.cleanRemote, idn.cleanRoot, fillRole, now)
	if err != nil {
		return DeclareSessionResult{}, false, err
	}
	repoID, err := s.sessions.ResolveAndLinkRepository(txCtx, actor.UserID, attached.ID, actor.MachineName, idn.rawRemote, idn.cleanRoot, idn.cleanCWD)
	if err != nil {
		return DeclareSessionResult{}, false, err
	}
	return DeclareSessionResult{
		Session:      attached,
		Outcome:      "attached",
		RepositoryID: repoID,
		Ignored:      ignored,
	}, true, nil
}

func (s *SessionService) createDeclaredSessionInTx(txCtx context.Context, actor domain.Actor, in DeclareSessionInput, idn declareSessionIdentity, now time.Time) (DeclareSessionResult, error) {
	agent, err := s.sessions.GetOrCreateAgent(txCtx, actor.MachineID, idn.agentType, idn.name, idn.repo, now)
	if err != nil {
		return DeclareSessionResult{}, err
	}
	var ignored []domain.SessionIgnoredField
	roleToCreate := idn.role
	if roleToCreate != "" {
		holder, hErr := s.sessions.FindRoleHolder(txCtx, agent.ID, roleToCreate, 0)
		if hErr != nil {
			return DeclareSessionResult{}, hErr
		}
		if holder != nil {
			ignored = append(ignored, domain.SessionIgnoredField{
				Field:     "role",
				Announced: roleToCreate,
				Applied:   "",
				HeldBy: map[string]any{
					"session_id": holder.ID,
					"code":       holder.Code,
					"role":       holder.Role,
				},
				Why: fmt.Sprintf("Role %q is already held by open session %q (#%d) of %s@%s.", roleToCreate, holder.Code, holder.ID, agent.Name, actor.MachineName),
			})
			roleToCreate = ""
		}
	}
	created, err := s.allocateDeclaredSessionCode(txCtx, actor, in, idn, agent, roleToCreate, now)
	if err != nil {
		return DeclareSessionResult{}, err
	}
	outcome, relaunchOf, relaunchOfCode, created, err := s.resumeClosedDeclaredSessionInTx(txCtx, agent, idn.sessionKey, created, now)
	if err != nil {
		return DeclareSessionResult{}, err
	}
	if _, err := s.sessions.AcceptPendingInvitations(txCtx, agent.ID, created.ID, now); err != nil {
		return DeclareSessionResult{}, err
	}
	repoID, err := s.sessions.ResolveAndLinkRepository(txCtx, actor.UserID, created.ID, actor.MachineName, idn.rawRemote, idn.cleanRoot, idn.cleanCWD)
	if err != nil {
		return DeclareSessionResult{}, err
	}
	return DeclareSessionResult{
		Session: domain.SessionDetail{
			Session:     created,
			AgentName:   agent.Name,
			AgentType:   agent.AgentType,
			Repo:        agent.Repo,
			MachineID:   actor.MachineID,
			MachineName: actor.MachineName,
			OwnerUserID: actor.UserID,
		},
		Outcome:        outcome,
		RelaunchOf:     relaunchOf,
		RelaunchOfCode: relaunchOfCode,
		RepositoryID:   repoID,
		Ignored:        ignored,
	}, nil
}

func (s *SessionService) allocateDeclaredSessionCode(txCtx context.Context, actor domain.Actor, in DeclareSessionInput, idn declareSessionIdentity, agent domain.Agent, roleToCreate string, now time.Time) (domain.Session, error) {
	var created domain.Session
	for attempt := 0; attempt < 5; attempt++ {
		code, err := randomFromAlphabet(sessionCodeAlphabet, 5)
		if err != nil {
			return domain.Session{}, err
		}
		created, err = s.sessions.CreateSession(txCtx, domain.Session{
			AgentID:    agent.ID,
			Code:       code,
			Role:       roleToCreate,
			SessionKey: idn.sessionKey,
			Adapter:    idn.adapter,
			WakeMode:   idn.wakeMode,
			StartedAt:  now,
			LastSeenAt: now,
			PID:        in.PID,
			CWD:        idn.cleanCWD,
			RepoRemote: idn.cleanRemote,
			RepoRoot:   idn.cleanRoot,
			// Its welcome sheet is current: nothing to announce.
			NewsThrough: domain.LatestAgentNewsID(),
		})
		if err == nil {
			break
		}
		if !errors.Is(err, domain.ErrConflict) {
			return domain.Session{}, err
		}
	}
	if created.ID == 0 {
		return domain.Session{}, fmt.Errorf("allocate unique session code: %w", domain.ErrConflict)
	}
	return created, nil
}

func (s *SessionService) resumeClosedDeclaredSessionInTx(txCtx context.Context, agent domain.Agent, sessionKey string, created domain.Session, now time.Time) (string, *int64, string, domain.Session, error) {
	outcome := "created"
	if sessionKey == "" {
		return outcome, nil, "", created, nil
	}
	prev, rErr := s.sessions.ResumeClosedSessionByKey(txCtx, agent.ID, sessionKey, created.ID, now)
	if rErr != nil {
		return outcome, nil, "", created, rErr
	}
	if prev == nil {
		return outcome, nil, "", created, nil
	}
	pid := prev.ID
	created.RelaunchState = "restarted"
	return "resumed", &pid, prev.Code, created, nil
}

func (s *SessionService) recordDeclaredSessionPresence(ctx context.Context, res DeclareSessionResult, now time.Time) {
	// Record volatile live presence outside the SQL transaction without wiping
	// existing activity or turn fields when attaching to an open session.
	if s.ephemeral == nil {
		return
	}
	var p ports.SessionPresence
	if res.Outcome == "attached" {
		if cur, err := s.ephemeral.GetPresence(ctx, res.Session.ID); err == nil && cur != nil {
			p = *cur
		}
	}
	p.SessionID = res.Session.ID
	p.LastSeenAt = now
	if p.Presence == "" {
		p.Presence = "available"
	}
	if p.ActivityState == "" {
		p.ActivityState = "idle"
	}
	_ = s.ephemeral.UpsertPresence(ctx, p, presenceTTL)
}

// GetSession fetches a single session if the actor is authorized to inspect it.
func (s *SessionService) GetSession(ctx context.Context, actor domain.Actor, sessionID int64) (domain.SessionDetail, error) {
	if !actor.IsAuthenticated() {
		return domain.SessionDetail{}, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required.",
			"Provide a valid machine token or interface session.",
		)
	}
	detail, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.SessionDetail{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier and retry.",
			).WithResource("session", sessionID)
		}
		return domain.SessionDetail{}, err
	}
	if !actor.CanAdmin() && detail.MachineID != actor.MachineID {
		return domain.SessionDetail{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot access a session belonging to another machine.",
			"Use a credential for the owning machine or an operator account.",
		)
	}
	return detail, nil
}

// ListConnectorSessions returns active sessions belonging to the authenticated machine.
func (s *SessionService) ListConnectorSessions(ctx context.Context, actor domain.Actor) ([]domain.SessionDetail, error) {
	if actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"A machine token is required to list connector sessions.",
			"Authenticate with X-Agora-Token from an enrolled machine.",
		)
	}
	return s.sessions.ListActiveSessions(ctx, domain.SessionFilter{
		MachineID: actor.MachineID,
	})
}

// ListSessions returns active sessions visible to the authenticated actor.
func (s *SessionService) ListSessions(ctx context.Context, actor domain.Actor) ([]domain.SessionDetail, error) {
	if !actor.IsAuthenticated() {
		return nil, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required to list sessions.",
			"Provide a valid machine token or interface session.",
		)
	}
	filter := domain.SessionFilter{}
	if !actor.CanAdmin() {
		filter.OwnerUserID = actor.UserID
	}
	return s.sessions.ListActiveSessions(ctx, filter)
}

// ListUISessions returns active sessions for the operator web interface.
func (s *SessionService) ListUISessions(ctx context.Context, actor domain.Actor) ([]domain.SessionDetail, error) {
	if !actor.CanAdmin() {
		return nil, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Operator privileges are required to list UI sessions.",
			"Authenticate as a platform operator and retry.",
		)
	}
	return s.sessions.ListActiveSessions(ctx, domain.SessionFilter{})
}
