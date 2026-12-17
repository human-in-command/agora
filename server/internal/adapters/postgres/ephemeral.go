package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// EphemeralStore implements ports.EphemeralStore for the Solo profile using
// the four PostgreSQL UNLOGGED tables defined in 000002_ephemeral_solo.sql:
// ephemeral_session_presence, ephemeral_rate_limits, ephemeral_kv, and
// ephemeral_locks.
type EphemeralStore struct {
	pool  *pgxpool.Pool
	clock ports.Clock
}

// Compile-time check that *EphemeralStore implements ports.EphemeralStore.
var _ ports.EphemeralStore = (*EphemeralStore)(nil)

// NewEphemeralStore creates a Solo-profile EphemeralStore backed by pool.
// If clock is nil, ports.RealClock{} is used.
func NewEphemeralStore(pool *pgxpool.Pool, clock ports.Clock) *EphemeralStore {
	if clock == nil {
		clock = ports.RealClock{}
	}
	return &EphemeralStore{
		pool:  pool,
		clock: clock,
	}
}

// UpsertPresence creates or updates volatile session presence with a sliding TTL.
func (s *EphemeralStore) UpsertPresence(ctx context.Context, p ports.SessionPresence, ttl time.Duration) error {
	if ttl <= 0 {
		return fmt.Errorf("postgres ephemeral: ttl must be positive: %w", domain.ErrInvalidInput)
	}
	now := s.clock.Now().UTC()
	lastSeen := p.LastSeenAt
	if lastSeen.IsZero() {
		lastSeen = now
	}
	expiresAt := now.Add(ttl)

	const q = `
INSERT INTO ephemeral_session_presence (
	session_id, last_seen_at, last_pulse_at, pulse_state,
	waiting_until, last_read_at, presence, presence_note,
	presence_at, in_turn, activity_state, activity_detail,
	activity_since, activity_at, last_busy_at, expires_at
) VALUES (
	$1, $2, $3, $4,
	$5, $6, $7, $8,
	$9, $10, $11, $12,
	$13, $14, $15, $16
)
ON CONFLICT (session_id) DO UPDATE SET
	last_seen_at    = EXCLUDED.last_seen_at,
	last_pulse_at   = EXCLUDED.last_pulse_at,
	pulse_state     = EXCLUDED.pulse_state,
	waiting_until   = EXCLUDED.waiting_until,
	last_read_at    = EXCLUDED.last_read_at,
	presence        = EXCLUDED.presence,
	presence_note   = EXCLUDED.presence_note,
	presence_at     = EXCLUDED.presence_at,
	in_turn         = EXCLUDED.in_turn,
	activity_state  = EXCLUDED.activity_state,
	activity_detail = EXCLUDED.activity_detail,
	activity_since  = EXCLUDED.activity_since,
	activity_at     = EXCLUDED.activity_at,
	last_busy_at    = GREATEST(ephemeral_session_presence.last_busy_at, EXCLUDED.last_busy_at),
	expires_at      = EXCLUDED.expires_at`

	_, err := s.pool.Exec(ctx, q,
		p.SessionID,
		lastSeen.UTC(),
		utcTimePtr(p.LastPulseAt),
		nullableString(p.PulseState),
		utcTimePtr(p.WaitingUntil),
		utcTimePtr(p.LastReadAt),
		nullableString(p.Presence),
		nullableString(p.PresenceNote),
		utcTimePtr(p.PresenceAt),
		p.InTurn,
		nullableString(p.ActivityState),
		nullableString(p.ActivityDetail),
		utcTimePtr(p.ActivitySince),
		utcTimePtr(p.ActivityAt),
		utcTimePtr(p.LastBusyAt),
		expiresAt,
	)
	if err != nil {
		return fmt.Errorf("postgres ephemeral: upsert presence %d: %w", p.SessionID, err)
	}
	return nil
}

// GetPresence returns the non-expired presence for sessionID, or (nil, nil) if absent or expired.
func (s *EphemeralStore) GetPresence(ctx context.Context, sessionID int64) (*ports.SessionPresence, error) {
	now := s.clock.Now().UTC()
	const q = `
SELECT
	session_id, last_seen_at, last_pulse_at, pulse_state,
	waiting_until, last_read_at, presence, presence_note,
	presence_at, in_turn, activity_state, activity_detail,
	activity_since, activity_at, last_busy_at
FROM ephemeral_session_presence
WHERE session_id = $1 AND expires_at > $2`

	p, err := scanPresence(s.pool.QueryRow(ctx, q, sessionID, now))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("postgres ephemeral: get presence %d: %w", sessionID, err)
	}
	return &p, nil
}

