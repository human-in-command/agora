package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func (rt *Router) registerUIActionRoutes() {
	// Messaging & For You
	rt.mux.HandleFunc("POST /api/v3/ui/message", rt.handleUIPostMessage)
	rt.mux.HandleFunc("POST /api/v3/ui/answer", rt.handleUIAnswerQuestion)
	rt.mux.HandleFunc("POST /api/v3/ui/question/{request_id}/close", rt.handleUICloseQuestion)
	rt.mux.HandleFunc("POST /api/v3/ui/requests/{request_id}/{action}", rt.handleUIRequestAction)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/pin", rt.handleUIPinThread)
	rt.mux.HandleFunc("PUT /api/v3/ui/threads/{thread_id}/pin", rt.handleUISetThreadPin)
	rt.mux.HandleFunc("DELETE /api/v3/ui/threads/{thread_id}/pin", rt.handleUIUnpinThread)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/wakeups/preview", rt.handleUIWakeupPreview)

	// Thread administration
	rt.mux.HandleFunc("POST /api/v3/admin/threads/{thread_id}/close", rt.handleAdminCloseThread)
	rt.mux.HandleFunc("POST /api/v3/admin/threads/{thread_id}/reopen", rt.handleAdminReopenThread)
	rt.mux.HandleFunc("POST /api/v3/admin/threads/{thread_id}/rename", rt.handleAdminRenameThread)
	rt.mux.HandleFunc("POST /api/v3/admin/threads/{thread_id}/goal", rt.handleAdminSetThreadGoal)
	rt.mux.HandleFunc("PUT /api/v3/ui/threads/{thread_id}/access", rt.handleUISetThreadAccess)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/open-to-team", rt.handleUIOpenThreadToTeam)
	rt.mux.HandleFunc("POST /api/v3/ui/join-requests/{request_id}/dismiss", rt.handleUIDismissJoinRequest)
	rt.mux.HandleFunc("POST /api/v3/ui/join-requests/{request_id}/reject", rt.handleUIRejectJoinRequest)

	// Launches, sessions, machines & subscriptions
	rt.mux.HandleFunc("GET /api/v3/ui/launch", rt.handleUIGetLaunchOffers)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/launch", rt.handleUIGetThreadLaunch)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/launch", rt.handleUILaunchInThread)
	rt.mux.HandleFunc("GET /api/v3/ui/candidates", rt.handleUICandidatesParity)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/candidates", rt.handleUICandidatesParity)
	rt.mux.HandleFunc("POST /api/v3/ui/sessions/terminate", rt.handleUITerminateSessionsBatch)
	rt.mux.HandleFunc("POST /api/v3/ui/sessions/handoffs", rt.handleUIHandoffsBatch)
	rt.mux.HandleFunc("GET /api/v3/ui/handoffs/{handoff_id}/handoff-note", rt.handleUIGetHandoffNote)
	rt.mux.HandleFunc("POST /api/v3/ui/sessions/{session_id}/role", rt.handleUISetSessionRole)
	rt.mux.HandleFunc("POST /api/v3/ui/sessions/{session_id}/effort", rt.handleUISetSessionEffort)
	rt.mux.HandleFunc("POST /api/v3/ui/actions/{action_id}/close", rt.handleUICloseAction)
	rt.mux.HandleFunc("POST /api/v3/ui/installations", rt.handleUICreateInstallationCode)
	rt.mux.HandleFunc("POST /api/v3/admin/machines/{name}/merge", rt.handleAdminMergeMachine)
	rt.mux.HandleFunc("POST /api/v3/admin/machines/{name}/revoke", rt.handleAdminRevokeMachine)
	rt.mux.HandleFunc("POST /api/v3/admin/machines/{name}/withdraw", rt.handleAdminWithdrawMachine)
	rt.mux.HandleFunc("POST /api/v3/ui/machines/choices", rt.handleUISetMachineChoice)
	rt.mux.HandleFunc("POST /api/v3/ui/machines/projects/dismiss", rt.handleUIDismissMachineProject)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/attach", rt.handleUIAttachToolAccount)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/detach", rt.handleUIDetachToolAccount)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/manual-only", rt.handleUISetToolAccountManualOnly)

	// Permissions & reconnects (UI side; POST /ui/permissions/{id}/answer is registered by orchestration)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/permissions", rt.handleUIThreadPermissions)
	rt.mux.HandleFunc("POST /api/v3/ui/reconnects", rt.handleUIStartReconnect)
	rt.mux.HandleFunc("GET /api/v3/ui/reconnects/{stream_id}", rt.handleUIGetReconnect)
	rt.mux.HandleFunc("POST /api/v3/ui/reconnects/{stream_id}/code", rt.handleUIPasteReconnectCode)
	rt.mux.HandleFunc("POST /api/v3/ui/reconnects/{stream_id}/cancel", rt.handleUICancelReconnect)
}

// --- Helpers ---

func (rt *Router) requireDB() error {
	if rt.deps.DB == nil {
		return fmt.Errorf("database pool not configured")
	}
	return nil
}

func (rt *Router) ensureHumanAgent(ctx context.Context, actor domain.Actor) (int64, string, error) {
	if err := rt.requireDB(); err != nil {
		return 0, "", err
	}
	var (
		agentID   int64
		agentName string
		machName  string
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT a.id, a.name, m.name
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.user_id = $1 AND a.agent_type = 'human'
		ORDER BY a.id ASC
		LIMIT 1
	`, actor.UserID).Scan(&agentID, &agentName, &machName)
	if err == nil {
		return agentID, agentName + "@" + machName, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, "", fmt.Errorf("lookup human agent: %w", err)
	}

	// Ensure an interface machine exists for the user, then create their human agent row.
	var machID int64
	err = rt.deps.DB.QueryRow(ctx, `
		SELECT id, name FROM machines
		WHERE owner_user_id = $1 AND is_interface = TRUE AND retired_at IS NULL
		ORDER BY id ASC
		LIMIT 1
	`, actor.UserID).Scan(&machID, &machName)
	if errors.Is(err, pgx.ErrNoRows) {
		machName = "agora"
		err = rt.deps.DB.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface)
			VALUES ($1, $2, 'application', TRUE, TRUE)
			ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = TRUE
			RETURNING id, name
		`, actor.UserID, machName).Scan(&machID, &machName)
	}
	if err != nil {
		return 0, "", fmt.Errorf("ensure interface machine: %w", err)
	}

	name := strings.ToLower(strings.TrimSpace(actor.UserLogin))
	if len(name) < 2 {
		name = "human"
	}
	err = rt.deps.DB.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'human', $2, '', $3)
		ON CONFLICT (machine_id, name) DO UPDATE
		SET last_seen_at = now(),
		    user_id = COALESCE(agents.user_id, EXCLUDED.user_id)
		RETURNING id, name
	`, machID, name, actor.UserID).Scan(&agentID, &agentName)
	if err != nil {
		return 0, "", fmt.Errorf("ensure human agent: %w", err)
	}
	return agentID, agentName + "@" + machName, nil
}

type uiThreadMeta struct {
	ID             int64
	Subject        string
	Goal           *string
	State          string
	Scope          string
	OwnerUserID    *int64
	TeamID         *int64
	TeamVisibility string
	Access         string
	CreatedBy      int64
}

func (rt *Router) loadVisibleThread(ctx context.Context, userID, threadID int64) (uiThreadMeta, error) {
	if err := rt.requireDB(); err != nil {
		return uiThreadMeta{}, err
	}
	var m uiThreadMeta
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT t.id, t.subject, t.goal, t.state, t.scope, t.owner_user_id,
		       t.team_id, t.team_visibility, t.access, t.created_by
		FROM threads t
		WHERE t.id = $1
		  AND (
		      t.owner_user_id = $2
		      OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $2 AND COALESCE(mb.role, 'member') <> 'guest')
		      OR EXISTS (
		          SELECT 1 FROM thread_participants tp
		          JOIN agents a ON a.id = tp.agent_id
		          WHERE tp.thread_id = t.id AND a.user_id = $2
		      )
		  )
	`, threadID, userID).Scan(
		&m.ID, &m.Subject, &m.Goal, &m.State, &m.Scope,
		&m.OwnerUserID, &m.TeamID, &m.TeamVisibility, &m.Access, &m.CreatedBy,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uiThreadMeta{}, domain.NotFound(apiv3.CodeNotFound, "Thread was not found.", "Verify the thread ID.")
		}
		return uiThreadMeta{}, fmt.Errorf("load thread %d: %w", threadID, err)
	}
	return m, nil
}

func (rt *Router) insertSystemMessage(ctx context.Context, t uiThreadMeta, content, event string, eventData map[string]any) (int64, error) {
	var rawEventData []byte
	if eventData != nil {
		rawEventData, _ = json.Marshal(eventData)
	}
	var evPtr *string
	if event != "" {
		evPtr = &event
	}
	now := rt.deps.Clock.Now().UTC()
	var msgID int64
	err := rt.deps.DB.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, $7)
		RETURNING id
	`, t.ID, t.OwnerUserID, t.TeamID, content, evPtr, rawEventData, now).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert system message: %w", err)
	}
	_, _ = rt.deps.DB.Exec(ctx, `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, msgID, now, t.ID)
	rt.publishUIEvent(ctx, "message.created", t.ID, map[string]any{"thread_id": t.ID, "message_id": msgID})
	return msgID, nil
}

