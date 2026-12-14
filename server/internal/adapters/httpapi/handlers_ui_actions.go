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
	"github.com/jackc/pgx/v5/pgconn"

	"agora/server/internal/adapters/machinereturn"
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
	rt.mux.HandleFunc("POST /api/v3/admin/threads/{thread_id}/goal/confirm", rt.handleAdminConfirmThreadGoal)
	rt.mux.HandleFunc("PUT /api/v3/ui/threads/{thread_id}/access", rt.handleUISetThreadAccess)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/open-to-team", rt.handleUIOpenThreadToTeam)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/open-to-team", rt.handleAgentOpenThreadToTeam)
	rt.mux.HandleFunc("PUT /api/v3/ui/network/color", rt.handleUISetNetworkColor)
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
	rt.mux.HandleFunc("POST /api/v3/ui/sessions/{session_id}/compact", rt.handleUIRequestCompact)
	rt.mux.HandleFunc("POST /api/v3/ui/actions/{action_id}/close", rt.handleUICloseAction)
	rt.mux.HandleFunc("POST /api/v3/ui/installations", rt.handleUICreateInstallationCode)
	rt.mux.HandleFunc("POST /api/v3/admin/machines/{id}/merge", rt.handleAdminMergeMachine)
	rt.mux.HandleFunc("POST /api/v3/admin/machines/{id}/revoke", rt.handleAdminRevokeMachine)
	rt.mux.HandleFunc("POST /api/v3/admin/machines/{id}/withdraw", rt.handleAdminWithdrawMachine)
	rt.mux.HandleFunc("POST /api/v3/ui/machines/choices", rt.handleUISetMachineChoice)
	rt.mux.HandleFunc("POST /api/v3/ui/machines/projects/dismiss", rt.handleUIDismissMachineProject)
	rt.mux.HandleFunc("PUT /api/v3/ui/machines/{id}/launches-elsewhere", rt.handleUISetMachineLaunchesElsewhere)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/attach", rt.handleUIAttachToolAccount)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/detach", rt.handleUIDetachToolAccount)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/manual-only", rt.handleUISetToolAccountManualOnly)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/suspended", rt.handleUISetToolAccountSuspended)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/marks", rt.handleUISetToolAccountMarks)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/weight", rt.handleUISetToolAccountWeight)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/auto-pick", rt.handleUISetToolAccountAutoPick)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/preferred-tool", rt.handleUISetToolAccountPreferredTool)
	rt.mux.HandleFunc("POST /api/v3/ui/tool-accounts/{account_id}/billing-tier", rt.handleUISetToolAccountBillingTier)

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
		  AND `+userSeesThreadSQL("t", "$2")+`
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

// requireOperableThread enforces that the operator user may mutate the thread
// (owner for personal threads; non-guest member for team threads). A user who
// can only see the thread gets 403 thread_not_operable.
func (rt *Router) requireOperableThread(ctx context.Context, actor domain.Actor, t uiThreadMeta) error {
	if actor.PlatformAdmin {
		return nil
	}
	if t.Scope == "personal" {
		if t.OwnerUserID != nil && *t.OwnerUserID == actor.UserID {
			return nil
		}
		return domain.Forbidden(
			apiv3.CodeThreadNotOperable,
			fmt.Sprintf("Thread %d is not yours: closing, renaming, setting the goal or reopening is reserved to its owner (personal thread) or to the members of its team (team thread).", t.ID),
			"Ask its owner or a member of its team.",
		).WithDetails(map[string]any{"thread_id": t.ID})
	}
	if t.Scope == "team" && t.TeamID != nil && *t.TeamID > 0 {
		var isMember bool
		err := rt.deps.DB.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM team_members tm
				JOIN teams team ON team.id = tm.team_id
				LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
				WHERE tm.team_id = $1
				  AND tm.user_id = $2
				  AND COALESCE(mb.role, 'member') <> 'guest'
			)
		`, *t.TeamID, actor.UserID).Scan(&isMember)
		if err != nil {
			return fmt.Errorf("check team operability for thread %d: %w", t.ID, err)
		}
		if isMember {
			return nil
		}
	}
	return domain.Forbidden(
		apiv3.CodeThreadNotOperable,
		fmt.Sprintf("Thread %d is not yours: closing, renaming, setting the goal or reopening is reserved to its owner (personal thread) or to the members of its team (team thread).", t.ID),
		"Ask its owner or a member of its team.",
	).WithDetails(map[string]any{"thread_id": t.ID})
}

// resolveHumanRecipientForRequest verifies that requestID is addressed to a
// human agent belonging to actor.UserID, returning that human agent's ID and
// canonical handle, or 403 not_recipient otherwise.
func (rt *Router) resolveHumanRecipientForRequest(ctx context.Context, actor domain.Actor, requestID int64) (int64, string, error) {
	var (
		agentID   int64
		agentName string
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT a.id, a.name
		FROM request_statuses rs
		JOIN agents a ON a.id = rs.agent_id
		LEFT JOIN machines m ON m.id = a.machine_id
		WHERE rs.message_id = $1
		  AND a.agent_type IN ('human', 'humain')
		  AND COALESCE(a.user_id, m.owner_user_id) = $2
		ORDER BY rs.id ASC
		LIMIT 1
	`, requestID, actor.UserID).Scan(&agentID, &agentName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", domain.Forbidden(
				apiv3.RefusalCode("not_recipient"),
				fmt.Sprintf("Request %d is not addressed to the signed-in user.", requestID),
				"Agent requests are handled by the targeted agent.",
			).WithDetails(map[string]any{"request_id": requestID})
		}
		return 0, "", fmt.Errorf("lookup human recipient for request %d: %w", requestID, err)
	}
	return agentID, agentName + "@agora", nil
}

// uiQuerier abstracts the pool and transaction connections so a system
// message can be written inside the same transaction as the state change it
// records.
type uiQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// lostUIThreadTransition resolves a guarded state transition that matched no
// row: the thread is gone (404) or its state changed since it was checked, in
// which case the re-read state is turned into the matching 409 refusal
// instead of overwriting the newer state.
func lostUIThreadTransition(ctx context.Context, q uiQuerier, threadID int64, target string) error {
	var current string
	err := q.QueryRow(ctx, `SELECT state FROM threads WHERE id = $1`, threadID).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Thread %d was not found.", threadID),
			"Verify the thread ID and retry.",
		)
	}
	if err != nil {
		return fmt.Errorf("re-read state of thread %d: %w", threadID, err)
	}
	return domain.RefuseLostThreadTransition(current, target)
}

