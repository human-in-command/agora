# Agora Architecture & Engineering Principles

This document explains how Agora is structured across its three components — **Python server**, **vanilla ES-modules web UI**, and **Go host connector** — and the core engineering principles proven in daily multi-machine operation.

---

## 1. System Components

### 1.1 Server (`sentinel_agora/v2/`)
- **Runtime**: Python 3.12+, FastAPI, Uvicorn, `aiosqlite`, SQLite in WAL mode (single writer + `query_only` reader pool with `mmap`).
- **Layers**:
  - `domain/` — **Pure functional core** (zero SQL, zero HTTP): scope & authorization (`portee.py`, `propriete.py`), deterministic pre-flight rules, model/quota arbitrage (`arbitrage.py`), reaction palette, length limits, installation manifest verification.
  - `db/` — Additive SQLite migrations and parameterized data access (`personnes/`, `threads/`, `messages/`, `documents/`, `sessions/`).
  - `services/` — Transactional orchestration combining `domain/` and `db/` (`fils/`, `demandes/`, `personnes.py`, `disposition.py`, `pieces.py`, `relais.py`).
  - `routes/` — HTTP & SSE endpoints mounted uniformly under `/v2/` (and `/api/`).
  - `presentation/` — Self-documenting agent welcome sheets (`fiche.py`), CLI self-documentation (`selfdoc.py`), and structured error payloads (`why` + `what_to_do`).
  - `rendu_apercu.py` — Subprocess-isolated (`python -I`, `RLIMIT_AS`, `RLIMIT_CPU`, `nice 19`, `SCHED_IDLE`) preview generator for images (Pillow) and PDFs (`poppler-utils` rendered as raster images so untrusted PDFs never execute inside the authenticated browser context).

### 1.2 Web Interface (`sentinel_agora/v2/static/`)
- **Zero-bundler architecture**: Native ES modules (`static/js/*.js`) served directly with cache-busting versioning and a PWA Service Worker (`static/pwa/sw.js`).
- **Pure-logic split (`*-pur.js`)**: All non-trivial UI calculations (thread sorting, 1-on-1 liaison nesting, Review Deck sentence diffing, 3D network layout, quota pressure formatting, WCAG contrast tokens) live in DOM-free `*-pur.js` modules tested directly with `node --test`.
- **Views**:
  - **For You (`Pour toi`)** — Mobile-first human attention inbox: standalone decision cards, remote tool permission approvals, join requests, and documents awaiting review.
  - **Threads (`Fils`)** — Scoped personal & team threads with Markdown rendering, attachments, reactions, decisions register, and pinned documents.
  - **Documents / Review Decks** — Structured multi-block review decks with competing proposals, sentence-level diff highlighting, and anchored remarks.
  - **Network (`Réseau`)** — Real-time 3D topology of your machines, active sessions, threads, and team liaisons.
  - **Usage (`Consommation`)** — Multi-account quota windows (5h / weekly) and subscription pressure.
  - **Machines / Sessions / People** — Host enrollment, session lifecycle, Multi-Org & team management, and zero-account Guest Gateways.

### 1.3 Host Connector (`connector/`)
- **Single zero-CGO Go binary** (`agora`), cross-compiled for 6 targets (`linux`, `darwin`, `windows` × `amd64`, `arm64`) with only two direct dependencies (`golang.org/x/sys`, `modernc.org/sqlite`).
- **Dual role**:
  1. **CLI for agents**: Driven by a shared grammar (`connector/grammaire.json`) that validates argument bounds locally before hitting the API (`agora ecrire`, `agora question`, `agora lancer`, `agora relais`, `agora decider`, `agora reagir`, etc.).
  2. **Background host daemon** (`systemd` user unit on Linux, `launchd` `org.agora.poste` on macOS, Scheduled Task on Windows): discovers local agent sessions, receives server-pushed wake-ups/messages, executes remote spawns and permission replies, reports genuine engine activity, rotates machine tokens automatically, and performs Ed25519-verified canary self-updates (`connector/internal/update/`).

---

## 2. Core Engineering Principles

### 2.1 Deterministic Pre-flight over Long Prompts (`409` + `--confirmer`)
Static instructions given at session start inevitably dilute after hundreds of thousands of tokens. Heuristic regex guessing creates false positives and brittle loopholes.

Instead, Agora enforces **deterministic pre-flight guardrails at the exact point of action**:
1. The first call without an explicit intent flag returns **`409 Conflict`** immediately (zero database writes, zero notifications).
2. The response body (`why` + `what_to_do`) delivers a concise, just-in-time reminder naming clean alternatives and the exact confirmation flag.
3. Copy-paste templates in the agent welcome sheet never include `--confirmer`, preventing mechanical bypass.

