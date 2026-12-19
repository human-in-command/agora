# Odea Go Server Engineering Guide

> **Scope**: Operational conventions for the Go server (`server/`), applying the [axioms](axioms.md). Every package, handler, query, and test added to `server/` follows these rules so independent contributors and sub-sessions produce uniform, race-free, maintainable code.

---

## 1. Architecture: Pragmatic Hexagonal + Lightweight CQRS

The server separates pure business logic from I/O through four layers under `server/internal/`:

```text
server/
├── cmd/odea-server/        # Composition root (CLI flags, wiring, graceful shutdown)
├── api/                     # OpenAPI contract and generated wire DTOs
├── db/
│   ├── migrations/          # Numbered PostgreSQL DDL (goose / golang-migrate style)
├── docs/
│   └── architecture-ports.md
└── internal/
    ├── domain/              # Pure business types, invariants, state machines (zero I/O)
    ├── ports/               # Go interfaces owned by the application core (+ clock)
    ├── app/                 # Cohesive structs organized by capability
    └── adapters/
        ├── httpapi/         # net/http handlers, middleware, SSE/WebSocket streaming
        ├── machinereturn/   # Shared SQL for machine leave/return within caller transactions
        ├── postgres/        # pgx/v5 repositories, TxManager, Solo LISTEN/NOTIFY & UNLOGGED
        ├── s3/              # S3-compatible (MinIO / S3) ObjectStore implementation
        └── valkey/          # Cluster EventBus (Pub/Sub) + EphemeralStore (TTL hashes/locks)
```

### Dependency rules
- **`domain/`**: Standard library only. No `context.Context`, no `pgx`, no `net/http`, no `time.Now()` (receive `time.Time` as an argument). Every state transition and pre-flight guardrail lives here as a pure function.
- **`ports/`**: Interfaces only plus small value types shared across adapters (`TxManager`, `EventBus`, `EphemeralStore`, `ObjectStore`, `Clock`, and aggregate repositories). No implementation imports.
- **`app/`**: Depends only on `domain/` and `ports/`. Never imports `adapters/*` or `pgx`. Organize cohesive structs by capability and repositories by aggregate. Keep files at or below 600 lines, functions at or below 120 lines, and interfaces at or below 15 methods. New `httpapi/` handlers contain no SQL, and new `app/` code contains no `.(ports.` type assertions. Existing code above those limits is capped and must only go down.
- **`adapters/`**: Implement `ports/` and translate external protocols (HTTP, SQL, Valkey, S3) into `domain/` types.
- **`cmd/odea-server/`**: The only place that wires concrete adapters to `app/` services.

---

## 2. HTTP Layer (`net/http` stdlib Go 1.22+)

We use the standard library `net/http` enhanced routing (`METHOD /path/{param}`) with **no web framework** (no Gin, Echo, Fiber, or Chi):

- **Explicit method & path registration**: `mux.Handle("POST /api/v3/threads/{thread_id}/messages", ...)` — let `http.ServeMux` handle 404 and 405 automatically.
- **Thin handlers**: A handler parses/validates path params and JSON body, extracts the authenticated principal from `r.Context()`, calls one `app` command or query, and encodes the response. Zero SQL and zero business rules in handlers.
- **Middleware composition**: Plain `func(http.Handler) http.Handler` chain in a deterministic order: `Recover` -> `RequestID` -> `AccessLog` -> `Metrics` -> `Auth` -> `RateLimit` -> handler.
- **Strict JSON decoding**: Use `http.MaxBytesReader` on every request body, decode with `json.NewDecoder` (check for trailing tokens), and return structured RFC-style error envelopes matching the OpenAPI contract (including `409 Conflict` pre-flight payloads with `code`, `why`, and `what_to_do`).
- **Timeouts**: Always set `ReadHeaderTimeout`, `IdleTimeout`, and per-route write deadlines (exempting long-lived SSE / long-poll endpoints via `http.ResponseController`).

---

## 3. Data Access (`pgx/v5`)

