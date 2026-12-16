package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// ContentService core: struct, constructor, shared authorization and
// notification helpers used across the content domain files.

const gatewayCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// ContentService implements use cases for documents, attachments, review decks,
// guest gateways, and AEAD-encrypted secrets.
type ContentService struct {
	tx                ports.TxManager
	repo              ports.ContentRepository
	objects           ports.ObjectStore
	bus               ports.EventBus
	clock             ports.Clock
	secretKeys        domain.SecretKeyRing
	threadReadChecker func(ctx context.Context, actor domain.Actor, threadID int64) (bool, error)
	pendingCodesMu    sync.RWMutex
	pendingCodes      map[int64]string
}

// SetEventBus attaches a real-time EventBus so targeted deck breadcrumbs wake
// the recipient's connector immediately on machine_<id>.
func (s *ContentService) SetEventBus(bus ports.EventBus) {
	s.bus = bus
}

// SetThreadReadChecker attaches the canonical thread-read authorization check
// (MessagingService.CanReadThread) so cross-thread attachment, remark, and
// proposal visibility strictly follows the messaging authorization rules.
func (s *ContentService) SetThreadReadChecker(fn func(ctx context.Context, actor domain.Actor, threadID int64) (bool, error)) {
	s.threadReadChecker = fn
}

type agentMachineResolver interface {
	GetAgentMachineID(ctx context.Context, agentID int64) (int64, error)
}

// NewContentService wires a ContentService with its required ports and key ring.
func NewContentService(
	tx ports.TxManager,
	repo ports.ContentRepository,
	objects ports.ObjectStore,
	clk ports.Clock,
	secretKeys domain.SecretKeyRing,
) *ContentService {
	return &ContentService{
		tx:           tx,
		repo:         repo,
		objects:      objects,
		clock:        clk,
		secretKeys:   secretKeys,
		pendingCodes: make(map[int64]string),
	}
}

// AttachmentTokenSecret derives a stable 32-byte HMAC key for attachment
// download tokens from the active AEAD secret key when configured.
func (s *ContentService) AttachmentTokenSecret() []byte {
	key, ok := s.secretKeys.Keys[s.secretKeys.ActiveKeyID]
	if !ok || len(key) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("odea:attachment-token"))
	return mac.Sum(nil)
}

// DeriveGatewayCode deterministically derives a single-use agp- activation code
// from salt using the active secret key so operators can retrieve it while pending.
func (s *ContentService) DeriveGatewayCode(salt string) (string, bool) {
	key, ok := s.secretKeys.Keys[s.secretKeys.ActiveKeyID]
	if !ok || len(key) == 0 || strings.TrimSpace(salt) == "" {
		return "", false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("gateway/" + salt))
	encoded := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(mac.Sum(nil)))
	if len(encoded) > 26 {
		encoded = encoded[:26]
	}
	return "agp-" + encoded, true
}

// RecomputeGatewayCode returns the clear-text activation code for a pending
// gateway when it can be verified against gw.CodeHash.
func (s *ContentService) RecomputeGatewayCode(gw domain.GatewayRecord, now time.Time) (string, bool) {
	if gw.State(now) != "to_activate" {
		return "", false
	}
	if code, ok := s.DeriveGatewayCode(gw.Salt); ok && SHA256Hex(code) == gw.CodeHash {
		return code, true
	}
	s.pendingCodesMu.RLock()
	cached, ok := s.pendingCodes[gw.ID]
	s.pendingCodesMu.RUnlock()
	if ok && SHA256Hex(cached) == gw.CodeHash {
		return cached, true
	}
	return "", false
}

// RequireThreadReadable checks whether actor may read threadID, returning 404
// when the thread does not exist or lies outside the actor's scope.
func (s *ContentService) RequireThreadReadable(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, error) {
	return s.requireThreadReadable(ctx, actor, threadID)
}

func (s *ContentService) requireThreadReadable(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, error) {
	if actor.Kind == domain.ActorGateway {
		return domain.ThreadSummary{}, domain.Unauthorized(
			apiv3.CodeAccessDenied,
			"Gateway tokens are restricted to /api/v3/gateway/* endpoints.",
			"Use /api/v3/gateway/thread or /api/v3/gateway/documents instead.",
		)
	}
	thread, err := s.repo.GetThreadSummary(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		return domain.ThreadSummary{}, err
	}
	switch actor.Kind {
	case domain.ActorOperator:
		return s.requireThreadReadableOperator(ctx, actor, threadID, thread)
	case domain.ActorSession:
		return s.requireThreadReadableSession(ctx, actor, threadID, thread)
	}
	return domain.ThreadSummary{}, domain.Forbidden(
		apiv3.CodeSessionRequired,
		"A participating session or operator credential is required.",
		"Provide X-Agora-Session alongside X-Agora-Token or sign in as an operator.",
	)
}