func (rt *Router) insertSystemMessage(ctx context.Context, q uiQuerier, t uiThreadMeta, content, event string, eventData map[string]any) (int64, error) {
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
	err := q.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, $7)
		RETURNING id
	`, t.ID, t.OwnerUserID, t.TeamID, content, evPtr, rawEventData, now).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert system message: %w", err)
	}
	if _, err := q.Exec(ctx, `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, msgID, now, t.ID); err != nil {
		return 0, fmt.Errorf("update thread %d last message: %w", t.ID, err)
	}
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
			step          TEXT NOT NULL DEFAULT 'request',
			url           TEXT,
			user_code     TEXT,
			awaiting_code BOOLEAN NOT NULL DEFAULT FALSE,
			pasted_code   TEXT,
			message       TEXT,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			expires_at    TIMESTAMPTZ NOT NULL DEFAULT (now() + interval '15 minutes')
		);
		ALTER TABLE reconnect_streams ADD COLUMN IF NOT EXISTS card_id BIGINT;
		ALTER TABLE reconnect_streams ADD COLUMN IF NOT EXISTS pasted_code TEXT;
		ALTER TABLE reconnect_streams ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ DEFAULT (now() + interval '15 minutes');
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
		rawFor := strings.TrimSpace(*body.For)
		if agID, ok := domain.ParsePublicAgentRef(rawFor); ok {
			var foundAgent int64
			var foundSess *int64
			qErr := rt.deps.DB.QueryRow(r.Context(), `
				SELECT tp.agent_id, tp.session_id
				FROM thread_participants tp
				WHERE tp.thread_id = $1 AND tp.agent_id = $2
				ORDER BY (tp.session_id IS NOT NULL) DESC, tp.id ASC
				LIMIT 1
			`, t.ID, agID).Scan(&foundAgent, &foundSess)
			if qErr != nil {
				if errors.Is(qErr, pgx.ErrNoRows) {
					WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeUnknownAgent, fmt.Sprintf("Unknown agent %q.", rawFor), "Verify the 'for' recipient."))
					return
				}
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("resolve 'for' agent ref: %w", qErr))
				return
			}
			forAgent = &foundAgent
			forSession = foundSess
		} else if strings.HasPrefix(strings.ToLower(rawFor), "dispo:") && t.TeamID != nil && *t.TeamID > 0 {
			avID, parseErr := strconv.ParseInt(strings.TrimSpace(rawFor[len("dispo:"):]), 10, 64)
			if parseErr != nil || avID <= 0 {
				WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeUnknownAgent, fmt.Sprintf("Unknown agent %q.", rawFor), "Verify the 'for' recipient."))
				return
			}
			var foundAgent int64
			var foundSess *int64
			qErr := rt.deps.DB.QueryRow(r.Context(), `
				SELECT tp.agent_id, tp.session_id
				FROM availabilities av
				JOIN thread_participants tp ON tp.thread_id = $1 AND tp.agent_id = av.agent_id
				WHERE av.id = $2 AND av.team_id = $3 AND av.revoked_at IS NULL
				ORDER BY (tp.session_id IS NOT NULL) DESC, tp.id ASC
				LIMIT 1
			`, t.ID, avID, *t.TeamID).Scan(&foundAgent, &foundSess)
			if qErr != nil {
				if errors.Is(qErr, pgx.ErrNoRows) {
					WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeUnknownAgent, fmt.Sprintf("Unknown agent %q.", rawFor), "Verify the 'for' recipient."))
					return
				}
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("resolve 'for' dispo ref: %w", qErr))
				return
			}
			forAgent = &foundAgent
			forSession = foundSess
		} else {
			parsed, ref := domain.ParseAgentTarget(rawFor)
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
		"agent_type":   "human",
		"repo":         "aucun",
		"session_id":   nil,
		"session_code": nil,
		"session_role": nil,
	}
	resp := map[string]any{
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
	}
	if refs := rt.resolveTextRefs(r.Context(), actor, content); refs != nil {
		resp["refs"] = refs
	}
	WriteJSON(w, http.StatusCreated, resp)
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
		  AND `+userSeesThreadSQL("t", "$2")+`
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
	if t.State == "archived" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadArchived, "This thread is archived and read-only.", "Open a new thread instead."))
		return
	}
	if t.State == "closed" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadClosed, "This thread is closed: no more replies allowed.", "Reopen the thread before answering."))
		return
	}
	humanAgentID, humanHandle, err := rt.resolveHumanRecipientForRequest(r.Context(), actor, body.RequestID)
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
		WHERE message_id = $3 AND agent_id = $4 AND done_at IS NULL
	`, now, resultSummary, body.RequestID, humanAgentID); err != nil {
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
		  AND `+userSeesThreadSQL("t", "$2")+`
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
	if t.State == "archived" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadArchived, "This thread is archived and read-only.", "Open a new thread instead."))
		return
	}
	if t.State == "closed" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadClosed, "This thread is closed.", "Reopen the thread before closing questions."))
		return
	}
	humanAgentID, humanHandle, err := rt.resolveHumanRecipientForRequest(r.Context(), actor, reqID)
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
		UPDATE request_statuses SET done_at = $1, result = $2 WHERE message_id = $3 AND agent_id = $4 AND done_at IS NULL
	`, now, reason, reqID, humanAgentID); err != nil {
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
		threadID    int64
		ownerUserID *int64
	)
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT a.team_id, m.thread_id, t.owner_user_id
		FROM announcements a
		JOIN messages m ON m.id = a.message_id
		JOIN threads t ON t.id = m.thread_id
		WHERE a.message_id = $1
	`, reqID).Scan(&teamID, &threadID, &ownerUserID); err != nil {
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
		ann := rt.buildAnnouncementMap(r.Context(), actor, []int64{reqID})[reqID]
		WriteJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"request_id":   reqID,
			"thread_id":    threadID,
			"take_id":      takeID,
			"taken":        true,
			"announcement": ann,
		})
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
	ann := rt.buildAnnouncementMap(r.Context(), actor, []int64{reqID})[reqID]
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"request_id":   reqID,
		"thread_id":    threadID,
		"taken":        false,
		"announcement": ann,
	})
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
		n := strings.Join(strings.Fields(*body.Note), " ")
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
		Location:      rt.deps.Location,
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
	if err := rt.requireOperableThread(r.Context(), actor, t); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if t.State != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadClosed, "Thread is already closed or archived.", "Nothing to close."))
		return
	}

	if !body.Confirm {
		pRows, err := rt.deps.DB.Query(r.Context(), `
			SELECT m.id,
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || mach.name END,
			       COALESCE(s.code, '')
			FROM messages m
			JOIN request_statuses rs ON rs.message_id = m.id
			JOIN agents a ON a.id = rs.agent_id
			JOIN machines mach ON mach.id = a.machine_id
			LEFT JOIN sessions s ON s.id = rs.session_id
			WHERE m.thread_id = $1
			  AND m.kind = 'request'
			  AND m.deleted_at IS NULL
			  AND m.withdrawn_at IS NULL
			  AND rs.done_at IS NULL
			ORDER BY m.id ASC, rs.id ASC
		`, threadID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list pending requests for thread %d: %w", threadID, err))
			return
		}
		defer pRows.Close()
		order := make([]int64, 0)
		byReq := make(map[int64][]string)
		for pRows.Next() {
			var reqID int64
			var handle, code string
			if err := pRows.Scan(&reqID, &handle, &code); err == nil {
				if _, seen := byReq[reqID]; !seen {
					order = append(order, reqID)
				}
				rec := handle
				if code != "" {
					rec += "#" + code
				}
				byReq[reqID] = append(byReq[reqID], rec)
			}
		}
		if len(order) > 0 {
			pendingList := make([]map[string]any, 0, len(order))
			for _, reqID := range order {
				pendingList = append(pendingList, map[string]any{
					"request_id": reqID,
					"recipients": byReq[reqID],
				})
			}
			WriteJSON(w, http.StatusConflict, map[string]any{
				"error":   string(apiv3.CodePendingRequests),
				"message": fmt.Sprintf("This thread still has %d open request(s).", len(pendingList)),
				"hint":    "Resolve the open requests first or retry with confirm=true.",
				"pending": pendingList,
			})
			return
		}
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
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin close thread %d: %w", threadID, err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	tag, err := tx.Exec(r.Context(), `
		UPDATE threads
		SET state = 'closed', closed_at = $1, closed_by = $2, closed_reason = 'operator', conclusion = $3, last_activity_at = $1
		WHERE id = $4 AND state = 'open'
	`, now, humanAgentID, conclPtr, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin close thread %d: %w", threadID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, lostUIThreadTransition(r.Context(), tx, threadID, domain.ThreadStateClosed))
		return
	}
	sysText := "Thread closed by operator."
	if concl != "" {
		sysText = "Thread closed by operator: " + concl
	}
	sysMsgID, err := rt.insertSystemMessage(r.Context(), tx, t, sysText, "closed", map[string]any{"conclusion": concl})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin close thread %d: %w", threadID, err))
		return
	}
	decisionText := concl
	if decisionText == "" {
		decisionText = "Thread closed by operator"
	}
	decisionText = domain.TruncateRunes(decisionText, 500)
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, message_id, created_at)
		VALUES ($1, 'close', $2, TRUE, $3, $4, $5)
	`, threadID, decisionText, humanAgentID, sysMsgID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin close thread %d: %w", threadID, err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit close thread %d: %w", threadID, err))
		return
	}
	rt.publishUIEvent(r.Context(), "message.created", t.ID, map[string]any{"thread_id": t.ID, "message_id": sysMsgID})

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
	if err := rt.requireOperableThread(r.Context(), actor, t); err != nil {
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
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin reopen thread %d: %w", threadID, err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	tag, err := tx.Exec(r.Context(), `
		UPDATE threads
		SET state = 'open', closed_at = NULL, closed_by = NULL, closed_reason = NULL, reopened_at = $1, last_activity_at = $1
		WHERE id = $2 AND state = 'closed'
	`, now, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin reopen thread %d: %w", threadID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, lostUIThreadTransition(r.Context(), tx, threadID, domain.ThreadStateOpen))
		return
	}
	reason := strings.TrimSpace(body.Reason)
	sysText := "Thread reopened by operator."
	if reason != "" {
		sysText = "Thread reopened by operator: " + reason
	}
	sysMsgID, err := rt.insertSystemMessage(r.Context(), tx, t, sysText, "reopened", map[string]any{"reason": reason})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin reopen thread %d: %w", threadID, err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit reopen thread %d: %w", threadID, err))
		return
	}
	rt.publishUIEvent(r.Context(), "message.created", t.ID, map[string]any{"thread_id": t.ID, "message_id": sysMsgID})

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
	if err := rt.requireOperableThread(r.Context(), actor, t); err != nil {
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
	sysMsgID, err := rt.insertSystemMessage(r.Context(), rt.deps.DB, t, fmt.Sprintf("Thread renamed to %q by operator.", subj), "renamed", map[string]any{"old": t.Subject, "new": subj})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("admin rename thread %d: %w", threadID, err))
		return
	}
	rt.publishUIEvent(r.Context(), "message.created", t.ID, map[string]any{"thread_id": t.ID, "message_id": sysMsgID})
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
	if rt.deps.Messaging == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("messaging service not configured"))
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
	res, err := rt.deps.Messaging.SetThreadGoal(r.Context(), actor, threadID, body.Goal, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadGoalResultJSON(res, true))
}

func (rt *Router) handleAdminConfirmThreadGoal(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Messaging == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("messaging service not configured"))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.ConfirmThreadGoal(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadGoalResultJSON(res, false))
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
	if t.State == "archived" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadArchived, "Archived threads cannot change access.", "Choose an active thread."))
		return
	}
	if t.Scope == "team" && acc == "free" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeTeamAccess, "A team thread is never open-access: entry is only via an availability or an invitation.", "Leave the thread on 'invitation'."))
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
	rt.openThreadToTeam(w, r, actor)
}

func (rt *Router) handleAgentOpenThreadToTeam(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || (actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator) {
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
			apiv3.CodeSessionRequired,
			"An authenticated agent session or UI operator is required.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
		))
		return
	}
	rt.openThreadToTeam(w, r, actor)
}

func (rt *Router) openThreadToTeam(w http.ResponseWriter, r *http.Request, actor domain.Actor) {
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
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		var isParticipant bool
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT EXISTS(SELECT 1 FROM thread_participants WHERE thread_id = $1 AND agent_id = $2)
		`, threadID, actor.AgentID).Scan(&isParticipant); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check thread %d participation: %w", threadID, err))
			return
		}
		if !isParticipant {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Thread was not found.", "Verify the thread ID."))
			return
		}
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

