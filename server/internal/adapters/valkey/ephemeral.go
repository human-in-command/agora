package valkey

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	vk "github.com/valkey-io/valkey-go"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Atomic Lua scripts executed server-side in Valkey.
var (
	// replaceHashScript atomically replaces all fields of a hash key and sets
	// its millisecond TTL. KEYS[1] = key, ARGV[1] = ttl_ms, ARGV[2..] = field/value pairs.
	replaceHashScript = vk.NewLuaScript(`
redis.call("DEL", KEYS[1])
if #ARGV > 1 then
	redis.call("HSET", KEYS[1], unpack(ARGV, 2))
	redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
return 1
`)

	// releaseLockScript deletes a lock key only if its value still matches the
	// caller's owner token. KEYS[1] = lock key, ARGV[1] = owner token.
	releaseLockScript = vk.NewLuaScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

	// allowRateLimitScript implements an atomic fixed-window rate limiter.
	// KEYS[1] = counter key, ARGV[1] = limit, ARGV[2] = window_ms.
	// Returns {allowed (0|1), remaining, pttl_ms}.
	allowRateLimitScript = vk.NewLuaScript(`
local limit = tonumber(ARGV[1])
local window_ms = tonumber(ARGV[2])
local current = redis.call("INCR", KEYS[1])
if current == 1 then
	redis.call("PEXPIRE", KEYS[1], window_ms)
end
local pttl = redis.call("PTTL", KEYS[1])
if pttl < 0 then
	redis.call("PEXPIRE", KEYS[1], window_ms)
	pttl = window_ms
end
if current > limit then
	return {0, 0, pttl}
end
return {1, limit - current, pttl}
`)
)

// EphemeralStoreOption customizes a Valkey EphemeralStore.
type EphemeralStoreOption func(*EphemeralStore)

// WithKeyPrefix overrides the key prefix (default "agora:v1:").
func WithKeyPrefix(prefix string) EphemeralStoreOption {
	return func(s *EphemeralStore) {
		if prefix != "" {
			s.prefix = prefix
		}
	}
}

// WithClock injects a deterministic clock for timestamp defaults.
func WithClock(clock ports.Clock) EphemeralStoreOption {
	return func(s *EphemeralStore) {
		if clock != nil {
			s.clock = clock
		}
	}
}

// EphemeralStore implements ports.EphemeralStore for the Cluster profile using
// Valkey hashes, GETDEL strings, atomic Lua scripts, and SET NX PX locks.
type EphemeralStore struct {
	client vk.Client
	prefix string
	clock  ports.Clock
}

// Compile-time check that *EphemeralStore implements ports.EphemeralStore.
var _ ports.EphemeralStore = (*EphemeralStore)(nil)