// GetPresences returns a map of non-expired presences for the requested session IDs.
func (s *EphemeralStore) GetPresences(ctx context.Context, sessionIDs []int64) (map[int64]ports.SessionPresence, error) {
	result := make(map[int64]ports.SessionPresence, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return result, nil
	}

	now := s.clock.Now().UTC()
	const q = `
SELECT
	session_id, last_seen_at, last_pulse_at, pulse_state,
	waiting_until, last_read_at, presence, presence_note,
	presence_at, in_turn, activity_state, activity_detail,
	activity_since, activity_at, last_busy_at
FROM ephemeral_session_presence
WHERE session_id = ANY($1) AND expires_at > $2`

	rows, err := s.pool.Query(ctx, q, sessionIDs, now)
	if err != nil {
		return nil, fmt.Errorf("postgres ephemeral: get presences: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		p, err := scanPresence(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres ephemeral: scan presence: %w", err)
		}
		result[p.SessionID] = p
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres ephemeral: iterate presences: %w", err)
	}
	return result, nil
}

// DeletePresence removes the presence entry for sessionID.
func (s *EphemeralStore) DeletePresence(ctx context.Context, sessionID int64) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM ephemeral_session_presence WHERE session_id = $1`, sessionID); err != nil {
		return fmt.Errorf("postgres ephemeral: delete presence %d: %w", sessionID, err)
	}
	return nil
}

// GetRateLimit returns the non-expired rate limit state for key, or (nil, nil) if absent or expired.
func (s *EphemeralStore) GetRateLimit(ctx context.Context, key string) (*ports.RateLimitState, error) {
	now := s.clock.Now().UTC()
	const q = `
SELECT failures, locks, until_at, updated_at
FROM ephemeral_rate_limits
WHERE key = $1 AND expires_at > $2`

	var st ports.RateLimitState
	err := s.pool.QueryRow(ctx, q, key, now).Scan(&st.Failures, &st.Locks, &st.Until, &st.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("postgres ephemeral: get rate limit %q: %w", key, err)
	}
	st.Until = st.Until.UTC()
	st.UpdatedAt = st.UpdatedAt.UTC()
	return &st, nil
}

// SetRateLimit stores rate limit state for key with the given TTL.
func (s *EphemeralStore) SetRateLimit(ctx context.Context, key string, state ports.RateLimitState, ttl time.Duration) error {
	if ttl <= 0 {
		return fmt.Errorf("postgres ephemeral: ttl must be positive: %w", domain.ErrInvalidInput)
	}
	now := s.clock.Now().UTC()
	updatedAt := state.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = now
	}
	expiresAt := now.Add(ttl)

	const q = `
INSERT INTO ephemeral_rate_limits (key, failures, locks, until_at, updated_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (key) DO UPDATE SET
	failures   = EXCLUDED.failures,
	locks      = EXCLUDED.locks,
	until_at   = EXCLUDED.until_at,
	updated_at = EXCLUDED.updated_at,
	expires_at = EXCLUDED.expires_at`

	_, err := s.pool.Exec(ctx, q,
		key,
		state.Failures,
		state.Locks,
		state.Until.UTC(),
		updatedAt.UTC(),
		expiresAt,
	)
	if err != nil {
		return fmt.Errorf("postgres ephemeral: set rate limit %q: %w", key, err)
	}
	return nil
}

// DeleteRateLimit deletes any rate limit entry for key.
func (s *EphemeralStore) DeleteRateLimit(ctx context.Context, key string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM ephemeral_rate_limits WHERE key = $1`, key); err != nil {
		return fmt.Errorf("postgres ephemeral: delete rate limit %q: %w", key, err)
	}
	return nil
}

// SetKV stores a short-lived byte value under key with the given TTL.
func (s *EphemeralStore) SetKV(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return fmt.Errorf("postgres ephemeral: ttl must be positive: %w", domain.ErrInvalidInput)
	}
	expiresAt := s.clock.Now().UTC().Add(ttl)
	const q = `
INSERT INTO ephemeral_kv (key, value, expires_at)
VALUES ($1, $2, $3)
ON CONFLICT (key) DO UPDATE SET
	value      = EXCLUDED.value,
	expires_at = EXCLUDED.expires_at`

	if _, err := s.pool.Exec(ctx, q, key, value, expiresAt); err != nil {
		return fmt.Errorf("postgres ephemeral: set kv %q: %w", key, err)
	}
	return nil
}

// GetKV retrieves a non-expired byte value for key.
func (s *EphemeralStore) GetKV(ctx context.Context, key string) ([]byte, bool, error) {
	now := s.clock.Now().UTC()
	var val []byte
	err := s.pool.QueryRow(ctx,
		`SELECT value FROM ephemeral_kv WHERE key = $1 AND expires_at > $2`,
		key, now,
	).Scan(&val)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("postgres ephemeral: get kv %q: %w", key, err)
	}
	return val, true, nil
}

