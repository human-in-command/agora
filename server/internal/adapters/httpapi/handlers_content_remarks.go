package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

func (rt *Router) handleListDeckRemarks(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	limit := queryInt(r, "limit", apiv3.PageLimitDefault)
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	var afterID int64
	if rawAfter := strings.TrimSpace(r.URL.Query().Get("after")); rawAfter != "" {
		if parsed, pErr := strconv.ParseInt(rawAfter, 10, 64); pErr == nil && parsed > 0 {
			afterID = parsed
		}
	}
	items, total, err := rt.loadDeckRemarkPage(r.Context(), actor, threadID, deck.ID, afterID, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := deckRemarkListResponse{Items: items, Total: total, HasMore: len(items) > limit}
	if resp.HasMore {
		resp.Items = items[:limit]
		resp.NextCursor = ptrOf(strconv.FormatInt(resp.Items[len(resp.Items)-1].ID, 10))
	}
	if len(resp.Items) > 0 {
		refTexts := make([]string, 0, len(resp.Items))
		for _, it := range resp.Items {
			if it.Body != "" {
				refTexts = append(refTexts, it.Body)
			}
		}
		resp.Refs = rt.resolveTextRefs(r.Context(), actor, refTexts...)
	}
	WriteJSON(w, http.StatusOK, resp)
}

// loadDeckRemarkPage reads one page of the remarks of a deck, in id order, from the
// threads the actor can read. It returns the page, which holds one more row than
// the limit when there is a next page, and the total number of remarks readable.
func (rt *Router) loadDeckRemarkPage(ctx context.Context, actor domain.Actor, threadID, deckID, afterID int64, limit int) ([]deckRemarkItem, int, error) {
	candidateTIDs, err := rt.loadDeckRemarkThreadIDs(ctx, deckID)
	if err != nil {
		return nil, 0, err
	}
	readableTIDs, err := rt.readableRemarkThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return nil, 0, err
	}
	var total int
	_ = rt.deps.DB.QueryRow(ctx, `
		SELECT COUNT(*) FROM block_remarks WHERE deck_id = $1 AND thread_id = ANY($2::bigint[])
	`, deckID, readableTIDs).Scan(&total)
	items, err := rt.loadDeckRemarkItems(ctx, actor, deckID, readableTIDs, afterID, limit)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// loadDeckRemarkThreadIDs lists the threads holding remarks on a deck.
func (rt *Router) loadDeckRemarkThreadIDs(ctx context.Context, deckID int64) ([]int64, error) {
	tidRows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT thread_id FROM block_remarks WHERE deck_id = $1
	`, deckID)
	if err != nil {
		return nil, fmt.Errorf("list deck remark threads %d: %w", deckID, err)
	}
	defer tidRows.Close()
	var candidateTIDs []int64
	for tidRows.Next() {
		var tid int64
		if scanErr := tidRows.Scan(&tid); scanErr == nil {
			candidateTIDs = append(candidateTIDs, tid)
		}
	}
	tidRows.Close()
	return candidateTIDs, nil
}

// readableRemarkThreadIDs keeps the candidate threads the actor may read.
func (rt *Router) readableRemarkThreadIDs(ctx context.Context, actor domain.Actor, threadID int64, candidateTIDs []int64) ([]int64, error) {
	readableMap, err := rt.deps.Content.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return nil, err
	}
	readableTIDs := make([]int64, 0, len(readableMap))
	for tid, ok := range readableMap {
		if ok {
			readableTIDs = append(readableTIDs, tid)
		}
	}
	return readableTIDs, nil
}

// loadDeckRemarkItems reads the remarks of a deck after afterID, in id order, up to
// limit+1 rows, and shapes each one as a list item.
func (rt *Router) loadDeckRemarkItems(ctx context.Context, actor domain.Actor, deckID int64, readableTIDs []int64, afterID int64, limit int) ([]deckRemarkItem, error) {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT
			br.id, br.block_id, br.thread_id, br.body, br.at, br.anchor, br.anchor_version,
			br.resolved_at, br.resolved_by,
			a.id, a.name, m.name, a.agent_type, a.repo,
			br.by_session, s.code, s.role,
			b.version
		FROM block_remarks br
		JOIN agents a ON a.id = br.by_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = br.by_session
		LEFT JOIN blocks b ON b.id = br.block_id
		WHERE br.deck_id = $1 AND br.thread_id = ANY($2::bigint[]) AND br.id > $3
		ORDER BY br.id ASC
		LIMIT $4
	`, deckID, readableTIDs, afterID, limit+1)
	if err != nil {
		return nil, fmt.Errorf("list deck remarks %d: %w", deckID, err)
	}
	defer rows.Close()

	items := make([]deckRemarkItem, 0)
	for rows.Next() {
		var (
			id             int64
			blockID        *int64
			remarkThreadID int64
			body           string
			at             time.Time
			anchorRaw      []byte
			anchorVer      *int
			resolvedAt     *time.Time
			resolvedBy     *string
			author         domain.ActorIdentity
			sessionCode    *string
			sessionRole    *string
			blockVersion   *int
		)
		if err := rows.Scan(
			&id, &blockID, &remarkThreadID, &body, &at, &anchorRaw, &anchorVer,
			&resolvedAt, &resolvedBy,
			&author.AgentID, &author.Name, &author.Machine, &author.AgentType, &author.Repo,
			&author.SessionID, &sessionCode, &sessionRole,
			&blockVersion,
		); err != nil {
			return nil, fmt.Errorf("scan deck remark: %w", err)
		}
		if sessionCode != nil {
			author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			author.SessionRole = *sessionRole
		}
		anchor, anchorState := deckRemarkAnchor(anchorRaw, anchorVer, blockVersion)
		rt.maskActorIdentitiesForViewer(ctx, actor.UserID, &author)
		items = append(items, deckRemarkItem{
			ID:            id,
			Block:         blockID,
			BlockID:       blockID,
			ThreadID:      remarkThreadID,
			Body:          body,
			Author:        actorIdentityToJSON(author),
			CreatedAt:     at.UTC().Format(time.RFC3339Nano),
			Anchor:        anchor,
			AnchorVersion: anchorVer,
			AnchorState:   anchorState,
			ResolvedAt:    timeTextOrNil(resolvedAt),
			ResolvedBy:    derefStrPtr(resolvedBy),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck remarks: %w", err)
	}
	return items, nil
}

func (rt *Router) handleAddDeckRemark(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Body string `json:"body"`
		Text string `json:"text"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	text := strings.TrimSpace(body.Body)
	if text == "" {
		text = strings.TrimSpace(body.Text)
	}
	if text == "" || utf8.RuneCountInString(text) > domain.RemarkBodyMaxLen {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Remark body must be 1..200,000 characters.", "Provide a non-empty remark body."))
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID = deck.ID
	if deck.ArchivedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "Cannot remark on an archived document.", "Restore the document first."))
		return
	}
	var (
		byAgent   int64
		bySession *int64
	)
	switch actor.Kind {
	case domain.ActorOperator:
		agentID, _, err := rt.ensureHumanAgent(r.Context(), actor)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		byAgent = agentID
	case domain.ActorSession:
		byAgent = actor.AgentID
		sid := actor.SessionID
		bySession = &sid
	default:
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.CodeAccessDenied, "Only a session or human operator can post a deck remark.", "Authenticate with a session or UI cookie."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	var (
		remarkID    int64
		remarkRound int
	)
	// A global remark belongs to the deck's current round, like a block remark: without
	// it, it fell to round 1 and vanished from every later round (#134).
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO block_remarks (block_id, deck_id, thread_id, round, body, by_agent, by_session, at)
		VALUES (NULL, $1, $2, (SELECT GREATEST(COALESCE(round, 1), 1) FROM decks WHERE id = $1), $3, $4, $5, $6)
		RETURNING id, round
	`, deckID, threadID, text, byAgent, bySession, now).Scan(&remarkID, &remarkRound)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert deck global remark: %w", err))
		return
	}
	var author domain.ActorIdentity
	_ = rt.deps.DB.QueryRow(r.Context(), `
		SELECT a.id, a.name, m.name, a.agent_type, a.repo
		FROM agents a JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1
	`, byAgent).Scan(&author.AgentID, &author.Name, &author.Machine, &author.AgentType, &author.Repo)
	author.SessionID = bySession

	at := now.Format(time.RFC3339Nano)
	WriteJSON(w, http.StatusCreated, globalRemarkCreatedResponse{
		DocumentID: deckID,
		Remark: globalRemarkResponse{
			ID:        remarkID,
			Round:     remarkRound,
			Body:      text,
			By:        actorIdentityToJSON(author),
			Author:    actorIdentityToJSON(author),
			At:        at,
			CreatedAt: at,
		},
		Woken: rt.warnDeckOwnerOfRemark(r.Context(), actor, threadID, deck),
	})
}

