package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type EntrustSecretInput struct {
	Secret              string
	Note                string
	Label               string
	ForHuman            bool
	RecipientSessionIDs []int64
	TTLSeconds          int
	TTLMinutes          int
}

// EntrustSecretResult returns non-sensitive metadata for a newly stored secret.
type EntrustSecretResult struct {
	Record       domain.SecretRecord
	KeyID        string
	Label        string
	TTLMinutes   int
	AuthorHandle string
	OwnerUserID  int64
}

// ClaimSecretResult returns the decrypted secret payload to an authorized session.
type ClaimSecretResult struct {
	ID     int64
	Secret string
	Note   *string
	Erased bool
}

// RevealHumanSecretResult returns the one-time decrypted secret payload for a human operator.
type RevealHumanSecretResult struct {
	ID          int64
	ThreadID    int64
	Label       string
	Value       string
	RevealedAt  time.Time
	Consumed    bool
	OwnerUserID int64
}

// DestroyHumanSecretResult confirms destruction of an Agent-to-Human secret.
type DestroyHumanSecretResult struct {
	ID          int64
	ThreadID    int64
	Destroyed   bool
	DestroyedAt time.Time
	OwnerUserID int64
}

// EntrustSecret encrypts a secret with AES-256-GCM and stores its ciphertext,
// nonce, and key_id in secret_plaintexts with per-session recipient tracking
// (or one-time human reveal when ForHuman is true).
func (s *ContentService) EntrustSecret(ctx context.Context, actor domain.Actor, threadID int64, in EntrustSecretInput) (EntrustSecretResult, error) {
	if in.ForHuman {
		return s.entrustSecretForHuman(ctx, actor, threadID, in)
	}
	thread, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return EntrustSecretResult{}, err
	}
	if len(in.Secret) == 0 {
		return EntrustSecretResult{}, domain.InvalidInput(
			apiv3.CodeEmptySecret,
			"Secret payload cannot be empty.",
			"Provide a non-empty secret.",
			apiv3.FieldProblem{Name: "secret", Problem: "must not be empty"},
		)
	}
	notePtr, ref := secretNotePtr(in.Note)
	if ref != nil {
		return EntrustSecretResult{}, ref
	}
	ttl := domain.SecretDefaultTTL
	if in.TTLSeconds > 0 {
		ttl = time.Duration(in.TTLSeconds) * time.Second
	}
	if ttl > domain.SecretMaxTTL {
		ttl = domain.SecretMaxTTL
	}

	aad := secretAAD(threadID)
	env, err := domain.SealSecret(s.secretKeys, aad, []byte(in.Secret))
	if err != nil {
		return EntrustSecretResult{}, err
	}

	now := s.clock.Now().UTC()
	var res EntrustSecretResult
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		res, txErr = s.entrustSecretInTx(txCtx, thread, threadID, in, notePtr, ttl, env, agentID, sessionID, now)
		return txErr
	})
	if err != nil {
		return EntrustSecretResult{}, err
	}
	return res, nil
}

// secretNotePtr trims and length-checks an optional secret note.
func secretNotePtr(raw string) (*string, *domain.Refusal) {
	if n := strings.TrimSpace(raw); n != "" {
		if len(n) > domain.SecretNoteMaxLen {
			return nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Secret note exceeds 200 characters.",
				"Shorten the note to at most 200 characters.",
				apiv3.FieldProblem{Name: "note", Problem: "must be at most 200 characters"},
			)
		}
		return &n, nil
	}
	return nil, nil
}

// secretRecipients resolves the recipient sessions of a secret: the explicit
// list deduplicated, or the thread's active participant sessions.
func (s *ContentService) secretRecipients(ctx context.Context, threadID int64, requested []int64) ([]int64, error) {
	if len(requested) == 0 {
		return s.repo.ListActiveParticipantSessionIDs(ctx, threadID)
	}
	seen := make(map[int64]struct{}, len(requested))
	deduped := make([]int64, 0, len(requested))
	for _, id := range requested {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		deduped = append(deduped, id)
	}
	return deduped, nil
}

