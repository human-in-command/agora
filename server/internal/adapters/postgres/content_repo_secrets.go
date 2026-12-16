package postgres

// ContentRepo secrets: agent and human secret lifecycle, from creation to
// consumption and erasure.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
)

func (r *ContentRepo) CreateSecret(ctx context.Context, rec domain.SecretRecord, env domain.SecretEnvelope, recipientSessionIDs []int64) (domain.SecretRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO secrets (
			message_id, thread_id, note, entrusted_by, entrusted_at, expires_at, recipient_count, received_count
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 0)
		RETURNING id
	`, rec.MessageID, rec.ThreadID, rec.Note, rec.EntrustedBy, rec.EntrustedAt, rec.ExpiresAt, len(recipientSessionIDs)).Scan(&id)
	if err != nil {
		return domain.SecretRecord{}, fmt.Errorf("insert secret: %w", err)
	}

	_, err = q.Exec(ctx, `
		INSERT INTO secret_plaintexts (secret_id, ciphertext, nonce, key_id)
		VALUES ($1, $2, $3, $4)
	`, id, env.Ciphertext, env.Nonce, env.KeyID)
	if err != nil {
		return domain.SecretRecord{}, fmt.Errorf("insert secret plaintext envelope: %w", err)
	}

	for _, sessID := range recipientSessionIDs {
		_, err = q.Exec(ctx, `
			INSERT INTO secret_recipients (secret_id, session_id)
			VALUES ($1, $2)
			ON CONFLICT (secret_id, session_id) DO NOTHING
		`, id, sessID)
		if err != nil {
			return domain.SecretRecord{}, fmt.Errorf("insert secret recipient %d: %w", sessID, err)
		}
	}

	rec.ID = id
	rec.RecipientCount = len(recipientSessionIDs)
	return rec, nil
}

func (r *ContentRepo) CreateHumanSecret(ctx context.Context, rec domain.SecretRecord, env domain.SecretEnvelope) (domain.SecretRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO secrets (
			message_id, thread_id, note, entrusted_by, entrusted_at, expires_at,
			recipient_count, received_count, for_human, author_agent, author_session
		) VALUES ($1, $2, $3, $4, $5, $6, 1, 0, TRUE, $7, $8)
		RETURNING id
	`, rec.MessageID, rec.ThreadID, rec.Note, rec.EntrustedBy, rec.EntrustedAt, rec.ExpiresAt,
		rec.AuthorAgent, rec.AuthorSession,
	).Scan(&id)
	if err != nil {
		return domain.SecretRecord{}, fmt.Errorf("insert human secret: %w", err)
	}

	_, err = q.Exec(ctx, `
		INSERT INTO secret_plaintexts (secret_id, ciphertext, nonce, key_id)
		VALUES ($1, $2, $3, $4)
	`, id, env.Ciphertext, env.Nonce, env.KeyID)
	if err != nil {
		return domain.SecretRecord{}, fmt.Errorf("insert human secret plaintext envelope: %w", err)
	}

	rec.ID = id
	rec.RecipientCount = 1
	rec.ForHuman = true
	return rec, nil
}

