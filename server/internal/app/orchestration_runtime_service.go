package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	defaultTokenRotationPeriod = 7 * 24 * time.Hour
	defaultQuotaReadInterval   = 15 * time.Minute
	fastQuotaReadInterval      = 5 * time.Minute
	fastQuotaThreshold5h       = 60.0
	anthropicQuotaReadInterval = 30 * time.Minute
	// OpenRouter's only window is the UTC day's free-request counter, which an
	// agent session can move by dozens between two readings: the 15-minute
	// default (and its 5h fast path, which a "day" window never triggers)
	// left the displayed count visibly frozen. The connector caches its key
	// reading for 5 minutes, so a 5-minute slot is the finest useful cadence.
	openRouterQuotaReadInterval = 5 * time.Minute
	quotaBackoffBase            = 10 * time.Minute
	quotaBackoffCap             = time.Hour
	quotaReadSlotDuration       = 2 * time.Minute
	sessionPresenceTTL          = 15 * time.Minute
	maxActivityDetailRunes      = 40
	activityWorkMaxDuration     = 150 * time.Second
)

type quotaReadSlot struct {
	machine string
	until   time.Time
}

type quotaReadSlots struct {
	mu   sync.Mutex
	held map[int64]quotaReadSlot
}

func newQuotaReadSlots() *quotaReadSlots {
	return &quotaReadSlots{held: make(map[int64]quotaReadSlot)}
}

func (q *quotaReadSlots) FreeUp(accountID int64) {
	if q == nil {
		return
	}
	q.mu.Lock()
	delete(q.held, accountID)
	q.mu.Unlock()
}

// Next returns when the calling machine may read this account again:
// - allowed if it is in the future;
// - otherwise the end of another machine's active read slot if held;
// - otherwise, if request is true, grants a 2-minute slot to this machine and returns allowed (past or nil).
func (q *quotaReadSlots) Next(accountID int64, machine string, allowed *time.Time, now time.Time, request bool) *time.Time {
	if allowed != nil && allowed.After(now) {
		t := *allowed
		return &t
	}
	if q == nil {
		return allowed
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if h, ok := q.held[accountID]; ok && h.until.After(now) && h.machine != machine {
		t := h.until
		return &t
	}
	if request {
		q.held[accountID] = quotaReadSlot{machine: machine, until: now.Add(quotaReadSlotDuration)}
	}
	return allowed
}

type quotaBackoffState struct {
	N     int
	Until time.Time
}

func quotaBackoffDelay(n int) time.Duration {
	if n < 1 {
		n = 1
	}
	d := quotaBackoffBase
	for i := 1; i < n; i++ {
		if d >= quotaBackoffCap {
			break
		}
		d *= 2
	}
	if d > quotaBackoffCap {
		return quotaBackoffCap
	}
	return d
}

func advanceQuotaBackoff(prev *quotaBackoffState, now time.Time) quotaBackoffState {
	n := 0
	if prev != nil && prev.N > 0 {
		n = prev.N
	}
	n++
	return quotaBackoffState{
		N:     n,
		Until: now.Add(quotaBackoffDelay(n)),
	}
}

func readQuotaBackoff(caps []byte) *quotaBackoffState {
	if len(caps) == 0 {
		return nil
	}
	var root map[string]any
	if err := json.Unmarshal(caps, &root); err != nil {
		return nil
	}
	for _, key := range []string{"backoff", "recul"} {
		raw, ok := root[key].(map[string]any)
		if !ok {
			continue
		}
		untilStr, _ := raw["until"].(string)
		if untilStr == "" {
			untilStr, _ = raw["jusqua"].(string)
		}
		if untilStr == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339Nano, untilStr)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, untilStr)
			if err != nil {
				continue
			}
		}
		n := 0
		if nf, ok := raw["n"].(float64); ok && nf > 0 {
			n = int(nf)
		}
		return &quotaBackoffState{N: n, Until: parsed.UTC()}
	}
	return nil
}

func writeQuotaBackoff(caps []byte, st *quotaBackoffState) []byte {
	root := make(map[string]any)
	if len(caps) > 0 {
		_ = json.Unmarshal(caps, &root)
	}
	delete(root, "recul")
	if st == nil {
		delete(root, "backoff")
	} else {
		root["backoff"] = map[string]any{
			"n":     st.N,
			"until": st.Until.UTC().Format(time.RFC3339Nano),
		}
	}
	b, err := json.Marshal(root)
	if err != nil {
		return caps
	}
	return b
}

func isQuotaRateLimitError(errText string) bool {
	s := strings.ToLower(strings.TrimSpace(errText))
	if s == "" {
		return false
	}
	return strings.Contains(s, "(429)") || strings.Contains(s, " 429") || strings.Contains(s, "too many requests") || strings.Contains(s, "trop de requ")
}

func effectiveQuotaInterval(provider string, usage5h *float64) time.Duration {
	if strings.EqualFold(strings.TrimSpace(provider), "anthropic") {
		return anthropicQuotaReadInterval
	}
	if strings.EqualFold(strings.TrimSpace(provider), "openrouter") {
		return openRouterQuotaReadInterval
	}
	if usage5h != nil && *usage5h >= fastQuotaThreshold5h {
		return fastQuotaReadInterval
	}
	return defaultQuotaReadInterval
}

func nextQuotaReading(lastMeasured *time.Time, backoffUntil *time.Time, provider string, usage5h *float64) *time.Time {
	delay := effectiveQuotaInterval(provider, usage5h)
	var best *time.Time
	if lastMeasured != nil && !lastMeasured.IsZero() {
		t := lastMeasured.UTC().Add(delay)
		best = &t
	}
	if backoffUntil != nil && !backoffUntil.IsZero() {
		t := backoffUntil.UTC()
		if best == nil || t.After(*best) {
			best = &t
		}
	}
	return best
}

func (s *OrchestrationService) mergeSessionPresence(ctx context.Context, sessionID int64, now time.Time, mutate func(*ports.SessionPresence)) {
	if s.ephemeral == nil || sessionID <= 0 {
		return
	}
	var p ports.SessionPresence
	if existing, err := s.ephemeral.GetPresence(ctx, sessionID); err == nil && existing != nil {
		p = *existing
	}
	p.SessionID = sessionID
	p.LastSeenAt = now
	mutate(&p)
	_ = s.ephemeral.UpsertPresence(ctx, p, sessionPresenceTTL)
}

func normalizeReconnectKnown(known string) string {
	k := strings.TrimSpace(known)
	if k == "" {
		return ""
	}
	idx := strings.LastIndexByte(k, ':')
	if idx < 0 {
		return k
	}
	idPart := k[:idx]
	stepPart := strings.ToLower(strings.TrimSpace(k[idx+1:]))
	switch stepPart {
	case "demande":
		stepPart = "request"
	case "lien":
		stepPart = "link"
	case "fait":
		stepPart = "done"
	case "echoue":
		stepPart = "failed"
	case "annule":
		stepPart = "cancelled"
	case "expire":
		stepPart = "expired"
	}
	return idPart + ":" + stepPart
}

func machineDeliveryChannel(machineID int64) string {
	return fmt.Sprintf("machine_%d", machineID)
}

func permissionChannel(requestID string) string {
	return "perm_" + SHA256Hex(requestID)[:24]
}

func reconnectChannel(machineID int64) string {
	return fmt.Sprintf("reconnect_machine_%d", machineID)
}

// ParseDeliveryCursor parses a "<msg_id>.<bc_id>" delivery cursor.
func ParseDeliveryCursor(raw string) (int64, int64, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) != 2 {
		return 0, 0, false
	}
	msgID, err1 := strconv.ParseInt(parts[0], 10, 64)
	bcID, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || msgID < 0 || bcID < 0 {
		return 0, 0, false
	}
	return msgID, bcID, true
}

// ConnectorWaitSessionInput describes one session entry in POST /api/v3/connector/wait.
type ConnectorWaitSessionInput struct {
	SessionID int64
	After     string
	Listening bool
	State     string
	Blocked   *string
}

// ConnectorDeliveryWaitInput holds the full payload for POST /api/v3/connector/wait.
type ConnectorDeliveryWaitInput struct {
	Wait     time.Duration
	Limit    int
	Sessions []ConnectorWaitSessionInput
}

// ConnectorWaitSessionPage holds undelivered items for a single session.
type ConnectorWaitSessionPage struct {
	SessionID int64
	Items     []domain.DeliveryItem
}

// ConnectorWaitRejection describes why a session was rejected during wait.
type ConnectorWaitRejection struct {
	SessionID int64
	Code      string
	Cause     string
	Successor *int64
}

// ConnectorDeliveryWaitResult is the response model for POST /api/v3/connector/wait.
type ConnectorDeliveryWaitResult struct {
	Sessions   []ConnectorWaitSessionPage
	Rejected   []ConnectorWaitRejection
	Actions    []domain.Action
	Woken      bool
	ToReread   bool
	ServerTime time.Time
}

// WaitConnectorDelivery implements real event-driven long-polling for connector session delivery.
func (s *OrchestrationService) WaitConnectorDelivery(
	ctx context.Context,
	actor domain.Actor,
	in ConnectorDeliveryWaitInput,
) (ConnectorDeliveryWaitResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return ConnectorDeliveryWaitResult{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may call /api/v3/connector/wait.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	wait := in.Wait
	if wait < 0 {
		wait = 0
	}
	if wait > 55*time.Second {
		wait = 55 * time.Second
	}
	limit := in.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	// Backward compatibility: when called without a sessions list, wait for machine actions.
	if len(in.Sessions) == 0 {
		res, err := s.WaitConnectorEvents(ctx, actor, wait)
		if err != nil {
			return ConnectorDeliveryWaitResult{}, err
		}
		return ConnectorDeliveryWaitResult{
			Sessions:   []ConnectorWaitSessionPage{},
			Rejected:   []ConnectorWaitRejection{},
			Actions:    res.Actions,
			Woken:      res.Woken,
			ServerTime: res.ServerTime,
		}, nil
	}

	now := s.clock.Now().UTC()
	// Deduplicate requested sessions by session_id (last mention wins).
	deduped := make([]ConnectorWaitSessionInput, 0, len(in.Sessions))
	lastIdxBySession := make(map[int64]int, len(in.Sessions))
	for i, req := range in.Sessions {
		lastIdxBySession[req.SessionID] = i
	}
	for i, req := range in.Sessions {
		if lastIdxBySession[req.SessionID] == i {
			deduped = append(deduped, req)
		}
	}

	parityRepo, _ := s.repo.(ports.ConnectorDeliveryParityRepository)

	type validSession struct {
		state    domain.DeliverySessionState
		afterMsg int64
		afterBC  int64
	}
	valid := make([]validSession, 0, len(deduped))
	validIDs := make(map[int64]struct{}, len(deduped))
	rejected := make([]ConnectorWaitRejection, 0)

	for _, req := range deduped {
		st, err := s.repo.GetDeliverySessionState(ctx, req.SessionID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				rejected = append(rejected, ConnectorWaitRejection{
					SessionID: req.SessionID,
					Code:      "unknown",
					Cause:     "Session was not found.",
				})
				continue
			}
			return ConnectorDeliveryWaitResult{}, err
		}
		if st.MachineID != actor.MachineID {
			rejected = append(rejected, ConnectorWaitRejection{
				SessionID: req.SessionID,
				Code:      "unknown",
				Cause:     "Session belongs to another machine.",
			})
			continue
		}
		if st.EndedAt != nil {
			var succID *int64
			if parityRepo != nil {
				if sid, sErr := parityRepo.GetSessionSuccessorID(ctx, req.SessionID); sErr == nil {
					succID = sid
				}
			}
			rejected = append(rejected, ConnectorWaitRejection{
				SessionID: req.SessionID,
				Code:      "session_ended",
				Cause:     "Session has already ended.",
				Successor: succID,
			})
			continue
		}
		if st.Deliverer != "connector" {
			rejected = append(rejected, ConnectorWaitRejection{
				SessionID: req.SessionID,
				Code:      "not_claimed",
				Cause:     "Session delivery has not been claimed by the connector.",
			})
			continue
		}

		afterMsg := st.InboxMsgCursor
		afterBC := st.InboxBCCursor
		if strings.TrimSpace(req.After) != "" {
			mCur, bCur, ok := ParseDeliveryCursor(req.After)
			if !ok {
				rejected = append(rejected, ConnectorWaitRejection{
					SessionID: req.SessionID,
					Code:      "invalid_cursor",
					Cause:     "Cursor must match '<message_id>.<breadcrumb_id>'.",
				})
				continue
			}
			afterMsg = mCur
			afterBC = bCur
		}

		if req.Listening {
			if err := s.repo.UpdateDeliveryHeartbeat(ctx, req.SessionID, req.Blocked, now); err != nil {
				return ConnectorDeliveryWaitResult{}, err
			}
			pulseState := strings.TrimSpace(req.State)
			s.mergeSessionPresence(ctx, req.SessionID, now, func(p *ports.SessionPresence) {
				t := now
				p.LastPulseAt = &t
				if pulseState != "" {
					p.PulseState = pulseState
					if pulseState == "alive_busy" {
						v := true
						p.InTurn = &v
					} else if pulseState == "alive_idle" {
						v := false
						p.InTurn = &v
					}
				}
			})
		} else if req.Blocked != nil && parityRepo != nil {
			// Non-listening stream (e.g. external watch process): never refresh
			// pulse or heartbeat timestamps, only update delivery blockage if reported.
			if err := parityRepo.UpdateDeliveryBlockageOnly(ctx, req.SessionID, *req.Blocked, now); err != nil {
				return ConnectorDeliveryWaitResult{}, err
			}
		}
		valid = append(valid, validSession{
			state:    st,
			afterMsg: afterMsg,
			afterBC:  afterBC,
		})
		validIDs[st.SessionID] = struct{}{}
	}

	validSessionIDList := make([]int64, 0, len(valid))
	for _, vs := range valid {
		validSessionIDList = append(validSessionIDList, vs.state.SessionID)
	}

	collect := func() ([]ConnectorWaitSessionPage, bool, error) {
		if len(valid) == 0 {
			return []ConnectorWaitSessionPage{}, false, nil
		}
		// Take a fresh hold/end/claim snapshot on every read pass so sessions
		// held or ended during the long-poll are skipped immediately.
		freshStates, err := s.repo.GetDeliverySessionStates(ctx, validSessionIDList)
		if err != nil {
			return nil, false, err
		}
		pages := make([]ConnectorWaitSessionPage, 0, len(valid))
		hasItems := false
		for _, vs := range valid {
			fresh, ok := freshStates[vs.state.SessionID]
			if !ok || fresh.EndedAt != nil || fresh.Deliverer != "connector" || fresh.HeldAt != nil || fresh.Suspended || fresh.CreditPaused {
				continue
			}
			items, err := s.repo.FetchUndeliveredItems(ctx, fresh, vs.afterMsg, vs.afterBC, limit)
			if err != nil {
				return nil, false, err
			}
			if len(items) > 0 {
				viewerOwnerID := actor.UserID
				if viewerOwnerID <= 0 {
					viewerOwnerID = fresh.OwnerUserID
				}
				for i := range items {
					items[i] = domain.MaskCrossOwnerDeliveryItem(items[i], viewerOwnerID)
					s.applyDeliverySecret(&items[i])
				}
				hasItems = true
				pages = append(pages, ConnectorWaitSessionPage{
					SessionID: fresh.SessionID,
					Items:     items,
				})
			}
		}
		return pages, hasItems, nil
	}

	pages, hasItems, err := collect()
	if err != nil {
		return ConnectorDeliveryWaitResult{}, err
	}
	if hasItems || len(rejected) > 0 || len(valid) == 0 || wait == 0 || s.bus == nil {
		return ConnectorDeliveryWaitResult{
			Sessions:   pages,
			Rejected:   rejected,
			Actions:    []domain.Action{},
			Woken:      hasItems,
			ServerTime: s.clock.Now().UTC(),
		}, nil
	}

	sub, err := s.bus.Subscribe(
		ctx,
		machineDeliveryChannel(actor.MachineID),
		connectorChannel(actor.MachineID),
		actionChannel(actor.MachineID),
	)
	if err != nil {
		return ConnectorDeliveryWaitResult{}, fmt.Errorf("subscribe to connector delivery channels: %w", err)
	}
	defer func() { _ = sub.Close() }()

	// Re-check after subscribing to close the race window: a session claimed
	// since this request arrived, then the messages of the listed ones.
	if parityRepo != nil {
		claimed, err := parityRepo.HasOtherDeliveryClaimSince(ctx, actor.MachineID, now, validSessionIDList)
		if err != nil {
			return ConnectorDeliveryWaitResult{}, err
		}
		if claimed {
			return ConnectorDeliveryWaitResult{
				Sessions:   []ConnectorWaitSessionPage{},
				Rejected:   rejected,
				Actions:    []domain.Action{},
				Woken:      true,
				ToReread:   true,
				ServerTime: s.clock.Now().UTC(),
			}, nil
		}
	}
	pages, hasItems, err = collect()
	if err != nil {
		return ConnectorDeliveryWaitResult{}, err
	}
	if hasItems {
		return ConnectorDeliveryWaitResult{
			Sessions:   pages,
			Rejected:   rejected,
			Actions:    []domain.Action{},
			Woken:      true,
			ServerTime: s.clock.Now().UTC(),
		}, nil
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return ConnectorDeliveryWaitResult{
				Sessions:   []ConnectorWaitSessionPage{},
				Rejected:   rejected,
				Actions:    []domain.Action{},
				Woken:      false,
				ServerTime: s.clock.Now().UTC(),
			}, nil
		case <-timer.C:
			return ConnectorDeliveryWaitResult{
				Sessions:   []ConnectorWaitSessionPage{},
				Rejected:   rejected,
				Actions:    []domain.Action{},
				Woken:      false,
				ServerTime: s.clock.Now().UTC(),
			}, nil
		case ev, ok := <-sub.Events():
			if !ok {
				return ConnectorDeliveryWaitResult{
					Sessions:   []ConnectorWaitSessionPage{},
					Rejected:   rejected,
					Actions:    []domain.Action{},
					Woken:      false,
					ServerTime: s.clock.Now().UTC(),
				}, nil
			}
			if ev.Type == "delivery.claimed" {
				var claimedPayload struct {
					SessionID int64 `json:"session_id"`
				}
				_ = json.Unmarshal(ev.Payload, &claimedPayload)
				if claimedPayload.SessionID == 0 {
					// Unknown payload: ask connector to re-read its list to be safe.
					return ConnectorDeliveryWaitResult{
						Sessions:   []ConnectorWaitSessionPage{},
						Rejected:   rejected,
						Actions:    []domain.Action{},
						Woken:      true,
						ToReread:   true,
						ServerTime: s.clock.Now().UTC(),
					}, nil
				}
				if _, alreadyServed := validIDs[claimedPayload.SessionID]; !alreadyServed {
					return ConnectorDeliveryWaitResult{
						Sessions:   []ConnectorWaitSessionPage{},
						Rejected:   rejected,
						Actions:    []domain.Action{},
						Woken:      true,
						ToReread:   true,
						ServerTime: s.clock.Now().UTC(),
					}, nil
				}
			}
			pages, hasItems, err = collect()
			if err != nil {
				return ConnectorDeliveryWaitResult{}, err
			}
			if hasItems {
				return ConnectorDeliveryWaitResult{
					Sessions:   pages,
					Rejected:   rejected,
					Actions:    []domain.Action{},
					Woken:      true,
					ServerTime: s.clock.Now().UTC(),
				}, nil
			}
		}
	}
}