// entrustSecretInTx runs the transactional part of an agent secret entrustment.
func (s *ContentService) entrustSecretInTx(ctx context.Context, thread domain.ThreadSummary, threadID int64, in EntrustSecretInput, notePtr *string, ttl time.Duration, env domain.SecretEnvelope, agentID int64, sessionID *int64, now time.Time) (EntrustSecretResult, error) {
	recipients, err := s.secretRecipients(ctx, threadID, in.RecipientSessionIDs)
	if err != nil {
		return EntrustSecretResult{}, err
	}
	if len(recipients) == 0 {
		return EntrustSecretResult{}, domain.InvalidInput(
			apiv3.CodeNoRecipient,
			"No active recipient session found for this secret.",
			"Specify recipient_session_ids or ensure at least one active session participates in the thread.",
		)
	}
	placeholder := "[Secret entrusted]"
	if notePtr != nil {
		placeholder = fmt.Sprintf("[Secret entrusted: %s]", *notePtr)
	}
	msgID, err := s.repo.AppendThreadMessage(ctx, thread, "message", &agentID, sessionID, nil, nil, placeholder, nil, nil, now)
	if err != nil {
		return EntrustSecretResult{}, err
	}
	rec, err := s.repo.CreateSecret(ctx, domain.SecretRecord{
		MessageID:   msgID,
		ThreadID:    threadID,
		Note:        notePtr,
		EntrustedBy: agentID,
		EntrustedAt: now,
		ExpiresAt:   now.Add(ttl),
	}, env, recipients)
	if err != nil {
		return EntrustSecretResult{}, err
	}
	return EntrustSecretResult{
		Record: rec,
		KeyID:  env.KeyID,
	}, nil
}

// ClaimSecret decrypts and delivers an entrusted secret to an authorized
// recipient session, erasing secret_plaintexts once all recipients have claimed it.
func (s *ContentService) ClaimSecret(ctx context.Context, actor domain.Actor, threadID, secretID int64) (ClaimSecretResult, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return ClaimSecretResult{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active recipient session is required to claim a secret.",
			"Authenticate with X-Agora-Token and X-Agora-Session.",
		)
	}
	now := s.clock.Now().UTC()
	aad := secretAAD(threadID)

	var (
		res        ClaimSecretResult
		expiredErr error
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		rec, env, _, err := s.repo.GetSecretForRecipient(txCtx, threadID, secretID, actor.SessionID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Forbidden(
					apiv3.CodeAccessDenied,
					"Secret not found or this session is not an authorized recipient.",
					"Verify the secret ID and session identity.",
				)
			}
			return err
		}
		if rec.ErasedAt != nil || len(env.Ciphertext) == 0 {
			return domain.NewRefusal(
				410,
				apiv3.CodeExpired,
				"This secret has already been erased.",
				"Ask the sender to entrust a new secret if still needed.",
			)
		}
		if !rec.ExpiresAt.After(now) {
			if err := s.repo.EraseSecret(txCtx, rec.ID, "timeout", now); err != nil {
				return err
			}
			expiredErr = domain.NewRefusal(
				410,
				apiv3.CodeExpired,
				"This secret has expired and its encrypted payload was erased.",
				"Ask the sender to entrust a new secret.",
			)
			return nil
		}

		plain, err := domain.OpenSecret(s.secretKeys, aad, env)
		if err != nil {
			return fmt.Errorf("decrypt secret %d: %w", rec.ID, err)
		}
		allDelivered, err := s.repo.MarkSecretReceived(txCtx, rec.ID, actor.SessionID, now)
		if err != nil {
			return err
		}
		res = ClaimSecretResult{
			ID:     rec.ID,
			Secret: string(plain),
			Note:   rec.Note,
			Erased: allDelivered,
		}
		return nil
	})
	if err != nil {
		return ClaimSecretResult{}, err
	}
	if expiredErr != nil {
		return ClaimSecretResult{}, expiredErr
	}
	return res, nil
}