const networkColorPaletteSize = 14

func isValidHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (rt *Router) handleUISetNetworkColor(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Repo  string  `json:"repo"`
		Slot  *int    `json:"slot"`
		Color *string `json:"color"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	repo := strings.TrimSpace(body.Repo)
	if repo == "" || utf8.RuneCountInString(repo) > 100 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Repository name must be between 1 and 100 characters.",
			"Provide a valid repository name.",
			apiv3.FieldProblem{Name: "repo", Problem: "invalid"},
		))
		return
	}
	if (body.Slot == nil) == (body.Color == nil) {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Provide either slot (a palette index) or color (#rrggbb), not both.",
			"Send exactly one of slot or color.",
		))
		return
	}
	var normalizedColor *string
	if body.Slot != nil {
		if *body.Slot < 0 || *body.Slot >= networkColorPaletteSize {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Slot must be between 0 and %d.", networkColorPaletteSize-1),
				"Choose a valid palette index.",
				apiv3.FieldProblem{Name: "slot", Problem: "out_of_range"},
			))
			return
		}
	} else {
		raw := strings.TrimSpace(*body.Color)
		if !isValidHexColor(raw) {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Color must match #rrggbb.",
				"Provide a six-digit hexadecimal color.",
				apiv3.FieldProblem{Name: "color", Problem: "invalid_format"},
			))
			return
		}
		lower := strings.ToLower(raw)
		normalizedColor = &lower
	}

	setBy := strings.TrimSpace(actor.UserLogin)
	if setBy == "" {
		setBy = "interface"
	}
	now := rt.deps.Clock.Now().UTC()

	if body.Slot != nil {
		_, err = rt.deps.DB.Exec(r.Context(), `
			INSERT INTO repo_colors (owner_user_id, repo, slot, color, set_by, set_at)
			VALUES ($1, $2, $3, NULL, $4, $5)
			ON CONFLICT (owner_user_id, repo) DO UPDATE
			SET slot = EXCLUDED.slot,
			    color = NULL,
			    set_by = EXCLUDED.set_by,
			    set_at = EXCLUDED.set_at
		`, actor.UserID, repo, *body.Slot, setBy, now)
	} else {
		usage := make([]int, networkColorPaletteSize)
		if rows, qErr := rt.deps.DB.Query(r.Context(), `
			SELECT slot FROM repo_colors WHERE owner_user_id = $1
		`, actor.UserID); qErr == nil {
			for rows.Next() {
				var s int
				if rows.Scan(&s) == nil && s >= 0 {
					usage[s%networkColorPaletteSize]++
				}
			}
			rows.Close()
		}
		fallbackSlot := 0
		for i := 1; i < networkColorPaletteSize; i++ {
			if usage[i] < usage[fallbackSlot] {
				fallbackSlot = i
			}
		}
		_, err = rt.deps.DB.Exec(r.Context(), `
			INSERT INTO repo_colors (owner_user_id, repo, slot, color, set_by, set_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (owner_user_id, repo) DO UPDATE
			SET color = EXCLUDED.color,
			    set_by = EXCLUDED.set_by,
			    set_at = EXCLUDED.set_at
		`, actor.UserID, repo, fallbackSlot, *normalizedColor, setBy, now)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("persist network color for %q: %w", repo, err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"repo":  repo,
		"slot":  body.Slot,
		"color": normalizedColor,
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
		  AND `+userSeesThreadSQL("t", "$2")+`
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
		  AND `+userSeesThreadSQL("t", "$2")+`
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
					ck := domain.RepoPathKey(key)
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

	idx := rt.loadProjectIndex(ctx, userID)

	// Suspended providers (#121) are never offered: the human would only meet a 409.
	suspendedProviders := make(map[string]bool)
	sRows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT lower(ta.provider)
		FROM tool_accounts ta
		JOIN tool_account_choices tac
		  ON tac.tool_account_id = ta.id AND tac.kind = 'suspended' AND tac.state = 'confirmed'
		WHERE ta.owner_user_id = $1
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("query suspended providers: %w", err)
	}
	for sRows.Next() {
		var prov string
		if err := sRows.Scan(&prov); err != nil {
			sRows.Close()
			return nil, fmt.Errorf("scan suspended provider: %w", err)
		}
		suspendedProviders[prov] = true
	}
	sRows.Close()
	if err := sRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate suspended providers: %w", err)
	}

	rows, err := rt.deps.DB.Query(ctx, `
		SELECT m.id, m.name, i.id, i.tool, i.version, i.capabilities, i.measured_at, COALESCE(lower(ta.provider), '')
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = i.tool_account_id
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		ORDER BY m.name ASC, i.tool ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("query launch offers: %w", err)
	}
	defer rows.Close()
	var (
		insts        []domain.Installation
		versions     []*string
		accProviders []string
	)
	for rows.Next() {
		var (
			inst        domain.Installation
			ver         *string
			accProvider string
		)
		if err := rows.Scan(&inst.MachineID, &inst.MachineName, &inst.ID, &inst.Tool, &ver, &inst.Capabilities, &inst.MeasuredAt, &accProvider); err != nil {
			return nil, fmt.Errorf("scan launch offer: %w", err)
		}
		insts = append(insts, inst)
		versions = append(versions, ver)
		accProviders = append(accProviders, accProvider)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate launch offers: %w", err)
	}
	for i, inst := range domain.ShareSubscriptionModels(insts) {
		machID, machName, tool, instID := inst.MachineID, inst.MachineName, inst.Tool, inst.ID
		ver, capsRaw, accProvider := versions[i], inst.Capabilities, accProviders[i]
		if excludedTools[[2]any{machID, strings.ToLower(strings.TrimSpace(tool))}] {
			continue
		}
		if len(suspendedProviders) > 0 {
			// Same rule as domain.InstallationProvider: the linked account's provider,
			// else the tool's.
			prov := accProvider
			if prov == "" {
				prov = domain.ToolProvider(tool)
			}
			if suspendedProviders[prov] {
				continue
			}
		}
		var caps map[string]any
		if len(capsRaw) > 0 {
			_ = json.Unmarshal(capsRaw, &caps)
		}

		models := extractLaunchOfferModels(caps)
		repos := extractLaunchOfferRepos(caps, confirmedRepos[machID], excludedRepos[machID])
		for _, item := range repos {
			if m, ok := item.(map[string]any); ok {
				name, _ := m["name"].(string)
				path, _ := m["path"].(string)
				var set domain.SpaceSet
				if p, ok := idx.Resolve(domain.SessionProjectInput{
					CWD:       path,
					AgentRepo: name,
					MachineID: machID,
				}); ok {
					set = domain.SpaceSet{
						Keys:      domain.UnionSpaceKeys([][]string{p.Spaces}),
						AllSpaces: p.AllSpaces,
					}
				}
				setItemSpaces(m, set)
			}
		}

		offers = append(offers, map[string]any{
			"installation_id":    instID,
			"machine":            machName,
			"tool":               tool,
			"version":            derefStrPtr(ver),
			"capabilities":       caps,
			"models":             models,
			"repositories":       repos,
			"repository_details": repos,
		})
	}
	return offers, nil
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
		key := domain.RepoPathKey(path)
		if key == "" {
			key = domain.RepoPathKey(name)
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
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	offers, err := rt.queryLaunchOffers(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	filterLaunchOffersByContext(offers, contextMode, strings.TrimSpace(r.URL.Query().Get("keep_repo")))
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"active":      true,
		"offers":      offers,
		"unavailable": []any{},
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
		Level      string `json:"level"`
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
			Level:     body.Level,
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
	noteText := derefStrPtr(note)
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":           handoffID,
		"session_id":   sessionID,
		"state":        state,
		"body":         noteText,
		"handoff_note": noteText,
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
	var (
		actionType   string
		currentState string
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT a.type, a.state
		FROM actions a
		JOIN sessions s ON s.id = a.target_session_id
		JOIN agents ag ON ag.id = s.agent_id
		JOIN machines m ON m.id = ag.machine_id
		WHERE a.id = $1 AND m.owner_user_id = $2
	`, actionID, actor.UserID).Scan(&actionType, &currentState)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Action not found.", "Verify action_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load action %d: %w", actionID, err))
		return
	}
	// Only manual compaction requests and permission cards may be closed through this UI endpoint.
	switch actionType {
	case domain.ActionTypeSessionCompact, "compact", domain.ActionTypeSessionPermission, "permission", domain.ActionTypePermissionWait:
	default:
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Action not found.", "Verify action_id."))
		return
	}
	if currentState == domain.ActionStateDone || currentState == domain.ActionStateCancelled ||
		currentState == domain.ActionStateFailed || currentState == domain.ActionStateRejected {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "Action is already closed.", "Refresh the view."))
		return
	}
	closedBy := strings.TrimSpace(actor.UserLogin)
	if closedBy == "" {
		closedBy = actor.Handle()
	}
	if closedBy == "" {
		closedBy = "operator"
	}
	if isPermissionWaitType(actionType) {
		// "Seen": the card leaves For You but stays open, with its command,
		// until the blockage ends; the thread keeps displaying it.
		tag, err := rt.deps.DB.Exec(r.Context(), `
			UPDATE actions
			SET parameters = COALESCE(parameters, '{}'::jsonb)
			    || jsonb_build_object('vue', jsonb_build_object('par', $2::text, 'le', $3::text))
			WHERE id = $1 AND state = 'requested' AND NOT (COALESCE(parameters, '{}'::jsonb) ? 'vue')
		`, actionID, closedBy, now.Format(time.RFC3339Nano))
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark permission wait %d seen: %w", actionID, err))
			return
		}
		if tag.RowsAffected() == 0 {
			WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "Action is already seen or closed.", "Refresh the view."))
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":    actionID,
			"type":  actionType,
			"state": domain.ActionStateRequested,
			"seen":  true,
		})
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE actions
		SET state = $1,
		    finished_at = $2,
		    result = COALESCE(result, '{}'::jsonb) || jsonb_build_object('by', $4::text)
		WHERE id = $3 AND state IN ('requested', 'in_progress')
	`, st, now, actionID, closedBy)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("close action %d: %w", actionID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeAlreadyResolved, "Action is already closed.", "Refresh the view."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":          actionID,
		"type":        actionType,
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
	now := rt.deps.Clock.Now().UTC()
	var machineID *int64
	if mName := strings.TrimSpace(body.Machine); mName != "" {
		var id int64
		var isOperator bool
		back := domain.MachineReturn{Name: mName}
		// A retired machine too: its code brings it back.
		err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT m.id, m.is_operator, m.retired_at, COALESCE(target.name, '')
			FROM machines m
			LEFT JOIN machines target ON target.id = m.merged_into_machine_id
			WHERE m.owner_user_id = $1 AND m.name = $2 AND (m.retired_at IS NULL OR NOT m.is_operator)
		`, actor.UserID, mName).Scan(&id, &isOperator, &back.RetiredAt, &back.MergedInto)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Verify the machine name."))
				return
			}
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup machine %q: %w", mName, err))
			return
		}
		if isOperator {
			WriteError(w, r, rt.deps.Logger, domain.OperatorEntryNotEnrollable())
			return
		}
		if refusal := back.Check(now); refusal != nil {
			WriteError(w, r, rt.deps.Logger, refusal)
			return
		}
		machineID = &id
	}

	displayCode, normalizedCode, err := generateInstallationCode()
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("generate installation code: %w", err))
		return
	}
	sum := sha256.Sum256([]byte(normalizedCode))
	codeHash := hex.EncodeToString(sum[:])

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
	unixCmd := fmt.Sprintf("curl -fsS %s/api/v3/installer | sh -s -- %s", base, displayCode)
	winCmd := fmt.Sprintf("& ([scriptblock]::Create((irm %s/api/v3/installer?os=windows))) %s", base, displayCode)
	resp := map[string]any{
		"code":       displayCode,
		"expires_at": expiresAt.Format(time.RFC3339Nano),
		"expires_in": 600,
		"commands": map[string]string{
			"unix":    unixCmd,
			"windows": winCmd,
		},
	}
	if mName := strings.TrimSpace(body.Machine); mName != "" {
		resp["machine"] = mName
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusCreated, resp)
}

// ownedActiveMachine is ownedMachine without the retired ones.
func (rt *Router) ownedActiveMachine(ctx context.Context, actor domain.Actor, id int64) (domain.Machine, error) {
	m, err := rt.ownedMachine(ctx, actor, id)
	if err == nil && m.RetiredAt != nil {
		return domain.Machine{}, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Choose one of your active machines.")
	}
	return m, err
}

// ownedMachineFromPath reads the {id} of the route and returns that machine.
func (rt *Router) ownedMachineFromPath(r *http.Request, actor domain.Actor) (domain.Machine, error) {
	id, err := parsePositiveID(r.PathValue("id"), "id")
	if err != nil {
		return domain.Machine{}, err
	}
	return rt.ownedMachine(r.Context(), actor, id)
}

// ownedMachine returns the machine of this id when the actor owns it.
func (rt *Router) ownedMachine(ctx context.Context, actor domain.Actor, id int64) (domain.Machine, error) {
	var m domain.Machine
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT id, owner_user_id, name, is_operator, retired_at
		FROM machines
		WHERE id = $1 AND owner_user_id = $2
	`, id, actor.UserID).Scan(&m.ID, &m.OwnerUserID, &m.Name, &m.IsOperator, &m.RetiredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Machine{}, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Choose one of your own machines.")
	}
	if err != nil {
		return domain.Machine{}, fmt.Errorf("lookup machine %d: %w", id, err)
	}
	return m, nil
}

func (rt *Router) handleAdminRevokeMachine(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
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
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "Revoked by operator"
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	m, err := rt.ownedMachineFromPath(r, actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machineID, name := m.ID, m.Name
	now := rt.deps.Clock.Now().UTC()
	revokedBy := actor.UserLogin
	if revokedBy == "" {
		revokedBy = "operator"
	}
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin revoke machine %q: %w", name, err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if _, err := tx.Exec(r.Context(), `
		UPDATE machine_tokens
		SET revoked_at = $1, revoked_by = $2, revoked_reason = $3
		WHERE machine_id = $4 AND revoked_at IS NULL
	`, now, revokedBy, reason, machineID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke machine %q: %w", name, err))
		return
	}
	sessTag, err := tx.Exec(r.Context(), `
		UPDATE sessions
		SET ended_at = $1, end_reason = 'token_revoked'
		WHERE ended_at IS NULL
		  AND agent_id IN (SELECT id FROM agents WHERE machine_id = $2)
	`, now, machineID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("end sessions on revoke machine %q: %w", name, err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit revoke machine %q: %w", name, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"machine":        name,
		"revoked_at":     now.Format(time.RFC3339Nano),
		"sessions_ended": sessTag.RowsAffected(),
	})
}

// closeMachine locks a machine that leaves and ends what still awaits it.
func closeMachine(ctx context.Context, tx pgx.Tx, machineID int64, now time.Time) error {
	if _, err := machinereturn.Lock(ctx, tx, machineID); err != nil {
		return err
	}
	return machinereturn.ClosePending(ctx, tx, machineID, now)
}

func (rt *Router) handleAdminWithdrawMachine(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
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
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "Withdrawn by operator"
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	m, err := rt.ownedMachineFromPath(r, actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machineID, name := m.ID, m.Name
	if m.IsOperator {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeInvalidField, "Operator machine cannot be withdrawn.", "Choose a non-operator machine."))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	revokedBy := actor.UserLogin
	if revokedBy == "" {
		revokedBy = "operator"
	}
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin withdraw machine %q: %w", name, err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if err := closeMachine(r.Context(), tx, machineID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE machine_tokens SET revoked_at = $1, revoked_by = $2, revoked_reason = $3
		WHERE machine_id = $4 AND revoked_at IS NULL
	`, now, revokedBy, reason, machineID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke tokens on withdraw machine %q: %w", name, err))
		return
	}
	sessTag, err := tx.Exec(r.Context(), `
		UPDATE sessions
		SET ended_at = $1, end_reason = 'token_revoked'
		WHERE ended_at IS NULL
		  AND agent_id IN (SELECT id FROM agents WHERE machine_id = $2)
	`, now, machineID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("end sessions on withdraw machine %q: %w", name, err))
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE machines SET retired_at = $1 WHERE id = $2`, now, machineID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("withdraw machine %q: %w", name, err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit withdraw machine %q: %w", name, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"machine":        name,
		"retired_at":     now.Format(time.RFC3339Nano),
		"sessions_ended": sessTag.RowsAffected(),
	})
}

func (rt *Router) handleAdminMergeMachine(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		IntoID int64  `json:"into_id"`
		Reason string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	src, err := rt.ownedMachineFromPath(r, actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.IntoID <= 0 || body.IntoID == src.ID {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "A distinct target machine is required in 'into_id'.", "Specify the id of an active target machine."))
		return
	}
	if src.IsOperator {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeOperatorNotRemovable, "Operator machine cannot be merged.", "Choose a non-operator source machine."))
		return
	}
	dst, err := rt.ownedActiveMachine(r.Context(), actor, body.IntoID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if dst.IsOperator {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeOperatorNotRemovable, "A machine cannot be merged into the administration entry.", "Choose another target machine."))
		return
	}
	srcID, dstID, name, into := src.ID, dst.ID, src.Name, dst.Name
	now := rt.deps.Clock.Now().UTC()
	revokedBy := actor.UserLogin
	if revokedBy == "" {
		revokedBy = "operator"
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = fmt.Sprintf("Merged into %s", into)
	}
	reason = domain.TruncateRunes(reason, 300)
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin merge machine %q into %q: %w", name, into, err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if err := closeMachine(r.Context(), tx, srcID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE machine_tokens
		SET revoked_at = $1, revoked_by = $2, revoked_reason = $3
		WHERE machine_id = $4 AND revoked_at IS NULL
	`, now, revokedBy, reason, srcID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke tokens on merge machine %q: %w", name, err))
		return
	}
	sessTag, err := tx.Exec(r.Context(), `
		UPDATE sessions
		SET ended_at = $1, end_reason = 'token_revoked'
		WHERE ended_at IS NULL
		  AND agent_id IN (SELECT id FROM agents WHERE machine_id = $2)
	`, now, srcID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("end sessions on merge machine %q: %w", name, err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE machines
		SET merged_into_machine_id = $1, retired_at = COALESCE(retired_at, $2)
		WHERE id = $3
	`, dstID, now, srcID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("merge machine %q into %q: %w", name, into, err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit merge machine %q into %q: %w", name, into, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"machine":        name,
		"merged_into":    into,
		"sessions_ended": sessTag.RowsAffected(),
	})
}

func (rt *Router) handleUISetMachineChoice(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		MachineID     int64  `json:"machine_id"`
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
	resolveToolAccountKey := kind == "tool_account" && key == "" && body.ToolAccountID != nil
	validKinds := map[string]bool{
		"tool": true, "root": true, "tool_account": true,
		"repository": true, "trusted_root": true, "repository_zdr": true,
	}
	if !validKinds[kind] || (state != "confirmed" && state != "excluded") || (key == "" && !resolveToolAccountKey) {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid machine choice parameters.", "Provide valid machine_id, kind, key, and state ('confirmed' or 'excluded')."))
		return
	}
	if kind == "repository" || kind == "repository_zdr" || kind == "root" || kind == "trusted_root" {
		canon := domain.CanonicalRepoPathKey(key)
		if canon == "" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Invalid path key for machine choice.",
				"Provide an absolute non-root path without relative segments.",
				apiv3.FieldProblem{Name: "key", Problem: "must be an absolute canonical path"},
			))
			return
		}
		key = canon
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	m, err := rt.ownedActiveMachine(r.Context(), actor, body.MachineID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machineID := m.ID
	if resolveToolAccountKey {
		err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT key FROM tool_accounts WHERE id = $1 AND owner_user_id = $2
		`, *body.ToolAccountID, actor.UserID).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Tool account was not found.", "Verify the tool_account_id."))
			return
		}
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("load tool account key for machine choice: %w", err))
			return
		}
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
	if rt.deps.Orchestration != nil {
		rt.deps.Orchestration.NotifyMachineConfigChanged(r.Context(), machineID)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machine":    m.Name,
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
		MachineID int64  `json:"machine_id"`
		Key       string `json:"key"`
		Ignored   *bool  `json:"ignored"`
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
	// A path is stored under its canonical key (domain.RepoPathKey); a bare
	// folder name stays as given.
	if ck := domain.CanonicalRepoPathKey(key); ck != "" {
		key = ck
	}
	ignored := true
	if body.Ignored != nil {
		ignored = *body.Ignored
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	m, err := rt.ownedActiveMachine(r.Context(), actor, body.MachineID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machineID := m.ID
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
		// Remove every spelling of the same folder (rows written before keys
		// were canonical, e.g. `C:/Users/x` next to `c:\users\x`).
		err = rt.deleteIgnoredRepositorySpellings(r.Context(), machineID, key)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update ignored repository: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"machine": m.Name, "key": key, "ignored": ignored})
}

func (rt *Router) deleteIgnoredRepositorySpellings(ctx context.Context, machineID int64, key string) error {
	rows, err := rt.deps.DB.Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1`, machineID)
	if err != nil {
		return err
	}
	var victims []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil && (k == key || domain.SameRepoPath(k, key)) {
			victims = append(victims, k)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(victims) == 0 {
		return nil
	}
	_, err = rt.deps.DB.Exec(ctx, `DELETE FROM ignored_repositories WHERE machine_id = $1 AND key = ANY($2::text[])`, machineID, victims)
	return err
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
		To            int64 `json:"to"`
		TargetID      int64 `json:"target_id"`
		ToolAccountID int64 `json:"tool_account_id"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	targetID := body.To
	if targetID <= 0 {
		targetID = body.TargetID
	}
	if targetID <= 0 {
		targetID = body.ToolAccountID
	}
	if targetID <= 0 || targetID == accountID {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "A distinct target account ID is required in 'to'.", "Provide a valid target account ID."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var srcKey, srcProvider string
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT key, provider FROM tool_accounts WHERE id = $1 AND owner_user_id = $2`, accountID, actor.UserID).Scan(&srcKey, &srcProvider); err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Source tool account not found.", "Verify account_id."))
		return
	}
	var dstProvider string
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT provider FROM tool_accounts WHERE id = $1 AND owner_user_id = $2`, targetID, actor.UserID).Scan(&dstProvider); err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Target tool account not found.", "Verify 'to'."))
		return
	}
	if srcProvider != dstProvider {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Cannot attach accounts from different providers.", "Choose a target account with the same provider."))
		return
	}
	machineName := "ui"
	var instMach string
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT m.name
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE i.tool_account_id = $1 AND m.owner_user_id = $2
		ORDER BY i.id ASC
		LIMIT 1
	`, accountID, actor.UserID).Scan(&instMach); err == nil && strings.TrimSpace(instMach) != "" {
		machineName = strings.TrimSpace(instMach)
	}
	by := actor.UserLogin
	if by == "" {
		by = "operator"
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO tool_account_aliases (owner_user_id, key, tool_account_id, machine, set_at, set_by_user)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (owner_user_id, key) DO UPDATE SET tool_account_id = EXCLUDED.tool_account_id, machine = EXCLUDED.machine, set_at = EXCLUDED.set_at, set_by_user = EXCLUDED.set_by_user
	`, actor.UserID, srcKey, targetID, machineName, rt.deps.Clock.Now().UTC(), by)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("attach tool account: %w", err))
		return
	}
	_, _ = rt.deps.DB.Exec(r.Context(), `UPDATE installations SET tool_account_id = $1 WHERE tool_account_id = $2`, targetID, accountID)
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"attached":        true,
		"machine":         machineName,
		"tool_account_id": targetID,
		"account_id":      accountID,
		"attached_to":     targetID,
	})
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

