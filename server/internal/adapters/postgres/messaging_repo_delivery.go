package postgres

// MessagingRepo delivery: thread receipts, session liveness, unreceived
// messages and recipient status computation.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
)

func (r *MessagingRepo) UpsertThreadReceipt(ctx context.Context, rec domain.ThreadReceipt) error {
	q := QuerierFromContext(ctx, r.pool)
	mode := rec.Mode
	if mode != "push" && mode != "poll" {
		mode = "poll"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (session_id, thread_id) DO UPDATE
		SET received_at = CASE WHEN EXCLUDED.received_upto > thread_receipts.received_upto
		                       THEN EXCLUDED.received_at ELSE thread_receipts.received_at END,
		    mode = CASE WHEN EXCLUDED.received_upto > thread_receipts.received_upto
		                THEN EXCLUDED.mode ELSE thread_receipts.mode END,
		    received_upto = GREATEST(thread_receipts.received_upto, EXCLUDED.received_upto)
	`, rec.SessionID, rec.ThreadID, rec.ReceivedUpto, rec.ReceivedAt, mode)
	if err != nil {
		return fmt.Errorf("upsert thread receipt (%d, %d): %w", rec.SessionID, rec.ThreadID, err)
	}
	return nil
}

func (r *MessagingRepo) SeedThreadReceipt(ctx context.Context, rec domain.ThreadReceipt) error {
	q := QuerierFromContext(ctx, r.pool)
	mode := rec.Mode
	if mode != "push" && mode != "poll" {
		mode = "push"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (session_id, thread_id) DO NOTHING
	`, rec.SessionID, rec.ThreadID, rec.ReceivedUpto, rec.ReceivedAt, mode)
	if err != nil {
		return fmt.Errorf("seed thread receipt (%d, %d): %w", rec.SessionID, rec.ThreadID, err)
	}
	return nil
}

func (r *MessagingRepo) GetThreadReceiptUpto(ctx context.Context, sessionID, threadID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var upto int64
	err := q.QueryRow(ctx, `
		SELECT received_upto
		FROM thread_receipts
		WHERE session_id = $1 AND thread_id = $2
	`, sessionID, threadID).Scan(&upto)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("get thread receipt (%d, %d): %w", sessionID, threadID, err)
	}
	return upto, nil
}

func (r *MessagingRepo) GetSessionLiveness(ctx context.Context, sessionID int64) (domain.SessionLiveness, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.SessionLiveness
	err := q.QueryRow(ctx, `
		SELECT s.wake_mode,
		       s.started_at,
		       s.ended_at,
		       s.inbox_msg_cursor,
		       COALESCE(s.deliverer, ''),
		       s.deliverer_at,
		       COALESCE(s.delivery_blocked, '')
		FROM sessions s
		WHERE s.id = $1
	`, sessionID).Scan(
		&out.WakeMode,
		&out.StartedAt,
		&out.EndedAt,
		&out.InboxMsgCursor,
		&out.Deliverer,
		&out.DelivererAt,
		&out.DeliveryBlocked,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SessionLiveness{}, domain.ErrNotFound
		}
		return domain.SessionLiveness{}, fmt.Errorf("get session liveness %d: %w", sessionID, err)
	}
	return out, nil
}

