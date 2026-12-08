package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) registerCLIParityO5Routes() {
	// Public condensed Markdown capability reference.
	rt.mux.HandleFunc("GET /api/v3/capabilities.md", rt.handleCapabilitiesMarkdown)

	// Thread join-requests, reject-join, and mandate routes (agent API + UI mirrors).
	for _, prefix := range []string{"/api/v3/threads", "/api/v3/ui/threads"} {
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/join-requests", rt.handleCreateJoinRequest)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/reject-join", rt.handleRejectJoinRequest)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/mandate", rt.handleTakeThreadMandate)
	}

	// Served welcome sheet read-back for sessions.
	rt.mux.HandleFunc("GET /api/v3/sessions/{session_id}/served-welcome", rt.handleGetServedWelcome)
}

func (rt *Router) handleCreateJoinRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 || actor.AgentID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only an authenticated session can submit a join request.",
			"Authenticate with X-Agora-Token and X-Agora-Session.",
		))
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
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" || len([]rune(reason)) > 200 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A join request reason between 1 and 200 characters is required.",
			"Provide a concise one-line 'reason' explaining why you want to join.",
			apiv3.FieldProblem{Name: "reason", Problem: "must be 1..200 characters"},
		))
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database pool not configured"))
		return
	}

	ctx := r.Context()
	var (
		tState         string
		tAccess        string
		tScope         string
		tOwnerID       *int64
		tTeamID        *int64
		tCreatedBy     int64
		tCreatedSessID *int64
	)
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT state, access, scope, owner_user_id, team_id, created_by, created_session
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&tState, &tAccess, &tScope, &tOwnerID, &tTeamID, &tCreatedBy, &tCreatedSessID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", threadID),
				"Verify the thread ID.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load thread %d for join request: %w", threadID, err))
		return
	}
	if tScope == "personal" && tOwnerID != nil && *tOwnerID != actor.UserID && !actor.CanAdmin() {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Thread %d was not found.", threadID),
			"Verify the thread ID.",
		))
		return
	}
	if tScope == "team" && !actor.CanAdmin() {
		var isMember bool
		if tTeamID != nil {
			_ = rt.deps.DB.QueryRow(ctx, `
				SELECT EXISTS(
					SELECT 1
					FROM team_members tm
					JOIN teams team ON team.id = tm.team_id
					LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					WHERE tm.team_id = $1
					  AND tm.user_id = $2
					  AND COALESCE(mb.role, 'member') <> 'guest'
				)
			`, *tTeamID, actor.UserID).Scan(&isMember)
		}
		if !isMember {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", threadID),
				"Verify the thread ID.",
			))
			return
		}
	}
	if tState != domain.ThreadStateOpen {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeThreadClosed,
			"Cannot request to join a closed or archived thread.",
			"Reopen the thread first if it should accept new participants.",
		))
		return
	}

	// Check if already a participant.
	var already bool
	_ = rt.deps.DB.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2
			  AND (session_id IS NULL OR session_id = $3)
		)
	`, threadID, actor.AgentID, actor.SessionID).Scan(&already)
	if already {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			"already_participant",
			"You are already a participant in this thread.",
			"Read or post directly without requesting to join.",
		))
		return
	}

	// Open threads do not require a join request.
	if normalizeAccessV3(tAccess) == "free" {
		WriteJSON(w, http.StatusCreated, map[string]any{
			"thread_id": threadID,
			"free":      true,
			"warned":    []string{},
		})
		return
	}

	now := rt.deps.Clock.Now().UTC()

	// Rate limit: at most one pending request per (session, thread) per hour.
	var recentCount int
	_ = rt.deps.DB.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM entry_requests
		WHERE thread_id = $1 AND session_id = $2 AND created_at > $3
	`, threadID, actor.SessionID, now.Add(-1*time.Hour)).Scan(&recentCount)
	if recentCount > 0 {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusTooManyRequests,
			"recent_request",
			"A join request for this thread was already sent within the last hour.",
			"Wait for the thread creator to respond before requesting again.",
		))
		return
	}

	var reqID int64
	if err := rt.deps.DB.QueryRow(ctx, `
		INSERT INTO entry_requests (thread_id, agent_id, session_id, reason, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, threadID, actor.AgentID, actor.SessionID, reason, now).Scan(&reqID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert entry_request: %w", err))
		return
	}

	// Resolve creator identity to notify them via breadcrumb or For You.
	var (
		creatorName    string
		creatorMachine string
		creatorType    string
	)
	_ = rt.deps.DB.QueryRow(ctx, `
		SELECT a.name, m.name, a.agent_type
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1
	`, tCreatedBy).Scan(&creatorName, &creatorMachine, &creatorType)

	channel := "breadcrumb"
	warned := []string{}
	if strings.EqualFold(creatorType, "human") {
		channel = "for_you"
		if creatorName != "" {
			warned = append(warned, creatorName)
		}
	} else {
		creatorHandle := creatorName
		if creatorName != "" && creatorMachine != "" {
			creatorHandle = creatorName + "@" + creatorMachine
		}
		if creatorHandle != "" {
			warned = append(warned, creatorHandle)
		}
		requesterLabel := actor.Handle()
		if requesterLabel == "" {
			requesterLabel = fmt.Sprintf("session#%d", actor.SessionID)
		}
		if actor.SessionCode != "" {
			requesterLabel += "#" + actor.SessionCode
		}
		line := domain.TruncateRunes(fmt.Sprintf("%s requests to join thread #%d (%s)", requesterLabel, threadID, reason), 200)
		var toSess *int64
		if tCreatedSessID != nil && *tCreatedSessID > 0 {
			var ended *time.Time
			if err := rt.deps.DB.QueryRow(ctx, `SELECT ended_at FROM sessions WHERE id = $1`, *tCreatedSessID).Scan(&ended); err == nil && ended == nil {
				toSess = tCreatedSessID
			}
		}
		_, _ = rt.deps.DB.Exec(ctx, `
			INSERT INTO breadcrumbs (to_agent, thread_id, kind, line, from_agent, created_at, to_session)
			VALUES ($1, $2, 'signal', $3, $4, $5, $6)
		`, tCreatedBy, threadID, line, actor.AgentID, now, toSess)
	}

	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":         reqID,
		"thread_id":  threadID,
		"free":       false,
		"channel":    channel,
		"warned":     warned,
		"reason":     reason,
		"created_at": now.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleRejectJoinRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.deps.Messaging.GetThread(r.Context(), actor, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Target string `json:"target"`
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database pool not configured"))
		return
	}

	ctx := r.Context()
	type pendingReq struct {
		id         int64
		agentID    int64
		sessionID  int64
		agentName  string
		machName   string
		sessCode   string
		sessRole   string
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT er.id, er.agent_id, er.session_id, a.name, m.name, s.code, COALESCE(s.role, '')
		FROM entry_requests er
		JOIN agents a ON a.id = er.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN sessions s ON s.id = er.session_id
		WHERE er.thread_id = $1
		ORDER BY er.created_at ASC, er.id ASC
	`, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list entry requests for thread %d: %w", threadID, err))
		return
	}
	var pending []pendingReq
	for rows.Next() {
		var pr pendingReq
		if rows.Scan(&pr.id, &pr.agentID, &pr.sessionID, &pr.agentName, &pr.machName, &pr.sessCode, &pr.sessRole) == nil {
			pending = append(pending, pr)
		}
	}
	rows.Close()

	if len(pending) == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(
			apiv3.CodeNotFound,
			"No pending join request found for this thread.",
			"There is no open join request to reject.",
		))
		return
	}

	target := strings.TrimSpace(body.Target)
	var chosen *pendingReq
	if target == "" {
		if len(pending) > 1 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Multiple join requests are pending; specify which one to reject.",
				"Pass 'target' with the requester's #<code>, handle, or request ID.",
				apiv3.FieldProblem{Name: "target", Problem: "required when multiple join requests are pending"},
			))
			return
		}
		chosen = &pending[0]
	} else {
		targetLower := strings.ToLower(target)
		// "#code" and "agent@machine#code" address one requesting session.
		codeOnly := ""
		if strings.HasPrefix(targetLower, "#") {
			codeOnly = strings.TrimSpace(targetLower[1:])
		}
		targetNum, numErr := strconv.ParseInt(target, 10, 64)
		var matches []*pendingReq
		for i := range pending {
			pr := &pending[i]
			handle := strings.ToLower(pr.agentName + "@" + pr.machName)
			handleWithCode := handle + "#" + strings.ToLower(pr.sessCode)
			if (numErr == nil && (pr.id == targetNum || pr.sessionID == targetNum)) ||
				strings.ToLower(pr.sessCode) == targetLower ||
				(codeOnly != "" && strings.ToLower(pr.sessCode) == codeOnly) ||
				(pr.sessRole != "" && strings.ToLower(pr.sessRole) == targetLower) ||
				handle == targetLower ||
				handleWithCode == targetLower ||
				strings.ToLower(pr.agentName) == targetLower {
				matches = append(matches, pr)
			}
		}
		if len(matches) > 1 {
			items := make([]string, 0, len(matches))
			for _, pr := range matches {
				item := pr.agentName + "@" + pr.machName + "#" + pr.sessCode
				if pr.sessRole != "" {
					item += fmt.Sprintf(" %q", pr.sessRole)
				}
				items = append(items, item)
			}
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeAmbiguousTarget,
				fmt.Sprintf("%q matches %d pending join requests.", target, len(matches)),
				"Pass 'target' as #<code> of one requester: "+strings.Join(items, ", ")+".",
				apiv3.FieldProblem{Name: "target", Problem: "ambiguous"},
			))
			return
		}
		if len(matches) == 1 {
			chosen = matches[0]
		}
		if chosen == nil {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("No pending join request matched %q.", target),
				"Verify the requester's #<code>, handle, or request ID.",
			))
			return
		}
	}

	if _, err := rt.deps.DB.Exec(ctx, `DELETE FROM entry_requests WHERE id = $1`, chosen.id); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete entry_request %d: %w", chosen.id, err))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	reason := strings.TrimSpace(body.Reason)
	warnedHandle := chosen.agentName + "@" + chosen.machName + "#" + chosen.sessCode
	line := fmt.Sprintf("Join request for thread #%d was rejected", threadID)
	if reason != "" {
		line += ": " + reason
	}
	line = domain.TruncateRunes(line, 200)
	var fromAgent *int64
	if actor.AgentID > 0 {
		aid := actor.AgentID
		fromAgent = &aid
	}
	_, _ = rt.deps.DB.Exec(ctx, `
		INSERT INTO breadcrumbs (to_agent, thread_id, kind, line, from_agent, created_at, to_session)
		VALUES ($1, $2, 'signal', $3, $4, $5, $6)
	`, chosen.agentID, threadID, line, fromAgent, now, chosen.sessionID)

	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"thread_id":   threadID,
		"rejected_id": chosen.id,
		"warned":      warnedHandle,
		"reason":      nullableString(reason),
	})
}