- **Driver**: `github.com/jackc/pgx/v5/pgxpool` directly — no ORM, no `database/sql` wrapper unless required by a migration runner.
- **JIT is off**: `postgres.NewPool` sets `jit=off` on every pooled connection unless the DSN already sets `jit` (or `-c jit=…` in `options`). Odea runs many small queries, and a few have an estimated cost just above PostgreSQL's default `jit_above_cost` (100000); the server then compiles ~150-200 ms of machine code before running a ~30 ms query (measured: 300 ms with JIT, 35 ms without, on the Network overview's sessions query). The setting lives in code, not in `ALTER DATABASE`, so every installation gets it and it stays in Git.
- **Repository queries**: Use explicit `pgx/v5` SQL in dedicated repositories organized by aggregate. Keep query behavior and row mapping with the repository that owns the aggregate; avoid generic dynamic query builders.
- **Transactions via `TxManager`**:
  - Write use cases wrap multi-step mutations in `txManager.WithinTx(ctx, func(ctx context.Context) error { ... })`.
  - The active `pgx.Tx` is propagated through `ctx` (internal to `adapters/postgres`); repositories check for an active transaction on `ctx` and fall back to the pool for standalone reads.
  - Keep transactions short: **never** perform S3 uploads, HTTP calls, or Pub/Sub publishes inside a database transaction.
- **Schema discipline**:
  - `TIMESTAMPTZ` everywhere (UTC).
  - `BIGINT GENERATED ALWAYS AS IDENTITY` for surrogate keys.
  - `BOOLEAN` and `JSONB` native types — no SQLite integer booleans or text JSON blobs.
  - Tenant-first composite indexes on high-volume tables (`threads`, `messages`, `quota_history`).
  - Partial indexes for hot subsets (active wakeups, active handoffs, open requests, unrevoked tokens).
  - Accent-insensitive multi-word full-text search via the `unaccent` extension and a dedicated `agora_search` text search configuration.

---

## 4. Deployment Profiles: Solo vs Cluster

Odea runs cleanly in two profiles using the exact same `app/` and `domain/` code, selected at startup via configuration:

| Port | Solo Profile (single node, PostgreSQL only) | Cluster Profile (multi-node, horizontal scale) |
|---|---|---|
| **Database** | PostgreSQL 16/17 (`000001_baseline.sql`) | PostgreSQL 16/17 (`000001_baseline.sql`) |
| **`EventBus`** | PostgreSQL `LISTEN / NOTIFY` (dedicated connection) | Valkey Pub/Sub |
| **`EphemeralStore`** | PostgreSQL `UNLOGGED` tables (`000002_ephemeral_solo.sql`) + periodic TTL sweep | Valkey (Hashes, Keys with `EX`, `SET NX PX` locks) |
| **`ObjectStore`** | S3-compatible object storage (MinIO) | S3-compatible object storage (MinIO, AWS S3, Garage, R2) |

An `EventBus` event is a hint, never the state itself: a waiter subscribes first, then reads durable state, and does so again when `Events()` closes (the bus closes its subscriptions when it loses its connection, since events may have been missed).

High-churn ephemeral state (sub-second session heartbeats, live activity indicators, UI login rate-limit counters, short-lived distributed locks) **never** writes to WAL-logged PostgreSQL tables. See [`server/docs/architecture-ports.md`](../../server/docs/architecture-ports.md) for exact Go signatures and key schemas.

---

## 5. Error Handling: The Single Handling Rule

Every error is handled **exactly once**: either logged/recorded at the boundary OR wrapped and returned to the caller — **never both**.

1. **Domain sentinel errors**: Define typed or sentinel errors in `internal/domain/errors.go` (`ErrNotFound`, `ErrForbidden`, `ErrConflict`, `ErrPreFlightRequired`, `ErrInvalidInput`, `ErrRateLimited`).
2. **Wrapping with context**: At intermediate layers (`app/`, `adapters/postgres`), wrap with `fmt.Errorf("create message in thread %d: %w", threadID, err)` so `errors.Is` / `errors.As` work at the boundary. Never `slog.Error` and return the same error.
3. **Boundary translation**: `adapters/httpapi` maps domain errors to HTTP status codes and logs **once**:
   - `4xx` client/domain errors: `slog.Info` or `slog.Warn` (never `Error`), no stack trace.
   - `5xx` unexpected errors: `slog.Error` with request ID, route, actor, and wrapped cause; return a generic message to the client without leaking internals.
4. **No silent drops**: Ignored errors (`_ = ...`) are forbidden except on best-effort `Close()` of read-only bodies, and must be justified in a short comment.

---

## 6. Context, Concurrency & Zero Orphan Goroutines

