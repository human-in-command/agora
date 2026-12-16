package postgres

// Handoff thread inventory: the structured open-thread inventory for a
// session and its read-outside SQL fragment.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
)

// threadReadOutsideSQL is true when someone else than the owner may read the
// thread: a team, a guest (an access not revoked can be extended), or another
// human, themselves or through an agent.
func threadReadOutsideSQL(thread, owner string) string {
	return `(
		           ` + thread + `.scope = 'team'
		           OR ` + thread + `.owner_user_id IS DISTINCT FROM ` + owner + `
		           OR EXISTS (
		               SELECT 1 FROM gateways gw
		               WHERE gw.thread_id = ` + thread + `.id AND gw.revoked_at IS NULL
		           )
		           OR EXISTS (
		               SELECT 1 FROM thread_participants op
		               JOIN agents oa ON oa.id = op.agent_id
		               JOIN machines om ON om.id = oa.machine_id
		               WHERE op.thread_id = ` + thread + `.id
		                 AND (oa.agent_type IN ('invite', 'guest')
		                      OR COALESCE(oa.user_id, om.owner_user_id) IS DISTINCT FROM ` + owner + `)
		           )
		       )`
}

// BuildSessionThreadInventory builds the structured open-thread inventory for
// sessionID (goals, participants, open requests, active wake-ups, pinned docs,
// and active docs), sorted from most recently active to oldest.
func (r *OrchestrationRepo) BuildSessionThreadInventory(
	ctx context.Context,
	sessionID, agentID int64,
	now time.Time,
) ([]domain.HandoffThreadInventory, error) {
	q := QuerierFromContext(ctx, r.pool)
	seeds, err := listInventoryThreadSeeds(ctx, q, sessionID)
	if err != nil {
		return nil, err
	}
	if len(seeds) == 0 {
		return nil, nil
	}
	lineage := collectInventoryLineage(ctx, q, sessionID)
	out := make([]domain.HandoffThreadInventory, 0, len(seeds))
	for _, s := range seeds {
		la := s.lastActivityAt.UTC()
		inv := domain.HandoffThreadInventory{
			ID:             s.id,
			Subject:        s.subject,
			LastActivityAt: &la,
			ActivityLabel:  la.Format("02/01 15:04 UTC"),
			Goal:           strings.TrimSpace(s.goal),
			Outside:        s.outside,
		}
		loadInventoryParticipants(ctx, q, &inv, s.id, agentID, sessionID)
		loadInventoryRequests(ctx, q, &inv, s, agentID, sessionID, lineage)
		loadInventoryWakeups(ctx, q, &inv, s.id)
		pinnedDeckIDs := loadInventoryPinnedDocs(ctx, q, &inv, s.id)
		loadInventoryActiveDocs(ctx, q, &inv, s.id, pinnedDeckIDs)
		loadInventoryAttachments(ctx, q, &inv, s.id)
		applyInventoryGoalStaleness(ctx, q, &inv, s, now)
		inv.OpenCards = loadThreadOpenHumanCards(ctx, q, s.id, s.readsFrom)
		out = append(out, inv)
	}
	return domain.SortHandoffThreads(out), nil
}

// handoffThreadSeed is an open thread seed for the session inventory.
type handoffThreadSeed struct {
	id             int64
	subject        string
	goal           string
	goalReviewedAt *time.Time
	createdAt      time.Time
	lastActivityAt time.Time
	readsFrom      int64
	outside        bool
}