func (rt *Router) handleUISetToolAccountAutoPick(w http.ResponseWriter, r *http.Request) {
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
		AutoPick *bool `json:"auto_pick"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.AutoPick == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "auto_pick boolean is required.", "Send {\"auto_pick\": true} or {\"auto_pick\": false}."))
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
	if *body.AutoPick {
		state = "confirmed"
	}
	by := actor.UserLogin
	if by == "" {
		by = "operator"
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by)
		VALUES ($1, 'auto_pick', $2, $3, $4)
		ON CONFLICT (tool_account_id, kind)
		DO UPDATE SET state = EXCLUDED.state, decided_at = EXCLUDED.decided_at, decided_by = EXCLUDED.decided_by
	`, accountID, state, rt.deps.Clock.Now().UTC(), by)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("set tool account auto_pick: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"account_id": accountID, "auto_pick": *body.AutoPick})
}

func (rt *Router) handleUISetToolAccountPreferredTool(w http.ResponseWriter, r *http.Request) {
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
		PreferredTool string `json:"preferred_tool"`
		Tool          string `json:"tool"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rawTool := strings.TrimSpace(body.PreferredTool)
	if rawTool == "" {
		rawTool = strings.TrimSpace(body.Tool)
	}
	normTool := domain.NormalizeToolAlias(rawTool)
	if normTool != "" && len(normTool) > 40 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "preferred_tool must be at most 40 characters.", "Provide a valid tool name."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var candidate domain.ToolAccount
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT id, owner_user_id, provider, label, type, key
		FROM tool_accounts
		WHERE id = $1 AND owner_user_id = $2
	`, accountID, actor.UserID).Scan(&candidate.ID, &candidate.OwnerUserID, &candidate.Provider, &candidate.Label, &candidate.Type, &candidate.Key)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id."))
		return
	}
	if normTool != "" && !domain.SupportsParallelAccounts(normTool) {
		rows, qErr := rt.deps.DB.Query(r.Context(), `
			SELECT DISTINCT ta.id, ta.provider, ta.label, ta.key
			FROM tool_accounts ta
			WHERE ta.owner_user_id = $1
			  AND ta.id <> $2
			  AND (
			    lower(COALESCE(ta.preferred_tool, '')) = lower($3)
			    OR EXISTS (
			      SELECT 1
			      FROM installation_accounts ia
			      JOIN installations i ON i.id = ia.installation_id
			      JOIN machines m ON m.id = i.machine_id
			      WHERE ia.tool_account_id = ta.id
			        AND m.owner_user_id = $1
			        AND m.retired_at IS NULL
			        AND lower(i.tool) = lower($3)
			    )
			    OR EXISTS (
			      SELECT 1
			      FROM installations i
			      JOIN machines m ON m.id = i.machine_id
			      WHERE i.tool_account_id = ta.id
			        AND m.owner_user_id = $1
			        AND m.retired_at IS NULL
			        AND lower(i.tool) = lower($3)
			    )
			  )
			ORDER BY ta.id ASC
		`, actor.UserID, accountID, normTool)
		if qErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check parallel accounts for tool %q: %w", normTool, qErr))
			return
		}
		var existing []domain.ToolAccount
		for rows.Next() {
			var acc domain.ToolAccount
			if rows.Scan(&acc.ID, &acc.Provider, &acc.Label, &acc.Key) == nil {
				existing = append(existing, acc)
			}
		}
		rows.Close()
		if ref := domain.CheckParallelAccountAssignment(normTool, existing, candidate); ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
	}
	var prefParam any
	if normTool != "" {
		prefParam = normTool
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		UPDATE tool_accounts
		SET preferred_tool = $1
		WHERE id = $2 AND owner_user_id = $3
	`, prefParam, accountID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("set tool account preferred_tool: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"account_id":     accountID,
		"preferred_tool": nullableString(normTool),
	})
}

func (rt *Router) handleUISetToolAccountBillingTier(w http.ResponseWriter, r *http.Request) {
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
	var raw map[string]json.RawMessage
	if err := DecodeJSON(w, r, &raw, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rawVal, hasKey := raw["billing_tier_override"]
	if !hasKey {
		rawVal, hasKey = raw["billing_tier"]
	}
	if !hasKey {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"billing_tier_override is required.",
			"Send {\"billing_tier_override\": \"free\"}, {\"billing_tier_override\": \"paid\"}, or {\"billing_tier_override\": null}.",
		))
		return
	}
	var nextOverride domain.BillingTier
	trimmedRaw := strings.TrimSpace(string(rawVal))
	if trimmedRaw != "null" {
		var s string
		if err := json.Unmarshal(rawVal, &s); err != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"billing_tier_override must be \"free\", \"paid\", or null.",
				"Send {\"billing_tier_override\": \"free\"}, {\"billing_tier_override\": \"paid\"}, or {\"billing_tier_override\": null}.",
			))
			return
		}
		nextOverride = domain.BillingTier(strings.ToLower(strings.TrimSpace(s)))
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin billing_tier_override tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		provider, label, accType, detectedRaw string
		prevOverride                          *string
	)
	err = tx.QueryRow(r.Context(), `
		SELECT provider, label, type, billing_tier, billing_tier_override
		FROM tool_accounts
		WHERE id = $1 AND owner_user_id = $2
	`, accountID, actor.UserID).Scan(&provider, &label, &accType, &detectedRaw, &prevOverride)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load tool account for billing_tier_override: %w", err))
		return
	}

	if ref := domain.CheckBillingTierOverride(domain.BillingTier(detectedRaw), accType, nextOverride); ref != nil {
		WriteError(w, r, rt.deps.Logger, ref)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	var (
		overrideParam   any
		overrideAtParam any
		overrideAtPtr   *time.Time
	)
	if nextOverride != "" {
		overrideParam = string(nextOverride)
		overrideAtParam = now
		overrideAtPtr = &now
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE tool_accounts
		SET billing_tier_override = $1,
		    billing_tier_override_at = $2
		WHERE id = $3 AND owner_user_id = $4
	`, overrideParam, overrideAtParam, accountID, actor.UserID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update tool account billing_tier_override: %w", err))
		return
	}

	detected := domain.NormalizeBillingTier(domain.BillingTier(detectedRaw), accType)
	effective := domain.EffectiveBillingTier(detected, nextOverride)
	var prevVal any
	if prevOverride != nil && strings.TrimSpace(*prevOverride) != "" {
		prevVal = *prevOverride
	}
	actorID := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &actorID, "tool_account.billing_tier_override", "tool_account", &accountID, map[string]any{
		"provider":       provider,
		"label":          label,
		"detected_tier":  string(detected),
		"previous":       prevVal,
		"override":       nullableString(string(nextOverride)),
		"effective_tier": string(effective),
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit tool account billing_tier_override: %w", err))
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit billing_tier_override tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"account_id":               accountID,
		"billing_tier":             string(effective),
		"detected_billing_tier":    string(detected),
		"billing_tier_override":    nullableString(string(nextOverride)),
		"effective_billing_tier":   string(effective),
		"billing_tier_override_at": nullableTime(overrideAtPtr),
	})
}

