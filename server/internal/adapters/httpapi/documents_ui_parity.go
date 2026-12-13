package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"github.com/jackc/pgx/v5"
)

const (
	deckAutoFileDays     = 3
	deckBatchIDsMax      = 200
	deckPreviewMaxImages = 6
	deckPreviewMaxRunes  = 160
)

type deckNews struct {
	Added    int
	Modified int
	Remarks  int
	Replies  int
}

func (n deckNews) hasAny() bool {
	return n.Added > 0 || n.Modified > 0 || n.Remarks > 0 || n.Replies > 0
}

func (n deckNews) toJSON() map[string]any {
	return map[string]any{
		"added":    n.Added,
		"modified": n.Modified,
		"remarks":  n.Remarks,
		"replies":  n.Replies,
	}
}

type deckInboxRow struct {
	ID                  int64
	ThreadID            int64
	ThreadSubject       string
	OriginThreadID      int64
	OriginThreadSubject string
	IsOrigin            bool
	AccessMode          string
	Title               string
	Nature              string
	Audience            string
	DeckState           string
	Round               int
	ReadyAt             *time.Time
	CreatedAt           time.Time
	ArchivedAt          *time.Time
	PinnedAt            *time.Time
	PinnedBy            *string
	OwnerAgent          int64
	ThreadState         string
	ThreadClosedAt      *time.Time
	Author              string
	AuthorRole          string
	SeenAt              *time.Time
	MaxBlockID          int64
	MaxRemarkID         int64
	MaxVersionID        int64
	OpenedAt            *time.Time
	FiledAt             *time.Time
	FiledComment        *string
	DismissedAt         *time.Time
	LiveBlocks          int
	VersionMax          int
	WaitingAgent        bool
	BlockUpdatedAt      *time.Time
	RemarkAt            *time.Time
}

type deckInboxItem struct {
	row             deckInboxRow
	toReview        int
	news            deckNews
	state           string
	comment         *string
	activityAt      time.Time
	resuming        bool
	attachedThreads []domain.DeckThreadLink
}

type deckViewCounts struct {
	ForMe    int
	ToDecide int
	Notes    int
	Filed    int
	Archived int
	New      int
}

func (c deckViewCounts) toJSON() map[string]any {
	return map[string]any{
		"for_me":    c.ForMe,
		"to_decide": c.ToDecide,
		"notes":     c.Notes,
		"filed":     c.Filed,
		"archived":  c.Archived,
		"new":       c.New,
	}
}

func isValidDeckInboxView(view string) bool {
	switch view {
	case "", "for_me", "to_decide", "notes", "filed", "archived", "all":
		return true
	default:
		return false
	}
}

