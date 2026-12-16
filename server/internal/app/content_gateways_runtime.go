package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// Guest gateway runtime: activation, identity, posting and questions.

// GatewayAskInput carries parameters for a structured question from a guest gateway
// to the thread's human participant(s).
type GatewayAskInput struct {
	Content     string
	Summary     string
	Options     []string
	Recommended *int
}

// ActivateGatewayResult returns the bearer gateway token and initial thread view.
type ActivateGatewayResult struct {
	Token string
	View  GuestView
}

// ActivateGateway exchanges a one-time short code for an X-Agora-Passerelle bearer token.
// All invalid, unknown, expired, revoked, already-used, or closed-thread states return
// a single uniform 401 refusal to avoid leaking gateway code state.
func (s *ContentService) ActivateGateway(ctx context.Context, rawCode string) (ActivateGatewayResult, error) {
	trimmed := strings.TrimSpace(rawCode)
	normalized := domain.NormalizeGatewayCode(trimmed)
	if trimmed == "" || normalized == "" {
		return ActivateGatewayResult{}, gatewayClosedErr()
	}
	exactHash := SHA256Hex(trimmed)
	legacyHash := SHA256Hex(normalized)
	now := s.clock.Now().UTC()

	tokenHex, err := randomHex(32)
	if err != nil {
		return ActivateGatewayResult{}, err
	}
	rawToken := "agi-" + tokenHex
	tokenHash := SHA256Hex(rawToken)

	var gw domain.GatewayRecord
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		gw, err = s.activateGatewayInTx(txCtx, exactHash, legacyHash, tokenHash, now)
		return err
	})
	if err != nil {
		return ActivateGatewayResult{}, err
	}
	s.pendingCodesMu.Lock()
	delete(s.pendingCodes, gw.ID)
	s.pendingCodesMu.Unlock()

	view, err := s.buildGuestView(ctx, gw, 0)
	if err != nil {
		return ActivateGatewayResult{}, err
	}
	return ActivateGatewayResult{
		Token: rawToken,
		View:  view,
	}, nil
}

// activateGatewayInTx runs the transactional part of a gateway activation:
// code lookup (exact then legacy hash), freshness and open-thread checks.
func (s *ContentService) activateGatewayInTx(ctx context.Context, exactHash, legacyHash, tokenHash string, now time.Time) (domain.GatewayRecord, error) {
	rec, err := s.repo.GetGatewayByCodeHash(ctx, exactHash)
	if errors.Is(err, domain.ErrNotFound) && legacyHash != exactHash {
		rec, err = s.repo.GetGatewayByCodeHash(ctx, legacyHash)
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.GatewayRecord{}, gatewayClosedErr()
		}
		return domain.GatewayRecord{}, err
	}
	if rec.RevokedAt != nil || !rec.ExpiresAt.After(now) || rec.ActivatedAt != nil {
		return domain.GatewayRecord{}, gatewayClosedErr()
	}
	thread, err := s.repo.GetThreadSummary(ctx, rec.ThreadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.GatewayRecord{}, gatewayClosedErr()
		}
		return domain.GatewayRecord{}, err
	}
	if thread.State != "open" {
		return domain.GatewayRecord{}, gatewayClosedErr()
	}
	activated, err := s.repo.ActivateGateway(ctx, rec.ID, tokenHash, now)
	if err != nil {
		var ref *domain.Refusal
		if errors.As(err, &ref) {
			return domain.GatewayRecord{}, gatewayClosedErr()
		}
		return domain.GatewayRecord{}, err
	}
	return activated, nil
}

// requireGatewayPermission enforces the gateway's granular permission mode.
func requireGatewayPermission(gw domain.GatewayRecord, allowed bool, action string) error {
	if allowed {
		return nil
	}
	return domain.Forbidden(
		apiv3.CodeGatewayPermissionDenied,
		fmt.Sprintf("Gateway permission mode %q does not allow %s.", gw.NormalizedPermissions(), action),
		"Ask the thread operator to issue a gateway with the required permission mode.",
	)
}