// requireThreadReadableOperator checks the operator's membership on the thread.
func (s *ContentService) requireThreadReadableOperator(ctx context.Context, actor domain.Actor, threadID int64, thread domain.ThreadSummary) (domain.ThreadSummary, error) {
	if actor.UserID <= 0 {
		return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
	}
	ok, err := s.repo.IsUserThreadMember(ctx, threadID, actor.UserID)
	if err != nil {
		return domain.ThreadSummary{}, err
	}
	if !ok {
		return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
	}
	return thread, nil
}

// requireThreadReadableSession checks a session's participation and scope on the
// thread; team-scoped threads additionally verify the session's team scope.
func (s *ContentService) requireThreadReadableSession(ctx context.Context, actor domain.Actor, threadID int64, thread domain.ThreadSummary) (domain.ThreadSummary, error) {
	ok, err := s.repo.IsThreadParticipant(ctx, threadID, actor.AgentID)
	if err != nil {
		return domain.ThreadSummary{}, err
	}
	if thread.Scope == domain.ThreadScopeTeam {
		hasTeamScope, err := s.sessionHasTeamThreadScope(ctx, actor, threadID, thread)
		if err != nil {
			return domain.ThreadSummary{}, err
		}
		if !domain.IsThreadInSessionScope(actor, thread, hasTeamScope) {
			return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
	} else if !ok && !domain.IsThreadInSessionScope(actor, thread, false) {
		return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
	}
	if !ok {
		return domain.ThreadSummary{}, domain.Forbidden(
			apiv3.CodeNotParticipant,
			"You do not participate in this thread.",
			"Join or be invited to the thread before reading its content.",
		)
	}
	return thread, nil
}

// sessionHasTeamThreadScope reports whether the session actor holds team scope
// on the thread, from its explicit session-team grant when it has one.
func (s *ContentService) sessionHasTeamThreadScope(ctx context.Context, actor domain.Actor, threadID int64, thread domain.ThreadSummary) (bool, error) {
	if thread.TeamID == nil || *thread.TeamID <= 0 || actor.AgentID <= 0 {
		return false, nil
	}
	var sidPtr *int64
	if actor.SessionID > 0 {
		sid := actor.SessionID
		sidPtr = &sid
	}
	return s.repo.HasSessionTeamThreadScope(ctx, threadID, *thread.TeamID, actor.AgentID, sidPtr)
}

func (s *ContentService) requireThreadWritableSession(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return domain.ThreadSummary{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active participating session is required for this operation.",
			"Provide X-Agora-Token and X-Agora-Session.",
		)
	}
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return domain.ThreadSummary{}, err
	}
	if thread.State == "closed" {
		return domain.ThreadSummary{}, domain.Conflict(apiv3.CodeThreadClosed, "Thread is closed.", "Reopen the thread first.")
	}
	if thread.State == "archived" {
		return domain.ThreadSummary{}, domain.Conflict(apiv3.CodeThreadArchived, "Thread is archived.", "Archived threads are read-only.")
	}
	return thread, nil
}

func (s *ContentService) requireThreadWriter(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, int64, *int64, error) {
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return domain.ThreadSummary{}, 0, nil, err
	}
	if thread.State == "closed" {
		return domain.ThreadSummary{}, 0, nil, domain.Conflict(apiv3.CodeThreadClosed, "Thread is closed.", "Reopen the thread first.")
	}
	if thread.State == "archived" {
		return domain.ThreadSummary{}, 0, nil, domain.Conflict(apiv3.CodeThreadArchived, "Thread is archived.", "Archived threads are read-only.")
	}
	if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
		sID := actor.SessionID
		return thread, actor.AgentID, &sID, nil
	}
	if actor.Kind == domain.ActorOperator {
		humanAgentID, err := s.repo.EnsureHumanAgent(ctx, actor.UserID, actor.UserLogin, s.clock.Now().UTC())
		if err != nil {
			return domain.ThreadSummary{}, 0, nil, err
		}
		return thread, humanAgentID, nil, nil
	}
	return domain.ThreadSummary{}, 0, nil, domain.Forbidden(
		apiv3.CodeSessionRequired,
		"A participating session or operator credential is required.",
		"Provide X-Agora-Session or authenticate via the operator UI.",
	)
}