- **`context.Context` first**: Every I/O method takes `ctx context.Context` as its first parameter. Never store a `context.Context` in a struct.
- **Structured concurrency**: Every goroutine must have a clear owner and a bounded lifetime tied to a cancellable `ctx` or `errgroup.Group` / `sync.WaitGroup`. Fire-and-forget `go func()` without a shutdown join path is forbidden.
- **Graceful shutdown**: `cmd/odea-server` listens for `SIGINT`/`SIGTERM`, cancels the root context, drains HTTP servers with a bounded timeout, stops background workers (wakeup scheduler, ephemeral sweeper, `EventBus` subscribers), and closes pools in reverse dependency order.
- **Mandatory race & leak gates**:
  - All unit and integration tests run in CI with `go test -race ./...` (do not run test suites locally; see [development-workflow](development-workflow.md)).
  - Packages that spawn goroutines include `goleak.VerifyTestMain(m)` (`go.uber.org/goleak`) so any leaked goroutine fails CI immediately.

---

## 7. Observability (`log/slog` + `/metrics`)

- **Structured logging**: Use stdlib `log/slog` with JSON output in production and text output in local dev. Attach `request_id`, `actor_kind`, `actor_id`, and `thread_id` (when applicable) as structured attributes — never interpolate untrusted input into the log message string.
- **Secret redaction**: Never log tokens, hashes of short codes, bearer headers, passkey assertions, or `secret_plaintexts` content. Wrap sensitive strings in a redacted type (`RedactedString`) whose `LogValue()` returns `"[REDACTED]"`.
- **Metrics (`/metrics`)**: Expose Prometheus-compatible metrics on an internal bind address (or operator-protected endpoint):
  - HTTP request rate, latency histograms, and status classes by route pattern (never raw path with IDs, to avoid cardinality explosion).
  - `pgxpool` connection stats (`acquired`, `idle`, `wait_duration`).
  - `EventBus` publish/receive counts and subscriber lag.
  - Background worker ticks (wakeup fires, handoff timeouts, ephemeral sweeps).
- **Health endpoints**:
  - `GET /healthz`: liveness (process up).
  - `GET /readyz`: readiness (PostgreSQL ping + `EventBus`/`EphemeralStore` reachable).

---

## 8. Test Pyramid & Contract Verification

| Layer | Tools | Speed | Scope |
|---|---|---|---|
| **1. Domain unit tests** | `testing`, injected `Clock` | < 100 ms | Pure state machines, pre-flight rules, validation, pagination, crypto envelopes |
| **2. Adapter & SQL tests** | `server/internal/testpg` (PostgreSQL 17 template database cloning) | 2–10 s | Real migrations, repository queries, FK/CHECK/unique constraints, `LISTEN/NOTIFY`, `UNLOGGED` TTL, S3 round-trips |
| **3. HTTP integration tests** | `httptest.NewServer` + `server/internal/testpg` | 2–10 s | Full middleware chain, auth, `409` pre-flight contracts, SSE delivery, `-race` + `goleak` |
| **4. Black-box conformance harness** | Contract test suite (shared against reference server & Go server) | 10–30 s | Wire-level parity against OpenAPI spec: status codes, JSON shapes, error codes, edge cases |

### Testing rules
- **No mocks of SQL**: Test `adapters/postgres` against PostgreSQL 17 through `server/internal/testpg`, which clones a template database for isolated test data.
- **Deterministic time**: Never call `time.Sleep` in tests to synchronize goroutines or wait for expirations; inject `ports.Clock` and synchronize via channels or polling helpers with bounded timeouts.
- **In-memory fakes for fast `app/` tests**: `app/` unit tests may use lightweight in-memory fakes for `EventBus`, `EphemeralStore`, and `ObjectStore`, while integration tests verify the real adapters.

---

## 9. Definition of Done for Any Server Change

Before opening a review or merging a batch:
1. `go vet ./...` passes with zero warnings.
2. `go test -race ./...` passes (including `goleak` checks).
3. `golangci-lint` passes on the diff.
4. The Go architecture gate (`server/internal/architecture_test.go`) passes: `cd server && go test -count=1 ./internal`.
5. `python3 tools/leak_gate.py check` passes.
6. Any new HTTP route or payload change is reflected in `server/api/` OpenAPI specs and covered by the conformance harness.