func (rt *Router) publishUIEvent(ctx context.Context, eventType string, threadID int64, payload map[string]any) {
	if rt.deps.EventBus == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := ports.Event{
		Type:       eventType,
		Payload:    raw,
		OccurredAt: rt.deps.Clock.Now().UTC(),
	}
	if threadID <= 0 {
		return
	}

	seen := make(map[string]struct{}, 8)
	publishOnce := func(ch string) {
		if ch == "" {
			return
		}
		if _, dup := seen[ch]; dup {
			return
		}
		seen[ch] = struct{}{}
		evCopy := ev
		evCopy.Channel = ch
		_ = rt.deps.EventBus.Publish(ctx, ch, evCopy)
	}

	publishOnce(fmt.Sprintf("thread_%d", threadID))
	if rt.deps.DB == nil {
		return
	}

	// Route UI updates only to the thread's owner, team channel, and participating
	// human users, and wake up participating machine connectors.
	var (
		ownerUserID *int64
		teamID      *int64
	)
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT owner_user_id, team_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&ownerUserID, &teamID); err == nil {
		if ownerUserID != nil && *ownerUserID > 0 {
			publishOnce(UIUserEventChannel(*ownerUserID))
		}
		if teamID != nil && *teamID > 0 {
			publishOnce(UITeamEventChannel(*teamID))
		}
	}

	rows, qErr := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT a.machine_id, a.user_id
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		WHERE tp.thread_id = $1
	`, threadID)
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var (
				machineID *int64
				userID    *int64
			)
			if scanErr := rows.Scan(&machineID, &userID); scanErr == nil {
				if machineID != nil && *machineID > 0 {
					publishOnce(fmt.Sprintf("machine_%d", *machineID))
				}
				if userID != nil && *userID > 0 {
					publishOnce(UIUserEventChannel(*userID))
				}
			}
		}
	}
}

// publishSessionTeamUIEvent notifies team channels of any open team threads where the given
// sessions participate so collaborators see live working/presence updates without leaking
// machine internals or private threads.
func (rt *Router) publishSessionTeamUIEvent(ctx context.Context, sessionIDs []int64, eventType string) {
	if rt.deps.EventBus == nil || rt.deps.DB == nil || len(sessionIDs) == 0 {
		return
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT t.team_id
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		WHERE t.state = 'open'
		  AND t.team_id IS NOT NULL
		  AND (
		    tp.session_id = ANY($1::bigint[])
		    OR (
		      tp.session_id IS NULL
		      AND tp.agent_id IN (SELECT agent_id FROM sessions WHERE id = ANY($1::bigint[]))
		    )
		  )
	`, sessionIDs)
	if err != nil {
		return
	}
	defer rows.Close()
	payload, _ := json.Marshal(map[string]any{})
	now := rt.deps.Clock.Now().UTC()
	for rows.Next() {
		var teamID int64
		if scanErr := rows.Scan(&teamID); scanErr == nil && teamID > 0 {
			ch := UITeamEventChannel(teamID)
			_ = rt.deps.EventBus.Publish(ctx, ch, ports.Event{
				Channel:    ch,
				Type:       eventType,
				Payload:    payload,
				OccurredAt: now,
			})
		}
	}
}

func (rt *Router) ensurePermissionTable(ctx context.Context) error {
	if err := rt.requireDB(); err != nil {
		return err
	}
	_, err := rt.deps.DB.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS permission_requests (
			id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			request_id      TEXT NOT NULL UNIQUE,
			machine_id      BIGINT NOT NULL REFERENCES machines(id),
			session_id      BIGINT NOT NULL REFERENCES sessions(id),
			owner_user_id   BIGINT NOT NULL REFERENCES users(id),
			type            TEXT NOT NULL DEFAULT 'tool',
			tool            TEXT NOT NULL,
			input           TEXT NOT NULL DEFAULT '',
			input_truncated BOOLEAN NOT NULL DEFAULT FALSE,
			input_sha256    TEXT NOT NULL DEFAULT '',
			options         JSONB NOT NULL DEFAULT '["allow","deny"]'::jsonb,
			state           TEXT NOT NULL DEFAULT 'open',
			decision        TEXT,
			reason          TEXT,
			decided_by      TEXT,
			decided_ip      TEXT,
			decided_at      TIMESTAMPTZ,
			since_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
			expires_at      TIMESTAMPTZ NOT NULL DEFAULT (now() + interval '2 hours'),
			created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`)
	return err
}

func (rt *Router) ensureReconnectTable(ctx context.Context) error {
	if err := rt.requireDB(); err != nil {
		return err
	}
	_, err := rt.deps.DB.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS reconnect_streams (
			id            TEXT PRIMARY KEY,
			owner_user_id BIGINT NOT NULL REFERENCES users(id),
			machine_id    BIGINT REFERENCES machines(id),
			card_id       BIGINT,
			tool          TEXT NOT NULL DEFAULT '',
			step          TEXT NOT NULL DEFAULT 'requested',
			url           TEXT,
			user_code     TEXT,
			awaiting_code BOOLEAN NOT NULL DEFAULT FALSE,
			pasted_code   TEXT,
			message       TEXT,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			expires_at    TIMESTAMPTZ NOT NULL DEFAULT (now() + interval '15 minutes')
		)
	`)
	return err
}

// --- 1. Messaging & For You ---

func (rt *Router) handleUIPostMessage(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		ThreadID   int64   `json:"thread_id"`
		Content    string  `json:"content"`
		ViewingDoc *int64  `json:"viewing_doc"`
		For        *string `json:"for"`
		ReplyTo    *int64  `json:"reply_to"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.ThreadID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "thread_id must be a positive integer.", "Provide a valid thread_id."))
		return
	}
	content := strings.TrimSpace(body.Content)
	if content == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Message content cannot be empty.", "Provide non-empty content."))
		return
	}

	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, body.ThreadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if t.State != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadClosed, "Cannot post to a closed or archived thread.", "Reopen the thread first."))
		return
	}
	humanAgentID, humanHandle, err := rt.ensureHumanAgent(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	if body.ViewingDoc != nil {
		var exists bool
		_ = rt.deps.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM documents WHERE id = $1 AND thread_id = $2)`, *body.ViewingDoc, t.ID).Scan(&exists)
		if !exists {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Referenced document not found in this thread.", "Verify viewing_doc."))
			return
		}
	}
	if body.ReplyTo != nil {
		var exists bool
		_ = rt.deps.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM messages WHERE id = $1 AND thread_id = $2)`, *body.ReplyTo, t.ID).Scan(&exists)
		if !exists {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Referenced reply_to message not found in this thread.", "Verify reply_to."))
			return
		}
	}

	var (
		forAgent   *int64
		forSession *int64
	)
	if body.For != nil && strings.TrimSpace(*body.For) != "" {
		parsed, ref := domain.ParseAgentTarget(*body.For)
		if ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
		if parsed.SessionCode != "" {
			var agID, sessID int64
			qErr := rt.deps.DB.QueryRow(r.Context(), `
				SELECT s.agent_id, s.id
				FROM sessions s
				JOIN agents a ON a.id = s.agent_id
				JOIN machines m ON m.id = a.machine_id
				WHERE lower(s.code) = lower($1)
				  AND ($2::boolean OR m.owner_user_id = $3)
				LIMIT 1
			`, parsed.SessionCode, actor.PlatformAdmin, actor.UserID).Scan(&agID, &sessID)
			if qErr != nil {
				if errors.Is(qErr, pgx.ErrNoRows) {
					WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeUnknownSession, fmt.Sprintf("Unknown session code %q.", parsed.SessionCode), "Verify the 'for' recipient."))
					return
				}
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("resolve 'for' session: %w", qErr))
				return
			}
			forAgent = &agID
			forSession = &sessID
		} else {
			var agID int64
			qErr := rt.deps.DB.QueryRow(r.Context(), `
				SELECT a.id
				FROM agents a
				JOIN machines m ON m.id = a.machine_id
				WHERE lower(a.name) = lower($1)
				  AND lower(m.name) = lower($2)
				  AND m.retired_at IS NULL
				  AND ($3::boolean OR m.owner_user_id = $4)
				ORDER BY a.last_seen_at DESC
				LIMIT 1
			`, parsed.AgentName, parsed.MachineName, actor.PlatformAdmin, actor.UserID).Scan(&agID)
			if qErr != nil {
				if errors.Is(qErr, pgx.ErrNoRows) {
					WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeUnknownAgent, fmt.Sprintf("Unknown agent %q.", *body.For), "Verify the 'for' recipient."))
					return
				}
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("resolve 'for' agent: %w", qErr))
				return
			}
			forAgent = &agID
		}
	}

	// Ensure the human participates in the thread.
	_, _ = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, reads_from)
		VALUES ($1, $2, NULL, 'member', 0)
		ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
	`, t.ID, humanAgentID)

	now := rt.deps.Clock.Now().UTC()
	var msgID int64
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, author_agent, content, reply_to, viewing_doc, for_agent, for_session, created_at)
		VALUES ($1, $2, $3, 'message', $4, $5, $6, $7, $8, $9, $10)
		RETURNING id
	`, t.ID, t.OwnerUserID, t.TeamID, humanAgentID, content, body.ReplyTo, body.ViewingDoc, forAgent, forSession, now).Scan(&msgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert ui message: %w", err))
		return
	}
	_, _ = rt.deps.DB.Exec(r.Context(), `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, msgID, now, t.ID)
	rt.publishUIEvent(r.Context(), "message.created", t.ID, map[string]any{"thread_id": t.ID, "message_id": msgID})

	authorLogin := strings.Split(humanHandle, "@")[0]
	authorDisplay := authorLogin
	if actor.UserID > 0 {
		var dn string
		if qErr := rt.deps.DB.QueryRow(r.Context(), `SELECT COALESCE(NULLIF(display_name, ''), login) FROM users WHERE id = $1`, actor.UserID).Scan(&dn); qErr == nil && strings.TrimSpace(dn) != "" {
			authorDisplay = dn
		}
	}
	authorObj := map[string]any{
		"handle":       authorLogin + "@agora",
		"name":         authorDisplay,
		"display_name": authorDisplay,
		"machine":      "interface-" + authorLogin,
		"agent_type":   "humain",
		"repo":         "aucun",
		"session_id":   nil,
		"session_code": nil,
		"session_role": nil,
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"message": map[string]any{
			"id":          msgID,
			"thread_id":   t.ID,
			"kind":        "message",
			"author":      authorObj,
			"content":     content,
			"reply_to":    body.ReplyTo,
			"viewing_doc": body.ViewingDoc,
			"created_at":  now.Format(time.RFC3339Nano),
		},
	})
}