func (r *ContentRepo) ListHumanSecrets(ctx context.Context, threadID int64, now time.Time, limit int) ([]domain.HumanSecretMeta, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			s.id,
			s.thread_id,
			COALESCE(s.note, ''),
			COALESCE(a.name, ''),
			COALESCE(m.name, ''),
			sess.role,
			s.entrusted_at,
			s.expires_at,
			s.consumed_at,
			s.destroyed_at,
			s.erased_at,
			s.erased_reason
		FROM secrets s
		LEFT JOIN agents a ON a.id = COALESCE(s.author_agent, s.entrusted_by)
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions sess ON sess.id = s.author_session
		WHERE s.thread_id = $1 AND s.for_human = TRUE
		ORDER BY s.entrusted_at DESC, s.id DESC
		LIMIT $2
	`, threadID, limit)
	if err != nil {
		return nil, fmt.Errorf("list human secrets for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	out := make([]domain.HumanSecretMeta, 0)
	for rows.Next() {
		var (
			item         domain.HumanSecretMeta
			agentName    string
			machineName  string
			erasedAt     *time.Time
			erasedReason *string
		)
		if err := rows.Scan(
			&item.ID, &item.ThreadID, &item.Label,
			&agentName, &machineName, &item.AuthorRole,
			&item.CreatedAt, &item.ExpiresAt,
			&item.ConsumedAt, &item.DestroyedAt,
			&erasedAt, &erasedReason,
		); err != nil {
			return nil, fmt.Errorf("scan human secret: %w", err)
		}
		if agentName != "" && machineName != "" {
			item.AuthorHandle = agentName + "@" + machineName
		} else {
			item.AuthorHandle = agentName
		}
		item.Status = domain.HumanSecretStatus(item.ConsumedAt, item.DestroyedAt, erasedAt, erasedReason, item.ExpiresAt, now)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate human secrets: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) GetHumanSecretForUpdate(ctx context.Context, threadID, secretID int64) (domain.SecretRecord, domain.SecretEnvelope, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		rec        domain.SecretRecord
		env        domain.SecretEnvelope
		ciphertext []byte
		nonce      []byte
		keyID      *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			s.id, s.message_id, s.thread_id, s.note, s.entrusted_by, s.entrusted_at,
			s.expires_at, s.recipient_count, s.received_count, s.erased_at, s.erased_reason,
			s.for_human, s.author_agent, s.author_session,
			s.consumed_at, s.consumed_by, s.destroyed_at, s.destroyed_by,
			sp.ciphertext, sp.nonce, sp.key_id
		FROM secrets s
		LEFT JOIN secret_plaintexts sp ON sp.secret_id = s.id
		WHERE s.thread_id = $1 AND s.id = $2 AND s.for_human = TRUE
		FOR UPDATE OF s
	`, threadID, secretID).Scan(
		&rec.ID, &rec.MessageID, &rec.ThreadID, &rec.Note, &rec.EntrustedBy, &rec.EntrustedAt,
		&rec.ExpiresAt, &rec.RecipientCount, &rec.ReceivedCount, &rec.ErasedAt, &rec.ErasedReason,
		&rec.ForHuman, &rec.AuthorAgent, &rec.AuthorSession,
		&rec.ConsumedAt, &rec.ConsumedBy, &rec.DestroyedAt, &rec.DestroyedBy,
		&ciphertext, &nonce, &keyID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SecretRecord{}, domain.SecretEnvelope{}, domain.ErrNotFound
		}
		return domain.SecretRecord{}, domain.SecretEnvelope{}, fmt.Errorf("get human secret %d for update: %w", secretID, err)
	}
	if keyID != nil {
		env = domain.SecretEnvelope{
			Ciphertext: ciphertext,
			Nonce:      nonce,
			KeyID:      *keyID,
		}
	}
	return rec, env, nil
}

func (r *ContentRepo) ConsumeHumanSecret(ctx context.Context, secretID, userID int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `DELETE FROM secret_plaintexts WHERE secret_id = $1`, secretID); err != nil {
		return fmt.Errorf("wipe human secret plaintext %d: %w", secretID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE secrets
		SET consumed_at = $1,
		    consumed_by = $2,
		    received_count = 1,
		    erased_at = COALESCE(erased_at, $1),
		    erased_reason = COALESCE(erased_reason, 'delivered')
		WHERE id = $3
	`, now, userID, secretID); err != nil {
		return fmt.Errorf("mark human secret %d consumed: %w", secretID, err)
	}
	return nil
}

func (r *ContentRepo) DestroyHumanSecret(ctx context.Context, secretID, userID int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `DELETE FROM secret_plaintexts WHERE secret_id = $1`, secretID); err != nil {
		return fmt.Errorf("wipe human secret plaintext %d: %w", secretID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE secrets
		SET destroyed_at = COALESCE(destroyed_at, $1),
		    destroyed_by = COALESCE(destroyed_by, $2),
		    erased_at = COALESCE(erased_at, $1),
		    erased_reason = COALESCE(erased_reason, 'destroyed')
		WHERE id = $3
	`, now, userID, secretID); err != nil {
		return fmt.Errorf("mark human secret %d destroyed: %w", secretID, err)
	}
	return nil
}