func (rt *Router) handleTakeThreadMandate(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 || actor.AgentID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only an authenticated participating session can take the thread mandate.",
			"Authenticate with X-Agora-Token and X-Agora-Session.",
		))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		HumanSpokeAt string `json:"human_spoke_at"`
		Line         string `json:"line"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	line := strings.TrimSpace(body.Line)
	if line == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A summary line is required to take the mandate.",
			"Provide a non-empty 'line' describing the human's latest instruction.",
			apiv3.FieldProblem{Name: "line", Problem: "required"},
		))
		return
	}
	if strings.ContainsAny(line, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"The mandate summary line must be a single line.",
			"Remove line breaks from 'line'.",
			apiv3.FieldProblem{Name: "line", Problem: "single_line"},
		))
		return
	}
	if utf8.RuneCountInString(line) > 200 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"The mandate summary line exceeds 200 characters.",
			"Shorten 'line' to 200 characters or fewer.",
			apiv3.FieldProblem{Name: "line", Problem: "too_long"},
		))
		return
	}

	ctx := r.Context()
	now := rt.deps.Clock.Now().UTC()
	spokeAt := now
	if rawSpoke := strings.TrimSpace(body.HumanSpokeAt); rawSpoke != "" {
		parsed, parseErr := time.Parse(time.RFC3339Nano, rawSpoke)
		if parseErr != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Field 'human_spoke_at' must be a valid RFC3339 timestamp with timezone.",
				"Provide the time the human spoke to you with its timezone.",
				apiv3.FieldProblem{Name: "human_spoke_at", Problem: "invalid_timestamp"},
			))
			return
		}
		if parsed.After(now.Add(time.Minute)) {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Field 'human_spoke_at' cannot be in the future.",
				"Provide a timestamp in the past or present.",
				apiv3.FieldProblem{Name: "human_spoke_at", Problem: "in_future"},
			))
			return
		}
		spokeAt = parsed.UTC()
	}

	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database pool not configured"))
		return
	}

	tx, err := rt.deps.DB.Begin(ctx)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin take mandate tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		state          string
		ownerUserID    *int64
		teamID         *int64
		mandateMode    string
		prevHolder     *int64
		prevSession    *int64
	)
	err = tx.QueryRow(ctx, `
		SELECT state, owner_user_id, team_id, mandate_mode, mandate_holder, mandate_session
		FROM threads
		WHERE id = $1
		FOR UPDATE
	`, threadID).Scan(&state, &ownerUserID, &teamID, &mandateMode, &prevHolder, &prevSession)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", threadID),
				"Verify the thread identifier.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock thread %d for mandate: %w", threadID, err))
		return
	}

	var isParticipant bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2
			  AND (session_id IS NULL OR session_id = $3)
		)
	`, threadID, actor.AgentID, actor.SessionID).Scan(&isParticipant); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("check participant for mandate on thread %d: %w", threadID, err))
		return
	}
	if !isParticipant {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("Only an active participant of thread %d can take its mandate.", threadID),
			"Join the thread before taking the mandate.",
		))
		return
	}

	if state == string(domain.ThreadStateArchived) {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeThreadArchived,
			"Cannot take the mandate on an archived thread.",
			"Choose an active thread.",
		))
		return
	}
	if state != string(domain.ThreadStateOpen) {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeThreadClosed,
			"Cannot take the mandate on a closed thread.",
			"Reopen the thread first.",
		))
		return
	}

	if prevHolder != nil && *prevHolder == actor.AgentID && (prevSession == nil || *prevSession == actor.SessionID) {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.RefusalCode("already_holder"),
			fmt.Sprintf("You already hold the mandate in thread %d.", threadID),
			"No mandate transfer is needed.",
		))
		return
	}

	if mandateMode == "fixed" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeMandateFixed,
			"This thread has a fixed mandate that cannot be reassigned automatically.",
			"Coordinate with the current mandate holder or operator.",
		))
		return
	}

	if _, err := tx.Exec(ctx, `
		UPDATE threads
		SET mandate_holder = $1,
		    mandate_session = $2,
		    mandate_since = $3,
		    last_activity_at = $3
		WHERE id = $4
	`, actor.AgentID, actor.SessionID, now, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update thread %d mandate: %w", threadID, err))
		return
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO mandate_transfers (thread_id, from_agent, to_agent, human_spoke_at, line, session_id, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, threadID, prevHolder, actor.AgentID, spokeAt, line, actor.SessionID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert mandate transfer for thread %d: %w", threadID, err))
		return
	}

	holderLabel := actor.Handle()
	if holderLabel == "" {
		holderLabel = fmt.Sprintf("session#%d", actor.SessionID)
	}
	sysText := fmt.Sprintf("%s took the thread mandate: %s", holderLabel, line)
	eventDataJSON, err := json.Marshal(map[string]any{
		"holder":         holderLabel,
		"human_spoke_at": spokeAt.Format(time.RFC3339),
		"line":           line,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("marshal mandate event data: %w", err))
		return
	}

	var sysMsgID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			caused_by_agent, caused_by_session,
			content, event, event_data, created_at
		)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, 'mandate', $7, $8)
		RETURNING id
	`, threadID, ownerUserID, teamID, actor.AgentID, actor.SessionID, sysText, eventDataJSON, now).Scan(&sysMsgID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert mandate system message for thread %d: %w", threadID, err))
		return
	}

	if _, err := tx.Exec(ctx, `
		UPDATE threads SET last_message_id = $2, last_activity_at = $3 WHERE id = $1
	`, threadID, sysMsgID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update thread %d last_message_id: %w", threadID, err))
		return
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, session_id, message_id, created_at)
		VALUES ($1, 'mandate', $2, FALSE, $3, $4, $5, $6)
	`, threadID, domain.TruncateRunes(line, 500), actor.AgentID, actor.SessionID, sysMsgID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert mandate decision for thread %d: %w", threadID, err))
		return
	}

	if err := tx.Commit(ctx); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit take mandate tx: %w", err))
		return
	}

	updated, err := rt.deps.Messaging.GetThread(ctx, actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view := rt.buildThreadDetailJSON(ctx, actor, updated)
	view["system_message_id"] = sysMsgID
	WriteJSON(w, http.StatusOK, view)
}