// warnDeckOwnerOfRemark wakes the deck's owner about a global remark and returns
// the woken names, [] when none. A human annotating a human-targeted deck wakes
// nobody mid-review: the agent is woken once on final feedback.
func (rt *Router) warnDeckOwnerOfRemark(ctx context.Context, actor domain.Actor, threadID int64, deck domain.Deck) []string {
	woken := []string{}
	if actor.Kind == domain.ActorOperator && strings.EqualFold(strings.TrimSpace(deck.Audience), "human") {
		return woken
	}
	name, err := rt.deps.Content.WarnAgent(ctx, actor, threadID, deck.OwnerAgent, deck.CreatedSession, func(who, subject string) string {
		return domain.LineDeckRemark(who, deck.ID, threadID, subject)
	})
	if err == nil && name != "" {
		woken = append(woken, name)
	}
	return woken
}

func (rt *Router) handleAddBlockRemark(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Body          string          `json:"body"`
		Anchor        json.RawMessage `json:"anchor"`
		AnchorVersion *int            `json:"anchor_version"`
		ReplyTo       *int64          `json:"reply_to"`
		ReplyRef      *int64          `json:"reply_ref"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var anchorBytes []byte
	if trimmed := bytes.TrimSpace(body.Anchor); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		anchorBytes = trimmed
	}
	replyTo := body.ReplyTo
	if replyTo == nil && body.ReplyRef != nil {
		replyTo = body.ReplyRef
	}
	if body.ReplyRef != nil && len(anchorBytes) > 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Cannot provide both 'anchor' and 'reply_ref'.",
			"Omit 'anchor' when replying to an existing remark.",
			apiv3.FieldProblem{Name: "reply_ref", Problem: "mutually exclusive with anchor"},
		))
		return
	}
	anchorVersion := body.AnchorVersion
	anchorResumed := false
	if replyTo != nil && len(anchorBytes) == 0 {
		var (
			parentAnchor        []byte
			parentAnchorVersion *int
		)
		err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT anchor, anchor_version
			FROM block_remarks
			WHERE id = $1 AND block_id = $2
		`, *replyTo, blockID).Scan(&parentAnchor, &parentAnchorVersion)
		if err == nil {
			if trimmed := bytes.TrimSpace(parentAnchor); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
				anchorBytes = trimmed
				if anchorVersion == nil {
					anchorVersion = parentAnchorVersion
				}
				anchorResumed = true
			}
		}
	}
	rm, err := rt.deps.Content.AddBlockRemark(r.Context(), actor, threadID, blockID, app.AddBlockRemarkInput{
		Body:          body.Body,
		Anchor:        anchorBytes,
		AnchorVersion: anchorVersion,
		ReplyTo:       replyTo,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	woken := []string{}
	if !rt.isHumanReviewingHumanDeck(r.Context(), actor, threadID, blockID) {
		woken = rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
			return domain.LineBlockRemark(who, bid, threadID, subject)
		})
	}
	resp := blockRemarkCreatedResponse{BlockID: blockID, Remark: remarkToJSON(rm), Woken: woken}
	if replyTo != nil {
		resp.RepliesTo = replyTo
		resp.AnchorResumed = &anchorResumed
	}
	WriteJSON(w, http.StatusCreated, resp)
}

