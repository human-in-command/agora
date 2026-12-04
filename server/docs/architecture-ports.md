# Server Architecture Ports & Key Conventions

> **Scope**: Exact Go interfaces for the five core infrastructure ports in `server/internal/ports/` plus canonical key/channel naming conventions for Valkey (Cluster profile), PostgreSQL (Solo profile), and S3/MinIO object storage.

---

## 1. Core Port Signatures (`package ports`)

All five ports live in `server/internal/ports` with zero external adapter dependencies (stdlib only, plus `io` / `time` / `context`).

### 1.1 `Clock`

Provides deterministic time for domain logic, expiration checks, and testing.

```go
package ports

import "time"

// Clock provides the current UTC instant.
// Production uses SystemClock; tests inject a controllable FakeClock.
type Clock interface {
	Now() time.Time
}
```

### 1.2 `TxManager`

Manages ACID PostgreSQL transaction boundaries without leaking `pgx.Tx` into `app/` or `domain/`.

```go
package ports

import "context"

// TxOptions configures isolation and access mode for a transaction.
type TxOptions struct {
	ReadOnly bool
}

// TxManager executes fn inside a database transaction.
//
// Implementations attach the active transaction handle to the context passed
// to fn. Repository methods read that handle from ctx when present, or use the
// connection pool otherwise. Nested calls to WithinTx reuse the outer
// transaction (or a savepoint when required).
//
// If fn returns a non-nil error or panics, the transaction is rolled back.
// Domain events must be published after WithinTx returns nil, never inside fn.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
	WithinTxOptions(ctx context.Context, opts TxOptions, fn func(ctx context.Context) error) error
}
```

### 1.3 `EventBus`

Real-time fan-out for SSE streams, connector push wakeups, and cross-node cache invalidation.
- **Solo profile**: PostgreSQL `LISTEN / NOTIFY` over a dedicated connection.
- **Cluster profile**: Valkey `PUBLISH` / `SUBSCRIBE`.

```go
package ports

import (
	"context"
	"time"
)

// Event represents a single real-time notification broadcast on a channel.
// Payload must stay compact (< 7 KB) so PostgreSQL NOTIFY (8 KB limit) and
// Valkey Pub/Sub share identical semantics; carry IDs and small deltas, never
// full document bodies.
type Event struct {
	Channel    string
	Type       string
	Payload    []byte
	OccurredAt time.Time
}

// Subscription delivers events for one or more channels until Close is called
// or the parent context is cancelled.
type Subscription interface {
	Events() <-chan Event
	Close() error
}

// EventBus broadcasts and receives ephemeral real-time events.
// Delivery is at-most-once; durable state always lives in PostgreSQL and
// clients catch up via monotonic message/breadcrumb cursors after reconnect.
type EventBus interface {
	Publish(ctx context.Context, channel string, event Event) error
	Subscribe(ctx context.Context, channels ...string) (Subscription, error)
}
```

### 1.4 `EphemeralStore`

High-churn, TTL-bounded state that must not generate PostgreSQL WAL traffic: live session presence/activity, UI login rate limits, and short-lived distributed locks.
- **Solo profile**: PostgreSQL `UNLOGGED` tables (`000002_ephemeral_solo.sql`) with periodic TTL cleanup.
- **Cluster profile**: Valkey (`HSET`/`EXPIRE`, `INCR`/`EXPIRE`, `SET NX PX`).

```go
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
```

### 1.5 `ObjectStore`

Binary blob storage for thread/deck attachments (`attachments.object_key`) and derived previews.
- **Solo & Cluster profiles**: S3-compatible object storage is mandatory in all deployments (MinIO in Solo; MinIO, AWS S3, Garage, or Cloudflare R2 in Cluster). There is no local filesystem adapter.

```go
package ports

import (
	"context"
	"io"
	"time"
)

// ObjectMeta describes a stored binary object.
type ObjectMeta struct {
	Key         string
	ContentType string
	SizeBytes   int64
	SHA256      string
}

// ObjectStore persists immutable binary objects addressed by object key.
// Writes are always performed outside PostgreSQL transactions; orphaned keys
// from rolled-back transactions are reclaimed by a background GC sweep.
type ObjectStore interface {
	Put(ctx context.Context, key string, contentType string, size int64, body io.Reader) (ObjectMeta, error)
	Get(ctx context.Context, key string) (io.ReadCloser, ObjectMeta, error)
	Head(ctx context.Context, key string) (ObjectMeta, error)
	Delete(ctx context.Context, key string) error
	// PresignGet returns a short-lived download URL when supported by the backend.
	// Implementations that do not support presigning return ErrUnsupported.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
}
```

