package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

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
	rt.mux.HandleFunc("POST /api/v3/ui/remind", rt.handleUIRemindQuestion)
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

func (rt *Router) publishUIEvent(ctx context.Context, eventType string, threadID int64, payload any) {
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

	rt.publishThreadParticipantChannels(ctx, threadID, publishOnce)
}

// publishThreadParticipantChannels routes UI updates to the machines and human
// users participating in the thread, so their connectors wake up on the event.
func (rt *Router) publishThreadParticipantChannels(ctx context.Context, threadID int64, publishOnce func(string)) {
	if rt.deps.DB == nil {
		return
	}
	rows, qErr := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT a.machine_id, a.user_id
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		WHERE tp.thread_id = $1
	`, threadID)
	if qErr != nil {
		return
	}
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
	rt.publishUIEvent(r.Context(), "message.created", t.ID, uiMessageCreatedEvent{ThreadID: t.ID, MessageID: msgID})
	rt.wakeHibernatedThread(r.Context(), t.ID)
	authorLogin := strings.Split(humanHandle, "@")[0]
	authorDisplay := authorLogin
	if actor.UserID > 0 {
		var dn string
		if qErr := rt.deps.DB.QueryRow(r.Context(), `SELECT COALESCE(NULLIF(display_name, ''), login) FROM users WHERE id = $1`, actor.UserID).Scan(&dn); qErr == nil && strings.TrimSpace(dn) != "" {
			authorDisplay = dn
		}
	}
	resp := uiPostMessageResponse{
		Message: uiPostedMessage{
			ID:       msgID,
			ThreadID: t.ID,
			Kind:     "message",
			Author: uiPostedMessageAuthor{
				Handle:      authorLogin + "@agora",
				Name:        authorDisplay,
				DisplayName: authorDisplay,
				Machine:     "interface-" + authorLogin,
				AgentType:   "human",
				Repo:        "aucun",
			},
			Content:    content,
			ReplyTo:    body.ReplyTo,
			ViewingDoc: body.ViewingDoc,
			CreatedAt:  now.Format(time.RFC3339Nano),
		},
	}
	if refs := rt.resolveTextRefs(r.Context(), actor, content); refs != nil {
		resp.Refs = refs
	}
	WriteJSON(w, http.StatusCreated, resp)
}

// --- 3. Launches, sessions, machines & subscriptions ---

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
	results := make([]uiTerminateBatchResult, 0, len(body.Sessions))
	doneCount := 0
	refusedCount := 0
	for _, sid := range body.Sessions {
		if rt.deps.Orchestration == nil {
			refusedCount++
			results = append(results, uiTerminateBatchResult{SessionID: sid, Status: 500, Code: "internal_error", Reason: "orchestration not configured"})
			continue
		}
		res, err := rt.deps.Orchestration.TerminateSession(r.Context(), actor, sid, body.Comment)
		if err != nil {
			refusedCount++
			results = append(results, uiTerminateBatchResult{SessionID: sid, Status: httpStatusFromErr(err), Reason: err.Error()})
			continue
		}
		doneCount++
		results = append(results, uiTerminateBatchResult{SessionID: sid, OK: true, State: res.State, ActionID: &res.ID})
	}
	WriteJSON(w, http.StatusOK, uiTerminateBatchResponse{Results: results, Done: doneCount, Refused: refusedCount})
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
	results := make([]uiHandoffBatchResult, 0, len(body.Sessions))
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
			results = append(results, uiHandoffBatchResult{SessionID: sid, Status: 500, Reason: "orchestration not configured"})
			continue
		}
		h, err := rt.deps.Orchestration.RequestHandoff(r.Context(), actor, sid, app.RequestHandoffInput{})
		if err != nil {
			refusedCount++
			results = append(results, uiHandoffBatchResult{SessionID: sid, Status: httpStatusFromErr(err), Reason: err.Error()})
			continue
		}
		doneCount++
		results = append(results, uiHandoffBatchResult{SessionID: sid, OK: true, HandoffID: &h.ID, State: h.State})
	}
	WriteJSON(w, http.StatusOK, uiHandoffBatchResponse{Results: results, Done: doneCount, Refused: refusedCount})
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
	WriteJSON(w, http.StatusOK, uiHandoffNoteResponse{
		ID:          handoffID,
		SessionID:   sessionID,
		State:       state,
		Body:        noteText,
		HandoffNote: noteText,
		DepositedAt: nilableTimeStr(depositedAt),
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
	WriteJSON(w, http.StatusOK, uiSetSessionRoleResponse{ID: sessionID, SessionID: sessionID, Code: code, Role: role})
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
	WriteJSON(w, http.StatusOK, uiSetSessionEffortResponse{ID: act.ID, ActionID: act.ID, State: act.State, SessionID: sessionID, Reasoning: reasoning})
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
		WriteJSON(w, http.StatusOK, uiCloseActionSeenResponse{ID: actionID, Type: actionType, State: domain.ActionStateRequested, Seen: true})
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
	WriteJSON(w, http.StatusOK, uiCloseActionResponse{ID: actionID, Type: actionType, State: st, FinishedAt: uiActionFinishedAt(now)})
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
	resp := uiInstallationCodeResponse{
		Code:      displayCode,
		ExpiresAt: expiresAt.Format(time.RFC3339Nano),
		ExpiresIn: 600,
		Commands: map[string]string{
			"unix":    unixCmd,
			"windows": winCmd,
		},
	}
	if mName := strings.TrimSpace(body.Machine); mName != "" {
		resp.Machine = mName
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusCreated, resp)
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

func httpStatusFromErr(err error) int {
	var ref *domain.Refusal
	if errors.As(err, &ref) && ref.Status > 0 {
		return ref.Status
	}
	return http.StatusInternalServerError
}