func (rt *Router) loadOpenHumanDeckRemarks(ctx context.Context, deckID, threadID int64, humanIDs []int64, sinceRemID *int64) ([]domain.BlockRemark, error) {
	if len(humanIDs) == 0 {
		return nil, nil
	}
	allMyRemarks := make([]domain.BlockRemark, 0)
	rRows, rErr := rt.deps.DB.Query(ctx, `
		SELECT id, block_id, deck_id, thread_id, body, by_agent, at, anchor, anchor_version
		FROM block_remarks
		WHERE deck_id = $1 AND thread_id = $2 AND resolved_at IS NULL AND by_agent = ANY($3)
		ORDER BY id ASC
	`, deckID, threadID, humanIDs)
	if rErr != nil {
		return nil, fmt.Errorf("load human remarks: %w", rErr)
	}
	defer rRows.Close()
	for rRows.Next() {
		var rm domain.BlockRemark
		if scanErr := rRows.Scan(&rm.ID, &rm.BlockID, &rm.DeckID, &rm.ThreadID, &rm.Body, &rm.ByAgent, &rm.At, &rm.Anchor, &rm.AnchorVersion); scanErr == nil {
			allMyRemarks = append(allMyRemarks, rm)
		}
	}
	myRemarks := allMyRemarks
	if sinceRemID != nil {
		filtered := make([]domain.BlockRemark, 0, len(allMyRemarks))
		for _, rm := range allMyRemarks {
			if rm.ID > *sinceRemID {
				filtered = append(filtered, rm)
			}
		}
		if len(filtered) > 0 {
			myRemarks = filtered
		}
	}
	if rt.deps.Content != nil {
		if hasGW, gwErr := rt.deps.Content.ThreadHasActiveGateway(ctx, threadID); gwErr == nil && hasGW {
			myRemarks = domain.FilterDeckRemarksForGateway(myRemarks, threadID)
		}
	}
	return myRemarks, nil
}

func (rt *Router) handleResolveRemark(w http.ResponseWriter, r *http.Request) {
	rt.handleRemarkResolution(w, r, true)
}

func (rt *Router) handleReopenRemark(w http.ResponseWriter, r *http.Request) {
	rt.handleRemarkResolution(w, r, false)
}

func (rt *Router) handleRemarkResolution(w http.ResponseWriter, r *http.Request, resolve bool) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	remarkID, err := parsePositiveID(r.PathValue("remark_id"), "remark_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rm, already, err := rt.resolveRemark(r.Context(), actor, threadID, remarkID, resolve)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, remarkResolutionResponse{Remark: remarkToJSON(rm), Already: already})
}