// ClaimSessionDelivery claims persistent connector delivery ownership for an open session.
func (s *OrchestrationService) ClaimSessionDelivery(ctx context.Context, actor domain.Actor, sessionID int64, deliverer string) (domain.SessionDeliverer, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.SessionDeliverer{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may claim session delivery.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	deliverer = strings.TrimSpace(deliverer)
	if deliverer == "" {
		deliverer = "connector"
	}
	if deliverer != "connector" {
		return domain.SessionDeliverer{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Deliverer must be 'connector'.",
			"Send {\"deliverer\": \"connector\"}.",
			apiv3.FieldProblem{Name: "deliverer", Problem: "must be 'connector'"},
		)
	}

	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.SessionDeliverer{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.SessionDeliverer{}, err
	}
	if sess.MachineID != actor.MachineID {
		return domain.SessionDeliverer{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot claim delivery for a session belonging to another machine.",
			"Use the machine token of the owning machine.",
		)
	}
	if sess.EndedAt != nil {
		return domain.SessionDeliverer{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"Only active sessions can be claimed for delivery.",
		)
	}

	now := s.clock.Now().UTC()
	var claimed domain.SessionDeliverer
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		claimed, txErr = s.repo.ClaimSessionDelivery(txCtx, sessionID, actor.MachineID, deliverer, now)
		return txErr
	})
	if err != nil {
		return domain.SessionDeliverer{}, err
	}
	s.publishMachineWake(ctx, actor.MachineID, "delivery.claimed", map[string]any{
		"session_id": sessionID,
		"deliverer":  deliverer,
	})
	s.publishUIEvent(ctx, actor.UserID, "session.presence", map[string]any{
		"session_id": sessionID,
		"deliverer":  deliverer,
	})
	return claimed, nil
}

// ReleaseSessionDelivery releases connector delivery ownership for a session.
func (s *OrchestrationService) ReleaseSessionDelivery(ctx context.Context, actor domain.Actor, sessionID int64) error {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may release session delivery.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return err
	}
	if sess.MachineID != actor.MachineID {
		return domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot release delivery for a session belonging to another machine.",
			"Use the machine token of the owning machine.",
		)
	}
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.ReleaseSessionDelivery(txCtx, sessionID, actor.MachineID)
	}); err != nil {
		return err
	}
	s.publishUIEvent(ctx, actor.UserID, "session.presence", map[string]any{
		"session_id": sessionID,
		"deliverer":  nil,
	})
	return nil
}

// ConnectorAckInput represents one session cursor acknowledgement.
type ConnectorAckInput struct {
	SessionID int64
	UpTo      string
}

// ConnectorAckResult reports whether one cursor acknowledgement was accepted.
type ConnectorAckResult struct {
	SessionID int64
	Taken     bool
	Cursor    string
	Code      string
	Cause     string
}

// AckConnectorDelivery monotonically advances delivery cursors and thread receipts in PostgreSQL.
func (s *OrchestrationService) AckConnectorDelivery(
	ctx context.Context,
	actor domain.Actor,
	acks []ConnectorAckInput,
) ([]ConnectorAckResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may submit delivery acknowledgements.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()

	// Deduplicate valid acks by session_id (largest (msgCur, bcCur) wins),
	// while still reporting malformed cursor entries individually.
	type parsedAck struct {
		idx       int
		sessionID int64
		msgCur    int64
		bcCur     int64
		wakeMode  string
	}
	results := make([]ConnectorAckResult, 0, len(acks))
	parsed := make([]parsedAck, 0, len(acks))
	validIdxBySession := make(map[int64]int, len(acks))
	sessionIDs := make([]int64, 0, len(acks))

	for _, a := range acks {
		msgCur, bcCur, ok := ParseDeliveryCursor(a.UpTo)
		if !ok {
			results = append(results, ConnectorAckResult{
				SessionID: a.SessionID,
				Taken:     false,
				Code:      "invalid_cursor",
				Cause:     "Cursor must match '<message_id>.<breadcrumb_id>'.",
			})
			continue
		}
		if pIdx, exists := validIdxBySession[a.SessionID]; exists {
			prev := parsed[pIdx]
			if msgCur > prev.msgCur || (msgCur == prev.msgCur && bcCur > prev.bcCur) {
				parsed[pIdx].msgCur = msgCur
				parsed[pIdx].bcCur = bcCur
			}
			continue
		}
		resIdx := len(results)
		results = append(results, ConnectorAckResult{SessionID: a.SessionID})
		validIdxBySession[a.SessionID] = len(parsed)
		parsed = append(parsed, parsedAck{
			idx:       resIdx,
			sessionID: a.SessionID,
			msgCur:    msgCur,
			bcCur:     bcCur,
		})
		sessionIDs = append(sessionIDs, a.SessionID)
	}

	if len(sessionIDs) > 0 {
		states, err := s.repo.GetDeliverySessionStates(ctx, sessionIDs)
		if err != nil {
			return nil, err
		}
		var maxMsgID, maxBCID int64
		var hasBounds bool
		if parityRepo, ok := s.repo.(ports.ConnectorDeliveryParityRepository); ok {
			mID, bID, bErr := parityRepo.GetMaxDeliveryIDs(ctx)
			if bErr != nil {
				return nil, bErr
			}
			maxMsgID, maxBCID, hasBounds = mID, bID, true
		}
		valid := make([]parsedAck, 0, len(parsed))
		for _, p := range parsed {
			st, ok := states[p.sessionID]
			if !ok {
				results[p.idx] = ConnectorAckResult{
					SessionID: p.sessionID,
					Taken:     false,
					Code:      "unknown",
					Cause:     "Session was not found.",
				}
				continue
			}
			if st.MachineID != actor.MachineID {
				results[p.idx] = ConnectorAckResult{
					SessionID: p.sessionID,
					Taken:     false,
					Code:      "unknown",
					Cause:     "Session belongs to another machine.",
				}
				continue
			}
			if st.EndedAt != nil {
				results[p.idx] = ConnectorAckResult{
					SessionID: p.sessionID,
					Taken:     false,
					Code:      "session_ended",
					Cause:     "Session has already ended.",
				}
				continue
			}
			if hasBounds && (p.msgCur > maxMsgID || p.bcCur > maxBCID) {
				results[p.idx] = ConnectorAckResult{
					SessionID: p.sessionID,
					Taken:     false,
					Code:      "future_cursor",
					Cause:     "Cursor exceeds existing message or breadcrumb IDs.",
				}
				continue
			}
			p.wakeMode = st.WakeMode
			valid = append(valid, p)
		}

		if len(valid) > 0 {
			// Acquire session row locks in deterministic ascending session_id
			// order within a single transaction to avoid deadlocks and cut
			// transaction overhead for batched acknowledgements.
			sort.SliceStable(valid, func(i, j int) bool {
				return valid[i].sessionID < valid[j].sessionID
			})
			if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
				for _, p := range valid {
					newMsg, newBC, txErr := s.repo.AdvanceDeliveryCursor(txCtx, p.sessionID, p.msgCur, p.bcCur, p.wakeMode, now)
					if txErr != nil {
						return txErr
					}
					if sr, ok := s.repo.(ports.SecretReceiptRepository); ok && p.msgCur > 0 {
						if _, txErr := sr.MarkSecretsReceivedUpTo(txCtx, p.sessionID, p.msgCur, now); txErr != nil {
							return txErr
						}
					}
					results[p.idx] = ConnectorAckResult{
						SessionID: p.sessionID,
						Taken:     true,
						Cursor:    fmt.Sprintf("%d.%d", newMsg, newBC),
					}
				}
				return nil
			}); err != nil {
				return nil, err
			}
		}
	}
	if s.bus != nil {
		anyTaken := false
		for _, res := range results {
			if res.Taken {
				anyTaken = true
				break
			}
		}
		if anyTaken {
			raw, _ := json.Marshal(map[string]any{
				"machine_id": actor.MachineID,
			})
			ev := ports.Event{
				Type:       "receipt.updated",
				Payload:    raw,
				OccurredAt: now,
			}
			if actor.UserID > 0 {
				ch := fmt.Sprintf("user_%d", actor.UserID)
				ev.Channel = ch
				_ = s.bus.Publish(ctx, ch, ev)
			}
		}
	}
	return results, nil
}

// AnnounceTurnWait records held messages while a session is busy and posts a silent waiting_turn line.
func (s *OrchestrationService) AnnounceTurnWait(
	ctx context.Context,
	actor domain.Actor,
	sessionID int64,
	messageIDs []int64,
	since time.Time,
) (int64, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return 0, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may announce pending turn waits.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	if len(messageIDs) == 0 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"At least one message_id is required.",
			"Provide one or more message IDs.",
			apiv3.FieldProblem{Name: "message_ids", Problem: "must not be empty"},
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return 0, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return 0, err
	}
	if sess.MachineID != actor.MachineID {
		return 0, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another machine.",
			"Use the token of the owning machine.",
		)
	}
	if sess.EndedAt != nil {
		return 0, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"Ended sessions cannot record turn waits.",
		)
	}
	if s.messaging == nil {
		return 0, fmt.Errorf("messaging service not configured")
	}

	var threadID int64
	for _, mid := range messageIDs {
		msg, err := s.messaging.repo.GetMessage(ctx, mid)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return 0, domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Message %d was not found.", mid),
					"Verify the message identifier.",
				)
			}
			return 0, err
		}
		if threadID == 0 {
			threadID = msg.ThreadID
		} else if msg.ThreadID != threadID {
			return 0, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"All pending messages must belong to the same thread.",
				"Group message_ids by thread.",
				apiv3.FieldProblem{Name: "message_ids", Problem: "must belong to a single thread"},
			)
		}
	}

	th, err := s.messaging.repo.GetThread(ctx, threadID)
	if err != nil {
		return 0, err
	}
	// Verify that the session (or its agent) participates in the target thread.
	sid := sess.ID
	_, hasSessPart, err := s.messaging.repo.FindParticipant(ctx, threadID, sess.AgentID, &sid)
	if err != nil {
		return 0, err
	}
	hasAgentPart := false
	if !hasSessPart {
		_, hasAgentPart, err = s.messaging.repo.FindParticipant(ctx, threadID, sess.AgentID, nil)
		if err != nil {
			return 0, err
		}
	}
	if !hasSessPart && !hasAgentPart {
		return 0, domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("Session %d is not a participant of thread %d.", sess.ID, threadID),
			"Only announce turn waits for threads in which the session participates.",
		)
	}
	if th.State != domain.ThreadStateOpen {
		// Closed or archived thread: return 0 without writing a notice.
		return 0, nil
	}

	now := s.clock.Now().UTC()
	if since.IsZero() {
		since = now
	}
	var lineID int64
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		sid := sess.ID
		aid := sess.AgentID
		eventData, _ := json.Marshal(map[string]any{
			"session_id":  sess.ID,
			"message_ids": messageIDs,
			"since":       since.UTC().Format(time.RFC3339),
		})
		lineText := fmt.Sprintf("⏳ %s (%s) is busy with a turn — %d message(s) waiting for delivery.", sess.Handle(), sess.Code, len(messageIDs))
		createdMsg, err := s.messaging.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &aid,
			CausedBySession: &sid,
			Content:         lineText,
			Event:           "waiting_turn",
			EventData:       eventData,
			CreatedAt:       now,
		})
		if err != nil {
			return err
		}
		_, err = s.repo.CreateTurnWait(txCtx, sess.ID, th.ID, createdMsg.ID, messageIDs, since.UTC(), now)
		if err != nil {
			return err
		}
		lineID = createdMsg.ID
		return nil
	})
	if err != nil {
		return 0, err
	}
	return lineID, nil
}

// MarkTurnWaitDelivered marks a turn-wait notice delivered and adds a checkmark reaction from the session.
func (s *OrchestrationService) MarkTurnWaitDelivered(ctx context.Context, actor domain.Actor, sessionID, lineID int64) (bool, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return false, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may mark turn waits delivered.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return false, err
	}
	if sess.MachineID != actor.MachineID {
		return false, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another machine.",
			"Use the token of the owning machine.",
		)
	}
	tw, err := s.repo.GetTurnWait(ctx, sessionID, lineID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Turn wait line %d was not found for session %d.", lineID, sessionID),
				"Verify the line identifier.",
			)
		}
		return false, err
	}

	now := s.clock.Now().UTC()
	var placed bool
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		marked, err := s.repo.MarkTurnWaitDelivered(txCtx, sessionID, lineID, now)
		if err != nil {
			return err
		}
		if s.messaging != nil {
			sid := sess.ID
			_, added, err := s.messaging.repo.AddReaction(txCtx, domain.Reaction{
				MessageID: lineID,
				ThreadID:  tw.ThreadID,
				AgentID:   sess.AgentID,
				SessionID: &sid,
				Emoji:     "✅",
				CreatedAt: now,
			})
			if err != nil {
				return err
			}
			placed = marked || added
		} else {
			placed = marked
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return placed, nil
}