// handleUISetToolAccountSuspended suspends or resumes the subscription of an account's
// provider. Suspension holds per provider (installations are linked to their provider's
// account without an account key), so the choice is written on every account of the
// owner for that provider. A suspended provider is never chosen, neither by arbitration
// nor by an explicit tool or model, and its open sessions move elsewhere as messages
// reach them. Suspending again a provider already suspended changes nothing: a
// suspension made before sessions were switched keeps leaving them alone. No end date.
func (rt *Router) handleUISetToolAccountSuspended(w http.ResponseWriter, r *http.Request) {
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
		Suspended *bool `json:"suspended"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.Suspended == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "suspended boolean is required.", "Send {\"suspended\": true} or {\"suspended\": false}."))
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var provider string
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT provider FROM tool_accounts WHERE id = $1 AND owner_user_id = $2`, accountID, actor.UserID).Scan(&provider); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup tool account: %w", err))
		return
	}
	state := "excluded"
	if *body.Suspended {
		state = "confirmed"
	}
	by := actor.UserLogin
	if by == "" {
		by = "operator"
	}
	_, err = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by, switches_sessions)
		SELECT ta.id, 'suspended', $3::text, $4, $5,
		       $3::text = 'confirmed' AND NOT EXISTS (
		           SELECT 1
		           FROM tool_account_choices old
		           JOIN tool_accounts oa ON oa.id = old.tool_account_id
		           WHERE oa.owner_user_id = $1 AND lower(oa.provider) = lower($2)
		             AND old.kind = 'suspended' AND old.state = 'confirmed'
		             AND NOT old.switches_sessions
		       )
		FROM tool_accounts ta
		WHERE ta.owner_user_id = $1 AND lower(ta.provider) = lower($2)
		ON CONFLICT (tool_account_id, kind)
		DO UPDATE SET state = EXCLUDED.state, decided_at = EXCLUDED.decided_at, decided_by = EXCLUDED.decided_by,
		              switches_sessions = EXCLUDED.switches_sessions
		WHERE tool_account_choices.state <> EXCLUDED.state
	`, actor.UserID, provider, state, rt.deps.Clock.Now().UTC(), by)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("set provider suspended: %w", err))
		return
	}
	rt.wakeOwnerDeliveries(r.Context(), actor.UserID)
	WriteJSON(w, http.StatusOK, map[string]any{"account_id": accountID, "provider": provider, "suspended": *body.Suspended})
}

// wakeOwnerDeliveries makes the owner's machines read their deliveries again, so that
// messages held for a suspended subscription go out as soon as it is resumed.
func (rt *Router) wakeOwnerDeliveries(ctx context.Context, ownerUserID int64) {
	if rt.deps.EventBus == nil {
		return
	}
	rows, err := rt.deps.DB.Query(ctx, `SELECT id FROM machines WHERE owner_user_id = $1 AND retired_at IS NULL`, ownerUserID)
	if err != nil {
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return
	}
	for _, id := range ids {
		ch := fmt.Sprintf("machine_%d", id)
		_ = rt.deps.EventBus.Publish(ctx, ch, ports.Event{
			Channel:    ch,
			Type:       "delivery.resumed",
			Payload:    json.RawMessage(`{}`),
			OccurredAt: rt.deps.Clock.Now().UTC(),
		})
	}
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
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT pr.id, pr.request_id, pr.session_id, pr.kind, COALESCE(pr.tool, ''),
			       pr.input, pr.input_truncated, COALESCE(pr.input_sha256, ''),
			       pr.options, pr.state, pr.since, pr.expires_on, pr.created_at,
			       s.code, s.role, a.name || '@' || m.name, COALESCE(a.agent_type, ''),
			       COALESCE(a.repo, ''), m.name
			FROM permission_requests pr
			JOIN sessions s ON s.id = pr.session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE m.owner_user_id = $2
			  AND pr.state = 'open'
			  AND pr.decided_at IS NULL
			  AND s.ended_at IS NULL
			  AND (pr.expires_on IS NULL OR pr.expires_on > $3)
			  AND EXISTS (
			      SELECT 1
			      FROM thread_participants tp
			      WHERE tp.thread_id = $1
			        AND (tp.session_id = s.id OR (tp.agent_id = a.id AND tp.session_id IS NULL))
			  )
			ORDER BY COALESCE(pr.since, pr.created_at) ASC, pr.id ASC
		`, threadID, actor.UserID, rt.deps.Clock.Now().UTC())
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list thread permissions: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var row uiPermissionRow
			if err := rows.Scan(
				&row.ID, &row.RequestID, &row.SessionID, &row.Kind, &row.Tool,
				&row.InputRaw, &row.InputTruncated, &row.InputSHA256,
				&row.OptionsRaw, &row.State, &row.Since, &row.ExpiresOn, &row.CreatedAt,
				&row.SessionCode, &row.SessionRole, &row.Handle, &row.AgentType,
				&row.Repo, &row.Machine,
			); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan permission request: %w", err))
				return
			}
			items = append(items, buildUIPermissionCard(row))
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate permission requests: %w", err))
			return
		}
	}
	// Priority per session: open request > wait card > raw activity.
	now := rt.deps.Clock.Now().UTC()
	inThread := rt.threadSessionSet(r.Context(), threadID)
	var waitCards, activityCards []map[string]any
	for _, c := range rt.loadOpenPermissionWaitCards(r.Context(), actor.UserID) {
		waitCards = append(waitCards, buildPermissionWaitCard(c, "action"))
	}
	for _, c := range rt.loadThreadActivityPermissionWaits(r.Context(), actor.UserID, threadID, now) {
		activityCards = append(activityCards, buildPermissionWaitCard(c, "activity"))
	}
	items = mergeThreadPermissionWaits(items, waitCards, activityCards, inThread)
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id": threadID,
		"items":     items,
	})
}