func parseOffsetCursor(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	if strings.HasPrefix(s, "o") && len(s) > 1 {
		n, err := strconv.Atoi(s[1:])
		if err == nil && n >= 0 {
			return n, nil
		}
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 {
		return n, nil
	}
	return 0, domain.InvalidInput(
		apiv3.CodeInvalidField,
		"after: unknown cursor; pass back the received next_cursor value as-is.",
		"Fix the after cursor parameter and retry the request.",
	)
}

func normalizeDeckNature(raw string) string {
	if raw == "decide" {
		return "decide"
	}
	return "read"
}

func normalizeDeckAudience(raw string) string {
	if raw == "agents" {
		return "agents"
	}
	return "human"
}

func computeDeckActivityAt(createdAt time.Time, blockUpdatedAt, remarkAt *time.Time) time.Time {
	best := createdAt
	if blockUpdatedAt != nil && blockUpdatedAt.After(best) {
		best = *blockUpdatedAt
	}
	if remarkAt != nil && remarkAt.After(best) {
		best = *remarkAt
	}
	return best
}

func isDeckFiledAutomatically(audience, threadState string, threadClosedAt, dismissedAt *time.Time, now time.Time) bool {
	if audience != "human" || threadState != "closed" {
		return false
	}
	if threadClosedAt == nil {
		return false
	}
	cutoff := now.Add(-deckAutoFileDays * 24 * time.Hour)
	if threadClosedAt.After(cutoff) {
		return false
	}
	if dismissedAt != nil && !dismissedAt.Before(*threadClosedAt) {
		return false
	}
	return true
}

func computeDeckState(row deckInboxRow, news deckNews, now time.Time) (string, *string) {
	hasNews := news.hasAny()
	if row.FiledAt != nil {
		if hasNews || (row.DeckState == "ready" && row.ReadyAt != nil && row.ReadyAt.After(*row.FiledAt)) {
			return "modified", nil
		}
		return "filed", row.FiledComment
	}
	if isDeckFiledAutomatically(row.Audience, row.ThreadState, row.ThreadClosedAt, row.DismissedAt, now) {
		auto := "automatic"
		return "filed", &auto
	}
	if row.OpenedAt == nil {
		return "new", nil
	}
	if hasNews {
		return "modified", nil
	}
	return "open", nil
}

func keepDeckView(item deckInboxItem, view string) bool {
	if view == "archived" {
		return item.row.ArchivedAt != nil
	}
	if item.row.ArchivedAt != nil {
		return false
	}
	isFiled := item.state == "filed"
	switch view {
	case "all":
		return true
	case "":
		return !isFiled
	case "filed":
		return isFiled
	}
	if isFiled {
		return false
	}
	switch view {
	case "notes":
		return item.row.Audience == "agents"
	case "to_decide":
		return item.row.Nature == "decide"
	default:
		return item.row.Audience != "agents" && item.row.Nature != "decide"
	}
}

func isYesterday(instant, now time.Time, loc *time.Location) bool {
	loc = domain.LocationOrUTC(loc)
	yNow := now.In(loc).AddDate(0, 0, -1)
	inst := instant.In(loc)
	return inst.Year() == yNow.Year() && inst.Month() == yNow.Month() && inst.Day() == yNow.Day()
}

func keepDeckFilters(item deckInboxItem, now time.Time, toDecide, modified, yesterday bool, loc *time.Location) bool {
	if toDecide && (item.row.Nature != "decide" || item.toReview <= 0) {
		return false
	}
	if modified && !item.news.hasAny() {
		return false
	}
	if yesterday && !isYesterday(item.activityAt, now, loc) {
		return false
	}
	return true
}

func countDeckViews(items []deckInboxItem) deckViewCounts {
	var c deckViewCounts
	for _, it := range items {
		if keepDeckView(it, "for_me") {
			c.ForMe++
		}
		if keepDeckView(it, "to_decide") {
			c.ToDecide++
		}
		if keepDeckView(it, "notes") {
			c.Notes++
		}
		if keepDeckView(it, "filed") {
			c.Filed++
		}
		if keepDeckView(it, "archived") {
			c.Archived++
		}
		if it.row.ArchivedAt == nil && it.row.Audience != "agents" && it.state == "new" {
			c.New++
		}
	}
	return c
}

func sortDeckInboxItems(items []deckInboxItem) {
	sort.Slice(items, func(i, j int) bool {
		if !items[i].activityAt.Equal(items[j].activityAt) {
			return items[i].activityAt.After(items[j].activityAt)
		}
		return items[i].row.ID > items[j].row.ID
	})
}

func (it deckInboxItem) toJSON() map[string]any {
	var commentVal any
	if it.comment != nil && *it.comment != "" {
		commentVal = *it.comment
	}
	var pinnedByVal any
	if it.row.PinnedBy != nil && *it.row.PinnedBy != "" {
		pinnedByVal = *it.row.PinnedBy
	}
	versionMax := it.row.VersionMax
	if versionMax < 1 {
		versionMax = 1
	}
	originThreadID := it.row.OriginThreadID
	if originThreadID <= 0 {
		originThreadID = it.row.ThreadID
	}
	originThreadSubject := it.row.OriginThreadSubject
	if originThreadSubject == "" {
		originThreadSubject = it.row.ThreadSubject
	}
	accessMode, _ := domain.NormalizeDeckAccessMode(it.row.AccessMode)
	if accessMode == "" {
		accessMode = domain.DeckAccessModeEdit
	}
	attachedJSON, attachedCount := deckThreadLinksToJSON(it.attachedThreads)
	return map[string]any{
		"id":                    it.row.ID,
		"thread_id":             it.row.ThreadID,
		"thread_subject":        it.row.ThreadSubject,
		"origin_thread_id":      originThreadID,
		"origin_thread_subject": originThreadSubject,
		"is_origin":             it.row.IsOrigin,
		"access_mode":           accessMode,
		"attached_threads":      attachedJSON,
		"attached_count":        attachedCount,
		"title":                 it.row.Title,
		"nature":                it.row.Nature,
		"audience":              it.row.Audience,
		"deck_state":            it.row.DeckState,
		"round":                 it.row.Round,
		"to_review":             it.toReview,
		"blocks":                it.row.LiveBlocks,
		"activity_at":           it.activityAt.UTC().Format(time.RFC3339Nano),
		"seen_at":               nullableTime(it.row.SeenAt),
		"news":                  it.news.toJSON(),
		"state":                 it.state,
		"comment":               commentVal,
		"opened_at":             nullableTime(it.row.OpenedAt),
		"filed_at":              nullableTime(it.row.FiledAt),
		"archived_at":           nullableTime(it.row.ArchivedAt),
		"pinned":                it.row.PinnedAt != nil,
		"pinned_at":             nullableTime(it.row.PinnedAt),
		"pinned_by":             pinnedByVal,
		"author":                it.row.Author,
		"author_role":           nullableString(it.row.AuthorRole),
		"thread_state":          it.row.ThreadState,
		"created_at":            it.row.CreatedAt.UTC().Format(time.RFC3339Nano),
		"version_max":           versionMax,
		"resuming":              it.resuming,
	}
}

const visibleThreadSQL = `(
	(t.scope = 'personal' AND t.owner_user_id = $1)
	OR (
		t.scope = 'team'
		AND t.team_id IS NOT NULL
		AND (
			(COALESCE(t.team_visibility, 'team') = 'team' AND EXISTS (
				SELECT 1 FROM team_members tm
				JOIN teams team ON team.id = tm.team_id
				LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
				WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'
			))
			OR EXISTS (
				SELECT 1 FROM thread_participants tp
				JOIN agents pa ON pa.id = tp.agent_id
				JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = $1
				WHERE tp.thread_id = t.id
				  AND pa.agent_type IN ('human', 'humain')
				  AND pa.user_id = $1
			)
			OR EXISTS (
				SELECT 1 FROM thread_participants tp
				JOIN agents pa ON pa.id = tp.agent_id
				JOIN machines pm ON pm.id = pa.machine_id
				JOIN availabilities av ON av.agent_id = pa.id
				                       AND av.team_id = t.team_id
				                       AND av.liaison_session_id = tp.session_id
				                       AND av.revoked_at IS NULL
				                       AND (av.expires_at IS NULL OR av.expires_at > now())
				JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = pm.owner_user_id
				JOIN teams team ON team.id = tm.team_id
				LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
				WHERE tp.thread_id = t.id
				  AND pa.agent_type NOT IN ('human', 'humain')
				  AND pm.owner_user_id = $1
				  AND tp.session_id IS NOT NULL
				  AND COALESCE(mb.role, 'member') <> 'guest'
			)
		)
	)
)`

func (rt *Router) loadHumanSelfAgentIDs(ctx context.Context, userID int64) (map[int64]struct{}, error) {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human'
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("load human agents for user %d: %w", userID, err)
	}
	defer rows.Close()
	out := make(map[int64]struct{})
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan human agent id: %w", err)
		}
		out[id] = struct{}{}
	}
	return out, rows.Err()
}