// NewEphemeralStore creates a Valkey-backed EphemeralStore.
func NewEphemeralStore(client vk.Client, opts ...EphemeralStoreOption) *EphemeralStore {
	s := &EphemeralStore{
		client: client,
		prefix: DefaultKeyPrefix,
		clock:  ports.RealClock{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

func (s *EphemeralStore) presenceKey(sessionID int64) string {
	return s.prefix + "presence:session:" + strconv.FormatInt(sessionID, 10)
}

func (s *EphemeralStore) rateLimitKey(key string) string {
	return s.prefix + "ratelimit:login:" + key
}

func (s *EphemeralStore) rateLimitCounterKey(key string) string {
	return s.prefix + "ratelimit:window:" + key
}

func (s *EphemeralStore) kvKey(key string) string {
	return s.prefix + "kv:" + key
}

func (s *EphemeralStore) lockKey(name string) string {
	return s.prefix + "lock:" + name
}

// UpsertPresence stores volatile session presence in a Valkey hash with a sliding TTL.
func (s *EphemeralStore) UpsertPresence(ctx context.Context, p ports.SessionPresence, ttl time.Duration) error {
	if ttl <= 0 {
		return fmt.Errorf("valkey ephemeral: ttl must be positive: %w", domain.ErrInvalidInput)
	}
	lastSeen := p.LastSeenAt
	if lastSeen.IsZero() {
		lastSeen = s.clock.Now().UTC()
	}

	args := []string{
		strconv.FormatInt(ttlMilliseconds(ttl), 10),
		"session_id", strconv.FormatInt(p.SessionID, 10),
		"last_seen_at", lastSeen.UTC().Format(time.RFC3339Nano),
	}
	if p.LastPulseAt != nil {
		args = append(args, "last_pulse_at", p.LastPulseAt.UTC().Format(time.RFC3339Nano))
	}
	if p.PulseState != "" {
		args = append(args, "pulse_state", p.PulseState)
	}
	if p.WaitingUntil != nil {
		args = append(args, "waiting_until", p.WaitingUntil.UTC().Format(time.RFC3339Nano))
	}
	if p.LastReadAt != nil {
		args = append(args, "last_read_at", p.LastReadAt.UTC().Format(time.RFC3339Nano))
	}
	if p.Presence != "" {
		args = append(args, "presence", p.Presence)
	}
	if p.PresenceNote != "" {
		args = append(args, "presence_note", p.PresenceNote)
	}
	if p.PresenceAt != nil {
		args = append(args, "presence_at", p.PresenceAt.UTC().Format(time.RFC3339Nano))
	}
	if p.InTurn != nil {
		args = append(args, "in_turn", strconv.FormatBool(*p.InTurn))
	}
	if p.ActivityState != "" {
		args = append(args, "activity_state", p.ActivityState)
	}
	if p.ActivityDetail != "" {
		args = append(args, "activity_detail", p.ActivityDetail)
	}
	if p.ActivitySince != nil {
		args = append(args, "activity_since", p.ActivitySince.UTC().Format(time.RFC3339Nano))
	}
	if p.ActivityAt != nil {
		args = append(args, "activity_at", p.ActivityAt.UTC().Format(time.RFC3339Nano))
	}
	if p.LastBusyAt != nil {
		args = append(args, "last_busy_at", p.LastBusyAt.UTC().Format(time.RFC3339Nano))
	}

	if err := replaceHashScript.Exec(ctx, s.client, []string{s.presenceKey(p.SessionID)}, args).Error(); err != nil {
		return fmt.Errorf("valkey ephemeral: upsert presence %d: %w", p.SessionID, err)
	}
	return nil
}

// GetPresence retrieves the live presence hash for sessionID, or (nil, nil) if absent.
func (s *EphemeralStore) GetPresence(ctx context.Context, sessionID int64) (*ports.SessionPresence, error) {
	m, err := s.client.Do(ctx, s.client.B().Hgetall().Key(s.presenceKey(sessionID)).Build()).AsStrMap()
	if err != nil {
		return nil, fmt.Errorf("valkey ephemeral: get presence %d: %w", sessionID, err)
	}
	if len(m) == 0 {
		return nil, nil
	}
	p, err := decodePresenceHash(sessionID, m)
	if err != nil {
		return nil, fmt.Errorf("valkey ephemeral: decode presence %d: %w", sessionID, err)
	}
	return &p, nil
}

// GetPresences fetches multiple session presence hashes in a single pipelined round-trip.
func (s *EphemeralStore) GetPresences(ctx context.Context, sessionIDs []int64) (map[int64]ports.SessionPresence, error) {
	result := make(map[int64]ports.SessionPresence, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return result, nil
	}

	cmds := make(vk.Commands, len(sessionIDs))
	for i, id := range sessionIDs {
		cmds[i] = s.client.B().Hgetall().Key(s.presenceKey(id)).Build()
	}
	resps := s.client.DoMulti(ctx, cmds...)
	for i, resp := range resps {
		m, err := resp.AsStrMap()
		if err != nil {
			return nil, fmt.Errorf("valkey ephemeral: get presence %d: %w", sessionIDs[i], err)
		}
		if len(m) == 0 {
			continue
		}
		p, err := decodePresenceHash(sessionIDs[i], m)
		if err != nil {
			return nil, fmt.Errorf("valkey ephemeral: decode presence %d: %w", sessionIDs[i], err)
		}
		result[sessionIDs[i]] = p
	}
	return result, nil
}

// DeletePresence removes the presence hash for sessionID.
func (s *EphemeralStore) DeletePresence(ctx context.Context, sessionID int64) error {
	if err := s.client.Do(ctx, s.client.B().Del().Key(s.presenceKey(sessionID)).Build()).Error(); err != nil {
		return fmt.Errorf("valkey ephemeral: delete presence %d: %w", sessionID, err)
	}
	return nil
}

// GetRateLimit retrieves login/auth rate-limit state for key, or (nil, nil) if absent.
func (s *EphemeralStore) GetRateLimit(ctx context.Context, key string) (*ports.RateLimitState, error) {
	m, err := s.client.Do(ctx, s.client.B().Hgetall().Key(s.rateLimitKey(key)).Build()).AsStrMap()
	if err != nil {
		return nil, fmt.Errorf("valkey ephemeral: get rate limit %q: %w", key, err)
	}
	if len(m) == 0 {
		return nil, nil
	}
	st, err := decodeRateLimitHash(m)
	if err != nil {
		return nil, fmt.Errorf("valkey ephemeral: decode rate limit %q: %w", key, err)
	}
	return &st, nil
}

// SetRateLimit stores login/auth rate-limit state with the given TTL.
func (s *EphemeralStore) SetRateLimit(ctx context.Context, key string, state ports.RateLimitState, ttl time.Duration) error {
	if ttl <= 0 {
		return fmt.Errorf("valkey ephemeral: ttl must be positive: %w", domain.ErrInvalidInput)
	}
	updatedAt := state.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = s.clock.Now().UTC()
	}

	args := []string{
		strconv.FormatInt(ttlMilliseconds(ttl), 10),
		"failures", strconv.Itoa(state.Failures),
		"locks", strconv.Itoa(state.Locks),
		"until", state.Until.UTC().Format(time.RFC3339Nano),
		"updated_at", updatedAt.UTC().Format(time.RFC3339Nano),
	}
	if err := replaceHashScript.Exec(ctx, s.client, []string{s.rateLimitKey(key)}, args).Error(); err != nil {
		return fmt.Errorf("valkey ephemeral: set rate limit %q: %w", key, err)
	}
	return nil
}

// DeleteRateLimit deletes any rate-limit state stored for key.
func (s *EphemeralStore) DeleteRateLimit(ctx context.Context, key string) error {
	if err := s.client.Do(ctx, s.client.B().Del().Key(s.rateLimitKey(key)).Build()).Error(); err != nil {
		return fmt.Errorf("valkey ephemeral: delete rate limit %q: %w", key, err)
	}
	return nil
}

// AllowRateLimit atomically increments a fixed-window counter in Valkey using
// a Lua script and reports whether the request is within limit for window.
func (s *EphemeralStore) AllowRateLimit(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, remaining int, resetAt time.Time, err error) {
	if limit <= 0 || window <= 0 {
		return false, 0, time.Time{}, fmt.Errorf("valkey ephemeral: limit and window must be positive: %w", domain.ErrInvalidInput)
	}
	vals, err := allowRateLimitScript.Exec(
		ctx,
		s.client,
		[]string{s.rateLimitCounterKey(key)},
		[]string{strconv.Itoa(limit), strconv.FormatInt(ttlMilliseconds(window), 10)},
	).AsIntSlice()
	if err != nil {
		return false, 0, time.Time{}, fmt.Errorf("valkey ephemeral: allow rate limit %q: %w", key, err)
	}
	if len(vals) != 3 {
		return false, 0, time.Time{}, fmt.Errorf("valkey ephemeral: unexpected lua response length %d", len(vals))
	}
	now := s.clock.Now().UTC()
	return vals[0] == 1, int(vals[1]), now.Add(time.Duration(vals[2]) * time.Millisecond), nil
}

// SetKV stores a short-lived byte value under key with millisecond TTL.
func (s *EphemeralStore) SetKV(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return fmt.Errorf("valkey ephemeral: ttl must be positive: %w", domain.ErrInvalidInput)
	}
	cmd := s.client.B().Set().Key(s.kvKey(key)).Value(string(value)).PxMilliseconds(ttlMilliseconds(ttl)).Build()
	if err := s.client.Do(ctx, cmd).Error(); err != nil {
		return fmt.Errorf("valkey ephemeral: set kv %q: %w", key, err)
	}
	return nil
}

// GetKV retrieves a byte value for key.
func (s *EphemeralStore) GetKV(ctx context.Context, key string) ([]byte, bool, error) {
	b, err := s.client.Do(ctx, s.client.B().Get().Key(s.kvKey(key)).Build()).AsBytes()
	if vk.IsValkeyNil(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("valkey ephemeral: get kv %q: %w", key, err)
	}
	return b, true, nil
}

// GetAndDeleteKV atomically retrieves and deletes key via Valkey GETDEL.
func (s *EphemeralStore) GetAndDeleteKV(ctx context.Context, key string) ([]byte, bool, error) {
	b, err := s.client.Do(ctx, s.client.B().Getdel().Key(s.kvKey(key)).Build()).AsBytes()
	if vk.IsValkeyNil(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("valkey ephemeral: get and delete kv %q: %w", key, err)
	}
	return b, true, nil
}

// TryLock attempts to acquire a distributed lock using SET NX PX with a random
// owner token. Release verifies the token via an atomic Lua script.
func (s *EphemeralStore) TryLock(ctx context.Context, name string, ttl time.Duration) (ports.Lease, bool, error) {
	if ttl <= 0 {
		return nil, false, fmt.Errorf("valkey ephemeral: ttl must be positive: %w", domain.ErrInvalidInput)
	}
	token, err := generateOwnerToken()
	if err != nil {
		return nil, false, fmt.Errorf("valkey ephemeral: generate lock token: %w", err)
	}
	lockKey := s.lockKey(name)
	cmd := s.client.B().Set().Key(lockKey).Value(token).Nx().PxMilliseconds(ttlMilliseconds(ttl)).Build()
	err = s.client.Do(ctx, cmd).Error()
	if vk.IsValkeyNil(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("valkey ephemeral: try lock %q: %w", name, err)
	}
	return &valkeyLease{
		client: s.client,
		key:    lockKey,
		owner:  token,
	}, true, nil
}

type valkeyLease struct {
	client vk.Client
	key    string
	owner  string
}

func (l *valkeyLease) Release(ctx context.Context) error {
	if l == nil || l.client == nil {
		return nil
	}
	if err := releaseLockScript.Exec(ctx, l.client, []string{l.key}, []string{l.owner}).Error(); err != nil {
		return fmt.Errorf("valkey ephemeral: release lock %q: %w", l.key, err)
	}
	return nil
}

func decodePresenceHash(sessionID int64, m map[string]string) (ports.SessionPresence, error) {
	p := ports.SessionPresence{
		SessionID:      sessionID,
		PulseState:     m["pulse_state"],
		Presence:       m["presence"],
		PresenceNote:   m["presence_note"],
		ActivityState:  m["activity_state"],
		ActivityDetail: m["activity_detail"],
	}
	var err error
	if v, ok := m["last_seen_at"]; ok && v != "" {
		if p.LastSeenAt, err = time.Parse(time.RFC3339Nano, v); err != nil {
			return ports.SessionPresence{}, err
		}
		p.LastSeenAt = p.LastSeenAt.UTC()
	}
	if p.LastPulseAt, err = parseOptionalTime(m["last_pulse_at"]); err != nil {
		return ports.SessionPresence{}, err
	}
	if p.WaitingUntil, err = parseOptionalTime(m["waiting_until"]); err != nil {
		return ports.SessionPresence{}, err
	}
	if p.LastReadAt, err = parseOptionalTime(m["last_read_at"]); err != nil {
		return ports.SessionPresence{}, err
	}
	if p.PresenceAt, err = parseOptionalTime(m["presence_at"]); err != nil {
		return ports.SessionPresence{}, err
	}
	if p.ActivitySince, err = parseOptionalTime(m["activity_since"]); err != nil {
		return ports.SessionPresence{}, err
	}
	if p.ActivityAt, err = parseOptionalTime(m["activity_at"]); err != nil {
		return ports.SessionPresence{}, err
	}
	if p.LastBusyAt, err = parseOptionalTime(m["last_busy_at"]); err != nil {
		return ports.SessionPresence{}, err
	}
	if v, ok := m["in_turn"]; ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return ports.SessionPresence{}, err
		}
		p.InTurn = &b
	}
	return p, nil
}