func (rt *Router) handleUIAnswerQuestion(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		RequestID int64   `json:"request_id"`
		Options   []int   `json:"options"`
		Body      *string `json:"body"`
		Text      *string `json:"text"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.RequestID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "request_id must be a positive integer.", "Provide a valid request_id."))
		return
	}
	answerText := ""
	if body.Body != nil {
		answerText = strings.TrimSpace(*body.Body)
	} else if body.Text != nil {
		answerText = strings.TrimSpace(*body.Text)
	}
	if len(body.Options) == 0 && answerText == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Either options or body must be provided.", "Select an option or enter a text answer."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var (
		threadID    int64
		kind        string
		answeredAt  *time.Time
		withdrawnAt *time.Time
		rawOptions  []byte
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT m.thread_id, m.kind, m.answered_at, m.withdrawn_at, m.options
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		WHERE m.id = $1
		  AND m.deleted_at IS NULL
		  AND (t.owner_user_id = $2 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $2 AND COALESCE(mb.role, 'member') <> 'guest'))
	`, body.RequestID, actor.UserID).Scan(&threadID, &kind, &answeredAt, &withdrawnAt, &rawOptions)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Question was not found.", "Verify request_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load question %d: %w", body.RequestID, err))
		return
	}
	if kind != "request" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Referenced message is not a request.", "Provide a request message ID."))
		return
	}
	if answeredAt != nil || withdrawnAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "This question has already been answered or closed.", "Refresh For You."))
		return
	}

	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	humanAgentID, humanHandle, err := rt.ensureHumanAgent(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	// Build human-readable answer text combining chosen 0-based options and free text.
	var optLabels []string
	if len(rawOptions) > 0 {
		_ = json.Unmarshal(rawOptions, &optLabels)
	}
	var parts []string
	for _, idx := range body.Options {
		if idx < 0 || idx >= len(optLabels) {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Option index %d is out of range.", idx),
				"Provide valid 0-based option indices.",
				apiv3.FieldProblem{Name: "options", Problem: "contains out-of-range index"},
			))
			return
		}
		parts = append(parts, optLabels[idx])
	}
	if answerText != "" {
		parts = append(parts, answerText)
	}
	msgContent := strings.Join(parts, " — ")
	if msgContent == "" {
		msgContent = "Answered."
	}

	var optsJSON []byte
	if len(body.Options) > 0 {
		optsJSON, _ = json.Marshal(body.Options)
	}
	now := rt.deps.Clock.Now().UTC()

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin answer tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	updTag, err := tx.Exec(r.Context(), `
		UPDATE messages
		SET answer_options = $1, answer_text = $2, answered_at = $3, answered_by = $4
		WHERE id = $5 AND answered_at IS NULL AND withdrawn_at IS NULL
	`, optsJSON, emptyToNil(answerText), now, humanAgentID, body.RequestID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update answered message: %w", err))
		return
	}
	if updTag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "This question has already been answered or closed.", "Refresh For You."))
		return
	}

	resultSummary := domain.TruncateRunes(msgContent, 300)
	if _, err := tx.Exec(r.Context(), `
		UPDATE request_statuses
		SET done_at = $1, result = $2
		WHERE message_id = $3 AND done_at IS NULL
	`, now, resultSummary, body.RequestID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update request statuses: %w", err))
		return
	}

	var replyMsgID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, author_agent, content, reply_to, created_at)
		VALUES ($1, $2, $3, 'message', $4, $5, $6, $7)
		RETURNING id
	`, t.ID, t.OwnerUserID, t.TeamID, humanAgentID, msgContent, body.RequestID, now).Scan(&replyMsgID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert answer reply message: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, replyMsgID, now, t.ID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update thread last activity: %w", err))
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit answer tx: %w", err))
		return
	}
	rt.publishUIEvent(r.Context(), "message.created", t.ID, map[string]any{"thread_id": t.ID, "message_id": replyMsgID})

	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id": body.RequestID,
		"thread_id":  t.ID,
		"message": map[string]any{
			"id":         replyMsgID,
			"thread_id":  t.ID,
			"kind":       "message",
			"author":     humanHandle,
			"content":    msgContent,
			"reply_to":   body.RequestID,
			"created_at": now.Format(time.RFC3339Nano),
		},
		"request": map[string]any{
			"id":          body.RequestID,
			"answered_at": now.Format(time.RFC3339Nano),
			"options":     body.Options,
			"text":        answerText,
		},
	})
}

func (rt *Router) handleUICloseQuestion(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqID, err := parsePositiveID(r.PathValue("request_id"), "request_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Comment string `json:"comment"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	reason := strings.TrimSpace(body.Comment)
	if reason == "" {
		reason = "Closed by human"
	}
	reason = domain.TruncateRunes(reason, 200)
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var threadID int64
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT m.thread_id
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		WHERE m.id = $1 AND m.kind = 'request' AND m.deleted_at IS NULL
		  AND (t.owner_user_id = $2 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $2 AND COALESCE(mb.role, 'member') <> 'guest'))
	`, reqID, actor.UserID).Scan(&threadID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Question not found.", "Verify request_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load question %d: %w", reqID, err))
		return
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	humanAgentID, humanHandle, err := rt.ensureHumanAgent(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin close question tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	closeTag, err := tx.Exec(r.Context(), `
		UPDATE messages
		SET withdrawn_reason = $1, withdrawn_at = $2, withdrawn_by = $3
		WHERE id = $4 AND answered_at IS NULL AND withdrawn_at IS NULL
	`, reason, now, humanAgentID, reqID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("close question %d: %w", reqID, err))
		return
	}
	if closeTag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "This question has already been answered or closed.", "Refresh For You."))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE request_statuses SET done_at = $1, result = $2 WHERE message_id = $3 AND done_at IS NULL
	`, now, reason, reqID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("resolve request statuses %d: %w", reqID, err))
		return
	}
	evData, _ := json.Marshal(map[string]any{"request_id": reqID})
	var sysMsgID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, caused_by_agent, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', $4, $5, 'question_closed', $6, $7)
		RETURNING id
	`, t.ID, t.OwnerUserID, t.TeamID, humanAgentID, fmt.Sprintf("Question #%d closed by %s: %s", reqID, humanHandle, reason), evData, now).Scan(&sysMsgID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert question closed system message: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, sysMsgID, now, t.ID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update thread last activity: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit close question tx: %w", err))
		return
	}
	rt.publishUIEvent(r.Context(), "message.created", t.ID, map[string]any{"thread_id": t.ID, "message_id": sysMsgID})

	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id": reqID,
		"thread_id":  threadID,
		"withdrawal": map[string]any{
			"reason":       reason,
			"withdrawn_at": now.Format(time.RFC3339Nano),
			"withdrawn_by": humanHandle,
		},
		"system_message_id": sysMsgID,
	})
}

func (rt *Router) handleUIRequestAction(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqID, err := parsePositiveID(r.PathValue("request_id"), "request_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	action := strings.ToLower(strings.TrimSpace(r.PathValue("action")))
	if action != "take" && action != "release" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Unsupported request action.", "Use 'take' or 'release'."))
		return
	}
	humanAgentID, _, err := rt.ensureHumanAgent(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()

	var (
		teamID      int64
		ownerUserID *int64
	)
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT a.team_id, t.owner_user_id
		FROM announcements a
		JOIN messages m ON m.id = a.message_id
		JOIN threads t ON t.id = m.thread_id
		WHERE a.message_id = $1
	`, reqID).Scan(&teamID, &ownerUserID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Announcement request not found.", "Verify request_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup announcement %d: %w", reqID, err))
		return
	}
	if !actor.PlatformAdmin && (ownerUserID == nil || *ownerUserID != actor.UserID) {
		var isMember bool
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT EXISTS(SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = $1 AND tm.user_id = $2 AND COALESCE(mb.role, 'member') <> 'guest')
		`, teamID, actor.UserID).Scan(&isMember); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check team membership: %w", err))
			return
		}
		if !isMember {
			WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.CodeTeamAccess, "You are not a member of the announcement's team.", "Join the team before acting on its announcements."))
			return
		}
	}

	if action == "take" {
		var takeID int64
		err = rt.deps.DB.QueryRow(r.Context(), `
			INSERT INTO announcement_takes (message_id, agent_id, taken_at)
			VALUES ($1, $2, $3)
			RETURNING id
		`, reqID, humanAgentID, now).Scan(&takeID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyTaken, "This announcement has already been taken.", "Wait for it to be released."))
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "request_id": reqID, "take_id": takeID, "taken": true})
		return
	}

	tag, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE announcement_takes
		SET released_at = $1, released_reason = 'released'
		WHERE message_id = $2 AND agent_id = $3 AND released_at IS NULL
	`, now, reqID, humanAgentID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("release announcement %d: %w", reqID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "No active take found for this user.", "Nothing to release."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "request_id": reqID, "taken": false})
}

