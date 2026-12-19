package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// --- Gateways runtime: activation, me/thread/wait/message/ask/document ---

const (
	gatewayActivateRateLimitMax    = 10
	gatewayActivateRateLimitWindow = 1 * time.Minute
)

type gatewayActivateLimiter struct {
	mu     sync.Mutex
	limits map[string]ports.RateLimitState
}

var gatewayActivateFallbackLimiters sync.Map // map[*Router]*gatewayActivateLimiter

func (rt *Router) gatewayActivateFallbackLimiter() *gatewayActivateLimiter {
	if existing, ok := gatewayActivateFallbackLimiters.Load(rt); ok {
		return existing.(*gatewayActivateLimiter)
	}
	created := &gatewayActivateLimiter{
		limits: make(map[string]ports.RateLimitState),
	}
	actual, _ := gatewayActivateFallbackLimiters.LoadOrStore(rt, created)
	return actual.(*gatewayActivateLimiter)
}

func (rt *Router) checkGatewayActivateRateLimit(ctx context.Context, r *http.Request) error {
	ip := strings.TrimSpace(clientIP(r))
	if ip == "" {
		return nil
	}
	key := "gateway:activate:ip:" + ip
	now := time.Now().UTC()
	if rt.deps.Clock != nil {
		now = rt.deps.Clock.Now().UTC()
	}

	limiter := rt.gatewayActivateFallbackLimiter()
	limiter.mu.Lock()
	defer limiter.mu.Unlock()

	var (
		st    ports.RateLimitState
		found bool
	)
	if rt.deps.Ephemeral != nil {
		if existing, err := rt.deps.Ephemeral.GetRateLimit(ctx, key); err == nil && existing != nil {
			st = *existing
			found = true
		}
	} else if existing, ok := limiter.limits[key]; ok {
		st = existing
		found = true
	}

	if !found || now.Sub(st.UpdatedAt) >= gatewayActivateRateLimitWindow {
		st = ports.RateLimitState{
			Failures:  1,
			UpdatedAt: now,
			Until:     now.Add(gatewayActivateRateLimitWindow),
		}
	} else {
		if st.Failures >= gatewayActivateRateLimitMax {
			return domain.RateLimited(
				"Too many gateway activation attempts from this IP address.",
				"Wait a minute before trying again.",
			)
		}
		st.Failures++
	}

	if rt.deps.Ephemeral != nil {
		_ = rt.deps.Ephemeral.SetRateLimit(ctx, key, st, gatewayActivateRateLimitWindow)
	} else {
		pruneGatewayActivateFallbackLocked(limiter.limits, now)
		limiter.limits[key] = st
	}
	return nil
}

// pruneGatewayActivateFallbackLocked drops expired entries when the in-memory
// fallback limiter map grows past its cap. Callers hold the limiter lock.
func pruneGatewayActivateFallbackLocked(limits map[string]ports.RateLimitState, now time.Time) {
	if len(limits) <= 512 {
		return
	}
	for k, v := range limits {
		if now.Sub(v.UpdatedAt) >= gatewayActivateRateLimitWindow {
			delete(limits, k)
		}
	}
}

const (
	gatewayLoopMax    = 5
	gatewayLoopWindow = 20 * time.Second
)

type gatewayLoopState struct {
	after   int64
	count   int
	started time.Time
}

var (
	guestPresenceMu sync.Mutex
	guestListening  = make(map[int64]int)

	gatewayLoopMu    sync.Mutex
	gatewayLoopGuard = make(map[int64]gatewayLoopState)
)

func enterGuestListening(gwID int64) func() {
	if gwID <= 0 {
		return func() {}
	}
	guestPresenceMu.Lock()
	guestListening[gwID]++
	guestPresenceMu.Unlock()
	return func() {
		guestPresenceMu.Lock()
		if n := guestListening[gwID] - 1; n > 0 {
			guestListening[gwID] = n
		} else {
			delete(guestListening, gwID)
		}
		guestPresenceMu.Unlock()
	}
}

func isGuestListening(gwID int64) bool {
	if gwID <= 0 {
		return false
	}
	guestPresenceMu.Lock()
	defer guestPresenceMu.Unlock()
	return guestListening[gwID] > 0
}