// ServedWelcomeInput holds the payload for PUT /api/v3/connector/sessions/{session_id}/welcome.
type ServedWelcomeInput struct {
	Tool          string
	Source        string
	Body          string
	Characters    int
	Bytes         int
	MaxCharacters int
	MaxBytes      int
	Short         bool
}

// SaveServedWelcome persists the rendered welcome sheet delivered to a session.
func (s *OrchestrationService) SaveServedWelcome(ctx context.Context, actor domain.Actor, sessionID int64, in ServedWelcomeInput) (domain.ServedWelcome, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.ServedWelcome{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may save served welcomes.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ServedWelcome{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.ServedWelcome{}, err
	}
	if sess.MachineID != actor.MachineID {
		return domain.ServedWelcome{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another machine.",
			"Use the token of the owning machine.",
		)
	}
	tool := strings.TrimSpace(in.Tool)
	if tool == "" {
		tool = sess.AgentType
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = "startup"
	}
	in.Body = domain.TruncateRunes(in.Body, 64000)
	now := s.clock.Now().UTC()
	var saved domain.ServedWelcome
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		saved, txErr = s.repo.UpsertServedWelcome(txCtx, domain.ServedWelcome{
			SessionID:     sessionID,
			Tool:          tool,
			Source:        source,
			Body:          in.Body,
			Characters:    max(0, in.Characters),
			Bytes:         max(0, in.Bytes),
			MaxCharacters: max(0, in.MaxCharacters),
			MaxBytes:      max(0, in.MaxBytes),
			IsShort:       in.Short,
			ServedAt:      now,
		})
		return txErr
	})
	return saved, err
}

// RepositoryEndCheckInput holds the payload for POST /api/v3/sessions/{session_id}/repository-end-check.
type RepositoryEndCheckInput struct {
	MergedOnMain  bool
	MainBranch    string
	CommitsCount  int
	CommandAccess bool
}

// RepositoryEndCheckResult holds the response for POST /api/v3/sessions/{session_id}/repository-end-check.
type RepositoryEndCheckResult struct {
	Ask            bool
	Reason         string
	Question       string
	RepositoryID   int64
	DisplayName    string
	CurrentVersion int
	Describe       string
	Edit           string
	Verify         string
}

// RepositoryEndCheck performs the at-most-once end-of-session repository sheet check.
// The question is only asked for a non-liaison session that merged work onto the main
// branch of an active, tracked repository whose sheet the session has not already touched.
func (s *OrchestrationService) RepositoryEndCheck(
	ctx context.Context,
	actor domain.Actor,
	sessionID int64,
	in RepositoryEndCheckInput,
) (RepositoryEndCheckResult, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return RepositoryEndCheckResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication is required for repository end checks.",
			"Authenticate with a machine or session credential.",
		)
	}
	info, err := s.repo.GetSessionRepositoryInfo(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return RepositoryEndCheckResult{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return RepositoryEndCheckResult{}, err
	}
	if !actor.CanAdmin() && info.MachineID != actor.MachineID && info.OwnerUserID != actor.UserID {
		return RepositoryEndCheckResult{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot check a session belonging to another machine.",
			"Target a session owned by your machine.",
		)
	}
	if info.EndPromptAt != nil {
		return RepositoryEndCheckResult{Reason: "already_asked"}, nil
	}
	end, err := s.repo.GetRepositoryEndContext(ctx, sessionID, endCheckAuthorLabel(actor))
	if err != nil {
		return RepositoryEndCheckResult{}, err
	}
	dec := domain.EndOfSessionDecide(domain.EndOfSessionInput{
		IsLiaison:               end.IsLiaison,
		MergedOnMain:            in.MergedOnMain,
		AlreadyAsked:            false,
		AlreadyUpdatedInSession: end.Touched,
		Repo:                    end.Repo,
		MainBranch:              in.MainBranch,
		CommandAccess:           in.CommandAccess,
	})
	if !dec.Ask {
		return RepositoryEndCheckResult{Reason: dec.Reason}, nil
	}
	marked, err := s.repo.MarkSessionEndPrompted(ctx, sessionID, s.clock.Now().UTC())
	if err != nil {
		return RepositoryEndCheckResult{}, err
	}
	if !marked {
		return RepositoryEndCheckResult{Reason: "already_asked"}, nil
	}
	return RepositoryEndCheckResult{
		Ask:            true,
		Question:       dec.Question,
		RepositoryID:   dec.RepositoryID,
		DisplayName:    dec.DisplayName,
		CurrentVersion: dec.CurrentVersion,
		Describe:       dec.Describe,
		Edit:           dec.Edit,
		Verify:         dec.Verify,
	}, nil
}

// endCheckAuthorLabel returns the label under which an actor's sheet verifications are recorded.
func endCheckAuthorLabel(actor domain.Actor) string {
	return actorAuthorLabel(actor)
}

// ConnectorConfigView holds the durable configuration returned by GET /api/v3/connector/config.
type ConnectorConfigView struct {
	Machine       string
	Account       string
	Version       string
	Tools         map[string]string
	Roots         map[string]string
	ToolAccounts  map[string]string
	Repositories  map[string]string
	TrustedRoots  map[string]string
	Folders       []string
	Installations []domain.Installation
}

// GetConnectorConfig reads real inventory choices, folders, and installations from PostgreSQL.
func (s *OrchestrationService) GetConnectorConfig(ctx context.Context, actor domain.Actor) (ConnectorConfigView, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return ConnectorConfigView{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may read connector configuration.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	choices, err := s.repo.ListInventoryChoicesByMachine(ctx, actor.MachineID)
	if err != nil {
		return ConnectorConfigView{}, err
	}
	folders, err := s.repo.ListMachineFolders(ctx, actor.MachineID, 100)
	if err != nil {
		return ConnectorConfigView{}, err
	}
	installations, err := s.repo.ListInstallationsByMachine(ctx, actor.MachineID)
	if err != nil {
		return ConnectorConfigView{}, err
	}

	view := ConnectorConfigView{
		Machine:       actor.MachineName,
		Account:       actor.UserLogin,
		Tools:         map[string]string{},
		Roots:         map[string]string{},
		ToolAccounts:  map[string]string{},
		Repositories:  map[string]string{},
		TrustedRoots:  map[string]string{},
		Folders:       folders,
		Installations: installations,
	}

	for _, c := range domain.AlignChoiceSpellings(choices) {
		state := normalizeChoiceState(c.State)
		kind := normalizeChoiceKind(c.Kind)
		switch kind {
		case "tool":
			view.Tools[c.Key] = state
		case "root":
			view.Roots[c.Key] = state
		case "tool_account":
			view.ToolAccounts[c.Key] = state
		case "repository":
			view.Repositories[c.Key] = state
		case "trusted_root":
			view.TrustedRoots[c.Key] = state
		}
	}
	view.Folders = mergeConfirmedRepositoryFolders(folders, choices)
	view.Version = connectorConfigVersion(choices)
	return view, nil
}

// connectorConfigVersion identifies the choices of one machine. It depends on
// their content alone, so it survives a server restart and a choice written
// again unchanged; GET /api/v3/connector/config and GET
// /api/v3/connector/actions must both serve it, or a connector would reread
// its configuration at every poll.
func connectorConfigVersion(choices []domain.InventoryChoice) string {
	lines := make([]string, 0, len(choices))
	for _, c := range domain.AlignChoiceSpellings(choices) {
		lines = append(lines, normalizeChoiceKind(c.Kind)+"|"+c.Key+"|"+normalizeChoiceState(c.State))
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:8])
}

// GetConnectorFolders returns recent working directories observed on the machine
// together with confirmed repository paths from inventory choices.
func (s *OrchestrationService) GetConnectorFolders(ctx context.Context, actor domain.Actor) ([]string, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may list machine folders.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	folders, err := s.repo.ListMachineFolders(ctx, actor.MachineID, 100)
	if err != nil {
		return nil, err
	}
	choices, err := s.repo.ListInventoryChoicesByMachine(ctx, actor.MachineID)
	if err != nil {
		return nil, err
	}
	return mergeConfirmedRepositoryFolders(folders, choices), nil
}

func mergeConfirmedRepositoryFolders(sessionFolders []string, choices []domain.InventoryChoice) []string {
	out := make([]string, 0, len(sessionFolders)+len(choices))
	seen := make(map[string]struct{}, len(sessionFolders)+len(choices))
	for _, f := range sessionFolders {
		clean := domain.RepoPathKey(f)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, f)
	}
	for _, c := range choices {
		if normalizeChoiceKind(c.Kind) != "repository" || normalizeChoiceState(c.State) != "confirmed" {
			continue
		}
		clean := domain.RepoPathKey(c.Key)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, strings.TrimSpace(c.Key))
	}
	return out
}

// ConnectorChoicesInput holds installer choices pushed via PUT /api/v3/connector/choices.
type ConnectorChoicesInput struct {
	Tools        map[string]string
	Roots        map[string]string
	ToolAccounts map[string]string
	Repositories map[string]string
	TrustedRoots map[string]string
}

// PutConnectorChoices persists machine inventory choices into inventory_choices.
func (s *OrchestrationService) PutConnectorChoices(ctx context.Context, actor domain.Actor, in ConnectorChoicesInput) (ConnectorConfigView, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return ConnectorConfigView{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may update machine choices.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	groups := []struct {
		kind string
		data map[string]string
	}{
		{kind: "tool", data: in.Tools},
		{kind: "root", data: in.Roots},
		{kind: "tool_account", data: in.ToolAccounts},
		{kind: "repository", data: in.Repositories},
		{kind: "trusted_root", data: in.TrustedRoots},
	}

	now := s.clock.Now().UTC()
	decidedBy := actor.MachineName
	if decidedBy == "" {
		decidedBy = "connector"
	}

	var rows []domain.InventoryChoice
	for _, g := range groups {
		for k, st := range g.data {
			key := strings.TrimSpace(k)
			state := strings.ToLower(strings.TrimSpace(st))
			if key == "" || len(key) > 1024 {
				return ConnectorConfigView{}, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Choice key must be between 1 and 1024 characters.",
					"Provide valid non-empty keys.",
					apiv3.FieldProblem{Name: g.kind, Problem: "invalid key"},
				)
			}
			if g.kind == "repository" || g.kind == "repository_zdr" || g.kind == "root" || g.kind == "trusted_root" {
				canon := domain.CanonicalRepoPathKey(key)
				if canon == "" {
					return ConnectorConfigView{}, domain.InvalidInput(
						apiv3.CodeInvalidField,
						fmt.Sprintf("Invalid path key %q for %s.", k, g.kind),
						"Provide an absolute non-root path without relative segments.",
						apiv3.FieldProblem{Name: g.kind, Problem: "must be an absolute canonical path"},
					)
				}
				key = canon
			}
			if state != "confirmed" && state != "excluded" {
				return ConnectorConfigView{}, domain.InvalidInput(
					apiv3.CodeInvalidField,
					fmt.Sprintf("Invalid choice state %q for %s.", st, g.kind),
					"Use 'confirmed' or 'excluded'.",
					apiv3.FieldProblem{Name: g.kind, Problem: "state must be confirmed or excluded"},
				)
			}
			rows = append(rows, domain.InventoryChoice{
				MachineID: actor.MachineID,
				Kind:      g.kind,
				Key:       key,
				State:     state,
				DecidedAt: now,
				DecidedBy: decidedBy,
			})
		}
	}

	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, c := range rows {
			if _, err := s.repo.UpsertInventoryChoice(txCtx, c); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return ConnectorConfigView{}, err
	}

	s.NotifyMachineConfigChanged(ctx, actor.MachineID)
	return s.GetConnectorConfig(ctx, actor)
}

// NotifyMachineConfigChanged wakes the waiting connector of a machine after a
// write to its inventory choices. Every writer of inventory_choices calls it,
// once the write is committed.
func (s *OrchestrationService) NotifyMachineConfigChanged(ctx context.Context, machineID int64) {
	s.publishMachineWake(ctx, machineID, "config.updated", map[string]any{
		"machine_id": machineID,
	})
}

// ConnectorSessionMetricInput holds one session's metrics from PUT /api/v3/connector/sessions/metrics.
type ConnectorSessionMetricInput struct {
	SessionID    int64
	Tool         string
	Version      string
	Present      map[string]any
	Missing      map[string]any
	Model        string
	Reasoning    string
	ContextUsed  *int
	ContextMax   *int
	InTurn       *bool
	Nature       string
	MetricState  string
	MetricReason string
	MeasuredFor  *time.Time
}

// ConnectorSessionAck reports acceptance or refusal of one session metric or activity item.
type ConnectorSessionAck struct {
	SessionID            int64
	Taken                bool
	Code                 string
	Reason               string
	AutoHandoffTriggered bool
	ObservedCompactions  []int64
}