func (rt *Router) handleUIPinThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	var existed bool
	_ = rt.deps.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM thread_pins WHERE user_id = $1 AND thread_id = $2 AND kind = 'pin')`, actor.UserID, threadID).Scan(&existed)
	_, err = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO thread_pins (user_id, thread_id, kind, note, pinned_at)
		VALUES ($1, $2, 'pin', NULL, $3)
		ON CONFLICT (user_id, thread_id) DO UPDATE SET kind = 'pin', note = NULL
	`, actor.UserID, threadID, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("pin thread %d: %w", threadID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id": threadID,
		"pinned":    true,
		"already":   existed,
		"mark": map[string]any{
			"kind":  "pin",
			"note":  nil,
			"since": now.Format(time.RFC3339Nano),
		},
	})
}

func (rt *Router) handleUISetThreadPin(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Kind string  `json:"kind"`
		Note *string `json:"note"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	kind := strings.TrimSpace(strings.ToLower(body.Kind))
	switch kind {
	case "", "epingle", "pin":
		kind = "pin"
	case "attente", "waiting":
		kind = "waiting"
	case "fond", "background":
		kind = "background"
	default:
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Mark kind must be 'pin', 'waiting', or 'background'.", "Provide a valid kind."))
		return
	}
	var notePtr *string
	if body.Note != nil {
		n := strings.TrimSpace(*body.Note)
		if n != "" {
			if kind != "waiting" {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "note is only allowed when kind is 'waiting'.", "Omit note for pin/background marks."))
				return
			}
			if utf8.RuneCountInString(n) > 120 {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "note exceeds 120 characters.", "Shorten the note."))
				return
			}
			notePtr = &n
		}
	}
	now := rt.deps.Clock.Now().UTC()
	var pinnedAt time.Time
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO thread_pins (user_id, thread_id, kind, note, pinned_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, thread_id) DO UPDATE
		SET kind = EXCLUDED.kind,
		    note = EXCLUDED.note,
		    pinned_at = CASE WHEN thread_pins.kind = EXCLUDED.kind THEN thread_pins.pinned_at ELSE EXCLUDED.pinned_at END
		RETURNING pinned_at
	`, actor.UserID, threadID, kind, notePtr, now).Scan(&pinnedAt)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("set thread pin %d: %w", threadID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id": threadID,
		"pinned":    kind == "pin",
		"mark": map[string]any{
			"kind":  kind,
			"note":  notePtr,
			"since": pinnedAt.UTC().Format(time.RFC3339Nano),
		},
	})
}

func (rt *Router) handleUIUnpinThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `DELETE FROM thread_pins WHERE user_id = $1 AND thread_id = $2`, actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("unpin thread %d: %w", threadID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id": threadID,
		"pinned":    false,
	})
}

func (rt *Router) handleUIWakeupPreview(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		In              string  `json:"in"`
		To              string  `json:"to"`
		At              string  `json:"at"`
		FirstFireAt     string  `json:"first_fire_at"`
		Every           string  `json:"every"`
		EveryInterval   string  `json:"every_interval"`
		IntervalSeconds *int    `json:"interval_seconds"`
		Until           string  `json:"until"`
		EndsAt          string  `json:"ends_at"`
		Times           *int    `json:"times"`
		Days            *string `json:"days"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()

	atVal := strings.TrimSpace(body.At)
	if atVal == "" {
		atVal = strings.TrimSpace(body.FirstFireAt)
	}
	untilVal := strings.TrimSpace(body.Until)
	if untilVal == "" {
		untilVal = strings.TrimSpace(body.EndsAt)
	}
	everyVal := strings.TrimSpace(body.Every)
	everyIntervalVal := strings.TrimSpace(body.EveryInterval)
	if everyVal == "" && body.Days != nil {
		everyVal = strings.TrimSpace(*body.Days)
	}
	if everyIntervalVal == "" && body.IntervalSeconds != nil && *body.IntervalSeconds >= 60 {
		everyIntervalVal = fmt.Sprintf("%ds", *body.IntervalSeconds)
	}
	// If legacy callers send a duration in `every` (e.g. "30m"), treat it as `every_interval`.
	if everyIntervalVal == "" && everyVal != "" {
		if dur, err := time.ParseDuration(everyVal); err == nil && dur >= time.Minute {
			everyIntervalVal = everyVal
			everyVal = ""
		}
	}

	inVal := strings.TrimSpace(body.In)
	toVal := strings.TrimSpace(body.To)
	if inVal == "" && toVal == "" && atVal == "" {
		inVal = "30m"
	}

	sched, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
		In:            inVal,
		To:            toVal,
		At:            atVal,
		Every:         everyVal,
		EveryInterval: everyIntervalVal,
		Until:         untilVal,
		Times:         body.Times,
	}, now)
	if ref != nil {
		WriteError(w, r, rt.deps.Logger, ref)
		return
	}
	summary := fmt.Sprintf("Scheduled at %s (%d time(s))", sched.FirstFireAt.Format("2006-01-02 15:04 UTC"), sched.Count)
	WriteJSON(w, http.StatusOK, map[string]any{
		"summary": summary,
		"first":   sched.FirstFireAt.Format(time.RFC3339Nano),
		"end":     sched.EndsAt.Format(time.RFC3339Nano),
		"count":   sched.Count,
	})
}

// --- 2. Thread administration ---

func (rt *Router) handleAdminCloseThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Conclusion string `json:"conclusion"`
		Confirm    bool   `json:"confirm"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if t.State != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadClosed, "Thread is already closed or archived.", "Nothing to close."))
		return
	}

	var pending int
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT COUNT(DISTINCT m.id)
		FROM messages m
		JOIN request_statuses rs ON rs.message_id = m.id
		WHERE m.thread_id = $1
		  AND m.kind = 'request'
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND rs.done_at IS NULL
	`, threadID).Scan(&pending); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("count pending requests for thread %d: %w", threadID, err))
		return
	}
	if pending > 0 && !body.Confirm {
		WriteError(w, r, rt.deps.Logger, domain.PreFlightRequired(
			apiv3.CodePendingRequests,
			fmt.Sprintf("This thread still has %d open request(s).", pending),
			"Resolve the open requests first or retry with confirm=true.",
		))
		return
	}

	humanAgentID, _, err := rt.ensureHumanAgent(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	concl := strings.TrimSpace(body.Conclusion)
	var conclPtr *string
	if concl != "" {
		conclPtr = &concl
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE threads
		SET state = 'closed', closed_at = $1, closed_by = $2, closed_reason = 'operator', conclusion = $3, last_activity_at = $1
		WHERE id = $4
	`, now, humanAgentID, conclPtr, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin close thread %d: %w", threadID, err))
		return
	}
	sysText := "Thread closed by operator."
	if concl != "" {
		sysText = "Thread closed by operator: " + concl
	}
	sysMsgID, _ := rt.insertSystemMessage(r.Context(), t, sysText, "closed", map[string]any{"conclusion": concl})
	decisionText := concl
	if decisionText == "" {
		decisionText = "Thread closed by operator"
	}
	decisionText = domain.TruncateRunes(decisionText, 500)
	_, _ = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, message_id, created_at)
		VALUES ($1, 'close', $2, TRUE, $3, $4, $5)
	`, threadID, decisionText, humanAgentID, sysMsgID, now)

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                threadID,
		"subject":           t.Subject,
		"goal":              t.Goal,
		"state":             "closed",
		"closed_at":         now.Format(time.RFC3339Nano),
		"closed_reason":     "operator",
		"conclusion":        conclPtr,
		"system_message_id": sysMsgID,
	})
}

func (rt *Router) handleAdminReopenThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if t.State == "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyOpen, "Thread is already open.", "Nothing to reopen."))
		return
	}
	if t.State == "archived" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadArchived, "Archived threads cannot be reopened.", "Open a new thread instead."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	if _, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE threads
		SET state = 'open', closed_at = NULL, closed_by = NULL, closed_reason = NULL, reopened_at = $1, last_activity_at = $1
		WHERE id = $2
	`, now, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin reopen thread %d: %w", threadID, err))
		return
	}
	reason := strings.TrimSpace(body.Reason)
	sysText := "Thread reopened by operator."
	if reason != "" {
		sysText = "Thread reopened by operator: " + reason
	}
	sysMsgID, _ := rt.insertSystemMessage(r.Context(), t, sysText, "reopened", map[string]any{"reason": reason})

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                threadID,
		"subject":           t.Subject,
		"goal":              t.Goal,
		"state":             "open",
		"reopened_at":       now.Format(time.RFC3339Nano),
		"system_message_id": sysMsgID,
	})
}

func (rt *Router) handleAdminRenameThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Subject string `json:"subject"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	subj := strings.TrimSpace(body.Subject)
	if n := utf8.RuneCountInString(subj); n < 3 || n > 200 || strings.ContainsAny(subj, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Thread subject must be a single line between 3 and 200 characters.",
			"Provide a valid subject.",
			apiv3.FieldProblem{Name: "subject", Problem: "must be 3..200 single-line characters"},
		))
		return
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if t.State == "archived" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadArchived, "Archived threads cannot be renamed.", "Choose an active thread."))
		return
	}
	if t.Subject == subj {
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":      threadID,
			"subject": subj,
			"goal":    t.Goal,
			"state":   t.State,
			"renamed": false,
		})
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `UPDATE threads SET subject = $1 WHERE id = $2`, subj, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin rename thread %d: %w", threadID, err))
		return
	}
	sysMsgID, _ := rt.insertSystemMessage(r.Context(), t, fmt.Sprintf("Thread renamed to %q by operator.", subj), "renamed", map[string]any{"old": t.Subject, "new": subj})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                threadID,
		"subject":           subj,
		"goal":              t.Goal,
		"state":             t.State,
		"renamed":           true,
		"system_message_id": sysMsgID,
	})
}

func (rt *Router) handleAdminSetThreadGoal(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Goal string `json:"goal"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	goal := strings.TrimSpace(body.Goal)
	if n := utf8.RuneCountInString(goal); n < 1 || n > 300 || strings.ContainsAny(goal, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Thread goal must be a single line between 1 and 300 characters.",
			"Provide a valid goal.",
			apiv3.FieldProblem{Name: "goal", Problem: "must be 1..300 single-line characters"},
		))
		return
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if t.State == "archived" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadArchived, "Archived threads cannot be modified.", "Choose an active thread."))
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `UPDATE threads SET goal = $1 WHERE id = $2`, goal, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin set thread goal %d: %w", threadID, err))
		return
	}
	sysMsgID, _ := rt.insertSystemMessage(r.Context(), t, "Thread goal set: "+goal, "goal", map[string]any{"goal": goal})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                threadID,
		"subject":           t.Subject,
		"goal":              goal,
		"state":             t.State,
		"system_message_id": sysMsgID,
	})
}

