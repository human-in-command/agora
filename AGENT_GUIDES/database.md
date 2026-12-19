# Database: PostgreSQL Access and Migrations

How the server reads and writes PostgreSQL, and how the schema evolves.

## Data Access (`pgx/v5`)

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

## Migrations

- **Schema change** → a new numbered migration (`00000N_<slug>.sql`): additive, idempotent, one transaction (no `CREATE INDEX CONCURRENTLY`), plus an upgrade test on a populated database. See [architecture §2.7](../docs/reference/architecture.md).
- **Never edit a released migration**: not its content, not its name. A mistake is fixed by the next one.
- **Never guess old values**: when a new column or a new code cannot be derived from the stored data, old rows keep what they have.