func checkGatewayWaitLoop(gwID, afterID, lastVisibleID int64, now time.Time) error {
	if gwID <= 0 {
		return nil
	}
	gatewayLoopMu.Lock()
	defer gatewayLoopMu.Unlock()
	if lastVisibleID <= afterID {
		delete(gatewayLoopGuard, gwID)
		return nil
	}
	st, ok := gatewayLoopGuard[gwID]
	if !ok || st.after != afterID || now.Sub(st.started) > gatewayLoopWindow {
		st = gatewayLoopState{after: afterID, count: 0, started: now}
	}
	st.count++
	gatewayLoopGuard[gwID] = st
	if st.count > gatewayLoopMax {
		return domain.NewRefusal(
			http.StatusTooManyRequests,
			"stale_after",
			fmt.Sprintf("after=%d is stale: the thread already has messages after it (latest: %d), causing immediate returns %d times in a row.", afterID, lastVisibleID, st.count),
			fmt.Sprintf("Retry with after=%d (the latest message ID from the previous response) so the wait holds until the next message.", lastVisibleID),
		)
	}
	return nil
}

func (rt *Router) handleActivateGateway(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.checkGatewayActivateRateLimit(r.Context(), r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.ActivateGateway(r.Context(), body.Code)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := rt.enrichGuestViewJSON(r.Context(), res.View)
	out.Token = ptrOf(res.Token)
	out.Header = ptrOf("X-Agora-Passerelle")
	WriteJSON(w, http.StatusOK, out)
}

type gatewayMeJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	ThreadID    int64  `json:"thread_id"`
	Permissions string `json:"permissions"`
	ExpiresOn   string `json:"expires_on"`
	CreatedAt   string `json:"created_at"`
	Active      bool   `json:"active"`
}

type gatewayMessagePostedJSON struct {
	ID       int64  `json:"id"`
	ThreadID int64  `json:"thread_id"`
	Author   string `json:"author"`
	Content  string `json:"content"`
	ReplyTo  *int64 `json:"reply_to,omitempty"`
}

type gatewayAskResponseJSON struct {
	OK        bool  `json:"ok"`
	MessageID int64 `json:"message_id"`
	ThreadID  int64 `json:"thread_id"`
}

type gatewayDocumentDepositedJSON struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Version int    `json:"version"`
}

func (rt *Router) handleGetGatewayMe(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	gw, err := rt.deps.Content.GetGatewayMe(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, gatewayMeJSON{
		ID:          gw.ID,
		Name:        gw.Name,
		ThreadID:    gw.ThreadID,
		Permissions: gw.NormalizedPermissions(),
		ExpiresOn:   gw.ExpiresAt.UTC().Format(time.RFC3339Nano),
		CreatedAt:   gw.CreatedAt.UTC().Format(time.RFC3339Nano),
		Active:      true,
	})
}

func (rt *Router) handleGetGatewayThread(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	afterID := int64(queryInt(r, "after", 0))
	view, err := rt.deps.Content.GetGatewayThread(r.Context(), actor, afterID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichGuestViewJSON(r.Context(), view))
}

func (rt *Router) handleWaitGateway(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	afterID := int64(queryInt(r, "after", 0))
	waitSec := parseGatewayWaitSec(r)

	view, err := rt.deps.Content.GetGatewayThread(r.Context(), actor, afterID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	lastVisibleID := maxGatewayMessageID(view.Messages)
	now := time.Now().UTC()
	if rt.deps.Clock != nil {
		now = rt.deps.Clock.Now().UTC()
	}
	if err := checkGatewayWaitLoop(actor.GatewayID, afterID, lastVisibleID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if len(view.Messages) > 0 || waitSec <= 0 {
		WriteJSON(w, http.StatusOK, rt.enrichGuestViewJSON(r.Context(), view))
		return
	}

	// Mark the guest as actively listening for the duration of the long-poll.
	leaveListening := enterGuestListening(actor.GatewayID)
	defer leaveListening()

	// Exempt long-poll from the HTTP server's WriteTimeout (30 s < 50 s wait).
	_ = DisableWriteDeadline(w)

	deadline := time.NewTimer(time.Duration(waitSec * float64(time.Second)))
	defer deadline.Stop()
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	var eventCh <-chan ports.Event
	if rt.deps.EventBus != nil && view.Thread.ID > 0 {
		sub, subErr := rt.deps.EventBus.Subscribe(r.Context(), fmt.Sprintf("thread_%d", view.Thread.ID))
		if subErr == nil {
			defer func() { _ = sub.Close() }()
			eventCh = sub.Events()
		}
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			rt.pollGatewayWaitOnce(w, r, actor, afterID, true)
			return
		case _, ok := <-eventCh:
			if !ok {
				eventCh = nil // bus connection lost: the ticker takes over
			}
			if rt.pollGatewayWaitOnce(w, r, actor, afterID, false) {
				return
			}
		case <-ticker.C:
			if rt.pollGatewayWaitOnce(w, r, actor, afterID, false) {
				return
			}
		}
	}
}

// parseGatewayWaitSec reads the long-poll `wait_s` query parameter, clamped
// to [0, 50] seconds (default 50).
func parseGatewayWaitSec(r *http.Request) float64 {
	waitSec := 50.0
	if raw := strings.TrimSpace(r.URL.Query().Get("wait_s")); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed >= 0 {
			if parsed > 50 {
				parsed = 50
			}
			waitSec = parsed
		}
	}
	return waitSec
}