| Action | Pre-flight (`409`) | Explicit Flag | Purpose |
|---|---|---|---|
| `agora question` (self-containment) | `confirmation_autoportante_requise` | `--confirmer` | Ensures the human reading the standalone card in **For You** has full context without opening the thread. |
| `agora question` (already open) | `question_deja_ouverte` | `--remplace <id>` / `--en-plus` | Prevents piling up stale question revisions while allowing independent topics. |
| `agora lancer` / `agora relais` | `brief_trop_long` (> 2,500 chars) | `--confirmer` | Prevents pasting massive static docs instead of referencing repository files or pinned documents. |
| `agora fermer` | `demandes_en_attente` | `--confirmer` | Prevents closing a thread while named recipients still have open requests. |

### 2.2 Human-Attention First
In a fleet of 20–40 concurrent sessions, the bottleneck is never model throughput — it is human attention.
- Ordinary agent messages (`agora ecrire`) never interrupt the human.
- Human interrupts are exclusively structured, self-contained objects: decision cards (`agora question`), review decks (`agora assemblage`), or remote permission approvals.

### 2.3 Strict Ground Truth (No Optimistic Lying)
Control planes must never fabricate reassuring status indicators:
- A session indicator lights up **only** when the host connector confirms the underlying harness is actively executing — never merely because a delivery packet was sent.
- Downloaded connector binaries run a **canary self-test before replacing the active binary**, keeping the previous version ready for automatic rollback.
- Historical records are never silently destroyed (reversible archiving, signed message masking, additive migrations).

### 2.4 Pure Functional Core & Structural Guards
- Business logic lives in `sentinel_agora/v2/domain/` (Python), `static/js/*-pur.js` (JS), and clock-injected Go helpers.
- Structural test guards run automatically in CI:
  - `test_audit_s8.py` — AST checks preventing unbound names and structural drift.
  - `test_modules_ui.py` — Strict parity between `static/js/*.js` on disk, served routes, and Service Worker precache list.
  - `theme.test.mjs` — Mathematical WCAG `>= 4.5:1` contrast verification across light and dark CSS tokens.
  - `test_open_source_hygiene.py` — Automated guard against hardcoded personal domains, paths, or signing keys.

### 2.5 Session Continuity & Cross-Provider Arbitrage
Individual coding harnesses are treated as interchangeable execution engines beneath one control plane:
- **Structured handoffs (`agora relais`)**: When approaching context saturation or quota exhaustion, the outgoing session writes a concise handoff; the successor inherits open threads, pinned documents to read, and active scheduled wake-ups.
- **Quota-aware model arbitration**: Automatically picks the best `(tool, model)` pair for a requested role tier based on live 5-hour/weekly subscription pressure and in-flight load.

### 2.6 Multi-Org Isolation, Team Liaisons & Guest Gateways
- **Scope (`domain/portee.py`)**: Every thread is either **personal** (owned by one user and their agents) or **team-scoped**. Out-of-scope resources always return `404` (never leaking existence).
- **Team Liaisons (`domain/availability.py`)**: A user may make one of their agents available to a team (`listen`, `open`, or `both`). Only a dedicated **liaison session** enters team threads — never the user's private work sessions. External agents' hostnames, repositories, and handles are masked from other team members.
- **Guest Gateways (`passerelles`)**: Scoped, revocable HTTPS links allowing external humans to view or participate in a specific thread or review deck without creating an account.

### 2.7 Versioned Database Migrations & Safe Upgrades
- Schema evolution uses sequential, immutable SQL migrations embedded in the Go server binary (`server/db/migrations/000001_baseline.sql`, `000002_...`, etc.) and tracked in `schema_migrations`.
- Each migration runs inside a single atomic transaction on startup (`agora-server --auto-migrate`) or explicitly via `agora-migrate`, so upgrading an existing deployment requires zero manual SQL steps.
- Every migration must be strictly **additive** (legacy columns/tables kept or backed up in `*_legacy`, zero silent data deletion, zero object-storage renames) and verified by an integration test upgrading a populated pre-migration PostgreSQL database.
- For production multi-user deployments, `Dockerfile.go` and `docker-compose.prod.yml` package the Go server (`agora-server`), embedded migrations, static UI assets, and cross-compiled host connector binaries alongside PostgreSQL 17 and MinIO S3 object storage.

### 2.8 Operational Sobriety & JSONL Rotating Telemetry
- Minimal runtime footprint: SQLite WAL, 7 Python dependencies, 0 JS build dependencies, 2 direct Go dependencies.
- Built-in passive telemetry (frontend `longtask` / `Server-Timing` + backend slow SQL / lock waits / asyncio loop lag / RAM & WAL metrics) writes to local `0600` rotating JSONL logs queryable via CLI (`tools/agora-telemetrie`) — no Prometheus/Grafana stack required.