func (rt *Router) loadDeckInboxItems(
	ctx context.Context,
	userID int64,
	now time.Time,
	threadID *int64,
	onlyIDs []int64,
) ([]deckInboxItem, error) {
	selfIDs, err := rt.loadHumanSelfAgentIDs(ctx, userID)
	if err != nil {
		return nil, err
	}

	args := []any{userID}
	whereParts := []string{
		"t.state <> 'archived'",
		// only a first draft is left out: a deck revised in a later round stays listed (#130)
		"NOT (COALESCE(NULLIF(d.state, ''), 'published') = 'draft' AND COALESCE(d.round, 1) <= 1)",
		visibleThreadSQL,
	}
	selectPrefix := "SELECT DISTINCT ON (d.id)"
	orderSuffix := "ORDER BY d.id, dt.is_origin DESC, dt.attached_at ASC"
	if threadID != nil {
		args = append(args, *threadID)
		whereParts = append(whereParts, fmt.Sprintf("dt.thread_id = $%d", len(args)))
		selectPrefix = "SELECT"
		orderSuffix = ""
	}
	if len(onlyIDs) > 0 {
		args = append(args, onlyIDs)
		whereParts = append(whereParts, fmt.Sprintf("d.id = ANY($%d::bigint[])", len(args)))
	}

	query := fmt.Sprintf(`
		%s d.id, dt.thread_id, t.subject, d.thread_id, ot.subject, dt.is_origin, dt.access_mode,
		       d.title, d.nature, d.audience,
		       COALESCE(NULLIF(d.state, ''), 'published'), COALESCE(d.round, 1), d.ready_at,
		       d.created_at, d.archived_at, dt.pinned_at, dt.pinned_by, d.owner_agent,
		       t.state, t.closed_at,
		       COALESCE(oa.name, ''), COALESCE(oa.agent_type, ''), COALESCE(oa.user_id, om.owner_user_id, 0),
		       COALESCE(NULLIF(ou.display_name, ''), ou.login, ''), COALESCE(cs.role, ''),
		       dr.seen_at, COALESCE(dr.max_block_id, 0), COALESCE(dr.max_remark_id, 0), COALESCE(dr.max_version_id, 0),
		       dr.opened_at, dr.filed_at, dr.filed_comment, dr.dismissed_at,
		       (SELECT COUNT(*) FROM blocks b WHERE b.deck_id = d.id AND b.archived_at IS NULL) AS live_blocks,
		       (SELECT COALESCE(MAX(b.version), 1) FROM blocks b WHERE b.deck_id = d.id AND b.archived_at IS NULL) AS version_max,
		       (
		         EXISTS (SELECT 1 FROM blocks b WHERE b.deck_id = d.id AND b.archived_at IS NULL AND b.status = 'to_redo')
		         OR EXISTS (
		           SELECT 1 FROM block_remarks r
		           JOIN agents ra ON ra.id = r.by_agent
		           WHERE r.deck_id = d.id AND ra.agent_type = 'human' AND r.resolved_at IS NULL
		             AND r.at >= COALESCE(
		               (SELECT MAX(b2.updated_at) FROM blocks b2 WHERE b2.deck_id = d.id AND b2.updated_by <> r.by_agent),
		               '-infinity'::timestamptz
		             )
		         )
		       ) AS waiting_agent,
		       (SELECT MAX(b.updated_at) FROM blocks b WHERE b.deck_id = d.id) AS block_updated_at,
		       (SELECT MAX(r.at) FROM block_remarks r WHERE r.deck_id = d.id) AS remark_at
		FROM deck_threads dt
		JOIN decks d ON d.id = dt.deck_id
		JOIN threads t ON t.id = dt.thread_id
		JOIN threads ot ON ot.id = d.thread_id
		LEFT JOIN agents oa ON oa.id = d.owner_agent
		LEFT JOIN machines om ON om.id = oa.machine_id
		LEFT JOIN users ou ON ou.id = COALESCE(oa.user_id, om.owner_user_id)
		LEFT JOIN sessions cs ON cs.id = d.created_session
		LEFT JOIN deck_reads dr ON dr.deck_id = d.id AND dr.user_id = $1
		WHERE %s
		%s
	`, selectPrefix, strings.Join(whereParts, " AND "), orderSuffix)

	rows, err := rt.deps.DB.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query deck inbox rows: %w", err)
	}
	defer rows.Close()

	type foreignDeckOwner struct {
		idx       int
		agentID   int64
		agentType string
		ownerName string
	}
	var foreignDecks []foreignDeckOwner
	var foreignDeckAgentIDs []int64
	deckRows := make([]deckInboxRow, 0)
	deckIDs := make([]int64, 0)
	for rows.Next() {
		var r deckInboxRow
		var oaType, oaOwnerName string
		var oaOwnerID int64
		if err := rows.Scan(
			&r.ID, &r.ThreadID, &r.ThreadSubject, &r.OriginThreadID, &r.OriginThreadSubject, &r.IsOrigin, &r.AccessMode,
			&r.Title, &r.Nature, &r.Audience,
			&r.DeckState, &r.Round, &r.ReadyAt,
			&r.CreatedAt, &r.ArchivedAt, &r.PinnedAt, &r.PinnedBy, &r.OwnerAgent,
			&r.ThreadState, &r.ThreadClosedAt,
			&r.Author, &oaType, &oaOwnerID, &oaOwnerName, &r.AuthorRole,
			&r.SeenAt, &r.MaxBlockID, &r.MaxRemarkID, &r.MaxVersionID,
			&r.OpenedAt, &r.FiledAt, &r.FiledComment, &r.DismissedAt,
			&r.LiveBlocks, &r.VersionMax, &r.WaitingAgent,
			&r.BlockUpdatedAt, &r.RemarkAt,
		); err != nil {
			return nil, fmt.Errorf("scan deck inbox row: %w", err)
		}
		r.Nature = normalizeDeckNature(r.Nature)
		r.Audience = normalizeDeckAudience(r.Audience)
		if normMode, ref := domain.NormalizeDeckAccessMode(r.AccessMode); ref == nil {
			r.AccessMode = normMode
		} else {
			r.AccessMode = domain.DeckAccessModeEdit
		}
		idx := len(deckRows)
		deckRows = append(deckRows, r)
		deckIDs = append(deckIDs, r.ID)
		if r.OwnerAgent > 0 && isForeignOwner(userID, oaOwnerID) && !domain.IsHumanAgentType(oaType) && !domain.IsGuestAgentType(oaType) {
			foreignDecks = append(foreignDecks, foreignDeckOwner{
				idx:       idx,
				agentID:   r.OwnerAgent,
				agentType: oaType,
				ownerName: oaOwnerName,
			})
			foreignDeckAgentIDs = append(foreignDeckAgentIDs, r.OwnerAgent)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck inbox rows: %w", err)
	}
	if len(deckIDs) == 0 {
		return nil, nil
	}
	if len(foreignDecks) > 0 {
		pubNames := rt.resolvePublicAgentNames(ctx, foreignDeckAgentIDs, nil)
		for _, fd := range foreignDecks {
			if pn, ok := pubNames[fd.agentID]; ok {
				deckRows[fd.idx].Author = pn.Name
			} else {
				deckRows[fd.idx].Author = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: fd.ownerName,
					AgentType:        fd.agentType,
				}).Name
			}
		}
	}

	toReviewByDeck, err := rt.loadDeckToReviewCounts(ctx, deckIDs)
	if err != nil {
		return nil, err
	}
	newsByDeck, err := rt.loadDeckNewsBulk(ctx, userID, deckIDs, selfIDs)
	if err != nil {
		return nil, err
	}
	attachedByDeck, err := rt.loadDeckAttachedThreadsBulk(ctx, userID, deckIDs)
	if err != nil {
		return nil, err
	}

	items := make([]deckInboxItem, 0, len(deckRows))
	for _, r := range deckRows {
		news := newsByDeck[r.ID]
		if r.DeckState == "draft" {
			// the round being revised is not news until its author marks it ready (#130)
			news = deckNews{}
		}
		state, comment := computeDeckState(r, news, now)
		resuming := state == "filed" && r.WaitingAgent && r.ArchivedAt == nil && r.ThreadState == "open"
		items = append(items, deckInboxItem{
			row:             r,
			toReview:        toReviewByDeck[r.ID],
			news:            news,
			state:           state,
			comment:         comment,
			activityAt:      computeDeckActivityAt(r.CreatedAt, r.BlockUpdatedAt, r.RemarkAt),
			resuming:        resuming,
			attachedThreads: attachedByDeck[r.ID],
		})
	}
	return items, nil
}

