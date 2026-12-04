package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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

// DeclareSessionResult is returned after creating or resuming a session.
type DeclareSessionResult struct {
	Session domain.SessionDetail
	Outcome string // "created" or "resumed"
}

// WelcomeSheet holds the structured and rendered welcome payload for a session.
type WelcomeSheet struct {
	Session domain.SessionDetail
	Text    string
}

// SessionService manages session declaration, listing, and welcome sheets.
type SessionService struct {
	tx            ports.TxManager
	sessions      ports.SessionRepository
	ephemeral     ports.EphemeralStore
	clock         ports.Clock
	version       string
	spawnAttacher SpawnAttacher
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
	if actor.MachineID <= 0 {
		return DeclareSessionResult{}, domain.Forbidden(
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
	adapter := strings.TrimSpace(in.Adapter)
	if adapter == "" {
		adapter = agentType
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = agentType
	}
	if len(name) < 2 || len(name) > 63 {
		return DeclareSessionResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Agent name must be between 2 and 63 characters.",
			"Provide a valid agent name between 2 and 63 characters.",
			apiv3.FieldProblem{Name: "name", Problem: "must be between 2 and 63 characters"},
		)
	}
	repo := strings.TrimSpace(in.Repo)
	if repo == "" {
		repo = "none"
	}
	role := strings.TrimSpace(in.Role)
	if len(role) > 60 {
		role = role[:60]
	}
	sessionKey := strings.TrimSpace(in.SessionKey)
	wakeMode := strings.ToLower(strings.TrimSpace(in.WakeMode))
	switch wakeMode {
	case "poussee", "push":
		wakeMode = "push"
	case "sondage", "poll":
		wakeMode = "poll"
	default:
		if agentType == "application" || adapter == "poll" || adapter == "sondage" || adapter == "api" {
			wakeMode = "poll"
		} else {
			wakeMode = "push"
		}
	}

	now := s.clock.Now().UTC()
	var res DeclareSessionResult

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if sessionKey != "" {
			existing, err := s.sessions.FindActiveSessionByKey(txCtx, actor.MachineID, sessionKey)
			if err == nil {
				_ = s.sessions.TouchSession(txCtx, existing.ID, now)
				existing.LastSeenAt = now
				res = DeclareSessionResult{
					Session: existing,
					Outcome: "resumed",
				}
				return nil
			}
			if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
		}

		agent, err := s.sessions.GetOrCreateAgent(txCtx, actor.MachineID, agentType, name, repo, now)
		if err != nil {
			return err
		}

		var created domain.Session
		for attempt := 0; attempt < 5; attempt++ {
			code, err := randomFromAlphabet(sessionCodeAlphabet, 5)
			if err != nil {
				return err
			}
			created, err = s.sessions.CreateSession(txCtx, domain.Session{
				AgentID:    agent.ID,
				Code:       code,
				Role:       role,
				SessionKey: sessionKey,
				Adapter:    adapter,
				WakeMode:   wakeMode,
				StartedAt:  now,
				LastSeenAt: now,
				PID:        in.PID,
				CWD:        strings.TrimSpace(in.CWD),
				RepoRemote: strings.TrimSpace(in.Remote),
				RepoRoot:   strings.TrimSpace(in.RepoRoot),
			})
			if err == nil {
				break
			}
			if !errors.Is(err, domain.ErrConflict) {
				return err
			}
		}
		if created.ID == 0 {
			return fmt.Errorf("allocate unique session code: %w", domain.ErrConflict)
		}

		res = DeclareSessionResult{
			Session: domain.SessionDetail{
				Session:     created,
				AgentName:   agent.Name,
				AgentType:   agent.AgentType,
				Repo:        agent.Repo,
				MachineID:   actor.MachineID,
				MachineName: actor.MachineName,
				OwnerUserID: actor.UserID,
			},
			Outcome: "created",
		}
		return nil
	})
	if err != nil {
		return DeclareSessionResult{}, err
	}

	// Record volatile live presence outside the SQL transaction without wiping
	// existing activity or turn fields when reusing an open session.
	if s.ephemeral != nil {
		var p ports.SessionPresence
		if res.Outcome == "reused" {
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

	if s.spawnAttacher != nil && (in.ActionID != nil || sessionKey != "") {
		_ = s.spawnAttacher.AttachDeclaredSession(ctx, actor.MachineID, res.Session, in.ActionID)
		if refreshed, getErr := s.sessions.GetSessionByID(ctx, res.Session.ID); getErr == nil {
			res.Session = refreshed
		}
	}

	return res, nil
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

// GetWelcome builds the welcome sheet for an active session.
func (s *SessionService) GetWelcome(ctx context.Context, actor domain.Actor, sessionID int64) (WelcomeSheet, error) {
	detail, err := s.GetSession(ctx, actor, sessionID)
	if err != nil {
		return WelcomeSheet{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Agora — you are %s (%s, repo %s), session %q (#%d).\n",
		detail.Handle(), detail.AgentType, detail.Repo, detail.Code, detail.ID)
	if detail.Role != "" {
		fmt.Fprintf(&b, "Role: %s.\n", detail.Role)
	}
	fmt.Fprintf(&b, "Session code: %s · Machine: %s · Wake mode: %s.\n",
		detail.Code, detail.MachineName, detail.WakeMode)

	return WelcomeSheet{
		Session: detail,
		Text:    b.String(),
	}, nil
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

// PatchSessionInput holds mutable fields for PATCH /api/v3/sessions/{session_id}.
type PatchSessionInput struct {
	HasRole         bool
	Role            string
	PushPaused      *bool
	HasPresence     bool
	Presence        string
	HasPresenceNote bool
	PresenceNote    string
}

// PatchSession updates mutable session fields (role, push_paused, presence, presence_note).
func (s *SessionService) PatchSession(ctx context.Context, actor domain.Actor, sessionID int64, in PatchSessionInput) (domain.SessionDetail, error) {
	detail, err := s.GetSession(ctx, actor, sessionID)
	if err != nil {
		return domain.SessionDetail{}, err
	}
	if actor.Kind == domain.ActorSession && actor.SessionID != sessionID {
		return domain.SessionDetail{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"A session may only modify itself.",
			"Target your own session identifier.",
		)
	}
	if detail.EndedAt != nil {
		return domain.SessionDetail{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"Ended sessions cannot be modified.",
		)
	}
	if !in.HasRole && in.PushPaused == nil && !in.HasPresence && !in.HasPresenceNote {
		return domain.SessionDetail{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"At least one mutable field (role, push_paused, presence, or presence_note) must be provided.",
			"Provide 'role', 'push_paused', 'presence', and/or 'presence_note'.",
		)
	}

	var (
		rolePtr   *string
		clearRole bool
	)
	if in.HasRole {
		trimmed := strings.TrimSpace(in.Role)
		if trimmed == "" {
			clearRole = true
		} else {
			if strings.ContainsAny(trimmed, "\r\n") || len([]rune(trimmed)) > 60 {
				return domain.SessionDetail{}, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Role must be a single line of at most 60 characters.",
					"Provide a short single-line role.",
					apiv3.FieldProblem{Name: "role", Problem: "must be single-line and <= 60 characters"},
				)
			}
			rolePtr = &trimmed
		}
	}

	var normPresence string
	if in.HasPresence {
		normPresence = strings.ToLower(strings.TrimSpace(in.Presence))
		switch normPresence {
		case "", "available", "busy", "away":
		case "disponible":
			normPresence = "available"
		case "occupee":
			normPresence = "busy"
		case "absente":
			normPresence = "away"
		default:
			return domain.SessionDetail{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Presence must be one of available, busy, away, or null.",
				"Provide a valid presence value or null to clear it.",
				apiv3.FieldProblem{Name: "presence", Problem: "must be available, busy, away, or null"},
			)
		}
	}

	var normNote string
	if in.HasPresenceNote {
		normNote = strings.TrimSpace(in.PresenceNote)
		if normNote != "" && (strings.ContainsAny(normNote, "\r\n") || len([]rune(normNote)) > 120) {
			return domain.SessionDetail{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Presence note must be a single line of at most 120 characters.",
				"Provide a short single-line presence note or null to clear it.",
				apiv3.FieldProblem{Name: "presence_note", Problem: "must be single-line and <= 120 characters"},
			)
		}
	}

	now := s.clock.Now().UTC()
	updated := detail
	if in.HasRole || in.PushPaused != nil {
		err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			updated, txErr = s.sessions.PatchSession(txCtx, sessionID, rolePtr, clearRole, in.PushPaused, now)
			return txErr
		})
		if err != nil {
			return domain.SessionDetail{}, err
		}
	}

	if (in.HasPresence || in.HasPresenceNote) && s.ephemeral != nil {
		cur, _ := s.ephemeral.GetPresence(ctx, sessionID)
		var next ports.SessionPresence
		if cur != nil {
			next = *cur
		}
		next.SessionID = sessionID
		next.LastSeenAt = now
		tNow := now
		if in.HasPresence {
			if normPresence == "" {
				next.Presence = ""
				next.PresenceNote = ""
				next.PresenceAt = nil
			} else {
				next.Presence = normPresence
				next.PresenceAt = &tNow
				if in.HasPresenceNote {
					next.PresenceNote = normNote
				}
			}
		} else if in.HasPresenceNote {
			next.PresenceNote = normNote
			next.PresenceAt = &tNow
		}
		_ = s.ephemeral.UpsertPresence(ctx, next, presenceTTL)
	}

	return updated, nil
}

// CloseSession ends an active session and records its end_reason in PostgreSQL.
func (s *SessionService) CloseSession(ctx context.Context, actor domain.Actor, sessionID int64, reason string) (domain.SessionDetail, error) {
	detail, err := s.GetSession(ctx, actor, sessionID)
	if err != nil {
		return domain.SessionDetail{}, err
	}
	if actor.Kind == domain.ActorSession && actor.SessionID != sessionID {
		return domain.SessionDetail{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"A session may only detach itself.",
			"Target your own session identifier.",
		)
	}
	if detail.EndedAt != nil {
		return detail, nil
	}
	endReason := "detached"
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "restarted", "detached", "expired", "token_revoked":
		endReason = strings.ToLower(strings.TrimSpace(reason))
	}
	now := s.clock.Now().UTC()
	var closed domain.SessionDetail
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		closed, txErr = s.sessions.CloseSession(txCtx, sessionID, endReason, now)
		return txErr
	})
	return closed, err
}

// Capabilities returns the API v3 server capability catalog.
func (s *SessionService) Capabilities() map[string]any {
	ver := s.version
	if ver == "" {
		ver = "dev"
	}
	return map[string]any{
		"api_version": "v3",
		"version":     ver,
		"features": map[string]bool{
			"enrollment": true,
			"sessions":   true,
			"welcome":    true,
			"machines":   true,
			"metrics":    true,
		},
		"auth": []string{
			"machine_token",
			"session_header",
			"interface_cookie",
			"gateway_token",
		},
	}
}