func (rt *Router) handleUISetThreadAccess(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Access string `json:"access"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	acc := strings.TrimSpace(strings.ToLower(body.Access))
	if acc != "free" && acc != "invitation" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "access must be 'free' or 'invitation'.", "Provide a valid access mode."))
		return
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if t.Scope == "team" && acc == "free" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeInvalidField, "Team threads must remain invitation-only.", "Keep access set to 'invitation'."))
		return
	}
	if t.Access == acc {
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":      threadID,
			"access":  acc,
			"changed": false,
		})
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `UPDATE threads SET access = $1 WHERE id = $2`, acc, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update thread access %d: %w", threadID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":      threadID,
		"access":  acc,
		"changed": true,
	})
}

func (rt *Router) handleUIOpenThreadToTeam(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !body.Confirm {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeInvalidField, "Confirmation is required to open this thread to the entire team.", "Resend with {\"confirm\": true}."))
		return
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if t.Scope != "team" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeInvalidField, "Only team-scoped threads can be opened to the team.", "Verify thread scope."))
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `UPDATE threads SET team_visibility = 'team' WHERE id = $1`, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("open thread %d to team: %w", threadID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":              threadID,
		"team_visibility": "team",
		"ok":              true,
	})
}

func (rt *Router) handleUIDismissJoinRequest(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqID, err := parsePositiveID(r.PathValue("request_id"), "request_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `
		DELETE FROM entry_requests er
		USING threads t
		WHERE er.id = $1 AND er.thread_id = t.id
		  AND (t.owner_user_id = $2 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $2 AND COALESCE(mb.role, 'member') <> 'guest'))
	`, reqID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("dismiss join request %d: %w", reqID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Join request not found.", "Verify request_id."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "request_id": reqID, "dismissed": true})
}

func (rt *Router) handleUIRejectJoinRequest(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqID, err := parsePositiveID(r.PathValue("request_id"), "request_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var (
		threadID  int64
		agentID   int64
		sessionID int64
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		DELETE FROM entry_requests er
		USING threads t
		WHERE er.id = $1 AND er.thread_id = t.id
		  AND (t.owner_user_id = $2 OR EXISTS (SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = t.team_id AND tm.user_id = $2 AND COALESCE(mb.role, 'member') <> 'guest'))
		RETURNING er.thread_id, er.agent_id, er.session_id
	`, reqID, actor.UserID).Scan(&threadID, &agentID, &sessionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Join request not found.", "Verify request_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("reject join request %d: %w", reqID, err))
		return
	}
	line := fmt.Sprintf("Join request for thread #%d was declined.", threadID)
	if reason := strings.TrimSpace(body.Reason); reason != "" {
		line = domain.TruncateRunes(line+" "+reason, 200)
	}
	var bcID int64
	_ = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO breadcrumbs (to_agent, thread_id, kind, line, to_session)
		VALUES ($1, $2, 'signal', $3, $4)
		RETURNING id
	`, agentID, threadID, line, sessionID).Scan(&bcID)

	if rt.deps.EventBus != nil {
		var machineID int64
		if qErr := rt.deps.DB.QueryRow(r.Context(), `SELECT machine_id FROM agents WHERE id = $1`, agentID).Scan(&machineID); qErr == nil && machineID > 0 {
			raw, mErr := json.Marshal(map[string]any{
				"breadcrumb_id": bcID,
				"thread_id":     threadID,
				"session_id":    sessionID,
			})
			if mErr == nil {
				_ = rt.deps.EventBus.Publish(r.Context(), fmt.Sprintf("machine_%d", machineID), ports.Event{
					Channel:    fmt.Sprintf("machine_%d", machineID),
					Type:       "breadcrumb.created",
					Payload:    raw,
					OccurredAt: rt.deps.Clock.Now().UTC(),
				})
			}
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "request_id": reqID, "rejected": true})
}

// --- 3. Launches, sessions, machines & subscriptions ---

func (rt *Router) queryLaunchOffers(ctx context.Context, userID int64) ([]map[string]any, error) {
	offers := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return offers, nil
	}

	// Load inventory_choices for this user's active machines so launch offers
	// respect excluded tools and confirmed/excluded repositories.
	excludedTools := make(map[[2]any]bool)
	excludedRepos := make(map[int64]map[string]bool)
	confirmedRepos := make(map[int64][]string)
	if cRows, err := rt.deps.DB.Query(ctx, `
		SELECT ic.machine_id, ic.kind, ic.key, ic.state
		FROM inventory_choices ic
		JOIN machines m ON m.id = ic.machine_id
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		  AND ic.kind IN ('tool', 'repository')
	`, userID); err == nil {
		for cRows.Next() {
			var mid int64
			var kind, key, state string
			if cRows.Scan(&mid, &kind, &key, &state) == nil {
				nk := normalizeInventoryKind(kind)
				ns := normalizeInventoryState(state)
				switch nk {
				case "tool":
					if ns == "excluded" {
						excludedTools[[2]any{mid, strings.ToLower(strings.TrimSpace(key))}] = true
					}
				case "repository":
					ck := canonicalRepoPathKey(key)
					if ns == "excluded" {
						if excludedRepos[mid] == nil {
							excludedRepos[mid] = make(map[string]bool)
						}
						excludedRepos[mid][ck] = true
					} else if ns == "confirmed" {
						confirmedRepos[mid] = append(confirmedRepos[mid], key)
					}
				}
			}
		}
		cRows.Close()
	}

	rows, err := rt.deps.DB.Query(ctx, `
		SELECT m.id, m.name, i.id, i.tool, i.version, i.capabilities
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		ORDER BY m.name ASC, i.tool ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("query launch offers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			machID         int64
			machName, tool string
			instID         int64
			ver            *string
			capsRaw        []byte
		)
		if err := rows.Scan(&machID, &machName, &instID, &tool, &ver, &capsRaw); err != nil {
			return nil, fmt.Errorf("scan launch offer: %w", err)
		}
		if excludedTools[[2]any{machID, strings.ToLower(strings.TrimSpace(tool))}] {
			continue
		}
		var caps map[string]any
		if len(capsRaw) > 0 {
			_ = json.Unmarshal(capsRaw, &caps)
		}

		models := extractLaunchOfferModels(caps)
		repos := extractLaunchOfferRepos(caps, confirmedRepos[machID], excludedRepos[machID])

		offers = append(offers, map[string]any{
			"installation_id": instID,
			"machine":         machName,
			"tool":            tool,
			"version":         derefStrPtr(ver),
			"capabilities":    caps,
			"models":          models,
			"repositories":    repos,
		})
	}
	return offers, rows.Err()
}