// PutConnectorSessionMetrics persists session metrics and triggers automatic handoffs when threshold is crossed.
func (s *OrchestrationService) PutConnectorSessionMetrics(
	ctx context.Context,
	actor domain.Actor,
	items []ConnectorSessionMetricInput,
) ([]ConnectorSessionAck, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may push session metrics.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	autoCfg, _ := s.repo.GetUserAutoSuccessorConfig(ctx, actor.UserID)
	if autoCfg.Threshold <= 0 {
		autoCfg.Threshold = domain.DefaultAutoSuccessorThreshold
	}

	// Phase 1: one read for the whole batch, then per-item ownership checks.
	guards, err := s.loadConnectorGuards(ctx, sessionIDsOf(items, func(it ConnectorSessionMetricInput) int64 { return it.SessionID }))
	if err != nil {
		return nil, err
	}
	type metricWork struct {
		it            ConnectorSessionMetricInput
		nature        string
		mState        string
		before        *int
		prevModel     string
		prevReasoning string
	}
	acks := make([]ConnectorSessionAck, len(items))
	work := make([]*metricWork, len(items))
	recs := make([]domain.SessionMetricRecord, 0, len(items))
	for i, it := range items {
		if ack, refused := refuseConnectorItem(it.SessionID, actor.MachineID, guards); refused {
			acks[i] = ack
			continue
		}
		nature := strings.ToLower(strings.TrimSpace(it.Nature))
		switch nature {
		case "fill", "remplissage":
			nature = "fill"
		case "cumulative", "cumul":
			nature = "cumulative"
		default:
			nature = ""
		}
		mState := strings.ToLower(strings.TrimSpace(it.MetricState))
		switch mState {
		case "failed", "echec":
			mState = "failed"
		case "ok":
			mState = "ok"
		case "":
			mState = ""
		default:
			mState = "ok"
		}
		var capsJSON []byte
		if len(it.Present) > 0 || len(it.Missing) > 0 {
			capsJSON, _ = json.Marshal(map[string]any{
				"present": it.Present,
				"missing": it.Missing,
				"version": it.Version,
			})
		}
		measuredAt := now
		recs = append(recs, domain.SessionMetricRecord{
			SessionID:    it.SessionID,
			ContextUsed:  it.ContextUsed,
			ContextMax:   it.ContextMax,
			Nature:       nature,
			MetricState:  mState,
			MetricReason: strings.TrimSpace(it.MetricReason),
			MeasuredAt:   &measuredAt,
			MeasuredFor:  it.MeasuredFor,
			Model:        strings.TrimSpace(it.Model),
			Reasoning:    strings.TrimSpace(it.Reasoning),
			Capabilities: capsJSON,
			InTurn:       it.InTurn,
		})
		g := guards[it.SessionID]
		work[i] = &metricWork{
			it:            it,
			nature:        nature,
			mState:        mState,
			before:        g.ContextUsed,
			prevModel:     g.Model,
			prevReasoning: g.Reasoning,
		}
	}

	// Phase 2: one transaction (one commit) for every accepted session.
	compRepo, hasCompRepo := s.repo.(ports.CompactionLifecycleRepository)
	observed := make(map[int64][]int64)
	if len(recs) > 0 {
		if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			if err := s.upsertSessionMetricsMany(txCtx, recs); err != nil {
				return err
			}
			for _, w := range work {
				if w == nil || !hasCompRepo || w.before == nil || *w.before <= 0 ||
					w.it.ContextUsed == nil || w.nature == "cumulative" ||
					!(float64(*w.it.ContextUsed) < float64(*w.before)*0.5) {
					continue
				}
				closedIDs, cErr := compRepo.CompleteOpenCompactionsForSession(txCtx, w.it.SessionID, *w.before, *w.it.ContextUsed, now)
				if cErr != nil {
					return cErr
				}
				observed[w.it.SessionID] = closedIDs
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}

	// Phase 3: presence and automatic handoff, per accepted session.
	for i, w := range work {
		if w == nil {
			continue
		}
		it, nature, mState := w.it, w.nature, w.mState
		observedCompactions := observed[it.SessionID]
		if it.InTurn != nil {
			inTurn := *it.InTurn
			s.mergeSessionPresence(ctx, it.SessionID, now, func(p *ports.SessionPresence) {
				v := inTurn
				p.InTurn = &v
			})
		}

		s.maybeRecordLaunchConfigDrift(ctx, actor, it, w.prevModel, w.prevReasoning, now)

		autoTriggered := false
		effectiveThreshold := domain.AutoHandoffEffectiveThreshold(autoCfg.Threshold, it.ContextMax)
		if autoCfg.Enabled && effectiveThreshold > 0 &&
			it.ContextUsed != nil && *it.ContextUsed >= effectiveThreshold &&
			nature != "cumulative" && (mState == "" || mState == "ok") {
			aboveCap := it.InTurn == nil || !*it.InTurn || float64(*it.ContextUsed) > domain.AutoHandoffInTurnCap(effectiveThreshold, it.ContextMax)
			if aboveCap {
				guard, gErr := s.repo.GetSessionAutoHandoffGuard(ctx, it.SessionID)
				recentAbandon := guard.LastAbandonedAt != nil && now.Before(guard.LastAbandonedAt.Add(time.Hour))
				cooldownKey := fmt.Sprintf("auto_handoff_cooldown:%d", it.SessionID)
				onCooldown := false
				if s.ephemeral != nil {
					if v, ok, err := s.ephemeral.GetKV(ctx, cooldownKey); err == nil && ok && len(v) > 0 {
						onCooldown = true
					}
				}
				onRefusalCooldown := s.isAutoHandoffRefusalOnCooldown(ctx, it.SessionID, now)
				globalRateLimited := (guard.LastGlobalAutoAt != nil && now.Before(guard.LastGlobalAutoAt.Add(time.Minute))) ||
					s.isAutoHandoffGlobalRateLimited(ctx, now)
				if gErr == nil &&
					!guard.SessionEnded &&
					!guard.AutoSuccessorExcluded &&
					guard.LaunchedByAgora &&
					!guard.HasActiveHandoff &&
					!guard.AlreadyRelayed &&
					!guard.HasPendingTerminate &&
					!recentAbandon &&
					!onCooldown &&
					!onRefusalCooldown &&
					!globalRateLimited {
					sess, sErr := s.sessions.GetSessionByID(ctx, it.SessionID)
					if sErr != nil {
						acks[i] = ConnectorSessionAck{SessionID: it.SessionID, Taken: true, ObservedCompactions: observedCompactions}
						continue
					}
					ctxUsed := *it.ContextUsed
					thresh := effectiveThreshold
					handoffTool := ""
					handoffModel := ""
					handoffEffort := ""
					sessTool := strings.TrimSpace(it.Tool)
					if sessTool == "" {
						sessTool = inferSessionTool(sess.Adapter, sess.AgentType)
					}
					zdrBlocked := false
					// On a client project the data marks choose the successor, in RequestHandoff.
					marks, marksErr := s.sessionProjectMarks(ctx, sess)
					if marksErr != nil {
						zdrBlocked = true
					} else if !marks.ClientZDR {
						if _, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
							insts, instErr := s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
							choices, choicesErr := s.repo.ListInventoryChoicesByMachine(ctx, sess.MachineID)
							accounts, accErr := s.repo.ListToolAccountsByOwner(ctx, sess.OwnerUserID)
							// A failed guard read refuses.
							if instErr != nil || choicesErr != nil || accErr != nil {
								zdrBlocked = true
							} else if domain.CheckSessionToolZDRAllowed(sessTool, sess.CWD, sess.Repo, insts, accounts, choices) != nil {
								// Non-ZDR session on a ZDR-required target: arbitrate a ZDR-compliant
								// successor tool on this machine, or suppress auto-handoff if none exists.
								declared, available, _ := filterAvailableInstallations(insts, choices)
								arbInsts := available
								if len(declared) == 0 {
									arbInsts = insts
								}
								if len(declared) > 0 && len(available) == 0 {
									zdrBlocked = true
								} else if choice, arbErr := s.arbitrateForRank(ctx, sess.OwnerUserID, domain.StandardRank, arbInsts, marks, true, "handoff"); arbErr == nil && choice != nil && domain.ModelGuaranteesZDR(choice.Model) {
									handoffTool = choice.Model.Tool
									handoffModel = choice.Model.ID
									handoffEffort = choice.Model.Effort
								} else {
									zdrBlocked = true
								}
							}
						}
					}
					if zdrBlocked {
						s.recordAutoHandoffRefusal(ctx, it.SessionID, now)
					} else {
						_, hErr := s.RequestHandoff(ctx, actor, it.SessionID, RequestHandoffInput{
							Tool:             handoffTool,
							Model:            handoffModel,
							Reasoning:        handoffEffort,
							Reason:           fmt.Sprintf("Automatic handoff: context reached %d tokens (threshold %d).", ctxUsed, thresh),
							TriggerKind:      "auto",
							TriggerContext:   &ctxUsed,
							TriggerThreshold: &thresh,
						})
						if hErr == nil {
							autoTriggered = true
							if s.ephemeral != nil {
								_ = s.ephemeral.SetKV(ctx, cooldownKey, []byte(now.Format(time.RFC3339)), time.Hour)
							}
							s.recordAutoHandoffGlobalTrigger(ctx, now)
						} else {
							s.logAutoHandoffFailure(sess, ctxUsed, thresh, it.ContextMax, hErr)
							s.recordAutoHandoffRefusal(ctx, it.SessionID, now)
						}
					}
				}
			}
		}

		acks[i] = ConnectorSessionAck{
			SessionID:            it.SessionID,
			Taken:                true,
			AutoHandoffTriggered: autoTriggered,
			ObservedCompactions:  observedCompactions,
		}
	}
	if len(acks) > 0 {
		s.publishUIEvent(ctx, actor.UserID, "session.metrics", map[string]any{
			"machine_id": actor.MachineID,
		})
	}
	return acks, nil
}

const (
	autoHandoffRefusalCooldown = 15 * time.Minute
	autoHandoffGlobalInterval  = time.Minute
	autoHandoffGlobalKVKey     = "auto_handoff_global_last"
)

func (s *OrchestrationService) logAutoHandoffFailure(sess domain.SessionDetail, ctxUsed, threshold int, contextMax *int, err error) {
	if err == nil {
		return
	}
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}
	attrs := []any{
		slog.Int64("session_id", sess.ID),
		slog.String("session_code", sess.Code),
		slog.String("agent", sess.AgentName),
		slog.String("machine", sess.MachineName),
		slog.Int("context_used", ctxUsed),
		slog.Int("threshold", threshold),
		slog.String("error", err.Error()),
	}
	if contextMax != nil && *contextMax > 0 {
		attrs = append(attrs, slog.Int("context_max", *contextMax))
	}
	var refusal *domain.Refusal
	if errors.As(err, &refusal) {
		attrs = append(attrs, slog.String("code", string(refusal.Code)))
		logger.Warn("automatic handoff refused", attrs...)
		return
	}
	logger.Error("automatic handoff failed", attrs...)
}

func (s *OrchestrationService) isAutoHandoffRefusalOnCooldown(ctx context.Context, sessionID int64, now time.Time) bool {
	if s.ephemeral != nil {
		key := fmt.Sprintf("auto_handoff_refusal:%d", sessionID)
		if v, ok, err := s.ephemeral.GetKV(ctx, key); err == nil && ok && len(v) > 0 {
			if ts, pErr := time.Parse(time.RFC3339Nano, string(v)); pErr == nil {
				if now.Before(ts.Add(autoHandoffRefusalCooldown)) {
					return true
				}
			} else {
				return true
			}
		}
	}
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	if until, ok := s.autoRefusalUntil[sessionID]; ok && now.Before(until) {
		return true
	}
	return false
}

func (s *OrchestrationService) recordAutoHandoffRefusal(ctx context.Context, sessionID int64, now time.Time) {
	if s.ephemeral != nil {
		key := fmt.Sprintf("auto_handoff_refusal:%d", sessionID)
		_ = s.ephemeral.SetKV(ctx, key, []byte(now.Format(time.RFC3339Nano)), autoHandoffRefusalCooldown)
	}
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	if s.autoRefusalUntil == nil {
		s.autoRefusalUntil = make(map[int64]time.Time)
	}
	s.autoRefusalUntil[sessionID] = now.Add(autoHandoffRefusalCooldown)
}

func (s *OrchestrationService) isAutoHandoffGlobalRateLimited(ctx context.Context, now time.Time) bool {
	if s.ephemeral != nil {
		if v, ok, err := s.ephemeral.GetKV(ctx, autoHandoffGlobalKVKey); err == nil && ok && len(v) > 0 {
			if ts, pErr := time.Parse(time.RFC3339Nano, string(v)); pErr == nil {
				if now.Before(ts.Add(autoHandoffGlobalInterval)) {
					return true
				}
			} else {
				return true
			}
		}
	}
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	return !s.autoGlobalLast.IsZero() && now.Before(s.autoGlobalLast.Add(autoHandoffGlobalInterval))
}

func (s *OrchestrationService) recordAutoHandoffGlobalTrigger(ctx context.Context, now time.Time) {
	if s.ephemeral != nil {
		_ = s.ephemeral.SetKV(ctx, autoHandoffGlobalKVKey, []byte(now.Format(time.RFC3339Nano)), autoHandoffGlobalInterval)
	}
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	s.autoGlobalLast = now
}

// ConnectorActivityInput holds one session's activity and token readings from PUT /api/v3/connector/activity.
type ConnectorActivityInput struct {
	SessionID        int64
	State            string
	Detail           string
	Since            *time.Time
	Permission       *ConnectorActivityPermission
	InputTokens      *int64
	OutputTokens     *int64
	CacheReadTokens  *int64
	CacheWriteTokens *int64
	Requests         *int
}

func normalizeActivityState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "working", "travaille", "thinking", "tool":
		return "working"
	case "waiting", "attend", "permission":
		return "waiting"
	case "idle", "inactif":
		return "idle"
	case "unknown", "inconnu":
		return "unknown"
	default:
		return ""
	}
}

func truncateActivityDetail(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) > maxActivityDetailRunes {
		return string(r[:maxActivityDetailRunes])
	}
	return s
}

func (s *OrchestrationService) publishUIEvent(ctx context.Context, userID int64, evType string, payloadMap map[string]any) {
	if s.bus == nil {
		return
	}
	raw, _ := json.Marshal(payloadMap)
	ev := ports.Event{
		Type:       evType,
		Payload:    raw,
		OccurredAt: s.clock.Now().UTC(),
	}
	if userID > 0 {
		ch := fmt.Sprintf("user_%d", userID)
		ev.Channel = ch
		_ = s.bus.Publish(ctx, ch, ev)
	}
}