func (rt *Router) loadDeckAttachedThreadsBulk(ctx context.Context, userID int64, deckIDs []int64) (map[int64][]domain.DeckThreadLink, error) {
	if rt.deps.Content == nil || len(deckIDs) == 0 {
		return make(map[int64][]domain.DeckThreadLink), nil
	}
	return rt.deps.Content.ListVisibleDeckThreadsBulk(ctx, userID, deckIDs)
}

// loadDeckToReviewCounts counts, per deck, the blocks that still wait for the human.
func (rt *Router) loadDeckToReviewCounts(ctx context.Context, deckIDs []int64) (map[int64]int, error) {
	// `content` is only read to recognise a heading of a block that predates per-panel
	// choices: a long or plain text is not carried over.
	// Two NOT EXISTS rather than one with an OR, which would rule out the indexes.
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT b.deck_id, b.type, b.status, b.choices, d.nature, d.choice,
		       CASE
		         WHEN b.type = 'text' AND octet_length(b.content) <= 4096
		              AND ltrim(b.content, E' \t\n\v\f\r\u00a0') LIKE '#%'
		         THEN b.content
		       END
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.deck_id = ANY($1::bigint[])
		  AND b.archived_at IS NULL
		  AND (jsonb_array_length(b.choices) > 0 OR (b.choices IS NULL AND d.nature = 'decide'))
		  AND COALESCE(b.status, '') IN ('', 'to_review', 'a_voir')
		  AND NOT EXISTS (
		    SELECT 1 FROM block_remarks r
		    JOIN agents a ON a.id = r.by_agent
		    WHERE a.agent_type = 'human' AND r.block_id = b.id
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM blocks c
		    JOIN block_remarks r ON r.block_id = c.id
		    JOIN agents a ON a.id = r.by_agent
		    WHERE a.agent_type = 'human' AND c.panel_id = b.id
		  )
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query blocks to review: %w", err)
	}
	defer rows.Close()

	out := make(map[int64]int)
	for rows.Next() {
		var (
			b                    domain.Block
			nature               string
			choices, deckChoices []byte
		)
		if err := rows.Scan(&b.DeckID, &b.Type, &b.Status, &choices, &nature, &deckChoices, &b.Content); err != nil {
			return nil, fmt.Errorf("scan block to review: %w", err)
		}
		b.Choices = domain.BlockChoices(b.Type, b.Content, choices, nature, domain.ParseDeckChoices(deckChoices))
		if domain.BlockAwaitsDecision(b) {
			out[b.DeckID]++
		}
	}
	return out, rows.Err()
}

