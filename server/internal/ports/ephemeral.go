package ports

import (
	"context"
	"time"
)

// SessionPresence holds volatile real-time liveness and activity for a session.
// Stored with a sliding TTL; absence means the session is not currently reporting.
type SessionPresence struct {
	SessionID      int64
	LastSeenAt     time.Time
	LastPulseAt    *time.Time
	PulseState     string // "", "alive_idle", "alive_busy"
	WaitingUntil   *time.Time
	LastReadAt     *time.Time
	Presence       string // "", "available", "busy", "away"
	PresenceNote   string
	PresenceAt     *time.Time
	InTurn         *bool
	ActivityState  string // "", "working", "waiting", "idle", "unknown"
	ActivityDetail string
	ActivitySince  *time.Time
	ActivityAt     *time.Time
	// LastBusyAt is the last time the session was observed busy (in-turn,
	// working activity, or alive_busy pulse), updated monotonically. The
	// handoff-note reminder rule compares it with the signal acknowledgement.
	LastBusyAt *time.Time
}

// RateLimitState tracks login/auth throttling for a single key.
type RateLimitState struct {
	Failures  int
	Locks     int
	Until     time.Time
	UpdatedAt time.Time
}

// Lease represents an acquired distributed lock that must be released when done.
type Lease interface {
	Release(ctx context.Context) error
}

// EphemeralStore manages volatile, TTL-scoped operational state.
type EphemeralStore interface {
	// Session presence & live activity
	UpsertPresence(ctx context.Context, p SessionPresence, ttl time.Duration) error
	GetPresence(ctx context.Context, sessionID int64) (*SessionPresence, error)
	GetPresences(ctx context.Context, sessionIDs []int64) (map[int64]SessionPresence, error)
	DeletePresence(ctx context.Context, sessionID int64) error

	// Login / auth rate limits
	GetRateLimit(ctx context.Context, key string) (*RateLimitState, error)
	SetRateLimit(ctx context.Context, key string, state RateLimitState, ttl time.Duration) error
	DeleteRateLimit(ctx context.Context, key string) error

	// Generic short-lived key-value entries (e.g., WebAuthn challenges, one-time nonces)
	SetKV(ctx context.Context, key string, value []byte, ttl time.Duration) error
	GetKV(ctx context.Context, key string) ([]byte, bool, error)
	GetAndDeleteKV(ctx context.Context, key string) ([]byte, bool, error)

	// Distributed mutual exclusion (e.g., wakeup scheduler tick, handoff timeout sweep)
	TryLock(ctx context.Context, name string, ttl time.Duration) (Lease, bool, error)
}
