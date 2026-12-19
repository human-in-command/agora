# Server: Layers, HTTP, Errors and Concurrency

Conventions for the Go server (`server/`), applying the [axioms](axioms.md). SQL and migrations are in [database.md](database.md), the response contract in [api-contract.md](api-contract.md), logs and metrics in [observability.md](observability.md), tests in [testing.md](testing.md).

## Layers: Pragmatic Hexagonal and Lightweight CQRS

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

## HTTP Layer (`net/http`, Standard Library)

We use the standard library `net/http` enhanced routing (`METHOD /path/{param}`) with **no web framework** (no Gin, Echo, Fiber, or Chi):

- **Explicit method & path registration**: `mux.Handle("POST /api/v3/threads/{thread_id}/messages", ...)` — let `http.ServeMux` handle 404 and 405 automatically.
- **Thin handlers**: A handler parses/validates path params and JSON body, extracts the authenticated principal from `r.Context()`, calls one `app` command or query, and encodes the response. Zero SQL and zero business rules in handlers.
- **Middleware composition**: Plain `func(http.Handler) http.Handler` chain in a deterministic order: `Recover` -> `RequestID` -> `AccessLog` -> `Metrics` -> `Auth` -> `RateLimit` -> handler.
- **Strict JSON decoding**: Use `http.MaxBytesReader` on every request body, decode with `json.NewDecoder` (check for trailing tokens), and return structured RFC-style error envelopes matching the OpenAPI contract (including `409 Conflict` pre-flight payloads with `code`, `why`, and `what_to_do`).
- **Timeouts**: Always set `ReadHeaderTimeout`, `IdleTimeout`, and per-route write deadlines (exempting long-lived SSE / long-poll endpoints via `http.ResponseController`).

## Error Handling: Each Error Is Handled Once

Every error is handled **exactly once**: either logged/recorded at the boundary OR wrapped and returned to the caller — **never both**.

1. **Domain sentinel errors**: Define typed or sentinel errors in `internal/domain/errors.go` (`ErrNotFound`, `ErrForbidden`, `ErrConflict`, `ErrPreFlightRequired`, `ErrInvalidInput`, `ErrRateLimited`).
2. **Wrapping with context**: At intermediate layers (`app/`, `adapters/postgres`), wrap with `fmt.Errorf("create message in thread %d: %w", threadID, err)` so `errors.Is` / `errors.As` work at the boundary. Never `slog.Error` and return the same error.
3. **Boundary translation**: `adapters/httpapi` maps domain errors to HTTP status codes and logs **once**:
   - `4xx` client/domain errors: `slog.Info` or `slog.Warn` (never `Error`), no stack trace.
   - `5xx` unexpected errors: `slog.Error` with request ID, route, actor, and wrapped cause; return a generic message to the client without leaking internals.
4. **No silent drops**: Ignored errors (`_ = ...`) are forbidden except on best-effort `Close()` of read-only bodies, and must be justified in a short comment.

## Context, Concurrency and Zero Orphan Goroutines

- **`context.Context` first**: Every I/O method takes `ctx context.Context` as its first parameter. Never store a `context.Context` in a struct.
- **Structured concurrency**: Every goroutine must have a clear owner and a bounded lifetime tied to a cancellable `ctx` or `errgroup.Group` / `sync.WaitGroup`. Fire-and-forget `go func()` without a shutdown join path is forbidden.
- **Graceful shutdown**: `cmd/odea-server` listens for `SIGINT`/`SIGTERM`, cancels the root context, drains HTTP servers with a bounded timeout, stops background workers (wakeup scheduler, ephemeral sweeper, `EventBus` subscribers), and closes pools in reverse dependency order.
- **Mandatory race & leak gates**:
  - All unit and integration tests run in CI with `go test -race ./...` (do not run test suites locally; see [development-workflow](development-workflow.md)).
  - Packages that spawn goroutines include `goleak.VerifyTestMain(m)` (`go.uber.org/goleak`) so any leaked goroutine fails CI immediately.

## Definition of Done for Any Server Change

Before opening a review or merging a batch:
1. `go vet ./...` passes with zero warnings.
2. `go test -race ./...` passes (including `goleak` checks).
3. `golangci-lint` passes on the diff.
4. The Go architecture gate (`server/internal/architecture_test.go`) passes: `cd server && go test -count=1 ./internal`.
5. `python3 tools/leak_gate.py check` passes.
6. Any new HTTP route or payload change is reflected in `server/api/` OpenAPI specs and covered by the conformance harness.
