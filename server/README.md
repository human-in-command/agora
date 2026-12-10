# Agora Go Server (`agora-server`)

Standalone Go implementation of the Agora `/api/v3/` server, organized around hexagonal ports and adapters (`domain`, `ports`, `app`, `adapters`).

## Architecture Overview

### Deployment Profiles

| Component | Solo Profile (`--profile=solo`) | Cluster Profile (`--profile=cluster`) |
| :--- | :--- | :--- |
| **Durable State** | PostgreSQL 17 | PostgreSQL 17 |
| **Real-Time Event Bus** | PostgreSQL `LISTEN` / `NOTIFY` | Valkey 8 Pub/Sub (`PUBLISH` / `SUBSCRIBE`) |
| **Ephemeral State** (presence, rate limits, locks) | PostgreSQL `UNLOGGED` tables | Valkey 8 TTL keys |
| **Object Storage** (attachments) | S3 / MinIO (or in-memory fallback for dev) | S3 / MinIO |
| **Topology** | Single instance (`--mode=all`) | N stateless API nodes (`--mode=api`) + worker node(s) (`--mode=worker`) behind a reverse proxy |

### Execution Modes (`--mode` / `AGORA_MODE`)

- `all` (default): runs both the HTTP `/api/v3/` server and the background worker loop.
- `api`: serves HTTP `/api/v3/` traffic, SSE streams, and connector long-polls only.
- `worker`: runs background worker loops only (no HTTP listener).

### Database Migrations

SQL migrations under `server/db/migrations/` are embedded into the compiled `agora-server` binary. Passing `--auto-migrate` (or `AGORA_AUTO_MIGRATE=1`) applies any pending migrations on startup and records them in `schema_migrations`. In a multi-node cluster deployment, enable `--auto-migrate` on a single bootstrap node (or run a dedicated migration step) before starting peer API and worker nodes.

### Health & Observability Endpoints

- `GET /healthz`: liveness probe (process is up).
- `GET /readyz`: readiness probe (verifies PostgreSQL connectivity).
- `GET /api/v3/health`: API version and server timestamp.
- `GET /metrics`: Prometheus text format metrics (HTTP requests, latencies, DB pool stats).

---

## Configuration

All settings can be supplied via environment variables; core runtime options also accept CLI flags (flags override environment variables).

| Environment Variable | CLI Flag | Default | Description |
| :--- | :--- | :--- | :--- |
| `AGORA_DATABASE_URL` | `--database-url` | *(empty)* | PostgreSQL connection URL (required for full API; omitting starts health-only router). |
| `AGORA_PROFILE` | `--profile` | `solo` | Deployment profile: `solo` or `cluster`. |
| `AGORA_MODE` | `--mode` | `all` | Execution mode: `all`, `api`, or `worker`. |
| `AGORA_LISTEN_ADDR` (alias `AGORA_LISTEN`) | `--listen` | `127.0.0.1:8080` | TCP address for the HTTP listener (`0.0.0.0:8080` in Docker). |
| `AGORA_VALKEY_ADDR` | `--valkey-addr` | *(empty)* | Comma-separated Valkey `host:port` addresses (required when `AGORA_PROFILE=cluster`). |
| `AGORA_AUTO_MIGRATE` | `--auto-migrate` | `false` | Apply embedded PostgreSQL migrations automatically on startup (`1`/`true`). |
| `AGORA_SHUTDOWN_TIMEOUT` | `--shutdown-timeout` | `10s` | Graceful HTTP shutdown timeout on `SIGINT`/`SIGTERM`. |
| `AGORA_S3_ENDPOINT` | — | *(empty)* | S3 / MinIO endpoint (`host:port`). Falls back to in-memory storage if unset. |
| `AGORA_S3_ACCESS_KEY` | — | *(empty)* | S3 / MinIO access key. |
| `AGORA_S3_SECRET_KEY` | — | *(empty)* | S3 / MinIO secret key. |
| `AGORA_S3_BUCKET` | — | `agora-attachments` | Target bucket name (created automatically if missing). |
| `AGORA_S3_REGION` | — | *(empty)* | Optional S3 region. |
| `AGORA_S3_USE_SSL` | — | `false` | Enable TLS for S3 connections (`1`/`true`). |
| `AGORA_SECRET_KEY` | — | *(ephemeral)* | 32-byte hex-encoded AEAD key for encrypting stored secrets. Generate with `openssl rand -hex 32`. |
| `AGORA_SECRET_KEY_ID` | — | `v1` | Key identifier for key rotation tracking. |
| `AGORA_STATIC_DIR` | — | *(empty)* | Optional directory containing prebuilt frontend static assets when serving the web UI alongside `/api/v3/`. |
| `AGORA_MODELS_DIR` | `--models-dir` | *(empty)* | Optional directory of the instance's own model files, read at startup over the shipped ones ([docs/models.md](../docs/models.md)). |