func (s *ContentService) requireGatewayActor(ctx context.Context, actor domain.Actor) (domain.GatewayRecord, error) {
	if actor.Kind != domain.ActorGateway || actor.GatewayID <= 0 {
		return domain.GatewayRecord{}, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"A valid X-Agora-Passerelle gateway token is required.",
			"Activate a gateway code via POST /api/v3/gateway/activate first.",
		)
	}
	gw, err := s.repo.GetGatewayByID(ctx, actor.GatewayID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.GatewayRecord{}, domain.Unauthorized(apiv3.CodeUnknownToken, "Gateway not found.", "Request a new gateway invitation.")
		}
		return domain.GatewayRecord{}, err
	}
	now := s.clock.Now().UTC()
	if gw.RevokedAt != nil {
		return domain.GatewayRecord{}, domain.Unauthorized(apiv3.CodeTokenRevoked, "Gateway has been revoked.", "Request a new gateway invitation.")
	}
	if !gw.ExpiresAt.After(now) {
		return domain.GatewayRecord{}, domain.Unauthorized(apiv3.CodeExpiredToken, "Gateway has expired.", "Request a new gateway invitation.")
	}
	return gw, nil
}

func secretAAD(threadID int64) []byte {
	return []byte(fmt.Sprintf("odea:secret:thread:%d", threadID))
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return apiv3.PageLimitDefault
	}
	if limit > apiv3.PageLimitMax {
		return apiv3.PageLimitMax
	}
	return limit
}

// DeleteObject removes a stored object by key when an object store is configured.
func (s *ContentService) DeleteObject(ctx context.Context, key string) error {
	if s == nil || s.objects == nil || strings.TrimSpace(key) == "" {
		return nil
	}
	return s.objects.Delete(ctx, key)
}

// WarnAgent stores a targeted breadcrumb for the author of a deck or block after
// a mutation. lineFor composes the line from the acting identity's name. It
// returns the notified agent's name, or "" when nobody is notified (the actor is
// the author, or the author left the thread). Failures never undo the mutation:
// callers treat the error as best effort.
func (s *ContentService) WarnAgent(
	ctx context.Context,
	actor domain.Actor,
	threadID, authorAgent int64,
	authorSession *int64,
	lineFor func(who, subject string) string,
) (string, error) {
	if authorAgent <= 0 || lineFor == nil {
		return "", nil
	}
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return "", err
	}
	now := s.clock.Now().UTC()
	var callerAgent int64
	var who string
	switch actor.Kind {
	case domain.ActorOperator:
		callerAgent, err = s.repo.EnsureHumanAgent(ctx, actor.UserID, actor.UserLogin, now)
		if err != nil {
			return "", err
		}
		who = actor.UserLogin
	default:
		callerAgent = actor.AgentID
		if callerAgent > 0 {
			who, _ = s.repo.GetAgentName(ctx, callerAgent)
		}
	}
	if who == "" {
		who = "someone"
	}
	lines, err := s.repo.ListAgentThreadSessions(ctx, threadID, authorAgent)
	if err != nil {
		return "", err
	}
	var chain []domain.SessionChainLink
	if authorSession != nil {
		chain, err = s.repo.DoneSessionChain(ctx, *authorSession)
		if err != nil {
			return "", err
		}
	}
	target, ok := domain.WhomToWake(authorAgent, authorSession, callerAgent, lines, chain)
	if !ok {
		return "", nil
	}
	bcID, err := s.repo.InsertDeckBreadcrumb(ctx, target.AgentID, target.SessionID, threadID, callerAgent, lineFor(who, thread.Subject), now)
	if err != nil {
		return "", err
	}
	if s.bus != nil {
		if resolver, ok := s.repo.(agentMachineResolver); ok {
			if machineID, merr := resolver.GetAgentMachineID(ctx, target.AgentID); merr == nil && machineID > 0 {
				ch := fmt.Sprintf("machine_%d", machineID)
				payload, _ := json.Marshal(map[string]any{
					"breadcrumb_id": bcID,
					"thread_id":     threadID,
					"agent_id":      target.AgentID,
					"session_id":    target.SessionID,
					"kind":          "breadcrumb",
				})
				_ = s.bus.Publish(ctx, ch, ports.Event{
					Channel:    ch,
					Type:       "breadcrumb",
					Payload:    payload,
					OccurredAt: now,
				})
			}
		}
	}
	name, _ := s.repo.GetAgentName(ctx, target.AgentID)
	return name, nil
}

