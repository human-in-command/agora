package app

import (
	"context"
	"encoding/json"
	"fmt"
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
	// quotaReadBackoffKey is the capabilities key of the pause between two meter
	// readings, kept apart from the account pause (#942).
	quotaReadBackoffKey     = domain.QuotaReadBackoffKey
	sessionPresenceTTL      = 15 * time.Minute
	maxActivityDetailRunes  = 40
	activityWorkMaxDuration = 150 * time.Second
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

// readQuotaBackoff reads the pause between two meter readings. It reads its own
// key only: a `backoff` left by a previous version, or written by a refusal,
// belongs to the account and never delays nor excuses a reading (#942).
func readQuotaBackoff(caps []byte) *quotaBackoffState {
	if len(caps) == 0 {
		return nil
	}
	var root map[string]any
	if err := json.Unmarshal(caps, &root); err != nil {
		return nil
	}
	raw, ok := root[quotaReadBackoffKey].(map[string]any)
	if !ok {
		return nil
	}
	untilStr, _ := raw["until"].(string)
	if strings.TrimSpace(untilStr) == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, untilStr)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, untilStr)
		if err != nil {
			return nil
		}
	}
	n := 0
	if nf, ok := raw["n"].(float64); ok && nf > 0 {
		n = int(nf)
	}
	return &quotaBackoffState{N: n, Until: parsed.UTC()}
}

// writeQuotaBackoff writes or removes the reading pause, leaving every other
// capability key alone: the account pause (`backoff`, `recul`) belongs to
// domain.WriteAccountBackoff, and a successful reading says nothing of the
// account's ability to work (#942).
func writeQuotaBackoff(caps []byte, st *quotaBackoffState) []byte {
	root := make(map[string]any)
	if len(caps) > 0 {
		_ = json.Unmarshal(caps, &root)
	}
	if st == nil {
		delete(root, quotaReadBackoffKey)
	} else {
		root[quotaReadBackoffKey] = map[string]any{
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

// isQuotaRateLimited reports whether a failed quota reading was refused for its
// rate. The structured code decides; the text only speaks for a connector that
// sends no code, as a reason may mention 429 without being one.
func isQuotaRateLimited(code, errText string) bool {
	if strings.TrimSpace(code) != "" {
		return apiv3.NormalizeQuotaReadCode(code) == apiv3.QuotaReadRateLimited
	}
	return isQuotaRateLimitError(errText)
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
	_, _ = s.repo.MarkPermissionRequestDelivered(ctx, pr.RequestID, s.clock.Now().UTC())
}