// GetGatewayMe returns lightweight metadata for the authenticated guest gateway.
// It is accessible in every permission mode (including write_only) and returns
// no thread messages or history.
func (s *ContentService) GetGatewayMe(ctx context.Context, actor domain.Actor) (domain.GatewayRecord, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return domain.GatewayRecord{}, err
	}
	_ = s.repo.TouchGateway(ctx, gw.ID, s.clock.Now().UTC())
	return gw, nil
}

// GetGatewayThread returns the isolated thread view for an authenticated guest gateway.
func (s *ContentService) GetGatewayThread(ctx context.Context, actor domain.Actor, afterID int64) (GuestView, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return GuestView{}, err
	}
	if err := requireGatewayPermission(gw, gw.CanRead(), "reading thread messages"); err != nil {
		return GuestView{}, err
	}
	_ = s.repo.TouchGateway(ctx, gw.ID, s.clock.Now().UTC())
	return s.buildGuestView(ctx, gw, afterID)
}

type gatewayReplyAppender interface {
	AppendThreadMessageWithReply(
		ctx context.Context,
		thread domain.ThreadSummary,
		kind string,
		authorAgent *int64,
		authorSession *int64,
		causedByAgent *int64,
		causedBySession *int64,
		content string,
		replyTo *int64,
		viewingDoc *int64,
		event *string,
		now time.Time,
	) (int64, error)
}

// PostGatewayMessage posts a message into the gateway's single assigned thread,
// optionally replying to an existing message in that thread.
func (s *ContentService) PostGatewayMessage(ctx context.Context, actor domain.Actor, content string, replyTo *int64) (int64, domain.GatewayRecord, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	if err := requireGatewayPermission(gw, gw.CanWrite(), "posting messages"); err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	body := strings.TrimSpace(content)
	if len(body) < apiv3.MessageMinLen || len(body) > apiv3.MessageMaxLen {
		return 0, domain.GatewayRecord{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Message content must be between 1 and 32,000 characters.",
			"Provide a non-empty message up to 32,000 characters.",
			apiv3.FieldProblem{Name: "content", Problem: "must be between 1 and 32000 characters"},
		)
	}

	now := s.clock.Now().UTC()
	var msgID int64
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		thread, err := s.repo.GetThreadSummary(txCtx, gw.ThreadID)
		if err != nil {
			return err
		}
		if thread.State != "open" {
			return domain.Conflict(
				apiv3.CodeThreadClosed,
				"This thread is closed and no longer accepts messages.",
				"Ask the operator to reopen the thread if discussion must continue.",
			)
		}
		agentID := gw.AgentID
		var id int64
		if appender, ok := s.repo.(gatewayReplyAppender); ok {
			id, err = appender.AppendThreadMessageWithReply(txCtx, thread, "message", &agentID, nil, nil, nil, body, replyTo, nil, nil, now)
		} else {
			id, err = s.repo.AppendThreadMessage(txCtx, thread, "message", &agentID, nil, nil, nil, body, nil, nil, now)
		}
		if err != nil {
			return err
		}
		_ = s.repo.TouchGateway(txCtx, gw.ID, now)
		msgID = id
		return nil
	})
	if err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	return msgID, gw, nil
}

// AskGatewayQuestion submits a structured question targeted at the human participant(s)
// of the gateway's assigned thread so it appears as a one-click card in For you.
func (s *ContentService) AskGatewayQuestion(ctx context.Context, actor domain.Actor, in GatewayAskInput) (int64, domain.GatewayRecord, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	if err := requireGatewayPermission(gw, gw.CanAsk(), "asking questions to the thread human"); err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	body := strings.TrimSpace(in.Content)
	if len(body) < apiv3.MessageMinLen || len(body) > apiv3.MessageMaxLen {
		return 0, domain.GatewayRecord{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Question content must be between 1 and 32,000 characters.",
			"Provide a non-empty question up to 32,000 characters.",
			apiv3.FieldProblem{Name: "content", Problem: "must be between 1 and 32000 characters"},
		)
	}
	summary := strings.TrimSpace(in.Summary)
	if len(summary) > apiv3.SummaryMaxLen {
		return 0, domain.GatewayRecord{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Summary must be at most %d characters.", apiv3.SummaryMaxLen),
			"Shorten the summary.",
			apiv3.FieldProblem{Name: "summary", Problem: "too long"},
		)
	}

	optionsJSON, recommended, err := gatewayAskOptions(in)
	if err != nil {
		return 0, domain.GatewayRecord{}, err
	}

	now := s.clock.Now().UTC()
	var msgID int64
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		msgID, err = s.appendGatewayQuestion(txCtx, gw, body, summary, optionsJSON, recommended, now)
		return err
	})
	if err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	return msgID, gw, nil
}