// threadSessionSet returns the IDs of the open sessions participating in the thread.
func (rt *Router) threadSessionSet(ctx context.Context, threadID int64) map[int64]struct{} {
	out := map[int64]struct{}{}
	if rt.deps.DB == nil {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT s.id FROM sessions s
		WHERE s.ended_at IS NULL
		  AND EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.thread_id = $1 AND tp.agent_id = s.agent_id
		        AND (tp.session_id IS NULL OR tp.session_id = s.id)
		  )
	`, threadID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out[id] = struct{}{}
		}
	}
	return out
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

// parseReconnectCard parses the reconnect "card" field, accepting either an
// integer card ID or a composite "<machine_id>:<tool>" string emitted by For You.
func parseReconnectCard(raw json.RawMessage) (cardID int64, machineID *int64, tool string, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, nil, "", nil
	}
	var num int64
	if err := json.Unmarshal(raw, &num); err == nil {
		if num < 0 {
			return 0, nil, "", domain.InvalidInput(apiv3.CodeInvalidField, "Field 'card' must be a non-negative integer or '<machine_id>:<tool>'.", "Provide a valid disconnection card identifier.")
		}
		return num, nil, "", nil
	}
	var str string
	if err := json.Unmarshal(raw, &str); err != nil {
		return 0, nil, "", domain.InvalidInput(apiv3.CodeInvalidField, "Field 'card' must be an integer or '<machine_id>:<tool>' string.", "Provide a valid disconnection card identifier.")
	}
	str = strings.TrimSpace(str)
	if str == "" {
		return 0, nil, "", nil
	}
	if idx := strings.IndexByte(str, ':'); idx >= 0 {
		machPart := strings.TrimSpace(str[:idx])
		toolPart := strings.TrimSpace(str[idx+1:])
		mid, parseErr := strconv.ParseInt(machPart, 10, 64)
		if parseErr != nil || mid <= 0 || toolPart == "" {
			return 0, nil, "", domain.InvalidInput(apiv3.CodeInvalidField, "Field 'card' must match '<machine_id>:<tool>'.", "Provide a valid disconnection card identifier.")
		}
		return 0, &mid, toolPart, nil
	}
	if parsed, parseErr := strconv.ParseInt(str, 10, 64); parseErr == nil && parsed >= 0 {
		return parsed, nil, "", nil
	}
	return 0, nil, "", domain.InvalidInput(apiv3.CodeInvalidField, "Field 'card' must be an integer or '<machine_id>:<tool>' string.", "Provide a valid disconnection card identifier.")
}

func (rt *Router) handleUIStartReconnect(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Card      json.RawMessage `json:"card"`
		MachineID *int64          `json:"machine_id"`
		Tool      string          `json:"tool"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	cardID, cardMachID, cardTool, err := parseReconnectCard(body.Card)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machineID := body.MachineID
	if machineID == nil && cardMachID != nil {
		machineID = cardMachID
	}
	tool := strings.TrimSpace(body.Tool)
	if tool == "" && cardTool != "" {
		tool = cardTool
	}
	if err := rt.ensureReconnectTable(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if machineID != nil {
		var owned bool
		if qErr := rt.deps.DB.QueryRow(r.Context(), `
			SELECT EXISTS(
				SELECT 1 FROM machines
				WHERE id = $1 AND owner_user_id = $2 AND retired_at IS NULL
			)
		`, *machineID, actor.UserID).Scan(&owned); qErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("verify machine ownership: %w", qErr))
			return
		}
		if !owned {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Verify the machine identifier."))
			return
		}
	}
	var rnd [12]byte
	_, _ = rand.Read(rnd[:])
	streamID := "rc-" + hex.EncodeToString(rnd[:])
	now := rt.deps.Clock.Now().UTC()
	expiresAt := now.Add(15 * time.Minute)

	_, err = rt.deps.DB.Exec(r.Context(), `
		INSERT INTO reconnect_streams (id, owner_user_id, machine_id, card_id, tool, step, created_at, updated_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, 'request', $6, $6, $7)
	`, streamID, actor.UserID, machineID, cardID, tool, now, expiresAt)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("start reconnect stream: %w", err))
		return
	}
	if machineID != nil && rt.deps.Orchestration != nil {
		rt.deps.Orchestration.PublishReconnectWake(r.Context(), *machineID, "reconnect.requested", streamID, "request", tool)
	}
	expStr := expiresAt.Format(time.RFC3339Nano)
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            streamID,
		"tool":          tool,
		"step":          "request",
		"url":           nil,
		"user_code":     nil,
		"awaiting_code": false,
		"message":       nil,
		"expires_at":    expStr,
		"expires_on":    expStr,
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
	if err := rt.ensureReconnectTable(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Orchestration == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("orchestration service is unavailable"))
		return
	}
	updated, err := rt.deps.Orchestration.PasteReconnectCode(r.Context(), actor, streamID, body.Code)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            updated.ID,
		"tool":          updated.Tool,
		"step":          updated.Step,
		"url":           nullableString(updated.URL),
		"user_code":     nullableString(updated.UserCode),
		"awaiting_code": updated.AwaitingCode,
		"message":       nullableString(updated.Message),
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
	if rt.deps.Orchestration == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("orchestration service is unavailable"))
		return
	}
	updated, err := rt.deps.Orchestration.CancelReconnectStream(r.Context(), actor, streamID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            updated.ID,
		"tool":          updated.Tool,
		"step":          updated.Step,
		"awaiting_code": updated.AwaitingCode,
		"message":       nullableString(updated.Message),
	})
}