func (r *MessagingRepo) ListUnreceivedMessages(ctx context.Context, sessionID, agentID int64, startedAt time.Time, threadID, readsFrom, floor int64, limit int) ([]domain.UnreceivedMessage, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = 10
	}
	const whereClause = `
		FROM messages m
		LEFT JOIN thread_receipts r
		  ON r.session_id = $1 AND r.thread_id = m.thread_id
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mc ON mc.id = a.machine_id
		WHERE m.thread_id = $2
		  AND m.id >= $3
		  AND m.id > COALESCE(r.received_upto, 0)
		  AND m.id > $4
		  AND m.kind <> 'system'
		  AND m.deleted_at IS NULL
		  AND m.archived_at IS NULL
		  AND (m.author_session IS NULL OR m.author_session <> $1)
		  AND (m.author_agent IS NULL OR m.author_agent <> $5 OR m.created_at >= $6)
	`
	var total int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) `+whereClause,
		sessionID, threadID, readsFrom, floor, agentID, startedAt,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count unreceived messages in thread %d: %w", threadID, err)
	}
	if total == 0 {
		return nil, 0, nil
	}
	rows, err := q.Query(ctx, `
		SELECT m.id, m.kind, m.content,
		       COALESCE(m.author_agent, 0), COALESCE(mc.owner_user_id, 0),
		       COALESCE(a.name, ''), COALESCE(a.agent_type, ''), COALESCE(mc.name, '')
		`+whereClause+`
		ORDER BY m.id ASC
		LIMIT $7
	`, sessionID, threadID, readsFrom, floor, agentID, startedAt, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list unreceived messages in thread %d: %w", threadID, err)
	}

	out := make([]domain.UnreceivedMessage, 0, limit)
	var authorIDs []int64
	for rows.Next() {
		var u domain.UnreceivedMessage
		if err := rows.Scan(
			&u.ID, &u.Kind, &u.Content,
			&u.AuthorAgentID, &u.AuthorOwnerUserID,
			&u.AuthorName, &u.AuthorType, &u.AuthorMachine,
		); err != nil {
			rows.Close()
			return nil, 0, fmt.Errorf("scan unreceived message: %w", err)
		}
		if u.AuthorAgentID > 0 {
			authorIDs = append(authorIDs, u.AuthorAgentID)
		}
		out = append(out, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate unreceived messages: %w", err)
	}
	if len(authorIDs) > 0 {
		pubNames := resolvePublicAgentNames(ctx, q, authorIDs, nil)
		for i := range out {
			if pub, ok := pubNames[out[i].AuthorAgentID]; ok {
				out[i].AuthorPublicName = pub.Name
			}
		}
	}
	return out, total, nil
}

// recipientAgentMeta carries the agent and machine identity of a recipient.
type recipientAgentMeta struct {
	name        string
	agentType   string
	machineID   int64
	machineName string
}

// recipientSessionRow carries one open or targeted session of a recipient.
type recipientSessionRow struct {
	id              int64
	agentID         int64
	code            string
	wakeMode        string
	lastSeenAt      time.Time
	endedAt         *time.Time
	deliveryBlocked string
}

// recipientOutageKey identifies a machine/tool disconnection.
type recipientOutageKey struct {
	machineID int64
	tool      string
}

// loadRecipientAgents reads the recipients' agents and their machines.
func loadRecipientAgents(ctx context.Context, q Querier, agentIDs []int64) (map[int64]recipientAgentMeta, []int64, error) {
	agentsMap := make(map[int64]recipientAgentMeta, len(agentIDs))
	machineIDs := make([]int64, 0, len(agentIDs))
	seenMachines := make(map[int64]struct{}, len(agentIDs))
	aRows, err := q.Query(ctx, `
		SELECT a.id, a.name, a.agent_type, m.id, m.name
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = ANY($1::bigint[])
	`, agentIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("query recipient agents: %w", err)
	}
	for aRows.Next() {
		var id int64
		var meta recipientAgentMeta
		if err := aRows.Scan(&id, &meta.name, &meta.agentType, &meta.machineID, &meta.machineName); err != nil {
			aRows.Close()
			return nil, nil, fmt.Errorf("scan recipient agent: %w", err)
		}
		agentsMap[id] = meta
		if meta.machineID > 0 {
			if _, ok := seenMachines[meta.machineID]; !ok {
				seenMachines[meta.machineID] = struct{}{}
				machineIDs = append(machineIDs, meta.machineID)
			}
		}
	}
	aRows.Close()
	if err := aRows.Err(); err != nil {
		return nil, nil, err
	}
	return agentsMap, machineIDs, nil
}

// loadToolOutages reads the disconnected tool connections of the given machines.
func loadToolOutages(ctx context.Context, q Querier, machineIDs []int64, now time.Time) map[recipientOutageKey]string {
	outages := make(map[recipientOutageKey]string)
	if len(machineIDs) == 0 {
		return outages
	}
	oRows, oErr := q.Query(ctx, `
		SELECT tc.machine_id, tc.tool, tc.since, tc.updated_at, m.name
		FROM tool_connections tc
		JOIN machines m ON m.id = tc.machine_id
		WHERE tc.machine_id = ANY($1::bigint[])
		  AND tc.state = 'disconnected'
	`, machineIDs)
	if oErr != nil {
		return outages
	}
	for oRows.Next() {
		var (
			mID       int64
			tool      string
			since     *time.Time
			updatedAt time.Time
			mName     string
		)
		if oRows.Scan(&mID, &tool, &since, &updatedAt, &mName) == nil {
			refSince := since
			if refSince == nil {
				u := updatedAt
				refSince = &u
			}
			outages[recipientOutageKey{machineID: mID, tool: strings.ToLower(strings.TrimSpace(tool))}] =
				domain.FormatToolOutageText(tool, mName, refSince, now)
		}
	}
	oRows.Close()
	return outages
}

// loadRecipientSessions reads the recipients' open sessions and any specifically
// targeted ones, indexed by agent and by session id.
func loadRecipientSessions(ctx context.Context, q Querier, agentIDs, specificSessionIDs []int64) (map[int64][]recipientSessionRow, map[int64]recipientSessionRow, error) {
	openByAgent := make(map[int64][]recipientSessionRow)
	bySessionID := make(map[int64]recipientSessionRow)
	sRows, err := q.Query(ctx, `
		SELECT s.id, s.agent_id, s.code, s.wake_mode, s.last_seen_at,
		       s.ended_at, COALESCE(s.delivery_blocked, '')
		FROM sessions s
		WHERE (s.agent_id = ANY($1::bigint[]) AND s.ended_at IS NULL)
		   OR (array_length($2::bigint[], 1) IS NOT NULL AND s.id = ANY($2::bigint[]))
		ORDER BY s.last_seen_at DESC, s.id DESC
	`, agentIDs, specificSessionIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("query recipient sessions: %w", err)
	}
	for sRows.Next() {
		var sr recipientSessionRow
		if err := sRows.Scan(
			&sr.id, &sr.agentID, &sr.code, &sr.wakeMode, &sr.lastSeenAt,
			&sr.endedAt, &sr.deliveryBlocked,
		); err != nil {
			sRows.Close()
			return nil, nil, fmt.Errorf("scan recipient session: %w", err)
		}
		bySessionID[sr.id] = sr
		if sr.endedAt == nil {
			openByAgent[sr.agentID] = append(openByAgent[sr.agentID], sr)
		}
	}
	sRows.Close()
	if err := sRows.Err(); err != nil {
		return nil, nil, err
	}
	return openByAgent, bySessionID, nil
}

// rankRecipientState orders session states from best to worst.
func rankRecipientState(st string) int {
	switch st {
	case "listening":
		return 0
	case "inactive":
		return 1
	case "unreachable":
		return 2
	default:
		return 3
	}
}

// recipientStatusForSession builds the status of one specifically targeted session.
func recipientStatusForSession(rec domain.RecipientTarget, handle string, sr recipientSessionRow, meta recipientAgentMeta, classify func(recipientSessionRow, recipientAgentMeta) (string, string)) domain.RecipientStatus {
	code := sr.code
	st, line := classify(sr, meta)
	openCount := 0
	listeningCount := 0
	if sr.endedAt == nil {
		openCount = 1
		if st == "listening" {
			listeningCount = 1
		}
	}
	seen := sr.lastSeenAt
	return domain.RecipientStatus{
		AgentID:           rec.AgentID,
		Handle:            handle,
		SessionCode:       &code,
		State:             st,
		Live:              st == "listening",
		Line:              line,
		SessionsOpen:      openCount,
		SessionsListening: listeningCount,
		LastSeenAt:        &seen,
	}
}

// recipientStatusForAgentSessions builds the best-of status over an agent's open sessions.
func recipientStatusForAgentSessions(rec domain.RecipientTarget, handle string, openSessions []recipientSessionRow, meta recipientAgentMeta, classify func(recipientSessionRow, recipientAgentMeta) (string, string)) domain.RecipientStatus {
	listeningCount := 0
	bestState := ""
	bestLine := ""
	var latestSeen *time.Time
	for _, sr := range openSessions {
		st, line := classify(sr, meta)
		if st == "listening" {
			listeningCount++
		}
		if bestState == "" || rankRecipientState(st) < rankRecipientState(bestState) {
			bestState = st
			bestLine = line
		}
		if latestSeen == nil || sr.lastSeenAt.After(*latestSeen) {
			tCopy := sr.lastSeenAt
			latestSeen = &tCopy
		}
	}
	return domain.RecipientStatus{
		AgentID:           rec.AgentID,
		Handle:            handle,
		SessionCode:       nil,
		State:             bestState,
		Live:              bestState == "listening",
		Line:              bestLine,
		SessionsOpen:      len(openSessions),
		SessionsListening: listeningCount,
		LastSeenAt:        latestSeen,
	}
}

// recipientClassifier returns the session classifier for the given outages and
// listening cutoff.
func (r *MessagingRepo) recipientClassifier(outages map[recipientOutageKey]string, cutoff time.Time) func(recipientSessionRow, recipientAgentMeta) (string, string) {
	return func(sr recipientSessionRow, meta recipientAgentMeta) (state string, line string) {
		if sr.endedAt != nil {
			return "ended", "session has ended"
		}
		if outageText := outages[recipientOutageKey{machineID: meta.machineID, tool: strings.ToLower(strings.TrimSpace(meta.agentType))}]; outageText != "" {
			return "unreachable", fmt.Sprintf("unreachable: %s; your message will be delivered when the connection returns", outageText)
		}
		if sr.deliveryBlocked != "" {
			return "unreachable", "delivery blocked: " + sr.deliveryBlocked
		}
		if sr.wakeMode != "push" {
			return "unreachable", "polling session (reads on its own schedule)"
		}
		if !sr.lastSeenAt.Before(cutoff) {
			return "listening", "listening right now"
		}
		return "inactive", "session open but inactive"
	}
}

func (r *MessagingRepo) ComputeRecipientsStatus(ctx context.Context, recipients []domain.RecipientTarget, now time.Time) ([]domain.RecipientStatus, error) {
	if len(recipients) == 0 {
		return []domain.RecipientStatus{}, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	const listeningWindow = 90 * time.Second
	cutoff := now.Add(-listeningWindow)

	agentIDs := make([]int64, 0, len(recipients))
	seenAgents := make(map[int64]struct{}, len(recipients))
	var specificSessionIDs []int64
	for _, rec := range recipients {
		if _, ok := seenAgents[rec.AgentID]; !ok {
			seenAgents[rec.AgentID] = struct{}{}
			agentIDs = append(agentIDs, rec.AgentID)
		}
		if rec.SessionID != nil && *rec.SessionID > 0 {
			specificSessionIDs = append(specificSessionIDs, *rec.SessionID)
		}
	}

	agentsMap, machineIDs, err := loadRecipientAgents(ctx, q, agentIDs)
	if err != nil {
		return nil, err
	}
	outages := loadToolOutages(ctx, q, machineIDs, now)
	openByAgent, bySessionID, err := loadRecipientSessions(ctx, q, agentIDs, specificSessionIDs)
	if err != nil {
		return nil, err
	}

	out := make([]domain.RecipientStatus, 0, len(recipients))
	for _, rec := range recipients {
		meta, ok := agentsMap[rec.AgentID]
		if !ok {
			continue
		}
		if strings.EqualFold(meta.agentType, "human") || strings.EqualFold(meta.agentType, "humain") {
			out = append(out, domain.RecipientStatus{
				AgentID:           rec.AgentID,
				Handle:            meta.name + "@agora",
				SessionCode:       nil,
				State:             "interface",
				Live:              false,
				Line:              "reads in the web interface",
				SessionsOpen:      0,
				SessionsListening: 0,
				LastSeenAt:        nil,
			})
			continue
		}

		handle := meta.name + "@" + meta.machineName
		if rec.SessionID != nil && *rec.SessionID > 0 {
			sr, found := bySessionID[*rec.SessionID]
			if !found {
				out = append(out, domain.RecipientStatus{
					AgentID: rec.AgentID,
					Handle:  handle,
					State:   "no_session",
					Live:    false,
					Line:    "no active session",
				})
				continue
			}
			out = append(out, recipientStatusForSession(rec, handle, sr, meta, r.recipientClassifier(outages, cutoff)))
			continue
		}

		openSessions := openByAgent[rec.AgentID]
		if len(openSessions) == 0 {
			out = append(out, domain.RecipientStatus{
				AgentID: rec.AgentID,
				Handle:  handle,
				State:   "no_session",
				Live:    false,
				Line:    "no open session",
			})
			continue
		}
		out = append(out, recipientStatusForAgentSessions(rec, handle, openSessions, meta, r.recipientClassifier(outages, cutoff)))
	}
	return out, nil
}
