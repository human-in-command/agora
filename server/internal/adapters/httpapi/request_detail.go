package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// requestDetailResponse is one request with its recipients and answer. Fields
// follow the sorted JSON names, the order the former map encoder used.
type requestDetailResponse struct {
	Answer      *requestAnswerResponse   `json:"answer"`
	Author      *requestIdentityResponse `json:"author"`
	Content     string                   `json:"content"`
	CreatedAt   string                   `json:"created_at"`
	ID          int64                    `json:"id"`
	Options     []string                 `json:"options"`
	Recommended *int                     `json:"recommended"`
	Removal     *requestRemovalResponse  `json:"removal"`
	Request     requestStatusesResponse  `json:"request"`
	Summary     *string                  `json:"summary"`
	Text        string                   `json:"text"`
	Thread      requestThreadResponse    `json:"thread"`
	ThreadID    int64                    `json:"thread_id"`
}

type requestThreadResponse struct {
	ID      int64  `json:"id"`
	Subject string `json:"subject"`
}

// requestIdentityResponse is an agent identity as a request shows it.
type requestIdentityResponse struct {
	AgentType   *string `json:"agent_type,omitempty"`
	Handle      string  `json:"handle"`
	Name        string  `json:"name"`
	SessionCode *string `json:"session_code"`
	SessionRole *string `json:"session_role"`
}

type requestAnswerResponse struct {
	AnsweredAt string                   `json:"answered_at"`
	AnsweredBy *requestIdentityResponse `json:"answered_by"`
	Body       string                   `json:"body"`
	Options    []int                    `json:"options"`
}

type requestRemovalResponse struct {
	Reason    string `json:"reason"`
	RemovedAt string `json:"removed_at"`
}

// requestStatusesResponse lists the recipients twice, as statuses and as
// recipients, for older and newer readers.
type requestStatusesResponse struct {
	Open       int                     `json:"open"`
	Recipients []requestStatusResponse `json:"recipients"`
	Statuses   []requestStatusResponse `json:"statuses"`
	Text       string                  `json:"text"`
}

type requestStatusResponse struct {
	DoneAt     *string `json:"done_at"`
	EtaMinutes *int    `json:"eta_minutes"`
	Line       string  `json:"line"`
	ReceivedAt *string `json:"received_at"`
	Recipient  string  `json:"recipient"`
	Result     *string `json:"result"`
	StartedAt  *string `json:"started_at"`
	State      string  `json:"state"`
}

// requestRow is the stored request and the identities around it.
type requestRow struct {
	threadID        int64
	threadSubject   string
	content         string
	summary         *string
	optionsRaw      []byte
	recommended     *int
	answerOptsRaw   []byte
	answerText      *string
	answeredAt      *time.Time
	answeredByName  *string
	answeredByMach  *string
	withdrawnReason *string
	withdrawnAt     *time.Time
	createdAt       time.Time
	authorName      *string
	authorMach      *string
	authorType      *string
	authorCode      *string
	authorRole      *string
	answeredByType  *string
	answeredByCode  *string
	answeredByRole  *string
}

func (rt *Router) handleGetRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	row, err := rt.loadRequestRow(r.Context(), messageID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, row.threadID, false); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.checkRequestReadable(r.Context(), actor, row.threadID, messageID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	statuses, err := rt.loadRequestStatuses(r.Context(), messageID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, buildRequestDetail(messageID, row, statuses))
}

func (rt *Router) loadRequestRow(ctx context.Context, messageID int64) (requestRow, error) {
	var q requestRow
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT m.thread_id, t.subject, m.content, m.summary, m.options, m.recommended,
		       m.answer_options, m.answer_text, m.answered_at, aa.name, am.name,
		       m.withdrawn_reason, m.withdrawn_at, m.created_at,
		       au.name, aum.name,
		       au.agent_type, aus.code, aus.role,
		       aa.agent_type, ans.code, ans.role
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		LEFT JOIN agents au ON au.id = m.author_agent
		LEFT JOIN machines aum ON aum.id = au.machine_id
		LEFT JOIN sessions aus ON aus.id = m.author_session
		LEFT JOIN agents aa ON aa.id = m.answered_by
		LEFT JOIN machines am ON am.id = aa.machine_id
		LEFT JOIN LATERAL (
			SELECT s.code, s.role
			FROM request_statuses rs
			JOIN sessions s ON s.id = rs.session_id
			WHERE rs.message_id = m.id AND rs.agent_id = m.answered_by
			ORDER BY rs.done_at DESC NULLS LAST, rs.id DESC
			LIMIT 1
		) ans ON TRUE
		WHERE m.id = $1 AND m.kind = 'request'
	`, messageID).Scan(
		&q.threadID, &q.threadSubject, &q.content, &q.summary, &q.optionsRaw, &q.recommended,
		&q.answerOptsRaw, &q.answerText, &q.answeredAt, &q.answeredByName, &q.answeredByMach,
		&q.withdrawnReason, &q.withdrawnAt, &q.createdAt,
		&q.authorName, &q.authorMach,
		&q.authorType, &q.authorCode, &q.authorRole,
		&q.answeredByType, &q.answeredByCode, &q.answeredByRole,
	)
	if isNoRows(err) {
		return q, domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Request %d was not found.", messageID),
			"Verify the request message identifier.",
		)
	}
	if err != nil {
		return q, fmt.Errorf("load request %d: %w", messageID, err)
	}
	return q, nil
}

// checkRequestReadable hides a request that predates a history-less entry of
// the calling session into the thread.
func (rt *Router) checkRequestReadable(ctx context.Context, actor domain.Actor, threadID, messageID int64) error {
	if actor.Kind != domain.ActorSession || actor.AgentID <= 0 {
		return nil
	}
	var readsFrom int64
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT COALESCE(MIN(reads_from), 0)
		FROM thread_participants
		WHERE thread_id = $1 AND agent_id = $2
		  AND (session_id IS NULL OR session_id = $3)
	`, threadID, actor.AgentID, actor.SessionID).Scan(&readsFrom)
	if err == nil && messageID < readsFrom {
		return domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Request %d predates your history-less entry into thread %d: it cannot be read.", messageID, threadID),
			"A participant of the thread can invite you with history.",
		)
	}
	return nil
}