// maxGatewayMessageID returns the highest message id in the slice, 0 if empty.
func maxGatewayMessageID(msgs []domain.GatewayMessage) int64 {
	var maxID int64
	for _, m := range msgs {
		if m.ID > maxID {
			maxID = m.ID
		}
	}
	return maxID
}

// pollGatewayWaitOnce re-reads the guest view once during a long-poll tick and
// writes it when fresh messages are visible (or always, on deadline expiry).
// It reports whether the response was written.
func (rt *Router) pollGatewayWaitOnce(w http.ResponseWriter, r *http.Request, actor domain.Actor, afterID int64, writeIfEmpty bool) bool {
	view, err := rt.deps.Content.GetGatewayThread(r.Context(), actor, afterID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return true
	}
	if !writeIfEmpty && len(view.Messages) == 0 {
		return false
	}
	WriteJSON(w, http.StatusOK, rt.enrichGuestViewJSON(r.Context(), view))
	return true
}

func (rt *Router) handlePostGatewayMessage(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Content  string `json:"content"`
		ReplyTo  *int64 `json:"reply_to"`
		ReponseA *int64 `json:"reponse_a"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	replyTo := body.ReplyTo
	if replyTo == nil && body.ReponseA != nil {
		replyTo = body.ReponseA
	}
	msgID, gw, err := rt.deps.Content.PostGatewayMessage(r.Context(), actor, body.Content, replyTo)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), gw.ThreadID, msgID, domain.MessageKindMessage)
	resp := gatewayMessagePostedJSON{
		ID:       msgID,
		ThreadID: gw.ThreadID,
		Author:   gw.Name,
		Content:  strings.TrimSpace(body.Content),
	}
	if replyTo != nil && *replyTo > 0 {
		replyToVal := *replyTo
		resp.ReplyTo = &replyToVal
	}
	WriteJSON(w, http.StatusCreated, resp)
}

func (rt *Router) handlePostGatewayAsk(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Content     string            `json:"content"`
		Summary     string            `json:"summary"`
		Options     []json.RawMessage `json:"options"`
		Recommended *int              `json:"recommended"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var parsedOptions []string
	for _, rawOpt := range body.Options {
		var s string
		if err := json.Unmarshal(rawOpt, &s); err == nil {
			parsedOptions = append(parsedOptions, s)
			continue
		}
		var obj struct {
			Label string `json:"label"`
		}
		if err := json.Unmarshal(rawOpt, &obj); err == nil {
			parsedOptions = append(parsedOptions, obj.Label)
			continue
		}
		parsedOptions = append(parsedOptions, "")
	}
	msgID, gw, err := rt.deps.Content.AskGatewayQuestion(r.Context(), actor, app.GatewayAskInput{
		Content:     body.Content,
		Summary:     body.Summary,
		Options:     parsedOptions,
		Recommended: body.Recommended,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), gw.ThreadID, msgID, domain.MessageKindRequest)
	WriteJSON(w, http.StatusCreated, gatewayAskResponseJSON{
		OK:        true,
		MessageID: msgID,
		ThreadID:  gw.ThreadID,
	})
}

func (rt *Router) handleDepositGatewayDocument(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	doc, err := rt.deps.Content.DepositGatewayDocument(r.Context(), actor, body.Title, body.Content)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), doc.ThreadID, 0, domain.MessageKindSystem)
	WriteJSON(w, http.StatusCreated, gatewayDocumentDepositedJSON{
		ID:      doc.ID,
		Title:   doc.Title,
		Version: doc.Version,
	})
}