func decodeRateLimitHash(m map[string]string) (ports.RateLimitState, error) {
	var st ports.RateLimitState
	var err error
	if v, ok := m["failures"]; ok && v != "" {
		if st.Failures, err = strconv.Atoi(v); err != nil {
			return ports.RateLimitState{}, err
		}
	}
	if v, ok := m["locks"]; ok && v != "" {
		if st.Locks, err = strconv.Atoi(v); err != nil {
			return ports.RateLimitState{}, err
		}
	}
	if v, ok := m["until"]; ok && v != "" {
		if st.Until, err = time.Parse(time.RFC3339Nano, v); err != nil {
			return ports.RateLimitState{}, err
		}
		st.Until = st.Until.UTC()
	}
	if v, ok := m["updated_at"]; ok && v != "" {
		if st.UpdatedAt, err = time.Parse(time.RFC3339Nano, v); err != nil {
			return ports.RateLimitState{}, err
		}
		st.UpdatedAt = st.UpdatedAt.UTC()
	}
	return st, nil
}

func parseOptionalTime(v string) (*time.Time, error) {
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return nil, err
	}
	u := t.UTC()
	return &u, nil
}

func ttlMilliseconds(d time.Duration) int64 {
	ms := d.Milliseconds()
	if ms < 1 {
		return 1
	}
	return ms
}

func generateOwnerToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