func (rt *Router) loadRequestStatuses(ctx context.Context, messageID int64) (requestStatusesResponse, error) {
	out := requestStatusesResponse{Statuses: []requestStatusResponse{}}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT rs.received_at, rs.started_at, rs.done_at, rs.eta_minutes, rs.result, a.name, m.name, COALESCE(rsess.code, '')
		FROM request_statuses rs
		JOIN agents a ON a.id = rs.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions rsess ON rsess.id = rs.session_id
		WHERE rs.message_id = $1
		ORDER BY rs.id ASC
	`, messageID)
	if err != nil {
		return out, fmt.Errorf("load request statuses %d: %w", messageID, err)
	}
	defer rows.Close()
	lines := make([]string, 0)
	for rows.Next() {
		var (
			receivedAt, startedAt, doneAt *time.Time
			etaMin                        *int
			result                        *string
			name, mach, code              string
		)
		if err := rows.Scan(&receivedAt, &startedAt, &doneAt, &etaMin, &result, &name, &mach, &code); err != nil {
			return out, fmt.Errorf("scan request status: %w", err)
		}
		state := requestRecipientState(receivedAt, startedAt, doneAt)
		if state != "done" {
			out.Open++
		}
		recipient := name + "@" + mach
		if code != "" {
			recipient += "#" + code
		}
		line := formatRequestStatusLine(recipient, state, etaMin, result)
		lines = append(lines, line)
		out.Statuses = append(out.Statuses, requestStatusResponse{
			DoneAt:     optionalTimeString(doneAt),
			EtaMinutes: etaMin,
			Line:       line,
			ReceivedAt: optionalTimeString(receivedAt),
			Recipient:  recipient,
			Result:     result,
			StartedAt:  optionalTimeString(startedAt),
			State:      state,
		})
	}
	out.Recipients = out.Statuses
	out.Text = strings.Join(lines, "\n")
	return out, nil
}

func requestRecipientState(receivedAt, startedAt, doneAt *time.Time) string {
	switch {
	case doneAt != nil:
		return "done"
	case startedAt != nil:
		return "in_progress"
	case receivedAt != nil:
		return "received"
	}
	return "pending"
}

func buildRequestDetail(messageID int64, q requestRow, statuses requestStatusesResponse) requestDetailResponse {
	return requestDetailResponse{
		Answer:      buildRequestAnswer(q),
		Author:      requestIdentity(q.authorName, q.authorMach, q.authorType, q.authorCode, q.authorRole),
		Content:     q.content,
		CreatedAt:   q.createdAt.UTC().Format(time.RFC3339Nano),
		ID:          messageID,
		Options:     parseRequestOptions(q.optionsRaw),
		Recommended: q.recommended,
		Removal:     buildRequestRemoval(q),
		Request:     statuses,
		Summary:     q.summary,
		Text:        q.content,
		Thread:      requestThreadResponse{ID: q.threadID, Subject: q.threadSubject},
		ThreadID:    q.threadID,
	}
}

// parseRequestOptions reads the stored options, either plain strings or
// objects; unreadable options are absent.
func parseRequestOptions(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	var parsed []string
	if err := json.Unmarshal(raw, &parsed); err == nil {
		return parsed
	}
	var rawItems []json.RawMessage
	if err := json.Unmarshal(raw, &rawItems); err == nil {
		return parseRawRequestOptions(rawItems)
	}
	return nil
}

func buildRequestAnswer(q requestRow) *requestAnswerResponse {
	if q.answeredAt == nil {
		return nil
	}
	opts := []int{}
	if len(q.answerOptsRaw) > 0 {
		var parsed []int
		// A malformed array keeps whatever was decoded before the error.
		_ = json.Unmarshal(q.answerOptsRaw, &parsed)
		if parsed != nil {
			opts = parsed
		}
	}
	ans := &requestAnswerResponse{
		AnsweredAt: q.answeredAt.UTC().Format(time.RFC3339Nano),
		AnsweredBy: requestIdentity(q.answeredByName, q.answeredByMach, q.answeredByType, q.answeredByCode, q.answeredByRole),
		Options:    opts,
	}
	if q.answerText != nil {
		ans.Body = *q.answerText
	}
	return ans
}

func buildRequestRemoval(q requestRow) *requestRemovalResponse {
	if q.withdrawnAt == nil {
		return nil
	}
	out := &requestRemovalResponse{RemovedAt: q.withdrawnAt.UTC().Format(time.RFC3339Nano)}
	if q.withdrawnReason != nil {
		out.Reason = *q.withdrawnReason
	}
	return out
}

// requestIdentity renders an agent identity carrying the handle, session code
// and session role, or nil when the agent is unknown. Human agents live under
// the @agora pseudo-machine.
func requestIdentity(name, machine, agentType, code, role *string) *requestIdentityResponse {
	if name == nil {
		return nil
	}
	handle := *name
	switch {
	case agentType != nil && (*agentType == "human" || *agentType == "humain"):
		handle += "@agora"
	case machine != nil:
		handle += "@" + *machine
	}
	out := &requestIdentityResponse{AgentType: agentType, Handle: handle, Name: *name}
	if code != nil && *code != "" {
		out.SessionCode = code
	}
	if role != nil && *role != "" {
		out.SessionRole = role
	}
	return out
}