// WarnDeckEnd notifies the deck owner then each live block author, once per
// agent, that the human finished the deck, with the open remark count and, for
// decide decks, the decision tally. For a multi-thread attached deck (!deck.IsOrigin), authors absent
// from threadID are notified in deck.OriginThreadID. It returns the names of
// the notified agents.
func (s *ContentService) WarnDeckEnd(ctx context.Context, actor domain.Actor, threadID, deckID int64) ([]string, error) {
	deck, err := s.repo.GetDeck(ctx, threadID, deckID, false)
	if err != nil {
		return nil, err
	}
	tally := domain.DeckDoneTally(deck)
	var warned []string
	for _, rcp := range domain.ToWarnOfEnd(deck.OwnerAgent, deck.CreatedSession, deck.Blocks) {
		name, werr := s.WarnAgent(ctx, actor, threadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
			return domain.LineDeckDone(who, deck.ID, deck.Title, threadID, subject, tally)
		})
		if (werr != nil || name == "") && !deck.IsOrigin && deck.OriginThreadID > 0 && deck.OriginThreadID != threadID {
			name, werr = s.WarnAgent(ctx, actor, deck.OriginThreadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
				return domain.LineDeckDone(who, deck.ID, deck.Title, deck.OriginThreadID, subject, tally)
			})
		}
		if werr == nil && name != "" {
			warned = append(warned, name)
		}
	}
	return warned, nil
}

// WarnDeckFeedback notifies the deck owner then each live block author, once
// per agent, that the human sent feedback on the deck. When
// onlyAbsentFromThread is true, authors who already participate in threadID
// (and therefore receive the thread wakeup) are skipped, while authors absent
// from an attached thread (!deck.IsOrigin) are notified in deck.OriginThreadID.
func (s *ContentService) WarnDeckFeedback(ctx context.Context, actor domain.Actor, threadID, deckID int64, onlyAbsentFromThread bool) ([]string, error) {
	deck, err := s.repo.GetDeck(ctx, threadID, deckID, false)
	if err != nil {
		return nil, err
	}
	var warned []string
	for _, rcp := range domain.ToWarnOfEnd(deck.OwnerAgent, deck.CreatedSession, deck.Blocks) {
		var name string
		var werr error
		if onlyAbsentFromThread {
			if deck.IsOrigin || deck.OriginThreadID <= 0 || deck.OriginThreadID == threadID {
				continue
			}
			lines, lerr := s.repo.ListAgentThreadSessions(ctx, threadID, rcp.AgentID)
			if lerr == nil && len(lines) > 0 {
				continue
			}
			name, werr = s.WarnAgent(ctx, actor, deck.OriginThreadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
				return domain.LineDeckFeedback(who, deck.ID, deck.OriginThreadID, subject)
			})
		} else {
			name, werr = s.WarnAgent(ctx, actor, threadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
				return domain.LineDeckFeedback(who, deck.ID, threadID, subject)
			})
			if (werr != nil || name == "") && !deck.IsOrigin && deck.OriginThreadID > 0 && deck.OriginThreadID != threadID {
				name, werr = s.WarnAgent(ctx, actor, deck.OriginThreadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
					return domain.LineDeckFeedback(who, deck.ID, deck.OriginThreadID, subject)
				})
			}
		}
		if werr == nil && name != "" {
			warned = append(warned, name)
		}
	}
	return warned, nil
}

// attachmentSniffBytes is how much of an upload is inspected to detect its type
// (one byte more than the magic header so truncation is known).
const attachmentSniffBytes = 49

// ceilingReader stops after remaining bytes so a streamed upload can never grow
// past the attachment ceiling plus one byte.
type ceilingReader struct {
	r         io.Reader
	remaining int64
}

func (c *ceilingReader) Read(p []byte) (int, error) {
	if c.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > c.remaining {
		p = p[:c.remaining]
	}
	n, err := c.r.Read(p)
	c.remaining -= int64(n)
	return n, err
}