// GetAndDeleteKV atomically retrieves and deletes key. Expired entries are
// deleted and reported as not found.
func (s *EphemeralStore) GetAndDeleteKV(ctx context.Context, key string) ([]byte, bool, error) {
	now := s.clock.Now().UTC()
	var (
		val       []byte
		expiresAt time.Time
	)
	err := s.pool.QueryRow(ctx,
		`DELETE FROM ephemeral_kv WHERE key = $1 RETURNING value, expires_at`,
		key,
	).Scan(&val, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("postgres ephemeral: get and delete kv %q: %w", key, err)
	}
	if !expiresAt.After(now) {
		return nil, false, nil
	}
	return val, true, nil
}

// TryLock attempts to acquire a distributed lock named name for ttl.
// Existing expired locks are atomically taken over.
func (s *EphemeralStore) TryLock(ctx context.Context, name string, ttl time.Duration) (ports.Lease, bool, error) {
	if ttl <= 0 {
		return nil, false, fmt.Errorf("postgres ephemeral: ttl must be positive: %w", domain.ErrInvalidInput)
	}
	token, err := generateOwnerToken()
	if err != nil {
		return nil, false, fmt.Errorf("postgres ephemeral: generate lock token: %w", err)
	}
	now := s.clock.Now().UTC()
	expiresAt := now.Add(ttl)

	const q = `
INSERT INTO ephemeral_locks (name, owner, expires_at)
VALUES ($1, $2, $3)
ON CONFLICT (name) DO UPDATE
	SET owner = EXCLUDED.owner, expires_at = EXCLUDED.expires_at
	WHERE ephemeral_locks.expires_at <= $4
RETURNING owner`

	var owner string
	err = s.pool.QueryRow(ctx, q, name, token, expiresAt, now).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("postgres ephemeral: try lock %q: %w", name, err)
	}
	if owner != token {
		return nil, false, nil
	}
	return &pgLease{
		pool:  s.pool,
		name:  name,
		owner: token,
	}, true, nil
}

// SweepExpired deletes expired rows across all four Solo UNLOGGED tables and
// returns the total number of rows removed.
func (s *EphemeralStore) SweepExpired(ctx context.Context) (int64, error) {
	now := s.clock.Now().UTC()
	tables := []string{
		"ephemeral_session_presence",
		"ephemeral_rate_limits",
		"ephemeral_kv",
		"ephemeral_locks",
	}
	var total int64
	for _, tbl := range tables {
		tag, err := s.pool.Exec(ctx, "DELETE FROM "+tbl+" WHERE expires_at <= $1", now)
		if err != nil {
			return total, fmt.Errorf("postgres ephemeral: sweep %s: %w", tbl, err)
		}
		total += tag.RowsAffected()
	}
	return total, nil
}

type pgLease struct {
	pool  *pgxpool.Pool
	name  string
	owner string
}

func (l *pgLease) Release(ctx context.Context) error {
	if l == nil || l.pool == nil {
		return nil
	}
	_, err := l.pool.Exec(ctx,
		`DELETE FROM ephemeral_locks WHERE name = $1 AND owner = $2`,
		l.name, l.owner,
	)
	if err != nil {
		return fmt.Errorf("postgres ephemeral: release lock %q: %w", l.name, err)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPresence(row rowScanner) (ports.SessionPresence, error) {
	var (
		p              ports.SessionPresence
		pulseState     *string
		presence       *string
		presenceNote   *string
		activityState  *string
		activityDetail *string
	)
	err := row.Scan(
		&p.SessionID,
		&p.LastSeenAt,
		&p.LastPulseAt,
		&pulseState,
		&p.WaitingUntil,
		&p.LastReadAt,
		&presence,
		&presenceNote,
		&p.PresenceAt,
		&p.InTurn,
		&activityState,
		&activityDetail,
		&p.ActivitySince,
		&p.ActivityAt,
		&p.LastBusyAt,
	)
	if err != nil {
		return ports.SessionPresence{}, err
	}
	p.LastSeenAt = p.LastSeenAt.UTC()
	p.LastPulseAt = utcTimePtr(p.LastPulseAt)
	p.WaitingUntil = utcTimePtr(p.WaitingUntil)
	p.LastReadAt = utcTimePtr(p.LastReadAt)
	p.PresenceAt = utcTimePtr(p.PresenceAt)
	p.ActivitySince = utcTimePtr(p.ActivitySince)
	p.ActivityAt = utcTimePtr(p.ActivityAt)
	p.LastBusyAt = utcTimePtr(p.LastBusyAt)
	if pulseState != nil {
		p.PulseState = *pulseState
	}
	if presence != nil {
		p.Presence = *presence
	}
	if presenceNote != nil {
		p.PresenceNote = *presenceNote
	}
	if activityState != nil {
		p.ActivityState = *activityState
	}
	if activityDetail != nil {
		p.ActivityDetail = *activityDetail
	}
	return p, nil
}

func nullableString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func utcTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func generateOwnerToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