// listInventoryThreadSeeds collects the session's open, non-archived threads.
func listInventoryThreadSeeds(ctx context.Context, q Querier, sessionID int64) ([]handoffThreadSeed, error) {
	tRows, err := q.Query(ctx, `
		SELECT DISTINCT ON (t.id)
		       t.id, t.subject, COALESCE(t.goal, ''), t.goal_reviewed_at, t.created_at, t.last_activity_at,
		       COALESCE(tp.reads_from, 0),
		       `+threadReadOutsideSQL("t", "me.owner_user_id")+`
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		JOIN agents ag ON ag.id = tp.agent_id
		JOIN machines me ON me.id = ag.machine_id
		WHERE tp.session_id = $1
		  AND t.state = 'open'
		  AND t.archived_at IS NULL
		ORDER BY t.id, tp.id DESC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list open threads for inventory of session %d: %w", sessionID, err)
	}
	var seeds []handoffThreadSeed
	for tRows.Next() {
		var sd handoffThreadSeed
		if err := tRows.Scan(&sd.id, &sd.subject, &sd.goal, &sd.goalReviewedAt, &sd.createdAt, &sd.lastActivityAt, &sd.readsFrom, &sd.outside); err != nil {
			tRows.Close()
			return nil, fmt.Errorf("scan inventory thread seed: %w", err)
		}
		seeds = append(seeds, sd)
	}
	if err := tRows.Err(); err != nil {
		tRows.Close()
		return nil, fmt.Errorf("iterate inventory thread seeds: %w", err)
	}
	tRows.Close()
	return seeds, nil
}

// collectInventoryLineage collects the session's relaunch lineage for
// attributing outgoing requests.
func collectInventoryLineage(ctx context.Context, q Querier, sessionID int64) map[int64]bool {
	lineage := map[int64]bool{sessionID: true}
	lRows, lErr := q.Query(ctx, `
		WITH RECURSIVE lin(sid, depth) AS (
			SELECT id, 0 FROM sessions WHERE id = $1
			UNION
			SELECT s.relaunch_of, l.depth + 1
			FROM lin l
			JOIN sessions s ON s.id = l.sid
			WHERE s.relaunch_of IS NOT NULL AND l.depth < 20
		)
		SELECT sid FROM lin
	`, sessionID)
	if lErr != nil {
		return lineage
	}
	for lRows.Next() {
		var sid int64
		if lRows.Scan(&sid) == nil {
			lineage[sid] = true
		}
	}
	lRows.Close()
	return lineage
}

// loadInventoryParticipants fills the other participants and alone check.
func loadInventoryParticipants(ctx context.Context, q Querier, inv *domain.HandoffThreadInventory, threadID, agentID, sessionID int64) {
	pRows, pErr := q.Query(ctx, `
		SELECT tp.agent_id, tp.session_id, a.name, COALESCE(m.name, ''),
		       COALESCE(sess.role, '')
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions sess ON sess.id = tp.session_id
		WHERE tp.thread_id = $1
		ORDER BY tp.id ASC
	`, threadID)
	if pErr != nil {
		return
	}
	var others []string
	for pRows.Next() {
		var (
			pAgentID   int64
			pSessionID *int64
			aName      string
			mName      string
			sRole      string
		)
		if pRows.Scan(&pAgentID, &pSessionID, &aName, &mName, &sRole) != nil {
			continue
		}
		if pAgentID == agentID && pSessionID != nil && *pSessionID == sessionID {
			continue
		}
		handle := aName
		if mName != "" {
			handle = aName + "@" + mName
		}
		if pSessionID != nil && strings.TrimSpace(sRole) != "" {
			handle = handle + "#" + strings.TrimSpace(sRole)
		}
		others = append(others, handle)
	}
	pRows.Close()
	inv.Participants = others
	inv.Alone = len(others) == 0
}

// loadInventoryRequests fills open requests for me and from my lineage.
func loadInventoryRequests(ctx context.Context, q Querier, inv *domain.HandoffThreadInventory, seed handoffThreadSeed, agentID, sessionID int64, lineage map[int64]bool) {
	rRows, rErr := q.Query(ctx, `
		SELECT m.id, m.author_session,
		       COALESCE(a.name || CASE WHEN mach.name IS NOT NULL AND mach.name <> '' THEN '@' || mach.name ELSE '' END, 'Odea') AS author_handle,
		       rs.agent_id, rs.session_id, rs.started_at, rs.received_at,
		       COALESCE(ta.name || CASE WHEN tmach.name IS NOT NULL AND tmach.name <> '' THEN '@' || tmach.name ELSE '' END, '?') AS target_handle
		FROM messages m
		JOIN request_statuses rs ON rs.message_id = m.id
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mach ON mach.id = a.machine_id
		LEFT JOIN agents ta ON ta.id = rs.agent_id
		LEFT JOIN machines tmach ON tmach.id = ta.machine_id
		WHERE m.thread_id = $1
		  AND m.kind = 'request'
		  AND m.id >= $2
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND rs.done_at IS NULL
		ORDER BY m.id DESC
		LIMIT 40
	`, seed.id, seed.readsFrom)
	if rErr != nil {
		return
	}
	fromMeByMsg := make(map[int64][]string)
	var fromMeOrder []int64
	forMeSeen := make(map[int64]bool)
	for rRows.Next() {
		var (
			msgID        int64
			authorSess   *int64
			authorHandle string
			rsAgentID    int64
			rsSessionID  *int64
			startedAt    *time.Time
			receivedAt   *time.Time
			targetHandle string
		)
		if rRows.Scan(&msgID, &authorSess, &authorHandle, &rsAgentID, &rsSessionID, &startedAt, &receivedAt, &targetHandle) != nil {
			continue
		}
		if rsAgentID == agentID && (rsSessionID == nil || *rsSessionID == sessionID) && !forMeSeen[msgID] {
			forMeSeen[msgID] = true
			inv.RequestsForMe = append(inv.RequestsForMe, domain.HandoffRequestSummary{
				ID:    msgID,
				From:  authorHandle,
				State: inventoryRequestState(startedAt, receivedAt),
			})
		}
		if authorSess != nil && lineage[*authorSess] {
			if _, exists := fromMeByMsg[msgID]; !exists {
				fromMeOrder = append(fromMeOrder, msgID)
			}
			fromMeByMsg[msgID] = append(fromMeByMsg[msgID], targetHandle)
		}
	}
	rRows.Close()
	for _, msgID := range fromMeOrder {
		inv.RequestsFromMe = append(inv.RequestsFromMe, domain.HandoffRequestSummary{
			ID:        msgID,
			WaitingOn: fromMeByMsg[msgID],
		})
	}
}

// inventoryRequestState derives the display state of a request status row.
func inventoryRequestState(startedAt, receivedAt *time.Time) string {
	if startedAt != nil {
		return "in_progress"
	}
	if receivedAt != nil {
		return "received"
	}
	return "open"
}

// loadInventoryWakeups fills the active scheduled wake-ups of a thread.
func loadInventoryWakeups(ctx context.Context, q Querier, inv *domain.HandoffThreadInventory, threadID int64) {
	wRows, wErr := q.Query(ctx, `
		SELECT number, body, next_fire_at, interval_seconds, days
		FROM wakeups
		WHERE thread_id = $1 AND state = 'active'
		ORDER BY number ASC
	`, threadID)
	if wErr != nil {
		return
	}
	for wRows.Next() {
		var (
			num         int
			body        string
			nextFireAt  *time.Time
			intervalSec *int
			days        *string
		)
		if wRows.Scan(&num, &body, &nextFireAt, &intervalSec, &days) != nil {
			continue
		}
		inv.Wakeups = append(inv.Wakeups, domain.HandoffWakeupSummary{
			Number:   num,
			NextFire: inventoryWakeupNextLabel(nextFireAt),
			Cadence:  inventoryWakeupCadence(intervalSec, days),
			Text:     body,
		})
	}
	wRows.Close()
}

// inventoryWakeupNextLabel formats a wake-up's next fire time.
func inventoryWakeupNextLabel(nextFireAt *time.Time) string {
	if nextFireAt != nil {
		return nextFireAt.UTC().Format("02/01 15:04 UTC")
	}
	return "?"
}

// inventoryWakeupCadence describes a wake-up's cadence from its interval/days.
func inventoryWakeupCadence(intervalSec *int, days *string) string {
	if intervalSec != nil && *intervalSec > 0 {
		if *intervalSec%3600 == 0 {
			return fmt.Sprintf("every %dh", *intervalSec/3600)
		}
		return fmt.Sprintf("every %dm", *intervalSec/60)
	}
	if days != nil && strings.TrimSpace(*days) != "" {
		return "days " + strings.TrimSpace(*days)
	}
	return "once"
}

// loadInventoryPinnedDocs fills pinned documents/decks and returns their deck ids.
func loadInventoryPinnedDocs(ctx context.Context, q Querier, inv *domain.HandoffThreadInventory, threadID int64) map[int64]bool {
	pinnedDeckIDs := make(map[int64]bool)
	pinRows, pinErr := q.Query(ctx, `
		SELECT d.id, d.title, d.round, doc.id,
		       COALESCE(doc.created_at,
		                (SELECT MAX(b.updated_at) FROM blocks b WHERE b.deck_id = d.id AND b.archived_at IS NULL),
		                d.ready_at, d.created_at) AS doc_date
		FROM deck_threads dt
		JOIN decks d ON d.id = dt.deck_id
		LEFT JOIN LATERAL (
			SELECT id, created_at FROM documents
			WHERE deck_id = d.id AND archived_at IS NULL
			ORDER BY id DESC LIMIT 1
		) doc ON true
		WHERE dt.thread_id = $1
		  AND COALESCE(dt.pinned_at, CASE WHEN dt.is_origin THEN d.pinned_at END) IS NOT NULL
		  AND d.archived_at IS NULL
		ORDER BY COALESCE(dt.pinned_at, CASE WHEN dt.is_origin THEN d.pinned_at END) DESC, d.id DESC
	`, threadID)
	if pinErr != nil {
		return pinnedDeckIDs
	}
	for pinRows.Next() {
		var (
			deckID  int64
			title   string
			round   int
			docID   *int64
			docDate *time.Time
		)
		if pinRows.Scan(&deckID, &title, &round, &docID, &docDate) != nil {
			continue
		}
		pinnedDeckIDs[deckID] = true
		if round < 1 {
			round = 1
		}
		inv.PinnedDocs = append(inv.PinnedDocs, inventoryPinnedDoc(deckID, title, round, docID, docDate))
	}
	pinRows.Close()
	return pinnedDeckIDs
}

// inventoryPinnedDoc builds the summary for a pinned document or deck.
func inventoryPinnedDoc(deckID int64, title string, round int, docID *int64, docDate *time.Time) domain.HandoffDocSummary {
	if docID != nil {
		return domain.HandoffDocSummary{
			ID:        *docID,
			Kind:      "doc",
			Title:     title,
			Version:   round,
			DateLabel: handoffDocDateLabel(docDate),
		}
	}
	return domain.HandoffDocSummary{
		ID:        deckID,
		Kind:      "deck",
		Title:     title,
		Version:   round,
		DateLabel: handoffDocDateLabel(docDate),
	}
}

// loadInventoryActiveDocs fills active non-pinned documents and decision decks.
func loadInventoryActiveDocs(ctx context.Context, q Querier, inv *domain.HandoffThreadInventory, threadID int64, pinnedDeckIDs map[int64]bool) {
	dRows, dErr := q.Query(ctx, `
		SELECT doc.id, doc.title, doc.deck_id, COALESCE(d.audience, 'human'), doc.created_at AS doc_date
		FROM documents doc
		LEFT JOIN decks d ON d.id = doc.deck_id
		LEFT JOIN deck_threads dt ON dt.deck_id = doc.deck_id AND dt.thread_id = $1
		WHERE (doc.thread_id = $1 OR dt.thread_id = $1)
		  AND doc.archived_at IS NULL
		  AND (d.id IS NULL OR d.archived_at IS NULL)
		ORDER BY doc.id DESC
		LIMIT 8
	`, threadID)
	if dErr == nil {
		for dRows.Next() {
			var (
				docID    int64
				title    string
				deckID   *int64
				audience string
				docDate  *time.Time
			)
			if dRows.Scan(&docID, &title, &deckID, &audience, &docDate) != nil {
				continue
			}
			if deckID != nil && pinnedDeckIDs[*deckID] {
				continue
			}
			kind := "doc"
			if audience == "agents" {
				kind = "note"
			}
			inv.ActiveDocs = append(inv.ActiveDocs, domain.HandoffDocSummary{
				ID:        docID,
				Kind:      kind,
				Title:     title,
				DateLabel: handoffDocDateLabel(docDate),
			})
		}
		dRows.Close()
	}
	loadInventoryDecisionDecks(ctx, q, inv, threadID)
}

// loadInventoryDecisionDecks fills active decision decks (including attached).
func loadInventoryDecisionDecks(ctx context.Context, q Querier, inv *domain.HandoffThreadInventory, threadID int64) {
	dkRows, dkErr := q.Query(ctx, `
		SELECT d.id, d.title,
		       COALESCE((SELECT MAX(b.updated_at) FROM blocks b WHERE b.deck_id = d.id AND b.archived_at IS NULL),
		                d.ready_at, d.created_at) AS doc_date
		FROM deck_threads dt
		JOIN decks d ON d.id = dt.deck_id
		WHERE dt.thread_id = $1
		  AND d.archived_at IS NULL
		  AND COALESCE(dt.pinned_at, CASE WHEN dt.is_origin THEN d.pinned_at END) IS NULL
		  AND d.nature = 'decide'
		ORDER BY d.id DESC
		LIMIT 8
	`, threadID)
	if dkErr != nil {
		return
	}
	for dkRows.Next() {
		var (
			deckID  int64
			title   string
			docDate *time.Time
		)
		if dkRows.Scan(&deckID, &title, &docDate) != nil {
			continue
		}
		inv.ActiveDocs = append(inv.ActiveDocs, domain.HandoffDocSummary{
			ID:        deckID,
			Kind:      "deck",
			Title:     title,
			DateLabel: handoffDocDateLabel(docDate),
		})
	}
	dkRows.Close()
}

// loadInventoryAttachments fills the thread's unarchived attachments.
func loadInventoryAttachments(ctx context.Context, q Querier, inv *domain.HandoffThreadInventory, threadID int64) {
	attRows, attErr := q.Query(ctx, `
		SELECT id, name, content_type, size_bytes, message_id
		FROM attachments
		WHERE thread_id = $1
		  AND archived_at IS NULL
		ORDER BY id DESC
		LIMIT 20
	`, threadID)
	if attErr != nil {
		return
	}
	for attRows.Next() {
		var att domain.HandoffAttachment
		if attRows.Scan(&att.ID, &att.Name, &att.ContentType, &att.SizeBytes, &att.MessageID) != nil {
			continue
		}
		inv.Attachments = append(inv.Attachments, att)
	}
	attRows.Close()
}

// applyInventoryGoalStaleness applies the single-source goal staleness rule.
func applyInventoryGoalStaleness(ctx context.Context, q Querier, inv *domain.HandoffThreadInventory, seed handoffThreadSeed, now time.Time) {
	// Goal staleness: single source of truth (goal_reviewed_at) and pure domain rule.
	reviewedAt := domain.GoalReviewedAt(inv.Goal, seed.goalReviewedAt, seed.createdAt)
	if reviewedAt == nil {
		return
	}
	var msgsSince int
	_ = q.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM messages
		WHERE thread_id = $1
		  AND created_at > $2
		  AND kind <> 'system'
		  AND deleted_at IS NULL
		  AND archived_at IS NULL
	`, seed.id, *reviewedAt).Scan(&msgsSince)
	inv.GoalDate = domain.GoalShortDate(reviewedAt)
	inv.GoalStale = domain.GoalIsStale(inv.Goal, reviewedAt, msgsSince, now)
}