// PutConnectorActivity persists per-minute session activity and token totals into activity_minutes and session_metrics.
func (s *OrchestrationService) PutConnectorActivity(
	ctx context.Context,
	actor domain.Actor,
	items []ConnectorActivityInput,
) ([]ConnectorSessionAck, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may push session activity.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	minute := now.Truncate(time.Minute)

	// Phase 1: one read for the whole batch, then per-item ownership checks.
	guards, err := s.loadConnectorGuards(ctx, sessionIDsOf(items, func(it ConnectorActivityInput) int64 { return it.SessionID }))
	if err != nil {
		return nil, err
	}
	type activityWork struct {
		it        ConnectorActivityInput
		normState string
		hasTokens bool
		curr      domain.SessionTokenBaseline
		workByMin map[time.Time]int
	}
	acks := make([]ConnectorSessionAck, len(items))
	work := make([]*activityWork, len(items))
	var presenceIDs []int64
	for i, it := range items {
		if ack, refused := refuseConnectorItem(it.SessionID, actor.MachineID, guards); refused {
			acks[i] = ack
			continue
		}
		w := &activityWork{it: it, normState: normalizeActivityState(it.State)}
		w.hasTokens = it.InputTokens != nil || it.OutputTokens != nil || it.CacheReadTokens != nil || it.CacheWriteTokens != nil || it.Requests != nil
		if w.hasTokens {
			if it.InputTokens != nil && *it.InputTokens > 0 {
				w.curr.Input = *it.InputTokens
			}
			if it.OutputTokens != nil && *it.OutputTokens > 0 {
				w.curr.Output = *it.OutputTokens
			}
			if it.CacheReadTokens != nil && *it.CacheReadTokens > 0 {
				w.curr.CacheRead = *it.CacheReadTokens
			}
			if it.CacheWriteTokens != nil && *it.CacheWriteTokens > 0 {
				w.curr.CacheWrite = *it.CacheWriteTokens
			}
			if it.Requests != nil && *it.Requests >= 0 {
				v := *it.Requests
				w.curr.Requests = &v
			}
		}
		if w.normState != "" {
			presenceIDs = append(presenceIDs, it.SessionID)
		}
		work[i] = w
	}
	// Credit working seconds since the previous activity report when the session was working.
	if len(presenceIDs) > 0 {
		prevMap := s.GetSessionPresences(ctx, presenceIDs)
		for _, w := range work {
			if w == nil || w.normState == "" {
				continue
			}
			if prev, ok := prevMap[w.it.SessionID]; ok {
				w.workByMin = distributeWorkingSeconds(prev.ActivityState, prev.ActivityAt, now)
			}
		}
	}

	// Phase 2: one transaction (one commit) for every accepted session.
	accepted := 0
	for _, w := range work {
		if w != nil {
			accepted++
		}
	}
	var closedReqs []closedPermissionRequest
	if accepted > 0 {
		sequential := hasDuplicateIDs(sessionIDsOf(items, func(it ConnectorActivityInput) int64 { return it.SessionID }))
		if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var lines []domain.ActivityMinuteRecord
			var mrecs []domain.SessionMetricRecord
			flush := func() error {
				if err := s.upsertActivityMinutesMany(txCtx, lines); err != nil {
					return err
				}
				if err := s.upsertSessionMetricsMany(txCtx, mrecs); err != nil {
					return err
				}
				lines, mrecs = nil, nil
				return nil
			}
			for _, w := range work {
				if w == nil {
					continue
				}
				it := w.it
				var delta *domain.SessionTokenBaseline
				if w.hasTokens {
					base, err := s.repo.GetSessionTokenBaseline(txCtx, it.SessionID)
					if err != nil {
						return err
					}
					delta = computeTokenDelta(base, w.curr)
				}
				g := guards[it.SessionID]
				minuteReasoning := domain.EffectiveMinuteReasoning("", g.Reasoning, g.Model)
				lines = append(lines, buildActivityMinuteRecords(it.SessionID, minute, w.workByMin, delta, minuteReasoning)...)
				if w.hasTokens {
					tNow := now
					mrecs = append(mrecs, domain.SessionMetricRecord{
						SessionID:          it.SessionID,
						TokensInput:        it.InputTokens,
						TokensOutput:       it.OutputTokens,
						TokensCacheRead:    it.CacheReadTokens,
						TokensCacheWrite:   it.CacheWriteTokens,
						TokensRequestCount: it.Requests,
						TokensAt:           &tNow,
					})
				}
				if sequential {
					// A session repeated in the batch must see its own earlier write.
					if err := flush(); err != nil {
						return err
					}
				}
			}
			if err := flush(); err != nil {
				return err
			}
			for _, w := range work {
				if w == nil || w.normState == "" {
					continue
				}
				var perm *domain.PermissionBlock
				if w.it.Permission != nil {
					perm = domain.NewPermissionBlock(w.it.Permission.Tool, w.it.Permission.Description)
				}
				closed, txErr := s.followPermissionWait(txCtx, w.it.SessionID, w.normState, strings.TrimSpace(w.it.Detail), w.it.Since, perm, now)
				if txErr != nil {
					return txErr
				}
				closedReqs = append(closedReqs, closed...)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	s.publishClosedPermissionRequests(ctx, closedReqs, now)

	// Phase 3: presence, per accepted session.
	for i, w := range work {
		if w == nil {
			continue
		}
		if w.normState != "" {
			normState := w.normState
			detail := truncateActivityDetail(w.it.Detail)
			since := w.it.Since
			s.mergeSessionPresence(ctx, w.it.SessionID, now, func(p *ports.SessionPresence) {
				t := now
				prevState := p.ActivityState
				p.ActivityState = normState
				p.ActivityDetail = detail
				p.ActivityAt = &t
				if since != nil {
					ts := since.UTC()
					p.ActivitySince = &ts
				} else if prevState != normState || p.ActivitySince == nil {
					p.ActivitySince = &t
				}
			})
		}
		acks[i] = ConnectorSessionAck{SessionID: w.it.SessionID, Taken: true}
	}
	if len(acks) > 0 {
		s.publishUIEvent(ctx, actor.UserID, "session.activity", map[string]any{
			"machine_id": actor.MachineID,
		})
	}
	return acks, nil
}

// computeTokenDelta computes the non-negative delta between two cumulative token snapshots.
// When prev is nil (first send of a fresh conversation), baseline is zero and the full
// snapshot is credited. When any counter goes backwards (rewritten transcript or reset),
// it returns nil so the baseline is reset without crediting anything.
func computeTokenDelta(prev *domain.SessionTokenBaseline, curr domain.SessionTokenBaseline) *domain.SessionTokenBaseline {
	if prev == nil {
		zero := 0
		prev = &domain.SessionTokenBaseline{Requests: &zero}
	}
	if curr.Input < prev.Input ||
		curr.Output < prev.Output ||
		curr.CacheRead < prev.CacheRead ||
		curr.CacheWrite < prev.CacheWrite {
		return nil
	}
	var reqDelta *int
	if prev.Requests != nil && curr.Requests != nil {
		if *curr.Requests < *prev.Requests {
			return nil
		}
		d := *curr.Requests - *prev.Requests
		reqDelta = &d
	}
	return &domain.SessionTokenBaseline{
		Input:      curr.Input - prev.Input,
		Output:     curr.Output - prev.Output,
		CacheRead:  curr.CacheRead - prev.CacheRead,
		CacheWrite: curr.CacheWrite - prev.CacheWrite,
		Requests:   reqDelta,
	}
}

// distributeWorkingSeconds credits elapsed working seconds between the previous report and now
// when the previous state was "working", capped at activityWorkMaxDuration and split across UTC minutes.
func distributeWorkingSeconds(prevState string, prevAt *time.Time, now time.Time) map[time.Time]int {
	if prevState != "working" || prevAt == nil {
		return nil
	}
	start := prevAt.UTC()
	end := now.UTC()
	if !end.After(start) {
		return nil
	}
	if maxEnd := start.Add(activityWorkMaxDuration); end.After(maxEnd) {
		end = maxEnd
	}
	out := make(map[time.Time]int)
	t := start
	for t.Before(end) {
		minStart := t.Truncate(time.Minute)
		edge := minStart.Add(time.Minute)
		segEnd := edge
		if end.Before(segEnd) {
			segEnd = end
		}
		sec := int(math.Round(segEnd.Sub(t).Seconds()))
		if sec > 0 {
			out[minStart] += sec
		}
		t = edge
	}
	return out
}

// buildActivityMinuteRecords merges credited working seconds and token deltas into
// sorted non-empty ActivityMinuteRecord increments ready for additive upsert.
func buildActivityMinuteRecords(
	sessionID int64,
	nowMinute time.Time,
	workByMin map[time.Time]int,
	delta *domain.SessionTokenBaseline,
	reasoning string,
) []domain.ActivityMinuteRecord {
	normReasoning := domain.NormalizeUsageReasoning(reasoning)
	byMin := make(map[time.Time]*domain.ActivityMinuteRecord, len(workByMin)+1)
	for m, sec := range workByMin {
		if sec <= 0 {
			continue
		}
		mt := m.UTC().Truncate(time.Minute)
		byMin[mt] = &domain.ActivityMinuteRecord{
			SessionID:      sessionID,
			Minute:         mt,
			WorkingSeconds: sec,
			Reasoning:      normReasoning,
		}
	}
	if delta != nil {
		req := 0
		if delta.Requests != nil && *delta.Requests > 0 {
			req = *delta.Requests
		}
		if delta.Input > 0 || delta.Output > 0 || delta.CacheRead > 0 || delta.CacheWrite > 0 || req > 0 {
			mt := nowMinute.UTC().Truncate(time.Minute)
			rec, ok := byMin[mt]
			if !ok {
				rec = &domain.ActivityMinuteRecord{
					SessionID: sessionID,
					Minute:    mt,
					Reasoning: normReasoning,
				}
				byMin[mt] = rec
			}
			rec.InputTokens += delta.Input
			rec.OutputTokens += delta.Output
			rec.CacheReadTokens += delta.CacheRead
			rec.CacheWriteTokens += delta.CacheWrite
			rec.Requests += req
		}
	}
	if len(byMin) == 0 {
		return nil
	}
	keys := make([]time.Time, 0, len(byMin))
	for k := range byMin {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Before(keys[j]) })
	out := make([]domain.ActivityMinuteRecord, 0, len(keys))
	for _, k := range keys {
		out = append(out, *byMin[k])
	}
	return out
}

// ConnectorToolAccountQuotaInput holds a single quota window inside PUT /api/v3/connector/tool-accounts.
type ConnectorToolAccountQuotaInput struct {
	Scope       string
	Window      string
	Utilization *float64
	ResetsAt    *time.Time
}

// ConnectorToolAccountInput holds a single tool account report from PUT /api/v3/connector/tool-accounts.
type ConnectorToolAccountInput struct {
	Provider      string
	ProviderLabel string
	Label         string
	Type          string
	BillingTier   string
	Tools         []string
	Identifier    string
	State         string
	Plan          string
	Reliability   string
	Error         string
	ErrorCode     string
	Deferred      bool
	Request       bool
	Contract      any
	Present       map[string]any
	Missing       map[string]any
	MissingCodes  map[string]string
	Quotas        []ConnectorToolAccountQuotaInput
}

// ConnectorToolAccountResult holds the server response for one tool account entry.
type ConnectorToolAccountResult struct {
	ID         int64
	Provider   string
	Label      string
	Quotas     []domain.QuotaWindow
	NextReadAt *time.Time
	Error      string
}

func normalizeChoiceKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "outil", "tool":
		return "tool"
	case "racine", "root":
		return "root"
	case "compte", "tool_account":
		return "tool_account"
	case "depot", "repository":
		return "repository"
	case "racine_confiance", "trusted_root":
		return "trusted_root"
	default:
		return strings.TrimSpace(kind)
	}
}

func normalizeChoiceState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "confirme", "confirmed":
		return "confirmed"
	case "exclu", "excluded":
		return "excluded"
	case "detecte", "detected":
		return "detected"
	default:
		return strings.TrimSpace(state)
	}
}

// PutConnectorToolAccounts persists tool accounts, quotas, and quota history, returning shared-cadence next_read_at slots.
func (s *OrchestrationService) PutConnectorToolAccounts(
	ctx context.Context,
	actor domain.Actor,
	items []ConnectorToolAccountInput,
) ([]ConnectorToolAccountResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may push tool accounts.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	out := make([]ConnectorToolAccountResult, 0, len(items))

	existingQuotas, err := s.repo.ListQuotasByOwner(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	latestMeasuredByAcc := make(map[int64]time.Time)
	usage5hByAcc := make(map[int64]float64)
	usage5hTimeByAcc := make(map[int64]time.Time)
	for _, qw := range existingQuotas {
		if prev, ok := latestMeasuredByAcc[qw.ToolAccountID]; !ok || qw.MeasuredAt.After(prev) {
			latestMeasuredByAcc[qw.ToolAccountID] = qw.MeasuredAt.UTC()
		}
		if domain.NormalizeQuotaWindow(qw.WindowName) == "5h" && qw.Utilization != nil {
			if prevT, ok := usage5hTimeByAcc[qw.ToolAccountID]; !ok || qw.MeasuredAt.After(prevT) {
				usage5hByAcc[qw.ToolAccountID] = *qw.Utilization
				usage5hTimeByAcc[qw.ToolAccountID] = qw.MeasuredAt.UTC()
			}
		}
	}

	for _, it := range items {
		provider := strings.ToLower(strings.TrimSpace(it.Provider))
		if provider == "" {
			continue
		}
		label := strings.TrimSpace(it.Label)
		if label == "" {
			label = provider
		}
		accType := strings.ToLower(strings.TrimSpace(it.Type))
		if !domain.IsValidAccountType(accType) {
			accType = domain.AccountTypeSubscription
		}
		key := strings.TrimSpace(it.Identifier)
		if len(key) < 3 {
			key = fmt.Sprintf("%s:machine:%s", provider, actor.MachineName)
		}
		errMsg := strings.TrimSpace(it.Error)

		var acc domain.ToolAccount
		var savedQuotas []domain.QuotaWindow
		var backoff *quotaBackoffState
		if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			acc, txErr = s.repo.UpsertToolAccount(txCtx, domain.ToolAccount{
				OwnerUserID: actor.UserID,
				Provider:    provider,
				Label:       label,
				Type:        accType,
				BillingTier: domain.BillingTier(strings.TrimSpace(it.BillingTier)),
				Key:         key,
			})
			if txErr != nil {
				return txErr
			}
			rel := strings.ToLower(strings.TrimSpace(it.Reliability))
			if rel != "official" && rel != "observed" && rel != "assumed" {
				rel = "observed"
			}
			if !it.Deferred && errMsg == "" {
				for _, q := range it.Quotas {
					win := domain.NormalizeQuotaWindow(q.Window)
					if win == "" {
						continue
					}
					qw, qErr := s.repo.UpsertQuota(txCtx, actor.UserID, domain.QuotaWindow{
						ToolAccountID: acc.ID,
						Scope:         strings.ToLower(strings.TrimSpace(q.Scope)),
						WindowName:    win,
						Utilization:   q.Utilization,
						ResetsAt:      q.ResetsAt,
						MeasuredAt:    now,
						Source:        "connector",
						Reliability:   rel,
						Machine:       actor.MachineName,
					})
					if qErr != nil {
						return qErr
					}
					savedQuotas = append(savedQuotas, qw)
				}
			}

			updatedCaps := domain.MergeToolAccountDeclaration(acc.Capabilities, domain.ToolAccountDeclaration{
				Machine:       actor.MachineName,
				Key:           key,
				ProviderLabel: it.ProviderLabel,
				Plan:          it.Plan,
				Tools:         it.Tools,
				State:         it.State,
				Error:         errMsg,
				ErrorCode:     it.ErrorCode,
				Deferred:      it.Deferred,
				Contract:      it.Contract,
				Present:       it.Present,
				Missing:       it.Missing,
				MissingCodes:  it.MissingCodes,
			}, now)

			backoff = readQuotaBackoff(updatedCaps)
			if !it.Deferred && isQuotaRateLimitError(errMsg) {
				nextB := advanceQuotaBackoff(backoff, now)
				backoff = &nextB
				updatedCaps = writeQuotaBackoff(updatedCaps, backoff)
			} else if len(savedQuotas) > 0 && backoff != nil {
				backoff = nil
				updatedCaps = writeQuotaBackoff(updatedCaps, nil)
			}

			acc, txErr = s.repo.UpsertToolAccount(txCtx, domain.ToolAccount{
				OwnerUserID:  actor.UserID,
				Provider:     provider,
				Label:        label,
				Type:         accType,
				Capabilities: updatedCaps,
				Key:          key,
			})
			return txErr
		}); err != nil {
			return nil, err
		}

		if !it.Deferred {
			s.quotaSlots.FreeUp(acc.ID)
		}

		var lastMeasured *time.Time
		if len(savedQuotas) > 0 {
			t := now
			lastMeasured = &t
			latestMeasuredByAcc[acc.ID] = now
		} else if prev, ok := latestMeasuredByAcc[acc.ID]; ok {
			t := prev
			lastMeasured = &t
		}

		var usage5h *float64
		for _, q := range savedQuotas {
			if domain.NormalizeQuotaWindow(q.WindowName) == "5h" && q.Utilization != nil {
				v := *q.Utilization
				usage5h = &v
				usage5hByAcc[acc.ID] = v
				break
			}
		}
		if usage5h == nil {
			if v, ok := usage5hByAcc[acc.ID]; ok {
				cp := v
				usage5h = &cp
			}
		}

		var backoffUntil *time.Time
		if backoff != nil {
			t := backoff.Until
			backoffUntil = &t
		}
		allowed := nextQuotaReading(lastMeasured, backoffUntil, provider, usage5h)
		nextRead := s.quotaSlots.Next(acc.ID, actor.MachineName, allowed, now, it.Deferred && it.Request)

		out = append(out, ConnectorToolAccountResult{
			ID:         acc.ID,
			Provider:   acc.Provider,
			Label:      acc.Label,
			Quotas:     savedQuotas,
			NextReadAt: nextRead,
			Error:      errMsg,
		})
	}
	var allSavedQuotas []domain.QuotaWindow
	for _, r := range out {
		allSavedQuotas = append(allSavedQuotas, r.Quotas...)
	}
	s.maybeWakeCreditResumed(ctx, actor.UserID, existingQuotas, allSavedQuotas, now)
	return out, nil
}

// maybeWakeCreditResumed nudges every active machine of ownerUserID on
// machineDeliveryChannel when a fresh quota reading brings a previously
// exhausted window below domain.CreditResumeThreshold (< 95%).
func (s *OrchestrationService) maybeWakeCreditResumed(
	ctx context.Context,
	ownerUserID int64,
	prev, updated []domain.QuotaWindow,
	now time.Time,
) {
	if s.bus == nil || s.machines == nil || !domain.QuotaDroppedBelowResume(prev, updated) {
		return
	}
	machines, err := s.machines.ListMachines(ctx, ownerUserID, false)
	if err != nil {
		return
	}
	raw, _ := json.Marshal(map[string]any{"reason": "credit_resumed"})
	for _, m := range machines {
		if m.ID <= 0 || m.RetiredAt != nil {
			continue
		}
		ch := machineDeliveryChannel(m.ID)
		_ = s.bus.Publish(ctx, ch, ports.Event{
			Channel:    ch,
			Type:       "credit.resumed",
			Payload:    raw,
			OccurredAt: now,
		})
	}
}

// ConnectorToolConnectionInput holds one tool connectivity entry from PUT /api/v3/connector/tool-connections.
type ConnectorToolConnectionInput struct {
	Tool      string
	State     string
	Since     *time.Time
	ExpiresOn *time.Time
	Reconnect bool
	Reason    string
	Source    string
	Pending   *int
}