func (rt *Router) handleUIRequestCompact(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sessionID, err := strconv.ParseInt(r.PathValue("session_id"), 10, 64)
	if err != nil || sessionID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid session_id.", "Pass a numeric session ID."))
		return
	}
	var body struct {
		ThreadID *int64 `json:"thread_id"`
		Reason   string `json:"reason"`
	}
	if r.Body != nil {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	ctx := r.Context()

	var (
		code        string
		role        *string
		agentName   string
		machineID   int64
		ownerUserID int64
		endedAt     *time.Time
		ctxUsed     *int
		ctxMax      *int
	)
	err = rt.deps.DB.QueryRow(ctx, `
		SELECT s.code, s.role, a.name, m.id, COALESCE(m.owner_user_id, 0), s.ended_at,
		       sm.context_used, sm.context_max
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE s.id = $1
	`, sessionID).Scan(&code, &role, &agentName, &machineID, &ownerUserID, &endedAt, &ctxUsed, &ctxMax)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeUnknownSession, fmt.Sprintf("Unknown session %d.", sessionID), "Verify the session identifier."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load session for compact %d: %w", sessionID, err))
		return
	}
	if !actor.CanAdmin() && ownerUserID > 0 && ownerUserID != actor.UserID {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeUnknownSession, fmt.Sprintf("Unknown session %d.", sessionID), "Verify the session identifier."))
		return
	}
	if endedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeSessionEnded, fmt.Sprintf("Session %d has already ended.", sessionID), "Only open sessions can be compacted."))
		return
	}

	// Idempotent: if an open compaction request already exists for this session, return it.
	var (
		existingID     int64
		existingType   string
		existingState  string
		existingReqAt  time.Time
		existingParams []byte
	)
	err = rt.deps.DB.QueryRow(ctx, `
		SELECT id, type, state, requested_at, parameters
		FROM actions
		WHERE target_session_id = $1
		  AND type IN ('agora/session.compact', 'compact', 'compacter')
		  AND state IN ('requested', 'in_progress')
		ORDER BY id DESC
		LIMIT 1
	`, sessionID).Scan(&existingID, &existingType, &existingState, &existingReqAt, &existingParams)
	if err == nil {
		var p map[string]any
		_ = json.Unmarshal(existingParams, &p)
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":           existingID,
			"type":         existingType,
			"state":        existingState,
			"session_id":   sessionID,
			"lane":         p["lane"],
			"reason":       p["reason"],
			"human_line":   p["human_line"],
			"percentage":   p["percentage"],
			"requested_at": existingReqAt.UTC().Format(time.RFC3339Nano),
			"finished_at":  nil,
			"result":       nil,
		})
		return
	}

	nameVal := code
	if role != nil && strings.TrimSpace(*role) != "" {
		nameVal = strings.TrimSpace(*role)
	} else if nameVal == "" {
		nameVal = agentName
	}
	var pct any
	humanLine := fmt.Sprintf("Compaction requested for session %s: type /compact in the session.", nameVal)
	if ctxUsed != nil && ctxMax != nil && *ctxMax > 0 {
		p := (*ctxUsed * 100) / *ctxMax
		pct = p
		humanLine = fmt.Sprintf("Session %s is approaching %d%% of its context: type /compact in the session.", nameVal, p)
	}
	reasonVal := strings.TrimSpace(body.Reason)
	if reasonVal == "" {
		reasonVal = "manual compaction requested"
	}
	params := map[string]any{
		"lane":       "human",
		"reason":     reasonVal,
		"human_line": humanLine,
		"percentage": pct,
	}
	paramsJSON, _ := json.Marshal(params)
	now := rt.deps.Clock.Now().UTC()
	reqHandle := actor.Handle()
	if reqHandle == "" {
		reqHandle = "operator"
	}

	var actID int64
	err = rt.deps.DB.QueryRow(ctx, `
		INSERT INTO actions (
			type, state, target_session_id, origin_thread_id,
			requester_handle, requester_kind, depth, parameters, requested_at
		)
		VALUES ($1, 'requested', $2, $3, $4, 'operator', 1, $5::jsonb, $6)
		RETURNING id
	`, domain.ActionTypeSessionCompact, sessionID, body.ThreadID, reqHandle, paramsJSON, now).Scan(&actID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("create compaction action for session %d: %w", sessionID, err))
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":           actID,
		"type":         domain.ActionTypeSessionCompact,
		"state":        "requested",
		"session_id":   sessionID,
		"lane":         "human",
		"reason":       reasonVal,
		"human_line":   humanLine,
		"percentage":   pct,
		"requested_at": now.Format(time.RFC3339Nano),
		"finished_at":  nil,
		"result":       nil,
	})
}

func httpStatusFromErr(err error) int {
	var ref *domain.Refusal
	if errors.As(err, &ref) && ref.Status > 0 {
		return ref.Status
	}
	return http.StatusInternalServerError
}