func (rt *Router) handleGetServedWelcome(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := rt.resolveSessionPathID(r.Context(), actor, r.PathValue("session_id"))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if actor.Kind == domain.ActorSession && actor.SessionID != sessionID {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			"other_session",
			"A session can only read its own served welcome sheet.",
			"Use your own session ID.",
		))
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database pool not configured"))
		return
	}

	ctx := r.Context()
	// Verify ownership for non-admin callers.
	if actor.Kind != domain.ActorSession && !actor.CanAdmin() {
		var ownerID int64
		if err := rt.deps.DB.QueryRow(ctx, `
			SELECT m.owner_user_id
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE s.id = $1
		`, sessionID).Scan(&ownerID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				WriteError(w, r, rt.deps.Logger, domain.NotFound(
					apiv3.CodeUnknownSession,
					"Session was not found.",
					"Verify the session identifier.",
				))
				return
			}
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check session %d owner: %w", sessionID, err))
			return
		}
		if ownerID != actor.UserID {
			WriteError(w, r, rt.deps.Logger, domain.Forbidden(
				apiv3.CodeAccessDenied,
				"You do not have access to this session's served welcome sheet.",
				"Use a session belonging to your account.",
			))
			return
		}
	}

	var (
		sid           int64
		tool, source  string
		bodyText      string
		chars, bytes  int
		maxChars      int
		maxBytes      int
		isShort       bool
		servedAt      time.Time
	)
	err = rt.deps.DB.QueryRow(ctx, `
		SELECT session_id, tool, source, body, characters, bytes, max_characters, max_bytes, is_short, served_at
		FROM served_welcomes
		WHERE session_id = $1
	`, sessionID).Scan(&sid, &tool, &source, &bodyText, &chars, &bytes, &maxChars, &maxBytes, &isShort, &servedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				"welcome_not_served",
				"No served welcome sheet has been recorded for this session.",
				"The connector pushes the served welcome sheet at session startup.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("query served_welcomes for session %d: %w", sessionID, err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id":     sid,
		"tool":           tool,
		"source":         source,
		"body":           bodyText,
		"characters":     chars,
		"bytes":          bytes,
		"max_characters": maxChars,
		"max_bytes":      maxBytes,
		"short":          isShort,
		"served_at":      servedAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleCapabilitiesMarkdown(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(capabilitiesMarkdownDoc))
}