// PutConnectorToolConnections persists live tool connection states in PostgreSQL.
func (s *OrchestrationService) PutConnectorToolConnections(
	ctx context.Context,
	actor domain.Actor,
	items []ConnectorToolConnectionInput,
) ([]domain.ToolConnection, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may push tool connections.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	saved := make([]domain.ToolConnection, 0, len(items))
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, it := range items {
			tool := strings.TrimSpace(it.Tool)
			if tool == "" {
				continue
			}
			state := strings.ToLower(strings.TrimSpace(it.State))
			switch state {
			case "connected", "disconnected", "unknown", "degraded":
			default:
				state = "unknown"
			}
			tc, err := s.repo.UpsertToolConnection(txCtx, domain.ToolConnection{
				MachineID: actor.MachineID,
				Tool:      tool,
				State:     state,
				Since:     it.Since,
				ExpiresOn: it.ExpiresOn,
				Reconnect: it.Reconnect,
				Reason:    strings.TrimSpace(it.Reason),
				Source:    strings.TrimSpace(it.Source),
				Pending:   it.Pending,
				UpdatedAt: now,
			})
			if err != nil {
				return err
			}
			saved = append(saved, tc)
		}
		return nil
	})
	return saved, err
}

// TokenRotationResult holds the response for POST /api/v3/connector/rotation.
type TokenRotationResult struct {
	Renewed bool
	Token   string
	NextAt  time.Time
}

// RotateMachineToken rotates the machine's bearer token when due (or when forced),
// and handles interrupted-rotation catch-up when called with an already-rotated
// token still inside its overlap window.
func (s *OrchestrationService) RotateMachineToken(ctx context.Context, actor domain.Actor, callerTokenHash string, force bool) (TokenRotationResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return TokenRotationResult{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may rotate machine tokens.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	if actor.MachineIsInterface {
		return TokenRotationResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Interface tokens cannot be rotated through the connector endpoint.",
			"Sign in to the interface instead.",
		)
	}

	var (
		callerTok domain.MachineToken
		err       error
	)
	callerTokenHash = strings.TrimSpace(callerTokenHash)
	if callerTokenHash != "" {
		callerTok, err = s.repo.GetMachineTokenByHash(ctx, actor.MachineID, callerTokenHash)
	} else {
		callerTok, err = s.repo.GetActiveMachineToken(ctx, actor.MachineID)
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return TokenRotationResult{}, domain.Conflict(
				apiv3.RefusalCode("rotation_impossible"),
				"This token is no longer the machine's token: it was replaced or revoked in the meantime.",
				"Re-read the token file or re-enroll the machine.",
			)
		}
		return TokenRotationResult{}, err
	}

	now := s.clock.Now().UTC()
	inOverlap := callerTok.RevokedAt != nil
	if !inOverlap {
		nextAt := callerTok.IssuedAt.Add(defaultTokenRotationPeriod)
		if !force && now.Before(nextAt) {
			return TokenRotationResult{
				Renewed: false,
				NextAt:  nextAt,
			}, nil
		}
	}

	suffix, err := randomHex(32)
	if err != nil {
		return TokenRotationResult{}, fmt.Errorf("generate rotated machine token: %w", err)
	}
	rawToken := "agora2-" + suffix
	tokenHash := SHA256Hex(rawToken)

	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		_, txErr := s.repo.RotateMachineToken(txCtx, actor.MachineID, callerTok.ID, tokenHash, now)
		if errors.Is(txErr, domain.ErrConflict) {
			return domain.Conflict(
				apiv3.RefusalCode("rotation_impossible"),
				"This token is no longer the machine's token: it was replaced or revoked in the meantime.",
				"Re-read the token file or re-enroll the machine.",
			)
		}
		return txErr
	}); err != nil {
		return TokenRotationResult{}, err
	}

	return TokenRotationResult{
		Renewed: true,
		Token:   rawToken,
		NextAt:  now.Add(defaultTokenRotationPeriod),
	}, nil
}

// ConnectorPermissionInput holds the payload for PUT /api/v3/connector/permissions.
type ConnectorPermissionInput struct {
	SessionID      int64
	RequestID      string
	Type           string
	Tool           string
	Input          any
	InputTruncated bool
	InputSHA256    string
	Options        []string
	Since          *time.Time
	ExpiresOn      *time.Time
}

// PutConnectorPermission registers or updates a live tool permission request in PostgreSQL.
func (s *OrchestrationService) PutConnectorPermission(ctx context.Context, actor domain.Actor, in ConnectorPermissionInput) (domain.PermissionRequest, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.PermissionRequest{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may declare permission requests.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	reqID := strings.TrimSpace(in.RequestID)
	if reqID == "" || len(reqID) > 128 {
		return domain.PermissionRequest{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"request_id must be between 1 and 128 characters.",
			"Provide a valid request_id.",
			apiv3.FieldProblem{Name: "request_id", Problem: "required"},
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, in.SessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.PermissionRequest{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", in.SessionID),
				"Verify the session identifier.",
			)
		}
		return domain.PermissionRequest{}, err
	}
	if sess.MachineID != actor.MachineID {
		return domain.PermissionRequest{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another machine.",
			"Use the token of the owning machine.",
		)
	}

	now := s.clock.Now().UTC()
	since := now
	if in.Since != nil {
		since = in.Since.UTC()
	}
	expiresOn := now.Add(5 * time.Minute)
	if in.ExpiresOn != nil {
		expiresOn = in.ExpiresOn.UTC()
	}
	kind := strings.TrimSpace(in.Type)
	if kind == "" {
		kind = "tool"
	}
	inputJSON, _ := json.Marshal(in.Input)
	optsJSON, _ := json.Marshal(in.Options)

	var saved domain.PermissionRequest
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		saved, txErr = s.repo.UpsertPermissionRequest(txCtx, domain.PermissionRequest{
			RequestID:      reqID,
			MachineID:      actor.MachineID,
			SessionID:      in.SessionID,
			Kind:           kind,
			Tool:           strings.TrimSpace(in.Tool),
			Input:          inputJSON,
			InputTruncated: in.InputTruncated,
			InputSHA256:    strings.TrimSpace(in.InputSHA256),
			Options:        optsJSON,
			Since:          since,
			ExpiresOn:      expiresOn,
			UpdatedAt:      now,
		})
		return txErr
	})
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return domain.PermissionRequest{}, domain.Conflict(
				apiv3.RefusalCode("different_request"),
				fmt.Sprintf("Permission request %q is already used for a different request.", reqID),
				"Use a fresh request_id per permission request.",
			)
		}
		return domain.PermissionRequest{}, err
	}
	if s.bus != nil && actor.UserID > 0 {
		raw, _ := json.Marshal(map[string]any{"request_id": saved.RequestID, "session_id": saved.SessionID})
		_ = s.bus.Publish(ctx, fmt.Sprintf("user_%d", actor.UserID), ports.Event{
			Type:       "permission.requested",
			Payload:    raw,
			OccurredAt: now,
		})
	}
	return saved, nil
}

// WaitPermissionAnswer long-polls PostgreSQL and EventBus for a human decision on a permission request.
func (s *OrchestrationService) WaitPermissionAnswer(ctx context.Context, actor domain.Actor, requestID string, wait time.Duration) (domain.PermissionRequest, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.PermissionRequest{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may wait for permission answers.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	if wait < 0 {
		wait = 0
	}
	if wait > permissionWaitMax {
		wait = permissionWaitMax
	}
	pr, err := s.repo.GetPermissionRequest(ctx, requestID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.PermissionRequest{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Permission request %q was not found.", requestID),
				"Verify the permission request identifier.",
			)
		}
		return domain.PermissionRequest{}, err
	}
	if pr.MachineID != actor.MachineID {
		return domain.PermissionRequest{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Permission request belongs to another machine.",
			"Authenticate with the owning machine token.",
		)
	}

	// refresh closes a request that is due or whose session ended (the
	// connector learns it here), then marks a human decision as delivered.
	refresh := func(cur domain.PermissionRequest) (domain.PermissionRequest, error) {
		cur, err := s.closeDuePermissionRequest(ctx, cur)
		if err != nil {
			return cur, err
		}
		s.markPermissionDecisionDelivered(ctx, cur)
		return cur, nil
	}

	pr, err = refresh(pr)
	if err != nil {
		return domain.PermissionRequest{}, err
	}
	if pr.State != "open" || wait == 0 || s.bus == nil {
		return pr, nil
	}

	sub, err := s.bus.Subscribe(ctx, permissionChannel(requestID))
	if err != nil {
		return domain.PermissionRequest{}, fmt.Errorf("subscribe to permission channel: %w", err)
	}
	defer func() { _ = sub.Close() }()

	// Re-check after subscribing.
	pr, err = s.repo.GetPermissionRequest(ctx, requestID)
	if err != nil {
		return pr, err
	}
	if pr, err = refresh(pr); err != nil || pr.State != "open" {
		return pr, err
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return pr, nil
		case <-timer.C:
			cur, err := s.repo.GetPermissionRequest(ctx, requestID)
			if err != nil {
				return pr, nil
			}
			return refresh(cur)
		case _, ok := <-sub.Events():
			if !ok {
				return pr, nil
			}
			pr, err = s.repo.GetPermissionRequest(ctx, requestID)
			if err != nil {
				return domain.PermissionRequest{}, err
			}
			if pr, err = refresh(pr); err != nil {
				return domain.PermissionRequest{}, err
			}
			if pr.State != "open" {
				return pr, nil
			}
		}
	}
}

// permissionWaitMax caps how long a connector may long-poll one request.
const permissionWaitMax = 25 * time.Second

// closeDuePermissionRequest closes an open request whose deadline passed or
// whose session ended, and returns the refreshed request.
func (s *OrchestrationService) closeDuePermissionRequest(ctx context.Context, pr domain.PermissionRequest) (domain.PermissionRequest, error) {
	if pr.State != "open" {
		return pr, nil
	}
	now := s.clock.Now().UTC()
	state, reason := "", ""
	if sess, err := s.sessions.GetSessionByID(ctx, pr.SessionID); err == nil && sess.EndedAt != nil {
		state, reason = "cancelled", "session_ended"
	} else if !pr.ExpiresOn.IsZero() && !pr.ExpiresOn.After(now) {
		state, reason = "expired", "expired"
	}
	if state == "" {
		return pr, nil
	}
	closed, err := s.repo.ClosePermissionRequest(ctx, pr.RequestID, pr.MachineID, state, reason, now)
	if err != nil {
		return pr, err
	}
	if closed {
		sid, oid := pr.SessionID, pr.ID
		details, _ := json.Marshal(map[string]any{"request_id": pr.RequestID, "state": state, "reason": reason, "by": "agora"})
		_ = s.repo.RecordAuditLog(ctx, domain.AuditLogEntry{
			At: now, ActorKind: "service", ActorSessionID: &sid,
			Action: "permission.closed", ObjectType: "permission_request", ObjectID: &oid, Details: details,
		})
	}
	return s.repo.GetPermissionRequest(ctx, pr.RequestID)
}

// markPermissionDecisionDelivered records, the first time only, that a human
// decision was handed to the connector.
func (s *OrchestrationService) markPermissionDecisionDelivered(ctx context.Context, pr domain.PermissionRequest) {
	if pr.State != "allowed" && pr.State != "denied" {
		return
	}
	if lr, ok := s.repo.(ports.PermissionRequestLifecycleRepository); ok {
		_, _ = lr.MarkPermissionRequestDelivered(ctx, pr.RequestID, s.clock.Now().UTC())
	}
}

// DecidePermission records an owner decision on an open permission request and wakes waiting connectors.
// requestRef may be either the opaque request_id or the numeric permission row ID used by the UI.
func (s *OrchestrationService) DecidePermission(ctx context.Context, actor domain.Actor, requestRef, decision, reason, inputSHA256 string) (domain.PermissionRequest, error) {
	if !actor.IsAuthenticated() || actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return domain.PermissionRequest{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Human operator authentication is required to answer permission requests.",
			"Authenticate as the owning human operator via the web interface.",
		)
	}
	pr, err := s.repo.GetPermissionRequest(ctx, requestRef)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.PermissionRequest{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Permission request %q was not found.", requestRef),
				"Verify the permission request identifier.",
			)
		}
		return domain.PermissionRequest{}, err
	}
	ownerUserID, err := s.repo.GetPermissionOwner(ctx, pr.RequestID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.PermissionRequest{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Permission request %q was not found.", requestRef),
				"Verify the permission request identifier.",
			)
		}
		return domain.PermissionRequest{}, err
	}
	if ownerUserID != actor.UserID {
		return domain.PermissionRequest{}, domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Permission request %q was not found.", requestRef),
			"Verify the permission request identifier.",
		)
	}

	now := s.clock.Now().UTC()
	dec := strings.ToLower(strings.TrimSpace(decision))
	sha := strings.TrimSpace(inputSHA256)
	trimmedReason := strings.TrimSpace(reason)
	trimmedReason = domain.TruncateRunes(trimmedReason, 300)

	recordRefusal := func(refusalCode string, closeExpired bool) {
		detailsRaw, _ := json.Marshal(map[string]any{
			"request_id":        pr.RequestID,
			"session_id":        pr.SessionID,
			"tool":              pr.Tool,
			"decision":          dec,
			"refusal":           refusalCode,
			"input_sha256":      pr.InputSHA256,
			"input_sha256_seen": sha,
		})
		userID := actor.UserID
		sessID := pr.SessionID
		objID := pr.ID
		_ = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			if err := s.repo.RecordAuditLog(txCtx, domain.AuditLogEntry{
				At:               now,
				ActorKind:        "user",
				ActorUserID:      &userID,
				ActorSessionID:   &sessID,
				OnBehalfOfUserID: &userID,
				Action:           "permission.answer_refused",
				ObjectType:       "permission_request",
				ObjectID:         &objID,
				Details:          detailsRaw,
			}); err != nil {
				return err
			}
			if closeExpired {
				closed, closeErr := s.repo.ClosePermissionRequest(txCtx, pr.RequestID, pr.MachineID, "expired", "expired", now)
				if closeErr != nil {
					return closeErr
				}
				if closed {
					closeDetails, _ := json.Marshal(map[string]any{
						"request_id": pr.RequestID,
						"state":      "expired",
						"by":         "server",
					})
					return s.repo.RecordAuditLog(txCtx, domain.AuditLogEntry{
						At:               now,
						ActorKind:        "service",
						ActorSessionID:   &sessID,
						OnBehalfOfUserID: &userID,
						Action:           "permission.closed",
						ObjectType:       "permission_request",
						ObjectID:         &objID,
						Details:          closeDetails,
					})
				}
			}
			return nil
		})
	}

	if pr.State != "open" {
		recordRefusal(string(apiv3.CodeAlreadyDecided), false)
		return domain.PermissionRequest{}, domain.Conflict(
			apiv3.CodeAlreadyDecided,
			fmt.Sprintf("Permission request %q is no longer open.", pr.RequestID),
			"Reload the permission request state.",
		)
	}
	if !pr.ExpiresOn.IsZero() && !pr.ExpiresOn.After(now) {
		recordRefusal(string(apiv3.CodeExpired), true)
		return domain.PermissionRequest{}, domain.Conflict(
			apiv3.CodeExpired,
			fmt.Sprintf("Permission request %q has expired.", pr.RequestID),
			"Answer in the session terminal.",
		)
	}

	var state string
	switch dec {
	case "allow":
		state = "allowed"
	case "deny":
		state = "denied"
	default:
		recordRefusal(string(apiv3.CodeInvalidField), false)
		return domain.PermissionRequest{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Decision must be 'allow' or 'deny'.",
			"Provide 'allow' or 'deny'.",
			apiv3.FieldProblem{Name: "decision", Problem: "must be allow or deny"},
		)
	}
	if sha == "" || pr.InputSHA256 == "" || sha != pr.InputSHA256 {
		recordRefusal(string(apiv3.CodeInputChanged), false)
		return domain.PermissionRequest{}, domain.Conflict(
			apiv3.CodeInputChanged,
			"Permission input digest is missing or no longer matches what was displayed.",
			"Reload the request and review the command before answering.",
		)
	}
	if state == "allowed" && pr.InputTruncated {
		recordRefusal(string(apiv3.CodeInputTruncated), false)
		return domain.PermissionRequest{}, domain.Conflict(
			apiv3.CodeInputTruncated,
			"A truncated tool input cannot be allowed remotely.",
			"Answer in the session terminal, or deny.",
		)
	}

	var updated domain.PermissionRequest
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		updated, txErr = s.repo.DecidePermissionRequest(txCtx, pr.RequestID, state, dec, trimmedReason, actor.Handle(), now)
		if errors.Is(txErr, domain.ErrConflict) {
			return domain.Conflict(
				apiv3.CodeAlreadyDecided,
				fmt.Sprintf("Permission request %q is no longer open.", pr.RequestID),
				"Reload the permission request state.",
			)
		}
		if txErr != nil {
			return txErr
		}
		detailsRaw, _ := json.Marshal(map[string]any{
			"request_id":        updated.RequestID,
			"session_id":        updated.SessionID,
			"tool":              updated.Tool,
			"decision":          dec,
			"state":             state,
			"reason":            trimmedReason,
			"input_sha256":      updated.InputSHA256,
			"input_sha256_seen": sha,
		})
		userID := actor.UserID
		sessID := updated.SessionID
		objID := updated.ID
		return s.repo.RecordAuditLog(txCtx, domain.AuditLogEntry{
			At:               now,
			ActorKind:        "user",
			ActorUserID:      &userID,
			ActorSessionID:   &sessID,
			OnBehalfOfUserID: &userID,
			Action:           "permission.answered",
			ObjectType:       "permission_request",
			ObjectID:         &objID,
			Details:          detailsRaw,
		})
	})
	if err != nil {
		return domain.PermissionRequest{}, err
	}
	if s.bus != nil {
		raw, _ := json.Marshal(map[string]any{"request_id": updated.RequestID, "state": updated.State, "decision": updated.Decision})
		_ = s.bus.Publish(ctx, permissionChannel(updated.RequestID), ports.Event{
			Type:       "permission.decided",
			Payload:    raw,
			OccurredAt: now,
		})
	}
	return updated, nil
}