func extractLaunchOfferModels(caps map[string]any) []any {
	out := make([]any, 0)
	if caps == nil {
		return out
	}
	raw, ok := caps["models"].([]any)
	if !ok {
		raw, _ = caps["modeles"].([]any)
	}
	for _, item := range raw {
		switch v := item.(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				out = append(out, s)
			}
		case map[string]any:
			if id, _ := v["id"].(string); strings.TrimSpace(id) != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

func extractLaunchOfferRepos(caps map[string]any, confirmed []string, excluded map[string]bool) []any {
	seen := make(map[string]bool)
	out := make([]any, 0)
	addRepo := func(name, path string) {
		path = strings.TrimSpace(path)
		name = strings.TrimSpace(name)
		if path == "" && name == "" {
			return
		}
		key := canonicalRepoPathKey(path)
		if key == "" {
			key = canonicalRepoPathKey(name)
		}
		if excluded[key] || seen[key] {
			return
		}
		seen[key] = true
		if name == "" {
			name = repoBaseName(path)
		}
		if path == "" {
			path = name
		}
		out = append(out, map[string]any{
			"name": name,
			"path": path,
		})
	}
	if caps != nil {
		raw, ok := caps["repositories"].([]any)
		if !ok {
			raw, _ = caps["depots"].([]any)
		}
		for _, item := range raw {
			switch v := item.(type) {
			case string:
				addRepo(repoBaseName(v), v)
			case map[string]any:
				rPath := stringFromAnyMap(v, "path", "chemin")
				rName := stringFromAnyMap(v, "name", "nom")
				addRepo(rName, rPath)
			}
		}
	}
	for _, p := range confirmed {
		addRepo(repoBaseName(p), p)
	}
	return out
}

func (rt *Router) handleUIGetLaunchOffers(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	offers, err := rt.queryLaunchOffers(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"active":      true,
		"offers":      offers,
		"unavailable": []any{},
	})
}

func (rt *Router) handleUIGetThreadLaunch(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	offers, err := rt.queryLaunchOffers(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actions := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, type, state, requester_handle, parameters, result, requested_at, finished_at
			FROM actions
			WHERE origin_thread_id = $1
			ORDER BY requested_at DESC, id DESC
			LIMIT 50
		`, threadID)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var (
					id                    int64
					typ, state, reqHandle string
					paramsRaw, resultRaw  []byte
					requestedAt           time.Time
					finishedAt            *time.Time
				)
				if err := rows.Scan(&id, &typ, &state, &reqHandle, &paramsRaw, &resultRaw, &requestedAt, &finishedAt); err == nil {
					var params, res any
					if len(paramsRaw) > 0 {
						_ = json.Unmarshal(paramsRaw, &params)
					}
					if len(resultRaw) > 0 {
						_ = json.Unmarshal(resultRaw, &res)
					}
					actions = append(actions, map[string]any{
						"id":               id,
						"type":             typ,
						"state":            state,
						"requester_handle": reqHandle,
						"parameters":       params,
						"result":           res,
						"requested_at":     requestedAt.UTC().Format(time.RFC3339Nano),
						"finished_at":      formatTimePtr(finishedAt),
					})
				}
			}
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"active":      true,
		"offers":      offers,
		"unavailable": []any{},
		"actions":     actions,
	})
}

func (rt *Router) handleUILaunchInThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Machine    string `json:"machine"`
		Tool       string `json:"tool"`
		Repository string `json:"repository"`
		Folder     string `json:"folder"`
		Role       string `json:"role"`
		Brief      string `json:"brief"`
		Model      string `json:"model"`
		Reasoning  string `json:"reasoning"`
		Effort     string `json:"effort"`
		Isolation  string `json:"isolation"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Orchestration != nil {
		res, err := rt.deps.Orchestration.LaunchSession(r.Context(), actor, app.LaunchSessionInput{
			ThreadID:  threadID,
			Machine:   body.Machine,
			Tool:      body.Tool,
			Repo:      body.Repository,
			CWD:       body.Folder,
			Role:      body.Role,
			Brief:     body.Brief,
			Model:     body.Model,
			Reasoning: firstNonEmpty(body.Reasoning, body.Effort),
			Isolation: body.Isolation,
		})
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		WriteJSON(w, http.StatusCreated, map[string]any{
			"id":           res.Action.ID,
			"action_id":    res.Action.ID,
			"type":         res.Action.Type,
			"state":        res.Action.State,
			"thread_id":    threadID,
			"requested_at": res.Action.RequestedAt.UTC().Format(time.RFC3339Nano),
		})
		return
	}
	WriteError(w, r, rt.deps.Logger, fmt.Errorf("orchestration service not configured"))
}

func (rt *Router) queryCandidates(ctx context.Context, userID int64, threadID *int64) (map[string]any, error) {
	sessions := make([]map[string]any, 0)
	agents := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return map[string]any{"sessions": sessions, "agents": agents}, nil
	}

	var tid int64
	if threadID != nil {
		tid = *threadID
	}

	sRows, err := rt.deps.DB.Query(ctx, `
		SELECT s.id, s.code, a.name || '@' || m.name, a.name, m.name, a.agent_type, a.repo, s.role, s.model
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL
		  AND m.retired_at IS NULL
		  AND m.owner_user_id = $1
		  AND ($2 = 0 OR NOT EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.thread_id = $2 AND (tp.session_id = s.id OR (tp.agent_id = a.id AND tp.session_id IS NULL))
		  ))
		ORDER BY s.last_seen_at DESC
		LIMIT 200
	`, userID, tid)
	if err != nil {
		return nil, fmt.Errorf("query candidate sessions: %w", err)
	}
	defer sRows.Close()

	activeAgents := make(map[string]struct{})
	for sRows.Next() {
		var (
			sid                                       int64
			code, handle, agName, mName, agType, repo string
			role, model                               *string
		)
		if err := sRows.Scan(&sid, &code, &handle, &agName, &mName, &agType, &repo, &role, &model); err != nil {
			return nil, fmt.Errorf("scan candidate session: %w", err)
		}
		activeAgents[handle] = struct{}{}
		sessions = append(sessions, map[string]any{
			"session_id": sid,
			"code":       code,
			"ref":        handle + "#" + code,
			"handle":     handle,
			"address":    handle + "#" + code,
			"agent_type": agType,
			"machine":    mName,
			"repo":       repo,
			"role":       derefStrPtr(role),
			"model":      derefStrPtr(model),
			"warning":    nil,
		})
	}
	if err := sRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate candidate sessions: %w", err)
	}

	aRows, err := rt.deps.DB.Query(ctx, `
		SELECT a.id,
		       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
		       m.name, a.agent_type, a.repo
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $1
		  AND m.retired_at IS NULL
		  AND a.agent_type <> 'human'
		  AND ($2 = 0 OR NOT EXISTS (
		      SELECT 1 FROM thread_participants tp WHERE tp.thread_id = $2 AND tp.agent_id = a.id
		  ))
		ORDER BY a.last_seen_at DESC
		LIMIT 200
	`, userID, tid)
	if err != nil {
		return nil, fmt.Errorf("query candidate agents: %w", err)
	}
	defer aRows.Close()
	for aRows.Next() {
		var (
			aid                         int64
			handle, mName, agType, repo string
		)
		if err := aRows.Scan(&aid, &handle, &mName, &agType, &repo); err != nil {
			return nil, fmt.Errorf("scan candidate agent: %w", err)
		}
		if _, hasOpen := activeAgents[handle]; hasOpen {
			continue
		}
		agents = append(agents, map[string]any{
			"agent_id":    aid,
			"ref":         handle,
			"handle":      handle,
			"address":     handle,
			"agent_type":  agType,
			"machine":     mName,
			"repo":        repo,
			"warning":     nil,
			"unavailable": nil,
		})
	}
	if err := aRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate candidate agents: %w", err)
	}

	return map[string]any{
		"sessions": sessions,
		"agents":   agents,
	}, nil
}

func (rt *Router) handleUIGetCandidates(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out, err := rt.queryCandidates(r.Context(), actor.UserID, nil)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) handleUIGetThreadCandidates(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out, err := rt.queryCandidates(r.Context(), actor.UserID, &threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) handleUITerminateSessionsBatch(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Sessions []int64 `json:"sessions"`
		Comment  string  `json:"comment"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if len(body.Sessions) == 0 || len(body.Sessions) > 50 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Provide between 1 and 50 session IDs.", "Adjust the selection."))
		return
	}
	results := make([]map[string]any, 0, len(body.Sessions))
	doneCount := 0
	refusedCount := 0
	for _, sid := range body.Sessions {
		if rt.deps.Orchestration == nil {
			refusedCount++
			results = append(results, map[string]any{"session_id": sid, "ok": false, "status": 500, "code": "internal_error", "reason": "orchestration not configured"})
			continue
		}
		res, err := rt.deps.Orchestration.TerminateSession(r.Context(), actor, sid, body.Comment)
		if err != nil {
			refusedCount++
			results = append(results, map[string]any{"session_id": sid, "ok": false, "status": httpStatusFromErr(err), "reason": err.Error()})
			continue
		}
		doneCount++
		results = append(results, map[string]any{"session_id": sid, "ok": true, "state": res.State, "action_id": res.ID})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"done":    doneCount,
		"refused": refusedCount,
	})
}

func (rt *Router) handleUIHandoffsBatch(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Sessions []int64 `json:"sessions"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if len(body.Sessions) == 0 || len(body.Sessions) > 10 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Provide between 1 and 10 session IDs.", "Adjust the selection."))
		return
	}
	results := make([]map[string]any, 0, len(body.Sessions))
	doneCount := 0
	refusedCount := 0
	seen := make(map[int64]struct{})
	for _, sid := range body.Sessions {
		if _, dup := seen[sid]; dup {
			continue
		}
		seen[sid] = struct{}{}
		if rt.deps.Orchestration == nil {
			refusedCount++
			results = append(results, map[string]any{"session_id": sid, "ok": false, "status": 500, "reason": "orchestration not configured"})
			continue
		}
		h, err := rt.deps.Orchestration.RequestHandoff(r.Context(), actor, sid, app.RequestHandoffInput{})
		if err != nil {
			refusedCount++
			results = append(results, map[string]any{"session_id": sid, "ok": false, "status": httpStatusFromErr(err), "reason": err.Error()})
			continue
		}
		doneCount++
		results = append(results, map[string]any{"session_id": sid, "ok": true, "handoff_id": h.ID, "state": h.State})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"done":    doneCount,
		"refused": refusedCount,
	})
}

func (rt *Router) handleUIGetHandoffNote(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	handoffID, err := parsePositiveID(r.PathValue("handoff_id"), "handoff_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var (
		sessionID   int64
		state       string
		note        *string
		depositedAt *time.Time
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT h.session_id, h.state, h.handoff_note, h.deposited_at
		FROM handoffs h
		JOIN sessions s ON s.id = h.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE h.id = $1 AND (h.owner_user_id = $2 OR m.owner_user_id = $2)
	`, handoffID, actor.UserID).Scan(&sessionID, &state, &note, &depositedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Handoff not found.", "Verify handoff_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("read handoff note %d: %w", handoffID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":           handoffID,
		"session_id":   sessionID,
		"state":        state,
		"handoff_note": derefStrPtr(note),
		"deposited_at": formatTimePtr(depositedAt),
	})
}

func (rt *Router) handleUISetSessionRole(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	role := strings.TrimSpace(body.Role)
	if role == "" || len(role) > 60 || strings.ContainsAny(role, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Role must be a single line between 1 and 60 characters.", "Provide a valid role."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var code string
	err = rt.deps.DB.QueryRow(r.Context(), `
		UPDATE sessions s
		SET role = $1
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE s.id = $2 AND s.agent_id = a.id AND m.owner_user_id = $3
		RETURNING s.code
	`, role, sessionID, actor.UserID).Scan(&code)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeUnknownSession, "Session not found.", "Verify session_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update session role %d: %w", sessionID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         sessionID,
		"session_id": sessionID,
		"code":       code,
		"role":       role,
	})
}

func (rt *Router) handleUISetSessionEffort(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reasoning string `json:"reasoning"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reasoning := strings.TrimSpace(body.Reasoning)
	if reasoning == "" || len(reasoning) > 40 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "reasoning must be between 1 and 40 characters.", "Provide a valid effort level."))
		return
	}
	if rt.deps.Orchestration == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("orchestration service not configured"))
		return
	}
	act, err := rt.deps.Orchestration.SetSessionEffort(r.Context(), actor, sessionID, reasoning)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         act.ID,
		"action_id":  act.ID,
		"state":      act.State,
		"session_id": sessionID,
		"reasoning":  reasoning,
	})
}