---

## 2. Valkey & PostgreSQL `LISTEN/NOTIFY` Conventions

All Valkey keys share a configurable prefix (default `agora:v1:`) so multiple environments can safely share a Valkey instance.

### 2.1 `EphemeralStore` Keys (Valkey)

| Purpose | Valkey Key Pattern | Type | Default TTL | Solo PG Table (`000002`) |
|---|---|---|---|---|
| Session live presence & activity | `agora:v1:presence:session:{session_id}` | Hash | 5 min (refreshed on pulse/heartbeat) | `ephemeral_session_presence` |
| UI login rate-limit counter | `agora:v1:ratelimit:login:{key}` | Hash | 24 h (or `until + 1h`) | `ephemeral_rate_limits` |
| WebAuthn registration/login challenge | `agora:v1:kv:webauthn:{challenge_id}` | String (bytes) | 5 min (single-use `GetAndDeleteKV`) | `ephemeral_kv` |
| Pre-flight confirmation token | `agora:v1:kv:preflight:{actor}:{sha256}` | String (bytes) | 10 min | `ephemeral_kv` |
| Tool reconnect flow state | `agora:v1:kv:reconnect:{id}` | String (bytes) | 15 min | `ephemeral_kv` |
| Gateway active listener marker | `agora:v1:kv:gw:listening:{pid}` | String (bytes) | 2 min (sliding) | `ephemeral_kv` |
| Gateway feedback transient state | `agora:v1:kv:gw:feedback:{pid}` | String (bytes) | 5 min | `ephemeral_kv` |
| Background worker leader lock | `agora:v1:lock:{worker_name}` | String (owner token) | 15–30 s (`SET NX PX`) | `ephemeral_locks` |

### 2.2 `EventBus` Channels (Valkey Pub/Sub & PG `LISTEN/NOTIFY`)

Channel names are lowercase ASCII matching `^[a-z0-9_]+$` so they work identically in Valkey and as unquoted PostgreSQL `LISTEN/NOTIFY` identifiers (max 63 bytes):

| Channel Pattern | Audience | Example Event Types |
|---|---|---|
| `thread_{thread_id}` | Participants & UI viewers of a thread | `message_created`, `message_updated`, `reaction_changed`, `step_changed`, `deck_updated`, `thread_state_changed` |
| `session_{session_id}` | Connector push stream for one session | `inbox_wakeup`, `action_requested`, `handoff_requested`, `session_ended` |
| `machine_{machine_id}` | Machine connector long-poll / SSE stream | `action_queued`, `session_spawn_requested`, `inventory_refresh` |
| `user_{user_id}` | Human web UI ("For You", network graph, alerts) | `question_opened`, `question_answered`, `permission_requested`, `alert_created`, `presence_changed` |
| `team_{team_id}` | Team-scoped threads & announcements | `announcement_posted`, `announcement_taken`, `thread_created` |

**Payload discipline**:
- JSON-encoded, strictly `< 7000` bytes (under PostgreSQL's 8000-byte `NOTIFY` payload limit).
- Carry entity IDs and minimal metadata (`{"thread_id":42,"message_id":9102}`); receivers fetch full state from PostgreSQL if needed.

---

## 3. Object Storage (`ObjectStore`) Key Conventions

Every attachment row in PostgreSQL stores its immutable `attachments.object_key`. Keys are content-addressed or ID-scoped, never derived from untrusted user filenames:

| Asset Kind | Object Key Pattern | Immutability |
|---|---|---|
| Thread / deck attachment | `attachments/{tenant_prefix}/{thread_id}/{attachment_id}/{sha256}` | Immutable (new upload = new `attachment_id`) |
| Derived image / PDF preview | `previews/{tenant_prefix}/{attachment_id}/{variant}.webp` | Regenerable cache |

Where `{tenant_prefix}` is:
- `u-{owner_user_id}` for personal-scope threads, or
- `t-{team_id}` for team-scope threads.

### Upload & Deletion Lifecycle
1. **Upload**: Stream body to `ObjectStore.Put` while computing SHA-256 and verifying `size_bytes <= 104857600` (100 MiB). Insert the `attachments` row in PostgreSQL only after `Put` succeeds.
2. **Rollback / Orphan GC**: If the database insert fails, call `ObjectStore.Delete` best-effort; a periodic GC job also removes objects older than 24 h that have no matching `attachments.object_key`.
3. **Archiving**: Archiving an attachment sets `attachments.archived_at` in PostgreSQL without deleting the blob immediately (reversible archive). Hard purge deletes the object first, then the row (or records a tombstone).