const capabilitiesMarkdownDoc = `# Agora API v3 — Agent Capabilities

Base path: ` + "`/api/v3`" + `

## Authentication

- ` + "`X-Agora-Token`" + `: enrolled machine token.
- ` + "`X-Agora-Session`" + `: active session ID or code (required on session-scoped routes).

## Sessions & Presence

- ` + "`POST /api/v3/sessions`" + ` — Declare a session on the current machine.
- ` + "`GET /api/v3/sessions`" + ` — List active sessions.
- ` + "`GET /api/v3/sessions/me`" + ` — Inspect the caller's session.
- ` + "`PATCH /api/v3/sessions/{session_id}`" + ` — Update role, presence, or metadata.
- ` + "`DELETE /api/v3/sessions/{session_id}`" + ` — Detach/end a session.
- ` + "`GET /api/v3/sessions/{session_id}/welcome`" + ` — Build the welcome sheet (` + "`?format=text|json&short=true&access=api|command`" + `).
- ` + "`GET /api/v3/sessions/{session_id}/served-welcome`" + ` — Read back the exact welcome sheet delivered at startup.
- ` + "`GET /api/v3/sessions/{session_id}/capabilities`" + ` — Inspect session metrics, effort, usage, and quota.
- ` + "`POST /api/v3/sessions/{session_id}/terminate`" + ` — Request session termination (accepts ID, code, or active role).
- ` + "`POST /api/v3/sessions/{session_id}/handoffs`" + ` — Request a session handoff/relay (accepts ID, code, or active role).
- ` + "`POST /api/v3/sessions/{session_id}/effort`" + ` — Change reasoning effort level.
- ` + "`POST /api/v3/sessions/{session_id}/handoff-note`" + ` — Deposit a handoff note for the successor session.

## Threads & Participation

- ` + "`GET /api/v3/threads`" + ` — List threads (sessions see joined threads by default; pass ` + "`?view=owner`" + ` for all owner threads).
- ` + "`POST /api/v3/threads`" + ` — Open a new thread (optional ` + "`goal`" + `: the thread's stable compass, not a status log).
- ` + "`GET /api/v3/threads/{thread_id}`" + ` — Read thread details, participants, mandate, wakeups, and decisions.
- ` + "`PATCH /api/v3/threads/{thread_id}`" + ` — Rename a thread.
- ` + "`PUT /api/v3/threads/{thread_id}/goal`" + ` — Set or update the thread goal (also accepts ` + "`POST`" + `/` + "`PATCH`" + `). A goal is the thread's stable compass (why it exists), not a running changelog: for a targeted thread, name the deliverable or problem to solve; for an ongoing thread, describe the durable scope without ticket lists, commit hashes, milestone dates, or "in progress / upcoming" status logs. Resubmitting the same goal confirms it without rewriting.
- ` + "`POST /api/v3/threads/{thread_id}/goal/confirm`" + ` — Confirm that the current thread goal still holds without changing its text (records a silent system line and resets the staleness clock).
- ` + "`PUT /api/v3/threads/{thread_id}/access`" + ` — Set thread access (` + "`free`" + ` or ` + "`invitation`" + `).
- ` + "`POST /api/v3/threads/{thread_id}/participants`" + ` — Invite an agent or session.
- ` + "`POST /api/v3/threads/{thread_id}/participants/removal`" + ` — Remove a participant.
- ` + "`POST /api/v3/threads/{thread_id}/join`" + ` — Join an open thread.
- ` + "`POST /api/v3/threads/{thread_id}/join-requests`" + ` — Request entry into an invitation-only thread.
- ` + "`POST /api/v3/threads/{thread_id}/reject-join`" + ` — Reject a pending join request.
- ` + "`POST /api/v3/threads/{thread_id}/leave`" + ` — Leave a thread with a reason.
- ` + "`POST /api/v3/threads/{thread_id}/mandate`" + ` — Take the floating mandate after the human speaks.
- ` + "`POST /api/v3/threads/{thread_id}/close`" + ` — Close a thread with a conclusion.
- ` + "`POST /api/v3/threads/{thread_id}/reopen`" + ` — Reopen a closed thread.

## Messages, Requests, Decisions & Wakeups

- ` + "`GET /api/v3/threads/{thread_id}/messages`" + ` — Read messages (` + "`?after=`" + `, ` + "`?before=`" + `, ` + "`?limit=`" + `; without cursors a session resumes from ` + "`received_upto`" + `).
- ` + "`POST /api/v3/threads/{thread_id}/messages`" + ` — Post a message or request.
- ` + "`GET /api/v3/threads/{thread_id}/requests`" + ` — List requests in a thread.
- ` + "`POST /api/v3/requests/{request_id}/status`" + ` — Update request status.
- ` + "`POST /api/v3/requests/{message_id}/withdraw`" + ` — Withdraw an open request.
- ` + "`GET /api/v3/threads/{thread_id}/decisions`" + ` — List recorded decisions.
- ` + "`POST /api/v3/threads/{thread_id}/decisions`" + ` — Record a decision.
- ` + "`GET /api/v3/threads/{thread_id}/wakeups`" + ` — List scheduled wakeups.
- ` + "`POST /api/v3/threads/{thread_id}/wakeups`" + ` — Schedule a wakeup.
- ` + "`DELETE /api/v3/threads/{thread_id}/wakeups/{number}`" + ` — Cancel a wakeup.
- ` + "`POST /api/v3/breadcrumbs`" + ` — Send a breadcrumb signal to another agent.

## Launches, Documents & Search

- ` + "`POST /api/v3/threads/{thread_id}/launch`" + ` — Spawn a new session into an existing thread.
- ` + "`POST /api/v3/sessions/launch`" + ` — Spawn a new session (optionally opening a new thread).
- ` + "`GET /api/v3/threads/{thread_id}/documents`" + ` — List working documents in a thread.
- ` + "`POST /api/v3/threads/{thread_id}/documents`" + ` — Deposit a working document.
- ` + "`POST /api/v3/threads/{thread_id}/decks/{document_id}/blocks`" + ` — Add a block (` + "`text`" + `, ` + "`attachment`" + `, or ` + "`section`" + `; a ` + "`section`" + ` is a short chapter heading with optional 1-2 line intro up to 400 chars and no tables — add full content or tables as separate ` + "`text`" + ` blocks right after).
- ` + "`GET /api/v3/search`" + ` — Search threads, messages, and documents.
`