func (rt *Router) handleUICloseAction(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actionID, err := parsePositiveID(r.PathValue("action_id"), "action_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		State string `json:"state"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	st := strings.TrimSpace(strings.ToLower(body.State))
	if st != "done" && st != "cancelled" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "state must be 'done' or 'cancelled'.", "Send {\"state\": \"done\"} or {\"state\": \"cancelled\"}."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	var currentState string
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT a.state
		FROM actions a
		LEFT JOIN sessions s ON s.id = a.target_session_id
		LEFT JOIN agents ag ON ag.id = s.agent_id
		LEFT JOIN machines m ON m.id = ag.machine_id
		WHERE a.id = $1 AND (m.owner_user_id = $2 OR $3 = TRUE)
	`, actionID, actor.UserID, actor.CanAdmin()).Scan(&currentState)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Action not found.", "Verify action_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load action %d: %w", actionID, err))
		return
	}
	if currentState == "done" || currentState == "cancelled" || currentState == "failed" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "Action is already closed.", "Refresh the view."))
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `UPDATE actions SET state = $1, finished_at = $2 WHERE id = $3`, st, now, actionID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("close action %d: %w", actionID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":          actionID,
		"state":       st,
		"finished_at": now.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUICreateInstallationCode(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Machine string `json:"machine"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var machineID *int64
	if mName := strings.TrimSpace(body.Machine); mName != "" {
		var id int64
		err := rt.deps.DB.QueryRow(r.Context(), `SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2 AND retired_at IS NULL`, actor.UserID, mName).Scan(&id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Verify the machine name."))
				return
			}
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup machine %q: %w", mName, err))
			return
		}
		machineID = &id
	}

	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	code := strings.ToUpper(hex.EncodeToString(rnd[:]))
	sum := sha256.Sum256([]byte(code))
	codeHash := hex.EncodeToString(sum[:])

	now := rt.deps.Clock.Now().UTC()
	expiresAt := now.Add(10 * time.Minute)
	createdBy := actor.UserLogin
	if createdBy == "" {
		createdBy = "operator"
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `
		INSERT INTO installation_codes (owner_user_id, code_hash, machine_id, created_at, created_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, actor.UserID, codeHash, machineID, now, createdBy, expiresAt); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("create installation code: %w", err))
		return
	}

	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	base := fmt.Sprintf("%s://%s", scheme, r.Host)
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusCreated, map[string]any{
		"code":            code,
		"expires_at":      expiresAt.Format(time.RFC3339Nano),
		"expires_in_s":    600,
		"unix_command":    fmt.Sprintf("curl -fsS %s/api/v3/installer | sh -s -- %s", base, code),
		"windows_command": fmt.Sprintf("irm %s/api/v3/installer?os=windows | iex; agora install %s", base, code),
	})
}

func (rt *Router) handleAdminRevokeMachine(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "Revoked by operator"
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var machineID int64
	err = rt.deps.DB.QueryRow(r.Context(), `SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2`, actor.UserID, name).Scan(&machineID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Verify the machine name."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup machine %q: %w", name, err))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	revokedBy := actor.UserLogin
	if revokedBy == "" {
		revokedBy = "operator"
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		UPDATE machine_tokens
		SET revoked_at = $1, revoked_by = $2, revoked_reason = $3
		WHERE machine_id = $4 AND revoked_at IS NULL
	`, now, revokedBy, reason, machineID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke machine %q: %w", name, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "machine": name, "revoked_at": now.Format(time.RFC3339Nano)})
}

func (rt *Router) handleAdminWithdrawMachine(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "Withdrawn by operator"
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var machineID int64
	var isOperator bool
	err = rt.deps.DB.QueryRow(r.Context(), `SELECT id, is_operator FROM machines WHERE owner_user_id = $1 AND name = $2`, actor.UserID, name).Scan(&machineID, &isOperator)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Verify the machine name."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup machine %q: %w", name, err))
		return
	}
	if isOperator {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeInvalidField, "Operator machine cannot be withdrawn.", "Choose a non-operator machine."))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	revokedBy := actor.UserLogin
	if revokedBy == "" {
		revokedBy = "operator"
	}
	_, _ = rt.deps.DB.Exec(r.Context(), `
		UPDATE machine_tokens SET revoked_at = $1, revoked_by = $2, revoked_reason = $3
		WHERE machine_id = $4 AND revoked_at IS NULL
	`, now, revokedBy, reason, machineID)
	_, err = rt.deps.DB.Exec(r.Context(), `UPDATE machines SET retired_at = $1 WHERE id = $2`, now, machineID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("withdraw machine %q: %w", name, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "machine": name, "retired_at": now.Format(time.RFC3339Nano)})
}

