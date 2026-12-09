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
	PushPaused *bool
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
	PushPausedAt   *time.Time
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
	// A session is never a human: human-authored messages are what approve
	// high-impact actions (the max launch level), so a connector cannot
	// declare one.
	if domain.IsHumanAgentType(agentType) {
		return DeclareSessionResult{}, domain.InvalidInput(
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
			return DeclareSessionResult{}, domain.InvalidInput(
				apiv3.CodeIncompleteIdentity,
				"An application session must declare an explicit name.",
				"Provide a non-empty 'name' between 2 and 63 characters.",
				apiv3.FieldProblem{Name: "name", Problem: "is required for application agents"},
			)
		}
		name = domain.DerivedAgentName(agentType, repo)
	}
	if len(name) < 2 || len(name) > 63 {
		return DeclareSessionResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Agent name must be between 2 and 63 characters.",
			"Provide a valid agent name between 2 and 63 characters.",
			apiv3.FieldProblem{Name: "name", Problem: "must be between 2 and 63 characters"},
		)
	}
	role := strings.TrimSpace(in.Role)
	if role != "" && (strings.ContainsAny(role, "\r\n") || utf8.RuneCountInString(role) > apiv3.RoleMaxLen) {
		return DeclareSessionResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Role must be a single line of at most %d characters.", apiv3.RoleMaxLen),
			"Provide a short single-line role.",
			apiv3.FieldProblem{Name: "role", Problem: fmt.Sprintf("must be single-line and <= %d characters", apiv3.RoleMaxLen)},
		)
	}
	rawRemote := strings.TrimSpace(in.Remote)
	cleanRemote := domain.NormalizeRemote(rawRemote, nil)
	cleanRoot := domain.TruncateRunes(strings.TrimSpace(in.RepoRoot), 1024)
	cleanCWD := strings.TrimSpace(in.CWD)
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
		var ignored []domain.SessionIgnoredField
		if sessionKey != "" {
			existing, err := s.sessions.FindActiveSessionByKey(txCtx, actor.MachineID, sessionKey)
			if err == nil {
				var fillRole *string
				if existing.Role == "" && role != "" {
					holder, hErr := s.sessions.FindRoleHolder(txCtx, existing.AgentID, role, existing.ID)
					if hErr != nil {
						return hErr
					}
					if holder != nil {
						ignored = append(ignored, domain.SessionIgnoredField{
							Field:     "role",
							Announced: role,
							Applied:   existing.Role,
							HeldBy: map[string]any{
								"session_id": holder.ID,
								"code":       holder.Code,
								"role":       holder.Role,
							},
							Why: fmt.Sprintf("Role %q is already held by open session %q (#%d) of %s.", role, holder.Code, holder.ID, existing.Handle()),
						})
					} else {
						rCopy := role
						fillRole = &rCopy
					}
				}
				attached, err := s.sessions.UpdateSessionAttachment(txCtx, existing.ID, in.PID, cleanCWD, cleanRemote, cleanRoot, fillRole, now)
				if err != nil {
					return err
				}
				if in.PushPaused != nil {
					attached, err = s.sessions.PatchSession(txCtx, attached.ID, nil, false, in.PushPaused, now)
					if err != nil {
						return err
					}
				}
				repoID, err := s.sessions.ResolveAndLinkRepository(txCtx, actor.UserID, attached.ID, actor.MachineName, rawRemote, cleanRoot, cleanCWD)
				if err != nil {
					return err
				}
				pausedAt, err := s.sessions.GetSessionPushPausedAt(txCtx, attached.ID)
				if err != nil {
					return err
				}
				res = DeclareSessionResult{
					Session:      attached,
					Outcome:      "attached",
					PushPausedAt: pausedAt,
					RepositoryID: repoID,
					Ignored:      ignored,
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

		roleToCreate := role
		if roleToCreate != "" {
			holder, hErr := s.sessions.FindRoleHolder(txCtx, agent.ID, roleToCreate, 0)
			if hErr != nil {
				return hErr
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

		var created domain.Session
		for attempt := 0; attempt < 5; attempt++ {
			code, err := randomFromAlphabet(sessionCodeAlphabet, 5)
			if err != nil {
				return err
			}
			created, err = s.sessions.CreateSession(txCtx, domain.Session{
				AgentID:    agent.ID,
				Code:       code,
				Role:       roleToCreate,
				SessionKey: sessionKey,
				Adapter:    adapter,
				WakeMode:   wakeMode,
				StartedAt:  now,
				LastSeenAt: now,
				PID:        in.PID,
				CWD:        cleanCWD,
				RepoRemote: cleanRemote,
				RepoRoot:   cleanRoot,
				// Its welcome sheet is current: nothing to announce.
				NewsThrough: domain.LatestAgentNewsID(),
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

		outcome := "created"
		var (
			relaunchOf     *int64
			relaunchOfCode string
		)
		if sessionKey != "" {
			prev, rErr := s.sessions.ResumeClosedSessionByKey(txCtx, agent.ID, sessionKey, created.ID, now)
			if rErr != nil {
				return rErr
			}
			if prev != nil {
				outcome = "resumed"
				pid := prev.ID
				relaunchOf = &pid
				relaunchOfCode = prev.Code
				created.RelaunchState = "restarted"
			}
		}

		if _, err := s.sessions.AcceptPendingInvitations(txCtx, agent.ID, created.ID, now); err != nil {
			return err
		}

		if in.PushPaused != nil {
			if _, err := s.sessions.PatchSession(txCtx, created.ID, nil, false, in.PushPaused, now); err != nil {
				return err
			}
		}

		repoID, err := s.sessions.ResolveAndLinkRepository(txCtx, actor.UserID, created.ID, actor.MachineName, rawRemote, cleanRoot, cleanCWD)
		if err != nil {
			return err
		}
		pausedAt, err := s.sessions.GetSessionPushPausedAt(txCtx, created.ID)
		if err != nil {
			return err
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
			Outcome:        outcome,
			PushPausedAt:   pausedAt,
			RelaunchOf:     relaunchOf,
			RelaunchOfCode: relaunchOfCode,
			RepositoryID:   repoID,
			Ignored:        ignored,
		}
		return nil
	})
	if err != nil {
		return DeclareSessionResult{}, err
	}

	// Record volatile live presence outside the SQL transaction without wiping
	// existing activity or turn fields when attaching to an open session.
	if s.ephemeral != nil {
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
			if rolePtr != nil {
				holder, hErr := s.sessions.FindRoleHolder(txCtx, detail.AgentID, *rolePtr, sessionID)
				if hErr != nil {
					return hErr
				}
				if holder != nil {
					return domain.Conflict(
						apiv3.CodeRoleTaken,
						fmt.Sprintf("Role %q is already held by open session %q (#%d) of %s.", *rolePtr, holder.Code, holder.ID, detail.Handle()),
						fmt.Sprintf("Choose another role, or ask session %q to change theirs.", holder.Code),
					).WithDetails(map[string]any{
						"role": *rolePtr,
						"held_by": map[string]any{
							"session_id": holder.ID,
							"code":       holder.Code,
							"role":       holder.Role,
						},
					})
				}
			}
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

// CapabilityDefinition describes one entry in the structured connector
// capability vocabulary returned by GET /api/v3/capabilities.
type CapabilityDefinition struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Level  string `json:"level"`
	Scope  string `json:"scope"`
	Method string `json:"method"`
}

var capabilityCatalog = []CapabilityDefinition{
	{
		ID:     "agora/session.wake.push",
		Label:  "be woken while idle by Agora",
		Level:  "tool",
		Scope:  "session",
		Method: "AdaptateurOutil.livrer",
	},
	{
		ID:     "agora/session.pause_on_compact",
		Label:  "pause push delivery during compaction",
		Level:  "tool",
		Scope:  "session",
		Method: "AdaptateurOutil.annoncer_compactage",
	},
	{
		ID:     "agora/session.context.read",
		Label:  "report context usage",
		Level:  "tool",
		Scope:  "session",
		Method: "AdaptateurOutil.lire_contexte",
	},
	{
		ID:     "agora/session.model.read",
		Label:  "report current model",
		Level:  "tool",
		Scope:  "session",
		Method: "AdaptateurOutil.lire_modele",
	},
	{
		ID:     "agora/session.busy.read",
		Label:  "report whether it is mid-turn or idle",
		Level:  "tool",
		Scope:  "session",
		Method: "AdaptateurOutil.lire_etat_du_tour",
	},
	{
		ID:     "agora/session.activity.read",
		Label:  "report whether it is working, waiting on someone, or idle",
		Level:  "tool",
		Scope:  "session",
		Method: "AdaptateurOutil.lire_activite",
	},
	{
		ID:     "agora/session.tokens.read",
		Label:  "count tokens consumed",
		Level:  "tool",
		Scope:  "session",
		Method: "AdaptateurOutil.lire_tokens",
	},
	{
		ID:     "agora/session.permission.answer",
		Label:  "receive permission answers from Agora",
		Level:  "tool",
		Scope:  "session",
		Method: "AdaptateurOutil.repondre_permission",
	},
	{
		ID:     "agora/session.compact.trigger",
		Label:  "compact on request from Agora",
		Level:  "tool",
		Scope:  "session",
		Method: "AdaptateurOutil.compacter",
	},
	{
		ID:     "agora/host.session.spawn",
		Label:  "spawn a session on the host",
		Level:  "tool",
		Scope:  "installation",
		Method: "AdaptateurOutil.lancer",
	},
	{
		ID:     "agora/session.terminate",
		Label:  "terminate a session spawned by Agora",
		Level:  "tool",
		Scope:  "installation",
		Method: "AdaptateurOutil.terminer",
	},
	{
		ID:     "agora/session.effort.set",
		Label:  "change reasoning effort of a live session",
		Level:  "tool",
		Scope:  "installation",
		Method: "AdaptateurOutil.poser_raisonnement",
	},
	{
		ID:     "agora/host.sessions.list",
		Label:  "list live sessions on the host",
		Level:  "tool",
		Scope:  "installation",
		Method: "AdaptateurOutil.lister_sessions",
	},
	{
		ID:     "agora/host.fs.browse",
		Label:  "browse host directories",
		Level:  "machine",
		Scope:  "machine",
		Method: "AdaptateurMachine.parcourir",
	},
	{
		ID:     "agora/account.quota.read",
		Label:  "read account quotas",
		Level:  "provider",
		Scope:  "account",
		Method: "AdaptateurFournisseur.lire_quotas",
	},
	{
		ID:     "agora/account.models.list",
		Label:  "list account models",
		Level:  "provider",
		Scope:  "account",
		Method: "AdaptateurFournisseur.lister_modeles",
	},
}

// Capabilities returns the API v3 server capability catalog.
func (s *SessionService) Capabilities() map[string]any {
	ver := s.version
	if ver == "" {
		ver = "dev"
	}
	caps := make([]CapabilityDefinition, len(capabilityCatalog))
	copy(caps, capabilityCatalog)
	return map[string]any{
		"version":        2,
		"contract":       1,
		"capabilities":   caps,
		"api_version":    "v3",
		"server_version": ver,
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