func (r *ContentRepo) GetSecretForRecipient(ctx context.Context, threadID, secretID, sessionID int64) (domain.SecretRecord, domain.SecretEnvelope, *time.Time, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		rec        domain.SecretRecord
		env        domain.SecretEnvelope
		receivedAt *time.Time
		ciphertext []byte
		nonce      []byte
		keyID      *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			s.id, s.message_id, s.thread_id, s.note, s.entrusted_by, s.entrusted_at,
			s.expires_at, s.recipient_count, s.received_count, s.erased_at, s.erased_reason,
			sp.ciphertext, sp.nonce, sp.key_id,
			sr.received_at
		FROM secrets s
		JOIN secret_recipients sr ON sr.secret_id = s.id AND sr.session_id = $3
		LEFT JOIN secret_plaintexts sp ON sp.secret_id = s.id
		WHERE s.thread_id = $1 AND s.id = $2
	`, threadID, secretID, sessionID).Scan(
		&rec.ID, &rec.MessageID, &rec.ThreadID, &rec.Note, &rec.EntrustedBy, &rec.EntrustedAt,
		&rec.ExpiresAt, &rec.RecipientCount, &rec.ReceivedCount, &rec.ErasedAt, &rec.ErasedReason,
		&ciphertext, &nonce, &keyID,
		&receivedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SecretRecord{}, domain.SecretEnvelope{}, nil, domain.ErrNotFound
		}
		return domain.SecretRecord{}, domain.SecretEnvelope{}, nil, fmt.Errorf("get secret %d for session %d: %w", secretID, sessionID, err)
	}
	if keyID != nil {
		env = domain.SecretEnvelope{
			Ciphertext: ciphertext,
			Nonce:      nonce,
			KeyID:      *keyID,
		}
	}
	return rec, env, receivedAt, nil
}

func (r *ContentRepo) MarkSecretReceived(ctx context.Context, secretID, sessionID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE secret_recipients
		SET received_at = $1
		WHERE secret_id = $2 AND session_id = $3 AND received_at IS NULL
	`, now, secretID, sessionID)
	if err != nil {
		return false, fmt.Errorf("mark secret recipient received: %w", err)
	}

	var receivedCount, recipientCount int
	if tag.RowsAffected() > 0 {
		err = q.QueryRow(ctx, `
			UPDATE secrets
			SET received_count = received_count + 1
			WHERE id = $1
			RETURNING received_count, recipient_count
		`, secretID).Scan(&receivedCount, &recipientCount)
	} else {
		err = q.QueryRow(ctx, `
			SELECT received_count, recipient_count FROM secrets WHERE id = $1
		`, secretID).Scan(&receivedCount, &recipientCount)
	}
	if err != nil {
		return false, fmt.Errorf("update secret received_count: %w", err)
	}

	if receivedCount >= recipientCount {
		if err := r.EraseSecret(ctx, secretID, "delivered", now); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func (r *ContentRepo) EraseSecret(ctx context.Context, secretID int64, reason string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `DELETE FROM secret_plaintexts WHERE secret_id = $1`, secretID)
	if err != nil {
		return fmt.Errorf("delete secret plaintext %d: %w", secretID, err)
	}
	_, err = q.Exec(ctx, `
		UPDATE secrets
		SET erased_at = COALESCE(erased_at, $1),
		    erased_reason = COALESCE(erased_reason, $2)
		WHERE id = $3
	`, now, reason, secretID)
	if err != nil {
		return fmt.Errorf("mark secret %d erased: %w", secretID, err)
	}
	return nil
}

// --- Gateway proposals ---