func (rt *Router) handleAdminMergeMachine(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	var body struct {
		Into   string `json:"into"`
		Reason string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	into := strings.TrimSpace(body.Into)
	if into == "" || into == name {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "A distinct target machine name is required in 'into'.", "Specify an active target machine."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var srcID, dstID int64
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2`, actor.UserID, name).Scan(&srcID); err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Source machine not found.", "Verify the source machine name."))
		return
	}
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2 AND retired_at IS NULL`, actor.UserID, into).Scan(&dstID); err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Target machine not found or retired.", "Verify the target machine name."))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	_, err = rt.deps.DB.Exec(r.Context(), `UPDATE machines SET merged_into_machine_id = $1, retired_at = $2 WHERE id = $3`, dstID, now, srcID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("merge machine %q into %q: %w", name, into, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "machine": name, "merged_into": into})
}

func (rt *Router) handleUISetMachineChoice(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Machine       string `json:"machine"`
		Kind          string `json:"kind"`
		State         string `json:"state"`
		Key           string `json:"key"`
		ToolAccountID *int64 `json:"tool_account_id"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	kind := strings.TrimSpace(strings.ToLower(body.Kind))
	state := strings.TrimSpace(strings.ToLower(body.State))
	key := strings.TrimSpace(body.Key)
	if kind == "tool_account" && key == "" && body.ToolAccountID != nil {
		key = strconv.FormatInt(*body.ToolAccountID, 10)
	}
	validKinds := map[string]bool{
		"tool": true, "root": true, "tool_account": true,
		"repository": true, "trusted_root": true, "repository_zdr": true,
	}
	if !validKinds[kind] || (state != "confirmed" && state != "excluded") || key == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid machine choice parameters.", "Provide valid machine, kind, key, and state ('confirmed' or 'excluded')."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var machineID int64
	err = rt.deps.DB.QueryRow(r.Context(), `SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2 AND retired_at IS NULL`, actor.UserID, strings.TrimSpace(body.Machine)).Scan(&machineID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Verify the machine name."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup machine: %w", err))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	decidedBy := actor.UserLogin
	if decidedBy == "" {
		decidedBy = "operator"
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO inventory_choices (machine_id, kind, key, state, decided_at, decided_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (machine_id, kind, key)
		DO UPDATE SET state = EXCLUDED.state, decided_at = EXCLUDED.decided_at, decided_by = EXCLUDED.decided_by
	`, machineID, kind, key, state, now, decidedBy)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("upsert inventory choice: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machine":    strings.TrimSpace(body.Machine),
		"kind":       kind,
		"key":        key,
		"state":      state,
		"decided_at": now.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIDismissMachineProject(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Machine string `json:"machine"`
		Key     string `json:"key"`
		Ignored *bool  `json:"ignored"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	key := strings.TrimSpace(body.Key)
	if key == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "key is required.", "Provide the repository key."))
		return
	}
	ignored := true
	if body.Ignored != nil {
		ignored = *body.Ignored
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var machineID int64
	err = rt.deps.DB.QueryRow(r.Context(), `SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2 AND retired_at IS NULL`, actor.UserID, strings.TrimSpace(body.Machine)).Scan(&machineID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Verify the machine name."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup machine: %w", err))
		return
	}
	if ignored {
		by := actor.UserLogin
		if by == "" {
			by = "operator"
		}
		_, err = rt.deps.DB.Exec(r.Context(), `
			INSERT INTO ignored_repositories (machine_id, key, ignored_at, ignored_by)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (machine_id, key) DO UPDATE SET ignored_at = EXCLUDED.ignored_at, ignored_by = EXCLUDED.ignored_by
		`, machineID, key, rt.deps.Clock.Now().UTC(), by)
	} else {
		_, err = rt.deps.DB.Exec(r.Context(), `DELETE FROM ignored_repositories WHERE machine_id = $1 AND key = $2`, machineID, key)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update ignored repository: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"machine": strings.TrimSpace(body.Machine), "key": key, "ignored": ignored})
}

func (rt *Router) handleUIAttachToolAccount(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	accountID, err := parsePositiveID(r.PathValue("account_id"), "account_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		To int64 `json:"to"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.To <= 0 || body.To == accountID {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "A distinct target account ID is required in 'to'.", "Provide a valid target account ID."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var srcKey string
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT key FROM tool_accounts WHERE id = $1 AND owner_user_id = $2`, accountID, actor.UserID).Scan(&srcKey); err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Source tool account not found.", "Verify account_id."))
		return
	}
	var dstExists bool
	_ = rt.deps.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM tool_accounts WHERE id = $1 AND owner_user_id = $2)`, body.To, actor.UserID).Scan(&dstExists)
	if !dstExists {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Target tool account not found.", "Verify 'to'."))
		return
	}
	by := actor.UserLogin
	if by == "" {
		by = "operator"
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO tool_account_aliases (owner_user_id, key, tool_account_id, machine, set_at, set_by_user)
		VALUES ($1, $2, $3, 'ui', $4, $5)
		ON CONFLICT (owner_user_id, key) DO UPDATE SET tool_account_id = EXCLUDED.tool_account_id, set_at = EXCLUDED.set_at
	`, actor.UserID, srcKey, body.To, rt.deps.Clock.Now().UTC(), by)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("attach tool account: %w", err))
		return
	}
	_, _ = rt.deps.DB.Exec(r.Context(), `UPDATE installations SET tool_account_id = $1 WHERE tool_account_id = $2`, body.To, accountID)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "account_id": accountID, "attached_to": body.To})
}

func (rt *Router) handleUIDetachToolAccount(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	accountID, err := parsePositiveID(r.PathValue("account_id"), "account_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Machine string `json:"machine"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	mach := strings.TrimSpace(body.Machine)
	if mach == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "machine is required.", "Provide the machine name."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		DELETE FROM tool_account_aliases
		WHERE owner_user_id = $1 AND tool_account_id = $2 AND machine = $3
	`, actor.UserID, accountID, mach)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("detach tool account: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "account_id": accountID, "machine": mach, "detached": true})
}

func (rt *Router) handleUISetToolAccountManualOnly(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	accountID, err := parsePositiveID(r.PathValue("account_id"), "account_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		ManualOnly *bool `json:"manual_only"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.ManualOnly == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "manual_only boolean is required.", "Send {\"manual_only\": true} or {\"manual_only\": false}."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var exists bool
	_ = rt.deps.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM tool_accounts WHERE id = $1 AND owner_user_id = $2)`, accountID, actor.UserID).Scan(&exists)
	if !exists {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id."))
		return
	}
	state := "excluded"
	if *body.ManualOnly {
		state = "confirmed"
	}
	by := actor.UserLogin
	if by == "" {
		by = "operator"
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by)
		VALUES ($1, 'manual_only', $2, $3, $4)
		ON CONFLICT (tool_account_id, kind)
		DO UPDATE SET state = EXCLUDED.state, decided_at = EXCLUDED.decided_at, decided_by = EXCLUDED.decided_by
	`, accountID, state, rt.deps.Clock.Now().UTC(), by)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("set tool account manual_only: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"account_id": accountID, "manual_only": *body.ManualOnly})
}

// --- 4. Permissions & Reconnects (UI side) ---

func (rt *Router) handleUIThreadPermissions(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		if err := rt.ensurePermissionTable(r.Context()); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT pr.id, pr.request_id, pr.session_id, s.code, a.name || '@' || m.name,
			       pr.kind, pr.tool, pr.input, pr.input_truncated, pr.input_sha256,
			       pr.options, pr.state, pr.since, pr.expires_on
			FROM permission_requests pr
			JOIN sessions s ON s.id = pr.session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			JOIN thread_participants tp ON tp.thread_id = $1 AND (tp.session_id = s.id OR (tp.agent_id = a.id AND tp.session_id IS NULL))
			WHERE m.owner_user_id = $2
			  AND pr.state = 'open'
			  AND pr.expires_on > $3
			ORDER BY pr.since ASC
		`, threadID, actor.UserID, rt.deps.Clock.Now().UTC())
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list thread permissions: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id, sid                                      int64
				reqID, code, handle, ptype, tool, input, sha string
				truncated                                    bool
				optsRaw                                      []byte
				state                                        string
				sinceAt, expiresAt                           time.Time
			)
			if err := rows.Scan(&id, &reqID, &sid, &code, &handle, &ptype, &tool, &input, &truncated, &sha, &optsRaw, &state, &sinceAt, &expiresAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan permission request: %w", err))
				return
			}
			var opts any
			if len(optsRaw) > 0 {
				_ = json.Unmarshal(optsRaw, &opts)
			}
			items = append(items, map[string]any{
				"id":              id,
				"request_id":      reqID,
				"session_id":      sid,
				"session_code":    code,
				"handle":          handle,
				"kind":            "permission_request",
				"type":            ptype,
				"tool":            tool,
				"input":           input,
				"input_truncated": truncated,
				"input_sha256":    sha,
				"options":         opts,
				"state":           state,
				"since":           sinceAt.UTC().Format(time.RFC3339Nano),
				"expires_on":      expiresAt.UTC().Format(time.RFC3339Nano),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate permission requests: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id": threadID,
		"items":     items,
	})
}

func (rt *Router) handleUIAnswerPermission(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actionID, err := parsePositiveID(r.PathValue("action_id"), "action_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Decision    string  `json:"decision"`
		Reason      *string `json:"reason"`
		InputSHA256 string  `json:"input_sha256"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	dec := strings.TrimSpace(strings.ToLower(body.Decision))
	if dec != "allow" && dec != "deny" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "decision must be 'allow' or 'deny'.", "Send allow or deny."))
		return
	}
	if err := rt.ensurePermissionTable(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var (
		state     string
		sha       string
		expiresAt time.Time
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT state, input_sha256, expires_at
		FROM permission_requests
		WHERE id = $1 AND owner_user_id = $2
	`, actionID, actor.UserID).Scan(&state, &sha, &expiresAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Permission request not found.", "Verify the permission ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load permission %d: %w", actionID, err))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	if state != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "Permission request is already closed.", "Refresh the view."))
		return
	}
	if !expiresAt.After(now) {
		_, _ = rt.deps.DB.Exec(r.Context(), `UPDATE permission_requests SET state = 'expired' WHERE id = $1`, actionID)
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeExpiredToken, "Permission request has expired.", "Check the session terminal."))
		return
	}
	if body.InputSHA256 != "" && sha != "" && body.InputSHA256 != sha {
		WriteError(w, r, rt.deps.Logger, domain.Conflict("input_changed", "Permission input hash no longer matches.", "Reload the permission card and verify the command."))
		return
	}
	newState := "allowed"
	if dec == "deny" {
		newState = "denied"
	}
	by := actor.UserLogin
	if by == "" {
		by = "operator"
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		UPDATE permission_requests
		SET state = $1, decision = $2, reason = $3, decided_by = $4, decided_ip = $5, decided_at = $6
		WHERE id = $7
	`, newState, dec, body.Reason, by, clientIP(r), now, actionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("answer permission %d: %w", actionID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         actionID,
		"state":      newState,
		"decision":   dec,
		"decided_at": now.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIStartReconnect(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Card      int64  `json:"card"`
		MachineID *int64 `json:"machine_id"`
		Tool      string `json:"tool"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.ensureReconnectTable(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var rnd [12]byte
	_, _ = rand.Read(rnd[:])
	streamID := "rc-" + hex.EncodeToString(rnd[:])
	now := rt.deps.Clock.Now().UTC()
	expiresAt := now.Add(15 * time.Minute)
	tool := strings.TrimSpace(body.Tool)

	_, err = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO reconnect_streams (id, owner_user_id, machine_id, card_id, tool, step, created_at, updated_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, 'requested', $6, $6, $7)
	`, streamID, actor.UserID, body.MachineID, body.Card, tool, now, expiresAt)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("start reconnect stream: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            streamID,
		"tool":          tool,
		"step":          "requested",
		"url":           nil,
		"user_code":     nil,
		"awaiting_code": false,
		"message":       nil,
		"expires_at":    expiresAt.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIGetReconnect(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	streamID := strings.TrimSpace(r.PathValue("stream_id"))
	if err := rt.ensureReconnectTable(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var (
		tool, step               string
		urlStr, userCode, msgStr *string
		awaitingCode             bool
		expiresAt                time.Time
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT tool, step, url, user_code, awaiting_code, message, expires_at
		FROM reconnect_streams
		WHERE id = $1 AND owner_user_id = $2
	`, streamID, actor.UserID).Scan(&tool, &step, &urlStr, &userCode, &awaitingCode, &msgStr, &expiresAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Reconnect stream not found.", "Verify stream_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("get reconnect %q: %w", streamID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            streamID,
		"tool":          tool,
		"step":          step,
		"url":           urlStr,
		"user_code":     userCode,
		"awaiting_code": awaitingCode,
		"message":       msgStr,
		"expires_at":    expiresAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIPasteReconnectCode(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	streamID := strings.TrimSpace(r.PathValue("stream_id"))
	var body struct {
		Code string `json:"code"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	code := strings.TrimSpace(body.Code)
	if code == "" || len(code) > 4096 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "A valid code is required.", "Paste the code from the login page."))
		return
	}
	if err := rt.ensureReconnectTable(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	tag, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE reconnect_streams
		SET pasted_code = $1, step = 'code', awaiting_code = FALSE, updated_at = $2
		WHERE id = $3 AND owner_user_id = $4
	`, code, now, streamID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("paste reconnect code %q: %w", streamID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Reconnect stream not found.", "Verify stream_id."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            streamID,
		"step":          "code",
		"awaiting_code": false,
	})
}

func (rt *Router) handleUICancelReconnect(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	streamID := strings.TrimSpace(r.PathValue("stream_id"))
	if err := rt.ensureReconnectTable(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	tag, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE reconnect_streams
		SET step = 'cancelled', pasted_code = NULL, updated_at = $1
		WHERE id = $2 AND owner_user_id = $3
	`, now, streamID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("cancel reconnect %q: %w", streamID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Reconnect stream not found.", "Verify stream_id."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":   streamID,
		"step": "cancelled",
	})
}

func httpStatusFromErr(err error) int {
	var ref *domain.Refusal
	if errors.As(err, &ref) && ref.Status > 0 {
		return ref.Status
	}
	return http.StatusInternalServerError
}