// DeleteConnectorPermission withdraws or expires an open permission request.
func (s *OrchestrationService) DeleteConnectorPermission(ctx context.Context, actor domain.Actor, requestID, reason string) error {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may close permission requests.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	state, ok := permissionWithdrawalState(reason)
	if !ok {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Unknown withdrawal reason %q.", strings.TrimSpace(reason)),
			"Use one of: withdrawn, expired, answered_elsewhere.",
			apiv3.FieldProblem{Name: "reason", Problem: "must be withdrawn, expired or answered_elsewhere"},
		)
	}
	trimmedReason := strings.ToLower(strings.TrimSpace(reason))
	now := s.clock.Now().UTC()
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		pr, getErr := s.repo.GetPermissionRequest(txCtx, requestID)
		if getErr != nil {
			if errors.Is(getErr, domain.ErrNotFound) {
				return permissionNotFound(requestID)
			}
			return getErr
		}
		if pr.MachineID != actor.MachineID {
			// Never reveal a request that belongs to another machine.
			return permissionNotFound(requestID)
		}
		closed, err := s.repo.ClosePermissionRequest(txCtx, requestID, actor.MachineID, state, trimmedReason, now)
		if err != nil {
			return err
		}
		if closed {
			var (
				sessIDPtr  *int64
				objIDPtr   *int64
				ownerIDPtr *int64
			)
			if getErr == nil {
				sid := pr.SessionID
				oid := pr.ID
				sessIDPtr = &sid
				objIDPtr = &oid
			}
			if actor.UserID > 0 {
				uid := actor.UserID
				ownerIDPtr = &uid
			}
			detailsRaw, _ := json.Marshal(map[string]any{
				"request_id": requestID,
				"state":      state,
				"reason":     trimmedReason,
				"by":         "connector",
			})
			if err := s.repo.RecordAuditLog(txCtx, domain.AuditLogEntry{
				At:               now,
				ActorKind:        "service",
				ActorSessionID:   sessIDPtr,
				OnBehalfOfUserID: ownerIDPtr,
				Action:           "permission.closed",
				ObjectType:       "permission_request",
				ObjectID:         objIDPtr,
				Details:          detailsRaw,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if s.bus != nil {
		raw, _ := json.Marshal(map[string]any{"request_id": requestID, "state": state})
		_ = s.bus.Publish(ctx, permissionChannel(requestID), ports.Event{
			Type:       "permission.closed",
			Payload:    raw,
			OccurredAt: now,
		})
	}
	return nil
}

const reconnectCodeTTL = 15 * time.Minute

func reconnectCodeKey(streamID string) string {
	return "reconnect:code:" + streamID
}

func (s *OrchestrationService) setReconnectCode(ctx context.Context, streamID, code string) {
	if s.ephemeral != nil {
		if err := s.ephemeral.SetKV(ctx, reconnectCodeKey(streamID), []byte(code), reconnectCodeTTL); err == nil {
			return
		}
	}
	s.reconnectCodeMu.Lock()
	defer s.reconnectCodeMu.Unlock()
	if s.reconnectCodes == nil {
		s.reconnectCodes = make(map[string]string)
	}
	s.reconnectCodes[streamID] = code
}

func (s *OrchestrationService) takeReconnectCode(ctx context.Context, streamID string) (string, bool) {
	if s.ephemeral != nil {
		if raw, ok, err := s.ephemeral.GetAndDeleteKV(ctx, reconnectCodeKey(streamID)); err == nil && ok {
			return string(raw), true
		}
	}
	s.reconnectCodeMu.Lock()
	defer s.reconnectCodeMu.Unlock()
	if s.reconnectCodes == nil {
		return "", false
	}
	code, ok := s.reconnectCodes[streamID]
	if ok {
		delete(s.reconnectCodes, streamID)
	}
	return code, ok
}

func (s *OrchestrationService) clearReconnectCode(ctx context.Context, streamID string) {
	if s.ephemeral != nil {
		_, _, _ = s.ephemeral.GetAndDeleteKV(ctx, reconnectCodeKey(streamID))
	}
	s.reconnectCodeMu.Lock()
	defer s.reconnectCodeMu.Unlock()
	if s.reconnectCodes != nil {
		delete(s.reconnectCodes, streamID)
	}
}

// PublishReconnectWake notifies a machine's connector waiting on /connector/reconnect.
func (s *OrchestrationService) PublishReconnectWake(ctx context.Context, machineID int64, eventType, streamID, step, tool string) {
	if s.bus == nil || machineID <= 0 {
		return
	}
	payload := map[string]any{"id": streamID, "step": step}
	if tool != "" {
		payload["tool"] = tool
	}
	raw, _ := json.Marshal(payload)
	_ = s.bus.Publish(ctx, reconnectChannel(machineID), ports.Event{
		Type:       eventType,
		Payload:    raw,
		OccurredAt: s.clock.Now().UTC(),
	})
}

// deliverReconnectFlow prepares a reconnect stream for the connector. When the
// flow is at step "code", it atomically pops the ephemeral in-memory OAuth code,
// attaches it to the returned flow, and transitions the persisted step to
// "verification" so the code is never stored in DB or delivered twice.
func (s *OrchestrationService) deliverReconnectFlow(ctx context.Context, machineID int64, flow *domain.ReconnectStream) (*domain.ReconnectStream, error) {
	if flow == nil {
		return nil, nil
	}
	if flow.Step != "code" {
		return flow, nil
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	code, ok := s.takeReconnectCode(ctx, flow.ID)
	out := *flow
	if ok {
		out.Code = code
	}
	now := s.clock.Now().UTC()
	awaitingFalse := false
	_ = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		_, txErr := s.repo.UpdateReconnectStreamStep(
			txCtx, flow.ID, machineID,
			"verification", "", "", &awaitingFalse, "", now,
		)
		return txErr
	})
	return &out, nil
}

// WaitConnectorReconnect long-polls for an active tool reconnection stream on the connector's machine.
func (s *OrchestrationService) WaitConnectorReconnect(
	ctx context.Context,
	actor domain.Actor,
	known string,
	wait time.Duration,
) (*domain.ReconnectStream, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may poll reconnection flows.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	if wait < 0 {
		wait = 0
	}
	if wait > 55*time.Second {
		wait = 55 * time.Second
	}

	normKnown := normalizeReconnectKnown(known)
	check := func() (*domain.ReconnectStream, bool, error) {
		rs, err := s.repo.GetActiveReconnectStreamForMachine(ctx, actor.MachineID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil, normKnown != "", nil
		}
		if err != nil {
			return nil, false, err
		}
		sig := rs.ID + ":" + rs.Step
		changed := sig != normKnown || rs.Step == "code"
		return &rs, changed, nil
	}

	flow, changed, err := check()
	if err != nil {
		return nil, err
	}
	if changed || wait == 0 || s.bus == nil {
		if changed {
			return s.deliverReconnectFlow(ctx, actor.MachineID, flow)
		}
		return flow, nil
	}

	sub, err := s.bus.Subscribe(ctx, reconnectChannel(actor.MachineID))
	if err != nil {
		return nil, fmt.Errorf("subscribe to reconnect channel: %w", err)
	}
	defer func() { _ = sub.Close() }()

	flow, changed, err = check()
	if err != nil {
		return nil, err
	}
	if changed {
		return s.deliverReconnectFlow(ctx, actor.MachineID, flow)
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return flow, nil
		case <-timer.C:
			return flow, nil
		case _, ok := <-sub.Events():
			if !ok {
				return flow, nil
			}
			flow, changed, err = check()
			if err != nil {
				return nil, err
			}
			if changed {
				return s.deliverReconnectFlow(ctx, actor.MachineID, flow)
			}
		}
	}
}

// ReconnectStepInput holds the payload for POST /api/v3/connector/reconnect/{id}.
type ReconnectStepInput struct {
	Step         string
	URL          string
	UserCode     string
	AwaitingCode *bool
	Message      string
}

// ReportConnectorReconnectStep updates a reconnection stream step and notifies waiters via EventBus.
func (s *OrchestrationService) ReportConnectorReconnectStep(
	ctx context.Context,
	actor domain.Actor,
	streamID string,
	in ReconnectStepInput,
) (domain.ReconnectStream, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may report reconnection steps.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	step := strings.ToLower(strings.TrimSpace(in.Step))
	switch step {
	case "link", "verification", "done", "failed", "cancelled", "expired":
	default:
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid reconnection step.",
			"Use link, verification, done, failed, cancelled, or expired.",
			apiv3.FieldProblem{Name: "step", Problem: "invalid step"},
		)
	}

	existing, err := s.repo.GetReconnectStreamByID(ctx, streamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ReconnectStream{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Reconnect stream %q was not found.", streamID),
				"Verify the reconnect stream identifier.",
			)
		}
		return domain.ReconnectStream{}, err
	}
	if existing.MachineID != actor.MachineID {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Reconnect stream belongs to another machine.",
			"Authenticate with the owning machine token.",
		)
	}

	now := s.clock.Now().UTC()
	trimmedURL := strings.TrimSpace(in.URL)
	if (step == "link" || trimmedURL != "") && !domain.AllowedReconnectURL(existing.Tool, trimmedURL) {
		_ = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			_, txErr := s.repo.UpdateReconnectStreamStep(
				txCtx, streamID, actor.MachineID,
				"failed", "", "", nil,
				"the host returned an unexpected login URL", now,
			)
			return txErr
		})
		if s.bus != nil {
			raw, _ := json.Marshal(map[string]any{"id": existing.ID, "step": "failed"})
			_ = s.bus.Publish(ctx, reconnectChannel(actor.MachineID), ports.Event{
				Type:       "reconnect.updated",
				Payload:    raw,
				OccurredAt: now,
			})
		}
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.RefusalCode("link_rejected"),
			"The login URL is not an allowed https URL for this tool.",
			"Abort the login in progress on the host.",
			apiv3.FieldProblem{Name: "url", Problem: "not an allowed https URL for this tool"},
		)
	}

	var updated domain.ReconnectStream
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		updated, txErr = s.repo.UpdateReconnectStreamStep(
			txCtx, streamID, actor.MachineID,
			step, trimmedURL, strings.TrimSpace(in.UserCode),
			in.AwaitingCode, strings.TrimSpace(in.Message), now,
		)
		if txErr != nil || step != "done" {
			return txErr
		}
		// The connector verified the login: the tool is connected now, not at its next
		// heartbeat, so the "cut-off tool" card does not come back after a success. A real
		// later disconnection is still pushed by the connector and overrides this row.
		_, txErr = s.repo.UpsertToolConnection(txCtx, domain.ToolConnection{
			MachineID: actor.MachineID,
			Tool:      existing.Tool,
			State:     "connected",
			Since:     &now,
			Source:    "reconnect",
			UpdatedAt: now,
		})
		return txErr
	})
	if err != nil {
		return domain.ReconnectStream{}, err
	}
	if step == "done" || step == "failed" || step == "cancelled" || step == "expired" {
		s.clearReconnectCode(ctx, streamID)
	}
	if s.bus != nil {
		raw, _ := json.Marshal(map[string]any{"id": updated.ID, "step": updated.Step})
		_ = s.bus.Publish(ctx, reconnectChannel(actor.MachineID), ports.Event{
			Type:       "reconnect.updated",
			Payload:    raw,
			OccurredAt: now,
		})
	}
	return updated, nil
}

// PasteReconnectCode stores an operator-pasted OAuth code in ephemeral memory only,
// transitions the stream to step "code", and wakes the machine connector immediately.
func (s *OrchestrationService) PasteReconnectCode(ctx context.Context, actor domain.Actor, streamID, rawCode string) (domain.ReconnectStream, error) {
	if !actor.IsAuthenticated() || actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Human operator authentication is required to paste a reconnection code.",
			"Authenticate as the owning human operator via the web interface.",
		)
	}
	existing, err := s.repo.GetReconnectStreamByID(ctx, streamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ReconnectStream{}, domain.NotFound(
				apiv3.CodeNotFound,
				"Reconnect stream not found.",
				"Restart reconnection from the For You card.",
			)
		}
		return domain.ReconnectStream{}, err
	}
	if existing.OwnerUserID != actor.UserID {
		return domain.ReconnectStream{}, domain.NotFound(
			apiv3.CodeNotFound,
			"Reconnect stream not found.",
			"Restart reconnection from the For You card.",
		)
	}
	if existing.Step != "link" || !existing.AwaitingCode {
		return domain.ReconnectStream{}, domain.Conflict(
			apiv3.RefusalCode("no_code_expected"),
			fmt.Sprintf("This login is not expecting a code right now (step: %s).", existing.Step),
			"Restart reconnection from the card if it failed.",
		)
	}
	cleaned, ok := domain.ValidateReconnectCode(rawCode)
	if !ok {
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.RefusalCode("unreadable_code"),
			fmt.Sprintf("The pasted code is not valid (empty, over %d characters, or contains whitespace/control characters).", domain.MaxReconnectCodeLength),
			"Copy the full code from the login page and paste it as-is.",
			apiv3.FieldProblem{Name: "code", Problem: "must be printable ASCII without whitespace"},
		)
	}

	s.setReconnectCode(ctx, streamID, cleaned)
	now := s.clock.Now().UTC()
	awaitingFalse := false
	var updated domain.ReconnectStream
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		updated, txErr = s.repo.UpdateReconnectStreamStep(
			txCtx, streamID, existing.MachineID,
			"code", "", "", &awaitingFalse, "", now,
		)
		return txErr
	})
	if err != nil {
		s.clearReconnectCode(ctx, streamID)
		return domain.ReconnectStream{}, err
	}
	updated.Code = ""
	s.PublishReconnectWake(ctx, existing.MachineID, "reconnect.code", updated.ID, updated.Step, updated.Tool)
	return updated, nil
}