---

## Development Commands

### Build Binaries

From `server/`:

```bash
go build -o bin/agora-server ./cmd/agora-server
go build -o bin/agora-loadtest ./cmd/agora-loadtest
go build -o bin/agora-migrate ./cmd/agora-migrate
```

### Unit, Race & Vet Checks

From `server/`:

```bash
go vet ./...
go test -count=1 -race ./...
```

### Black-Box Contract Test Suites

Both runners spin up ephemeral Docker dependencies, compile `agora-server`, bootstrap an operator and machine, run the full `/api/v3/` contract suite (`TestB1`..`TestB4`), and tear everything down on exit.

From the repository root:

```bash
# Solo profile (PostgreSQL 17 + MinIO)
./tests/contract/run-against-go.sh

# Cluster profile (PostgreSQL 17 + Valkey 8 + MinIO)
./tests/contract/run-against-go-cluster.sh
```

---

## Load Testing (`agora-loadtest`)

`agora-loadtest` is a standalone stdlib-only Go benchmark CLI that bootstraps/logs in as an operator, enrolls machines, declares sessions, opens threads, maintains active `/api/v3/connector/actions` long-polls per machine, and posts concurrent messages while measuring throughput, error rate, and p50/p95/p99 latencies. It exits with a non-zero status code if any request fails (`error_rate > 0`).

```bash
cd server
go run ./cmd/agora-loadtest \
  --base-url=http://127.0.0.1:8080 \
  --machines=20 \
  --sessions-per-machine=5 \
  --messages=500 \
  --concurrency=20 \
  --poll-wait=5 \
  --format=text
```

Pass `--format=json` to emit a machine-readable JSON report for CI or regression tracking.

---

## Offline SQLite → PostgreSQL Migration (`agora-migrate`)

`agora-migrate` migrates a legacy Agora SQLite database into PostgreSQL 17 offline. It opens the SQLite database strictly read-only (`mode=ro`), applies the embedded PostgreSQL baseline migrations (`--auto-migrate=true` by default), copies all durable tables in topological order with type and domain-value conversions (booleans, UTC timestamps, JSONB, AEAD-encrypted secrets, and `sessions` → `session_metrics` splitting), validates all foreign keys, recalibrates every PostgreSQL identity sequence, and runs a table-by-table `COUNT(*)` and `MAX(id)` integrity check.

```bash
cd server
go run ./cmd/agora-migrate \
  --sqlite /path/to/agora-copy.db \
  --postgres "$AGORA_DATABASE_URL" \
  --format text
```

### Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--sqlite` | *(required)* | Path to the source SQLite database (opened strictly read-only). |
| `--postgres` | `$AGORA_DATABASE_URL` | Target PostgreSQL connection URL. |
| `--auto-migrate` | `true` | Apply embedded PostgreSQL schema migrations before copying data. |
| `--truncate` | `false` | Truncate target PostgreSQL tables before copying (refuses non-empty targets when `false`). |
| `--verify-only` | `false` | Run table-by-table `COUNT(*)` and `MAX(id)` integrity verification without writing. |
| `--format` | `text` | Output format: `text` or `json`. |
| `--attachments-dir` | *(empty)* | Optional legacy attachments directory to upload to S3/MinIO when `AGORA_S3_ENDPOINT` is configured. |

To verify an existing migration without modifying PostgreSQL:

```bash
go run ./cmd/agora-migrate --sqlite /path/to/agora-copy.db --postgres "$AGORA_DATABASE_URL" --verify-only --format json
```

Exits with a non-zero status code if any table reports a row-count or `MAX(id)` mismatch.

---

## Docker & Compose Deployment

### Build the Container Image

From the repository root:

```bash
docker build -f server/Dockerfile -t agora-server:local .
```

The image uses a two-stage build (`golang:1.27-alpine` static `CGO_ENABLED=0` binary copied into a minimal non-root `alpine:3.21` runtime exposing `:8080` with a `/healthz` healthcheck).

### Solo Stack (PostgreSQL 17 + MinIO + 1x `agora-server`)

```bash
docker compose -f server/deploy/docker-compose.solo.yml config -q
docker compose -f server/deploy/docker-compose.solo.yml up -d --build
```

The API is exposed on `http://127.0.0.1:8080` (override with `AGORA_HTTP_PORT`).

### Cluster Stack (PostgreSQL 17 + Valkey 8 + MinIO + 2x API + 1x Worker + Nginx)

```bash
docker compose -f server/deploy/docker-compose.cluster.yml config -q
docker compose -f server/deploy/docker-compose.cluster.yml up -d --build
```

Nginx load-balances traffic across `agora-api-1` and `agora-api-2` on `http://127.0.0.1:8080` with buffering disabled and extended read timeouts for SSE and connector long-polling.