// gatewayAskOptions validates and serializes the options of a gateway question.
func gatewayAskOptions(in GatewayAskInput) ([]byte, *int, error) {
	if in.Recommended != nil && len(in.Options) == 0 {
		return nil, nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"recommended requires options.",
			"Provide one to six options or omit 'recommended'.",
			apiv3.FieldProblem{Name: "recommended", Problem: "cannot be set without options"},
		)
	}
	if len(in.Options) == 0 {
		return nil, nil, nil
	}
	const maxRequestOptions = 6
	const maxOptionChars = 200
	if len(in.Options) > maxRequestOptions {
		return nil, nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("At most %d options are allowed.", maxRequestOptions),
			"Reduce the number of options to 6 or fewer.",
			apiv3.FieldProblem{Name: "options", Problem: "too many options"},
		)
	}
	cleaned := make([]string, 0, len(in.Options))
	for _, o := range in.Options {
		trimmed := strings.TrimSpace(o)
		if trimmed == "" {
			return nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Each option must be non-empty.",
				"Remove empty options or omit 'options'.",
				apiv3.FieldProblem{Name: "options", Problem: "contains an empty option"},
			)
		}
		if len([]rune(trimmed)) > maxOptionChars {
			return nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Each option must be at most %d characters.", maxOptionChars),
				"Shorten the option label and put details in the question content.",
				apiv3.FieldProblem{Name: "options", Problem: "option too long"},
			)
		}
		cleaned = append(cleaned, trimmed)
	}
	if in.Recommended != nil && (*in.Recommended < 0 || *in.Recommended >= len(cleaned)) {
		return nil, nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("recommended=%d is out of range for %d option(s).", *in.Recommended, len(cleaned)),
			"Provide a zero-based index matching one of the options.",
			apiv3.FieldProblem{Name: "recommended", Problem: "out of range"},
		)
	}
	rawOpts, err := json.Marshal(cleaned)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal gateway ask options: %w", err)
	}
	if in.Recommended != nil {
		rec := *in.Recommended
		return rawOpts, &rec, nil
	}
	return rawOpts, nil, nil
}

// appendGatewayQuestion appends the guest question request and touches the gateway.
func (s *ContentService) appendGatewayQuestion(ctx context.Context, gw domain.GatewayRecord, body, summary string, optionsJSON []byte, recommended *int, now time.Time) (int64, error) {
	thread, err := s.repo.GetThreadSummary(ctx, gw.ThreadID)
	if err != nil {
		return 0, err
	}
	if thread.State != "open" {
		return 0, domain.Conflict(
			apiv3.CodeThreadClosed,
			"This thread is closed and no longer accepts questions.",
			"Ask the operator to reopen the thread if discussion must continue.",
		)
	}
	humanIDs, err := s.repo.ResolveThreadHumanAgentIDs(ctx, thread, now)
	if err != nil {
		return 0, err
	}
	if len(humanIDs) == 0 {
		return 0, domain.Conflict(
			apiv3.CodeRecipientRequired,
			"This thread has no human participant to receive the question.",
			"Ask the operator to join the thread first.",
		)
	}
	id, err := s.repo.AppendThreadRequest(ctx, thread, gw.AgentID, body, summary, optionsJSON, recommended, humanIDs, now)
	if err != nil {
		return 0, err
	}
	_ = s.repo.TouchGateway(ctx, gw.ID, now)
	return id, nil
}