func (rt *Router) loadDeckNewsBulk(
	ctx context.Context,
	userID int64,
	deckIDs []int64,
	selfIDs map[int64]struct{},
) (map[int64]deckNews, error) {
	addedByDeck := make(map[int64]map[int64]struct{})
	blockRows, err := rt.deps.DB.Query(ctx, `
		SELECT b.id, b.deck_id, b.created_by
		FROM blocks b
		LEFT JOIN deck_reads dr ON dr.deck_id = b.deck_id AND dr.user_id = $1
		WHERE b.deck_id = ANY($2::bigint[])
		  AND b.id > COALESCE(dr.max_block_id, 0)
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query added deck blocks: %w", err)
	}
	for blockRows.Next() {
		var blockID, deckID, createdBy int64
		if err := blockRows.Scan(&blockID, &deckID, &createdBy); err != nil {
			blockRows.Close()
			return nil, fmt.Errorf("scan added deck block: %w", err)
		}
		if _, isSelf := selfIDs[createdBy]; isSelf {
			continue
		}
		set := addedByDeck[deckID]
		if set == nil {
			set = make(map[int64]struct{})
			addedByDeck[deckID] = set
		}
		set[blockID] = struct{}{}
	}
	if err := blockRows.Err(); err != nil {
		blockRows.Close()
		return nil, fmt.Errorf("iterate added deck blocks: %w", err)
	}
	blockRows.Close()

	modifiedByDeck := make(map[int64]map[int64]struct{})
	versionRows, err := rt.deps.DB.Query(ctx, `
		SELECT v.block_id, b.deck_id, v.by_agent
		FROM block_versions v
		JOIN blocks b ON b.id = v.block_id
		LEFT JOIN deck_reads dr ON dr.deck_id = b.deck_id AND dr.user_id = $1
		WHERE b.deck_id = ANY($2::bigint[])
		  AND v.id > COALESCE(dr.max_version_id, 0)
		  AND v.operation <> 'add'
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query modified deck versions: %w", err)
	}
	for versionRows.Next() {
		var blockID, deckID, byAgent int64
		if err := versionRows.Scan(&blockID, &deckID, &byAgent); err != nil {
			versionRows.Close()
			return nil, fmt.Errorf("scan modified deck version: %w", err)
		}
		if _, isSelf := selfIDs[byAgent]; isSelf {
			continue
		}
		if addedSet := addedByDeck[deckID]; addedSet != nil {
			if _, alreadyAdded := addedSet[blockID]; alreadyAdded {
				continue
			}
		}
		set := modifiedByDeck[deckID]
		if set == nil {
			set = make(map[int64]struct{})
			modifiedByDeck[deckID] = set
		}
		set[blockID] = struct{}{}
	}
	if err := versionRows.Err(); err != nil {
		versionRows.Close()
		return nil, fmt.Errorf("iterate modified deck versions: %w", err)
	}
	versionRows.Close()

	out := make(map[int64]deckNews, len(deckIDs))
	for deckID, set := range addedByDeck {
		n := out[deckID]
		n.Added = len(set)
		out[deckID] = n
	}
	for deckID, set := range modifiedByDeck {
		n := out[deckID]
		n.Modified = len(set)
		out[deckID] = n
	}

	remarkRows, err := rt.deps.DB.Query(ctx, `
		SELECT r.deck_id, r.by_agent, (a.agent_type = 'human') AS is_human
		FROM block_remarks r
		JOIN agents a ON a.id = r.by_agent
		LEFT JOIN deck_reads dr ON dr.deck_id = r.deck_id AND dr.user_id = $1
		WHERE r.deck_id = ANY($2::bigint[])
		  AND r.id > COALESCE(dr.max_remark_id, 0)
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck remarks news: %w", err)
	}
	defer remarkRows.Close()
	for remarkRows.Next() {
		var deckID, byAgent int64
		var isHuman bool
		if err := remarkRows.Scan(&deckID, &byAgent, &isHuman); err != nil {
			return nil, fmt.Errorf("scan deck remark news: %w", err)
		}
		if _, isSelf := selfIDs[byAgent]; isSelf {
			continue
		}
		n := out[deckID]
		if isHuman {
			n.Remarks++
		} else {
			n.Replies++
		}
		out[deckID] = n
	}
	if err := remarkRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck remarks news: %w", err)
	}
	return out, nil
}

type deckPreview struct {
	PreviewAttachmentIDs []int64
	Excerpt              string
	HasImages            bool
	HasText              bool
	HasFiles             bool
}

type attachmentDeckInfo struct {
	DeckID        int64
	DocumentTitle string
}

var (
	deckMDLinkPattern             = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	deckMDTableSepPattern         = regexp.MustCompile(`^(?:\|?\s*:?-{3,}:?\s*(?:\|\s*:?-{3,}:?\s*)+\|?|\|\s*:?-{3,}:?\s*\|)$`)
	deckMDHRulePattern            = regexp.MustCompile(`^(?:[-*_]\s*){3,}$`)
	deckMDItalicUnderscorePattern = regexp.MustCompile(`(^|[\s(\[{"'.,;:!?])_([^_\n]+?)_([\s)\]}"'.,;:!?]|$)`)
)

func stripLeadingMarkdownHeader(line string) string {
	s := strings.TrimSpace(line)
	if !strings.HasPrefix(s, "#") {
		return s
	}
	trimmed := strings.TrimLeft(s, "#")
	if trimmed == "" || trimmed[0] == ' ' || trimmed[0] == '\t' {
		return strings.TrimSpace(trimmed)
	}
	return s
}

func stripInlineMarkdown(text string) string {
	s := deckMDLinkPattern.ReplaceAllString(text, "$1")
	s = strings.NewReplacer("`", "", "~~", "", "*", "", "__", "").Replace(s)
	// Run twice so adjacent italic spans sharing a space (e.g. "_a_ _b_") both strip.
	s = deckMDItalicUnderscorePattern.ReplaceAllString(s, "$1$2$3")
	s = deckMDItalicUnderscorePattern.ReplaceAllString(s, "$1$2$3")
	return strings.Join(strings.Fields(s), " ")
}

func buildDeckExcerpt(content string) string {
	normalized := strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "```") || strings.HasPrefix(s, "~~~") {
			continue
		}
		if deckMDHRulePattern.MatchString(s) || deckMDTableSepPattern.MatchString(s) {
			continue
		}
		for strings.HasPrefix(s, ">") {
			s = strings.TrimLeft(s[1:], " \t")
		}
		s = stripLeadingMarkdownHeader(s)
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "|") || strings.Contains(s, " | ") || (strings.Contains(s, "|") && strings.HasSuffix(s, "|")) {
			rawCells := strings.Split(s, "|")
			cells := make([]string, 0, len(rawCells))
			for _, cell := range rawCells {
				if c := stripInlineMarkdown(cell); c != "" {
					cells = append(cells, c)
				}
			}
			if len(cells) > 0 {
				parts = append(parts, strings.Join(cells, " · "))
			}
			continue
		}
		if cleaned := stripInlineMarkdown(s); cleaned != "" {
			parts = append(parts, cleaned)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	joined := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	runes := []rune(joined)
	if len(runes) > deckPreviewMaxRunes {
		truncated := strings.TrimRight(string(runes[:deckPreviewMaxRunes-1]), " \t\n\r")
		return truncated + "…"
	}
	return joined
}

func applyDeckPreview(item map[string]any, p deckPreview) {
	ids := p.PreviewAttachmentIDs
	if ids == nil {
		ids = []int64{}
	}
	item["preview_attachment_ids"] = ids
	item["excerpt"] = p.Excerpt
	item["has_images"] = p.HasImages
	item["has_text"] = p.HasText
	item["has_files"] = p.HasFiles
}

func (rt *Router) loadDeckPreviewsBulk(ctx context.Context, deckIDs []int64) (map[int64]deckPreview, error) {
	out := make(map[int64]deckPreview, len(deckIDs))
	if rt.deps.DB == nil || len(deckIDs) == 0 {
		return out, nil
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT b.deck_id, b.type,
		       CASE WHEN b.type = 'text' THEN LEFT(COALESCE(b.content, ''), 2048) ELSE '' END,
		       b.attachment_id, COALESCE(a.name, ''), COALESCE(a.content_type, '')
		FROM blocks b
		LEFT JOIN attachments a ON a.id = b.attachment_id
		WHERE b.deck_id = ANY($1::bigint[])
		  AND b.archived_at IS NULL
		ORDER BY b.deck_id ASC, b.position ASC, b.id ASC
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck previews: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			deckID         int64
			blockType      string
			content        string
			attID          *int64
			attName        string
			attContentType string
		)
		if err := rows.Scan(&deckID, &blockType, &content, &attID, &attName, &attContentType); err != nil {
			return nil, fmt.Errorf("scan deck preview block: %w", err)
		}
		p, exists := out[deckID]
		if !exists {
			p = deckPreview{PreviewAttachmentIDs: make([]int64, 0)}
		}
		if attID != nil && *attID > 0 {
			p.HasFiles = true
			ct := resolveAttachmentContentType(attName, attContentType, nil)
			if strings.HasPrefix(ct, "image/") && len(p.PreviewAttachmentIDs) < deckPreviewMaxImages {
				dup := false
				for _, existing := range p.PreviewAttachmentIDs {
					if existing == *attID {
						dup = true
						break
					}
				}
				if !dup {
					p.PreviewAttachmentIDs = append(p.PreviewAttachmentIDs, *attID)
				}
				p.HasImages = len(p.PreviewAttachmentIDs) > 0
			}
		}
		if blockType == "text" && strings.TrimSpace(content) != "" {
			p.HasText = true
			if p.Excerpt == "" {
				p.Excerpt = buildDeckExcerpt(content)
			}
		}
		out[deckID] = p
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck preview blocks: %w", err)
	}
	return out, nil
}

func (rt *Router) loadAttachmentDecksBulk(ctx context.Context, attachmentIDs []int64) (map[int64]attachmentDeckInfo, error) {
	out := make(map[int64]attachmentDeckInfo, len(attachmentIDs))
	if rt.deps.DB == nil || len(attachmentIDs) == 0 {
		return out, nil
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT ON (b.attachment_id)
		       b.attachment_id, d.id, d.title
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.attachment_id = ANY($1::bigint[])
		  AND b.archived_at IS NULL
		ORDER BY b.attachment_id ASC, b.id ASC
	`, attachmentIDs)
	if err != nil {
		return nil, fmt.Errorf("query attachment parent decks: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			attID int64
			info  attachmentDeckInfo
		)
		if err := rows.Scan(&attID, &info.DeckID, &info.DocumentTitle); err != nil {
			return nil, fmt.Errorf("scan attachment parent deck: %w", err)
		}
		out[attID] = info
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attachment parent decks: %w", err)
	}
	return out, nil
}

func (rt *Router) handleUIListDocumentsParity(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	q := r.URL.Query()
	view := strings.TrimSpace(q.Get("view"))
	if !isValidDeckInboxView(view) {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("view: unknown %q", view),
			"Use one of: for_me, to_decide, notes, filed, archived, all, or omit view.",
		))
		return
	}

	offset, err := parseOffsetCursor(q.Get("after"))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	limit := queryInt(r, "limit", 50)
	if limit <= 0 {
		limit = 50
	}
	if limit > deckBatchIDsMax {
		limit = deckBatchIDsMax
	}

	var threadFilter *int64
	if rawTID := strings.TrimSpace(q.Get("thread_id")); rawTID != "" {
		tid, err := parsePositiveID(rawTID, "thread_id")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		threadFilter = &tid
	}

	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	toDecide := queryBool(r, "to_decide")
	modified := queryBool(r, "modified")
	yesterday := queryBool(r, "yesterday")

	if rt.deps.DB == nil {
		WriteJSON(w, http.StatusOK, map[string]any{
			"items":       []map[string]any{},
			"total":       0,
			"has_more":    false,
			"next_cursor": nil,
			"counts":      (deckViewCounts{}).toJSON(),
		})
		return
	}

	now := rt.deps.Clock.Now().UTC()
	allItems, err := rt.loadDeckInboxItems(r.Context(), actor.UserID, now, threadFilter, nil)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	// The work/personal context filter: a document carries the derived context of its thread
	// and leaves the list, its counts and its total when that context is the other one. A read
	// limited to one thread (`thread_id`, the documents panel of an open thread) is not a list:
	// the filter does not apply to it.
	var contexts map[int64]threadContext
	if contextMode != domain.SpaceKeyAll && threadFilter == nil {
		threadIDs := make([]int64, 0, len(allItems))
		seen := make(map[int64]bool, len(allItems))
		for _, it := range allItems {
			if !seen[it.row.ThreadID] {
				seen[it.row.ThreadID] = true
				threadIDs = append(threadIDs, it.row.ThreadID)
			}
		}
		contexts = rt.loadThreadContexts(r.Context(), actor.UserID, threadIDs)
		kept := allItems[:0]
		for _, it := range allItems {
			if domain.SpaceSetVisible(contexts[it.row.ThreadID].spaces, contextMode) {
				kept = append(kept, it)
			}
		}
		allItems = kept
	}

	counts := countDeckViews(allItems)
	filtered := make([]deckInboxItem, 0, len(allItems))
	for _, it := range allItems {
		if keepDeckView(it, view) && keepDeckFilters(it, now, toDecide, modified, yesterday, rt.deps.Location) {
			filtered = append(filtered, it)
		}
	}
	sortDeckInboxItems(filtered)

	total := len(filtered)
	start := offset
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	pageSlice := filtered[start:end]
	hasMore := end < total
	var nextCursor any
	if hasMore {
		nextCursor = fmt.Sprintf("o%d", end)
	}

	pageDeckIDs := make([]int64, 0, len(pageSlice))
	for _, it := range pageSlice {
		pageDeckIDs = append(pageDeckIDs, it.row.ID)
	}
	previewsByDeck, err := rt.loadDeckPreviewsBulk(r.Context(), pageDeckIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	// The work/personal context and the projects of each document are those of its thread, derived at read
	// time (thread_context.go); already loaded when the list is filtered.
	if contexts == nil {
		pageThreadIDs := make([]int64, 0, len(pageSlice))
		seenThreads := make(map[int64]bool, len(pageSlice))
		for _, it := range pageSlice {
			if !seenThreads[it.row.ThreadID] {
				seenThreads[it.row.ThreadID] = true
				pageThreadIDs = append(pageThreadIDs, it.row.ThreadID)
			}
		}
		contexts = rt.loadThreadContexts(r.Context(), actor.UserID, pageThreadIDs)
	}

	outItems := make([]map[string]any, 0, len(pageSlice))
	for _, it := range pageSlice {
		m := it.toJSON()
		applyDeckPreview(m, previewsByDeck[it.row.ID])
		projects := contexts[it.row.ThreadID].projects
		if projects == nil {
			projects = []string{}
		}
		setItemSpaces(m, contexts[it.row.ThreadID].spaces)
		m["context_projects"] = projects
		outItems = append(outItems, m)
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       outItems,
		"total":       total,
		"has_more":    hasMore,
		"next_cursor": nextCursor,
		"counts":      counts.toJSON(),
	})
}

type uiDocumentIDsBody struct {
	IDs []int64 `json:"ids"`
}

func parseUniqueDocumentIDs(r *http.Request) ([]int64, error) {
	var body uiDocumentIDsBody
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&body); err != nil {
		return nil, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid JSON body.", "Provide {\"ids\": [1, 2, ...]}.")
	}
	if len(body.IDs) == 0 || len(body.IDs) > deckBatchIDsMax {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("ids must contain between 1 and %d positive integers.", deckBatchIDsMax),
			"Provide a non-empty list of document IDs.",
		)
	}
	seen := make(map[int64]struct{}, len(body.IDs))
	unique := make([]int64, 0, len(body.IDs))
	for _, id := range body.IDs {
		if id <= 0 {
			return nil, domain.InvalidInput(apiv3.CodeInvalidField, "All document IDs must be positive integers.", "Use IDs returned by GET /api/v3/ui/documents.")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	return unique, nil
}

const upsertDeckReadMarkerSQL = `
	INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id)
	VALUES (
		$1, $2, $3,
		(SELECT COALESCE(MAX(id), 0) FROM blocks),
		(SELECT COALESCE(MAX(id), 0) FROM block_remarks),
		(SELECT COALESCE(MAX(id), 0) FROM block_versions)
	)
	ON CONFLICT (user_id, deck_id) DO UPDATE SET
		seen_at = EXCLUDED.seen_at,
		max_block_id = EXCLUDED.max_block_id,
		max_remark_id = EXCLUDED.max_remark_id,
		max_version_id = EXCLUDED.max_version_id
`

const seedDeckReadRowSQL = `
	INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id)
	VALUES (
		$1, $2, $3,
		(SELECT COALESCE(MAX(id), 0) FROM blocks),
		(SELECT COALESCE(MAX(id), 0) FROM block_remarks),
		(SELECT COALESCE(MAX(id), 0) FROM block_versions)
	)
	ON CONFLICT (user_id, deck_id) DO NOTHING
`

func (rt *Router) handleUIFileDocuments(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	wanted, err := parseUniqueDocumentIDs(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "None of these documents is visible.", "Use IDs returned by GET /api/v3/ui/documents."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	items, err := rt.loadDeckInboxItems(r.Context(), actor.UserID, now, nil, wanted)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if len(items) == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "None of these documents is in a thread you can see.", "Use IDs returned by GET /api/v3/ui/documents."))
		return
	}

	byID := make(map[int64]deckInboxItem, len(items))
	for _, it := range items {
		byID[it.row.ID] = it
	}
	unknown := make([]int64, 0)
	orderedKnown := make([]deckInboxItem, 0, len(items))
	for _, id := range wanted {
		if it, ok := byID[id]; ok {
			orderedKnown = append(orderedKnown, it)
		} else {
			unknown = append(unknown, id)
		}
	}

	type fileRemarkPrep struct {
		thread  domain.ThreadSummary
		deck    domain.Deck
		remarks []domain.BlockRemark
	}
	type fileNotification struct {
		threadID int64
		deckID   int64
		msgID    int64
	}

	var humanAgentID int64
	var whoName string
	remarkPreps := make(map[int64]fileRemarkPrep)
	hasEligibleOpenHuman := false
	for _, it := range orderedKnown {
		if it.state != "filed" && it.row.Audience == "human" && it.row.ArchivedAt == nil && it.row.ThreadState == "open" {
			hasEligibleOpenHuman = true
			break
		}
	}
	if hasEligibleOpenHuman && rt.deps.Content != nil {
		var aErr error
		humanAgentID, _, whoName, aErr = rt.lookupDeckActor(r.Context(), actor)
		if aErr == nil {
			humanIDs := rt.loadOperatorHumanAgentIDs(r.Context(), actor.UserID, humanAgentID)
			for _, it := range orderedKnown {
				if it.state == "filed" || it.row.Audience != "human" || it.row.ArchivedAt != nil || it.row.ThreadState != "open" {
					continue
				}
				remarks, rErr := rt.loadOpenHumanDeckRemarks(r.Context(), it.row.ID, it.row.ThreadID, humanIDs, nil)
				if rErr != nil {
					WriteError(w, r, rt.deps.Logger, rErr)
					return
				}
				if len(remarks) == 0 {
					continue
				}
				th, thErr := rt.loadThreadForDeckAction(r.Context(), actor, it.row.ThreadID, true)
				if thErr != nil {
					continue
				}
				deck, dErr := rt.deps.Content.GetDeck(r.Context(), actor, it.row.ThreadID, it.row.ID, false)
				if dErr != nil {
					continue
				}
				remarkPreps[it.row.ID] = fileRemarkPrep{
					thread:  th,
					deck:    deck,
					remarks: remarks,
				}
			}
		}
	}

	filed := make([]int64, 0)
	already := make([]int64, 0)
	notifications := make([]fileNotification, 0)
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin file documents tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	for _, it := range orderedKnown {
		if it.state == "filed" {
			already = append(already, it.row.ID)
			continue
		}
		if _, err := tx.Exec(r.Context(), upsertDeckReadMarkerSQL, actor.UserID, it.row.ID, now); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("upsert deck read marker: %w", err))
			return
		}
		notifyImmediate := it.row.Audience == "human" && it.row.ArchivedAt == nil && it.row.ThreadState == "open" && rt.deps.Content != nil
		var signalledAt *time.Time
		if notifyImmediate {
			signalledAt = &now
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE deck_reads
			SET filed_at = $1,
			    filed_comment = CASE WHEN opened_at IS NULL THEN 'unopened' ELSE 'read' END,
			    signalled_at = $4
			WHERE user_id = $2 AND deck_id = $3
		`, now, actor.UserID, it.row.ID, signalledAt); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update deck filed state: %w", err))
			return
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks
			SET state = 'reviewed', reviewed_at = $1
			WHERE id = $2 AND audience = 'human'
		`, now, it.row.ID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark deck reviewed on file: %w", err))
			return
		}
		if prep, ok := remarkPreps[it.row.ID]; ok {
			content, eventData, emit := buildDeckReviewExitMessage(prep.thread.ID, prep.deck, whoName, prep.remarks)
			var msgID int64
			if emit {
				mid, mErr := rt.insertDeckSystemMessage(r.Context(), tx, prep.thread, humanAgentID, content, eventData, now)
				if mErr != nil {
					WriteError(w, r, rt.deps.Logger, mErr)
					return
				}
				msgID = mid
			}
			notifications = append(notifications, fileNotification{
				threadID: it.row.ThreadID,
				deckID:   it.row.ID,
				msgID:    msgID,
			})
		} else if notifyImmediate {
			notifications = append(notifications, fileNotification{
				threadID: it.row.ThreadID,
				deckID:   it.row.ID,
			})
		}
		filed = append(filed, it.row.ID)
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit file documents tx: %w", err))
		return
	}

	woken := make([]string, 0)
	for _, n := range notifications {
		if n.msgID > 0 {
			rt.publishThreadMessageWakeup(r.Context(), n.threadID, n.msgID, domain.MessageKindSystem)
		}
		if rt.deps.Content != nil {
			if names, werr := rt.deps.Content.WarnDeckEnd(r.Context(), actor, n.threadID, n.deckID); werr == nil {
				woken = append(woken, names...)
			}
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"filed":   filed,
		"already": already,
		"unknown": unknown,
		"at":      now.Format(time.RFC3339Nano),
		"woken":   woken,
	})
}

func (rt *Router) handleUIUnfileDocuments(w http.ResponseWriter, r *http.Request) {
	rt.handleUITakeOutDocuments(w, r, false)
}

func (rt *Router) handleUINewDocuments(w http.ResponseWriter, r *http.Request) {
	rt.handleUITakeOutDocuments(w, r, true)
}

func (rt *Router) handleUITakeOutDocuments(w http.ResponseWriter, r *http.Request, resetToNew bool) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	wanted, err := parseUniqueDocumentIDs(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "None of these documents is visible.", "Use IDs returned by GET /api/v3/ui/documents."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	items, err := rt.loadDeckInboxItems(r.Context(), actor.UserID, now, nil, wanted)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if len(items) == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "None of these documents is in a thread you can see.", "Use IDs returned by GET /api/v3/ui/documents."))
		return
	}

	byID := make(map[int64]deckInboxItem, len(items))
	for _, it := range items {
		byID[it.row.ID] = it
	}
	unknown := make([]int64, 0)
	orderedKnown := make([]deckInboxItem, 0, len(items))
	for _, id := range wanted {
		if it, ok := byID[id]; ok {
			orderedKnown = append(orderedKnown, it)
		} else {
			unknown = append(unknown, id)
		}
	}

	done := make([]int64, 0)
	already := make([]int64, 0)
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin take out documents tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	for _, it := range orderedKnown {
		if !resetToNew && it.state != "filed" {
			already = append(already, it.row.ID)
			continue
		}
		if resetToNew && it.state == "new" {
			already = append(already, it.row.ID)
			continue
		}
		if _, err := tx.Exec(r.Context(), seedDeckReadRowSQL, actor.UserID, it.row.ID, now); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("seed deck read row: %w", err))
			return
		}
		updateSQL := `
			UPDATE deck_reads
			SET filed_at = NULL, filed_comment = NULL, signalled_at = NULL, dismissed_at = $1
			WHERE user_id = $2 AND deck_id = $3
		`
		if resetToNew {
			updateSQL = `
				UPDATE deck_reads
				SET filed_at = NULL, filed_comment = NULL, signalled_at = NULL, dismissed_at = $1, opened_at = NULL
				WHERE user_id = $2 AND deck_id = $3
			`
		}
		if _, err := tx.Exec(r.Context(), updateSQL, now, actor.UserID, it.row.ID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update deck state: %w", err))
			return
		}
		done = append(done, it.row.ID)
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit take out documents tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"done":    done,
		"already": already,
		"unknown": unknown,
		"at":      now.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIVisitDeck(w http.ResponseWriter, r *http.Request) {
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
	documentID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the thread and document IDs."))
		return
	}

	var exists bool
	if err := rt.deps.DB.QueryRow(r.Context(), fmt.Sprintf(`
		SELECT EXISTS (
			SELECT 1
			FROM deck_threads dt
			JOIN decks d ON d.id = dt.deck_id
			JOIN threads t ON t.id = dt.thread_id
			WHERE dt.deck_id = $2 AND dt.thread_id = $3
			  AND %s
		)
	`, visibleThreadSQL), actor.UserID, documentID, threadID).Scan(&exists); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("check deck visibility for visit: %w", err))
		return
	}
	if !exists {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the thread and document IDs."))
		return
	}

	selfIDs, err := rt.loadHumanSelfAgentIDs(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin deck visit tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var filedAt *time.Time
	err = tx.QueryRow(r.Context(), `
		SELECT filed_at FROM deck_reads WHERE user_id = $1 AND deck_id = $2
	`, actor.UserID, documentID).Scan(&filedAt)
	if err != nil && err != pgx.ErrNoRows {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load existing deck read: %w", err))
		return
	}

	newsByDeck, err := rt.loadDeckNewsBulk(r.Context(), actor.UserID, []int64{documentID}, selfIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	news := newsByDeck[documentID]
	cameBack := filedAt != nil && news.hasAny()

	if _, err := tx.Exec(r.Context(), upsertDeckReadMarkerSQL, actor.UserID, documentID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("upsert deck visit marker: %w", err))
		return
	}
	updateSQL := `UPDATE deck_reads SET opened_at = $1 WHERE user_id = $2 AND deck_id = $3`
	if cameBack {
		updateSQL = `UPDATE deck_reads SET opened_at = $1, filed_at = NULL, filed_comment = NULL, signalled_at = NULL WHERE user_id = $2 AND deck_id = $3`
	}
	if _, err := tx.Exec(r.Context(), updateSQL, now, actor.UserID, documentID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update deck opened_at: %w", err))
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit deck visit tx: %w", err))
		return
	}

	nowISO := now.Format(time.RFC3339Nano)
	WriteJSON(w, http.StatusOK, map[string]any{
		"document_id": documentID,
		"thread_id":   threadID,
		"seen_at":     nowISO,
		"opened_at":   nowISO,
		"news":        news.toJSON(),
	})
}

// forYouDocumentsMax and forYouDecksMax bound the number of deck items surfaced in For You.
const (
	forYouDocumentsMax = 20
	forYouDecksMax     = 50
)

// loadForYouDocumentsAndDecks routes the For You documents and decks through the
// deck inbox so read markers, filing, re-entry on ready and draft exclusion
// behave exactly like the documents inbox.
func (rt *Router) loadForYouDocumentsAndDecks(ctx context.Context, userID int64, now time.Time) ([]map[string]any, []map[string]any) {
	documentsOut := make([]map[string]any, 0)
	decksOut := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return documentsOut, decksOut
	}
	items, err := rt.loadDeckInboxItems(ctx, userID, now, nil, nil)
	if err != nil || len(items) == 0 {
		return documentsOut, decksOut
	}
	sortDeckInboxItems(items)

	var docItems, deckItems []deckInboxItem
	for _, it := range items {
		if it.row.ArchivedAt != nil || it.row.Audience != "human" {
			continue
		}
		if it.state == "filed" || it.row.DeckState == "reviewed" {
			continue
		}
		if it.row.Nature == "decide" {
			if it.toReview > 0 && len(deckItems) < forYouDecksMax {
				deckItems = append(deckItems, it)
			}
			continue
		}
		if (it.state == "new" || it.state == "modified") && len(docItems) < forYouDocumentsMax {
			docItems = append(docItems, it)
		}
	}

	ids := make([]int64, 0, len(docItems)+len(deckItems))
	for _, it := range docItems {
		ids = append(ids, it.row.ID)
	}
	for _, it := range deckItems {
		ids = append(ids, it.row.ID)
	}
	previews := map[int64]deckPreview{}
	if len(ids) > 0 {
		if p, perr := rt.loadDeckPreviewsBulk(ctx, ids); perr == nil {
			previews = p
		}
	}
	for _, it := range docItems {
		m := it.toJSON()
		applyDeckPreview(m, previews[it.row.ID])
		documentsOut = append(documentsOut, m)
	}
	for _, it := range deckItems {
		m := it.toJSON()
		applyDeckPreview(m, previews[it.row.ID])
		decksOut = append(decksOut, m)
	}
	return documentsOut, decksOut
}