// CancelReconnectStream cancels an operator's reconnection flow, wipes any ephemeral
// code from memory, and wakes the machine connector immediately.
func (s *OrchestrationService) CancelReconnectStream(ctx context.Context, actor domain.Actor, streamID string) (domain.ReconnectStream, error) {
	if !actor.IsAuthenticated() || actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Human operator authentication is required to cancel a reconnection flow.",
			"Authenticate as the owning human operator via the web interface.",
		)
	}
	existing, err := s.repo.GetReconnectStreamByID(ctx, streamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ReconnectStream{}, domain.NotFound(
				apiv3.CodeNotFound,
				"Reconnect stream not found.",
				"Verify stream_id.",
			)
		}
		return domain.ReconnectStream{}, err
	}
	if existing.OwnerUserID != actor.UserID {
		return domain.ReconnectStream{}, domain.NotFound(
			apiv3.CodeNotFound,
			"Reconnect stream not found.",
			"Verify stream_id.",
		)
	}
	s.clearReconnectCode(ctx, streamID)
	if existing.FinishedAt != nil {
		existing.Code = ""
		return existing, nil
	}
	now := s.clock.Now().UTC()
	awaitingFalse := false
	var updated domain.ReconnectStream
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		updated, txErr = s.repo.UpdateReconnectStreamStep(
			txCtx, streamID, existing.MachineID,
			"cancelled", "", "", &awaitingFalse, "reconnection cancelled", now,
		)
		return txErr
	})
	if err != nil {
		return domain.ReconnectStream{}, err
	}
	updated.Code = ""
	s.PublishReconnectWake(ctx, existing.MachineID, "reconnect.cancelled", updated.ID, updated.Step, updated.Tool)
	return updated, nil
}

// StartReconnectStream creates a new reconnection flow for a machine and wakes its connector.
func (s *OrchestrationService) StartReconnectStream(ctx context.Context, actor domain.Actor, machineID int64, streamID, tool string) (domain.ReconnectStream, error) {
	if !actor.IsAuthenticated() || actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Human operator authentication is required to start a reconnection flow.",
			"Authenticate as the owning human operator via the web interface.",
		)
	}
	if machineID <= 0 {
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A valid machine is required to start a reconnection flow.",
			"Provide machine_id or machine.",
			apiv3.FieldProblem{Name: "machine_id", Problem: "must be a positive machine ID"},
		)
	}
	tool = strings.ToLower(strings.TrimSpace(tool))
	if tool == "" {
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Tool name is required.",
			"Provide the tool name to reconnect.",
			apiv3.FieldProblem{Name: "tool", Problem: "required"},
		)
	}
	ownerUserID, retired, err := s.repo.GetMachineOwnership(ctx, machineID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ReconnectStream{}, domain.NotFound(
				apiv3.CodeNoMachine,
				fmt.Sprintf("Machine %d was not found.", machineID),
				"Verify the machine identifier.",
			)
		}
		return domain.ReconnectStream{}, err
	}
	if ownerUserID != actor.UserID {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"You cannot start a reconnection flow on a machine belonging to another owner.",
			"Target a machine within your own workspace.",
		)
	}
	if retired {
		return domain.ReconnectStream{}, domain.Conflict(
			apiv3.CodeMachineRetired,
			fmt.Sprintf("Machine %d is retired and cannot start a reconnection flow.", machineID),
			"Choose an active machine.",
		)
	}
	if !domain.IsReconnectableTool(tool) {
		return domain.ReconnectStream{}, domain.Conflict(
			apiv3.RefusalCode("reconnect_unavailable"),
			fmt.Sprintf("Tool %q does not support remote reconnection.", tool),
			"Reconnect the tool directly on the host.",
		)
	}
	if strings.TrimSpace(streamID) == "" {
		suffix, err := randomHex(12)
		if err != nil {
			return domain.ReconnectStream{}, err
		}
		streamID = "rc_" + suffix
	}
	now := s.clock.Now().UTC()
	var created domain.ReconnectStream
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		created, txErr = s.repo.UpsertReconnectStream(txCtx, domain.ReconnectStream{
			ID:          streamID,
			MachineID:   machineID,
			OwnerUserID: actor.UserID,
			Tool:        tool,
			Step:        "request",
			CreatedAt:   now,
			UpdatedAt:   now,
		})
		return txErr
	})
	if err != nil {
		return domain.ReconnectStream{}, err
	}
	if s.bus != nil {
		raw, _ := json.Marshal(map[string]any{"id": created.ID, "step": created.Step, "tool": created.Tool})
		_ = s.bus.Publish(ctx, reconnectChannel(machineID), ports.Event{
			Type:       "reconnect.requested",
			Payload:    raw,
			OccurredAt: now,
		})
	}
	return created, nil
}

// TerminateLaunchAction stops a pending or completed launch action by its action ID.
func (s *OrchestrationService) TerminateLaunchAction(ctx context.Context, actor domain.Actor, actionID int64, reason string) (domain.Action, *int64, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.Action{}, nil, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"External gateways cannot terminate launch actions.",
			"Authenticate as a session, machine, or operator.",
		)
	}
	act, err := s.repo.GetActionByID(ctx, actionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Action{}, nil, domain.NotFound(
				domain.CodeActionNotFound,
				fmt.Sprintf("Launch action %d was not found.", actionID),
				"Verify the action identifier.",
			)
		}
		return domain.Action{}, nil, err
	}
	if act.Type != domain.ActionTypeSessionSpawn && act.Type != "launch" {
		return domain.Action{}, nil, domain.NotFound(
			domain.CodeActionNotFound,
			fmt.Sprintf("Action %d is not a launch action.", actionID),
			"Provide the identifier of a launch action.",
		)
	}
	ownerMachID, ownerUserID, ownErr := s.repo.GetActionOwnership(ctx, actionID)
	if ownErr != nil {
		return domain.Action{}, nil, ownErr
	}
	if !actor.CanAdmin() && ownerUserID != actor.UserID {
		return domain.Action{}, nil, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot terminate a launch action belonging to another owner.",
			"Target an action within your own workspace.",
		)
	}

	// If the launched session already declared itself, terminate the active
	// session currently holding its handoff lineage (or the original session if
	// it is still active or nothing remains active in the lineage).
	if len(act.Result) > 0 {
		var resMap map[string]any
		if json.Unmarshal(act.Result, &resMap) == nil {
			if rawSID, ok := resMap["session_id"]; ok {
				if f, ok := rawSID.(float64); ok && int64(f) > 0 {
					sid := s.resolveActiveLineageTarget(ctx, int64(f))
					termAct, err := s.TerminateSession(ctx, actor, sid, reason)
					return termAct, &sid, err
				}
			}
		}
	}

	// Enforce termination hierarchy even before the launched session declares itself:
	// operators and the target machine may always cancel; agent sessions may only cancel
	// launches initiated by themselves (or by a session in their handoff lineage).
	var lineage []int64
	if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
		if authzRepo, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
			if lin, linErr := authzRepo.GetSessionLineage(ctx, actor.SessionID); linErr == nil {
				lineage = lin
			}
		}
	}
	var launchRequesters []int64
	if act.RequesterSessionID != nil && *act.RequesterSessionID > 0 {
		launchRequesters = []int64{*act.RequesterSessionID}
	}
	if !domain.CanTerminateSession(actor, 0, ownerMachID, lineage, launchRequesters) {
		return domain.Action{}, nil, domain.Forbidden(
			domain.CodeNotLauncher,
			fmt.Sprintf("Launch action %d can only be terminated by its owner/operator or by the session that initiated it.", act.ID),
			"Ask the spawning session in the thread, or the human operator.",
		)
	}

	machineID := ownerMachID
	var toolName string
	if len(act.Parameters) > 0 {
		var pMap map[string]any
		if json.Unmarshal(act.Parameters, &pMap) == nil {
			if machineID <= 0 {
				if rawMID, ok := pMap["machine_id"]; ok {
					if f, ok := rawMID.(float64); ok {
						machineID = int64(f)
					}
				}
			}
			if rawTool, ok := pMap["tool"].(string); ok {
				toolName = strings.TrimSpace(rawTool)
			}
		}
	}

	now := s.clock.Now().UTC()
	termParams := map[string]any{
		"mode":             "launch",
		"launch":           act.ID,
		"launch_action_id": act.ID,
		"machine_id":       machineID,
		"tool":             toolName,
		"reason":           strings.TrimSpace(reason),
		"without_session":  true,
	}
	if len(act.Result) > 0 {
		var resMap map[string]any
		if json.Unmarshal(act.Result, &resMap) == nil {
			if job, _ := resMap["job"].(string); strings.TrimSpace(job) != "" {
				termParams["job"] = strings.TrimSpace(job)
			}
			if sk, _ := resMap["session_key"].(string); strings.TrimSpace(sk) != "" {
				termParams["session_key"] = strings.TrimSpace(sk)
			}
		}
	}
	paramsJSON, _ := json.Marshal(termParams)
	var reqAgentID, reqSessionID *int64
	if actor.AgentID > 0 {
		aid := actor.AgentID
		reqAgentID = &aid
	}
	if actor.SessionID > 0 {
		sid := actor.SessionID
		reqSessionID = &sid
	}
	handle := actor.Handle()
	if handle == "" {
		handle = "operator"
	}

	var created domain.Action
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		parentID := act.ID
		var txErr error
		created, txErr = s.repo.CreateAction(txCtx, domain.Action{
			Type:                 domain.ActionTypeSessionTerminate,
			TargetInstallationID: act.TargetInstallationID,
			TargetToolAccountID:  act.TargetToolAccountID,
			RequesterKind:        requesterKindOf(actor),
			RequesterAgentID:     reqAgentID,
			RequesterSessionID:   reqSessionID,
			RequesterHandle:      handle,
			OriginThreadID:       act.OriginThreadID,
			ParentActionID:       &parentID,
			Depth:                act.Depth + 1,
			State:                domain.ActionStateRequested,
			Parameters:           paramsJSON,
			RequestedAt:          now,
		})
		return txErr
	})
	if err != nil {
		return domain.Action{}, nil, err
	}
	if machineID > 0 {
		s.publishMachineWake(ctx, machineID, "action.requested", map[string]any{
			"action_id":        created.ID,
			"type":             created.Type,
			"launch_action_id": act.ID,
		})
	}
	return created, nil, nil
}

// resolveActiveLineageTarget resolves an already-ended session spawned by a
// launch action to the active successor currently holding its handoff lineage.
func (s *OrchestrationService) resolveActiveLineageTarget(ctx context.Context, originSID int64) int64 {
	if s.sessions == nil || originSID <= 0 {
		return originSID
	}
	sess, err := s.sessions.GetSessionByID(ctx, originSID)
	if err != nil || sess.EndedAt == nil {
		return originSID
	}
	authzRepo, ok := s.repo.(ports.OrchestrationAuthzRepository)
	if !ok {
		return originSID
	}
	lineage, err := authzRepo.GetSessionLineage(ctx, originSID)
	if err != nil || len(lineage) == 0 {
		return originSID
	}
	members := make([]domain.SessionLineageMember, 0, len(lineage))
	for _, id := range lineage {
		if id <= 0 {
			continue
		}
		if id == originSID {
			members = append(members, domain.SessionLineageMember{ID: id, EndedAt: sess.EndedAt})
			continue
		}
		mSess, mErr := s.sessions.GetSessionByID(ctx, id)
		if mErr != nil {
			continue
		}
		members = append(members, domain.SessionLineageMember{ID: mSess.ID, EndedAt: mSess.EndedAt})
	}
	if activeID, found := domain.ResolveActiveLineageSession(originSID, members); found {
		return activeID
	}
	return originSID
}

// SetSessionEffort dispatches an effort action to the session's connector. The
// session keeps its effort until the connector confirms the change
// (ReportActionResult).
func (s *OrchestrationService) SetSessionEffort(ctx context.Context, actor domain.Actor, sessionID int64, reasoning string) (domain.Action, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication is required to change session effort.",
			"Authenticate as the owning session or operator.",
		)
	}
	if actor.Kind == domain.ActorSession && actor.SessionID != sessionID {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"A session may only change its own reasoning effort.",
			"Target your own session identifier.",
		)
	}
	level := strings.TrimSpace(reasoning)
	if level == "" || len(level) > 40 {
		return domain.Action{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Reasoning level must be between 1 and 40 characters.",
			"Provide a valid reasoning level (e.g., low, medium, high, xhigh).",
			apiv3.FieldProblem{Name: "reasoning", Problem: "must be between 1 and 40 characters"},
		)
	}

	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Action{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.Action{}, err
	}
	if !actor.CanAdmin() && sess.OwnerUserID != actor.UserID {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another owner.",
			"Target a session within your own workspace.",
		)
	}
	if ref := domain.CheckSessionScope(actor, sess.MachineID); ref != nil {
		return domain.Action{}, ref
	}
	if sess.EndedAt != nil {
		return domain.Action{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"Ended sessions cannot change reasoning effort.",
		)
	}

	now := s.clock.Now().UTC()
	paramsJSON, _ := json.Marshal(map[string]any{
		"machine_id":  sess.MachineID,
		"session_id":  sess.ID,
		"tool":        inferSessionTool(sess.Adapter, sess.AgentType),
		"session_key": sess.SessionKey,
		"reasoning":   level,
	})
	var reqAgentID, reqSessionID *int64
	if actor.AgentID > 0 {
		aid := actor.AgentID
		reqAgentID = &aid
	}
	if actor.SessionID > 0 {
		sid := actor.SessionID
		reqSessionID = &sid
	}
	handle := actor.Handle()
	if handle == "" {
		handle = sess.Handle()
	}

	var created domain.Action
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		sid := sess.ID
		var txErr error
		created, txErr = s.repo.CreateAction(txCtx, domain.Action{
			Type:               domain.ActionTypeSessionEffortSet,
			TargetSessionID:    &sid,
			RequesterKind:      requesterKindOf(actor),
			RequesterAgentID:   reqAgentID,
			RequesterSessionID: reqSessionID,
			RequesterHandle:    handle,
			Depth:              1,
			State:              domain.ActionStateRequested,
			Parameters:         paramsJSON,
			RequestedAt:        now,
		})
		return txErr
	})
	if err != nil {
		return domain.Action{}, err
	}
	s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
		"action_id":  created.ID,
		"type":       created.Type,
		"session_id": sess.ID,
		"reasoning":  level,
	})
	return created, nil
}

// parsePositiveInt64Value converts a JSON-decoded numeric value to a positive int64.
func parsePositiveInt64Value(raw any) int64 {
	switch v := raw.(type) {
	case float64:
		if v > 0 && v == float64(int64(v)) {
			return int64(v)
		}
	case int64:
		if v > 0 {
			return v
		}
	case int:
		if v > 0 {
			return int64(v)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// applyDeliverySecret replaces the masked thread text of a secret message with
// the decrypted, instruction-prefixed text for the recipient session. When the
// clear text no longer exists, the thread text says so.
func (s *OrchestrationService) applyDeliverySecret(it *domain.DeliveryItem) {
	sec := it.Secret
	it.Secret = nil
	if sec == nil {
		return
	}
	if !sec.HasPlaintext {
		it.Content += domain.SecretErasedSuffix
		return
	}
	if s.secretKeys == nil {
		return
	}
	plain, err := domain.OpenSecret(*s.secretKeys, secretAAD(it.ThreadID), sec.Envelope)
	if err != nil {
		return
	}
	human := it.AuthorName
	if human == "" {
		human = it.AuthorHandle
	}
	it.Content = domain.SecretDeliveredBody(human, sec.Note, string(plain))
}

func permissionNotFound(requestID string) error {
	return domain.NotFound(
		apiv3.CodeNotFound,
		fmt.Sprintf("Permission request %q was not found.", requestID),
		"Verify the permission request identifier.",
	)
}
