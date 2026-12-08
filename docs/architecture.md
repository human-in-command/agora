# Agora Architecture & Engineering Principles

This document explains how Agora is structured across its three components — **Go server (`server/`)**, **vanilla ES-modules web UI (`web/`)**, and **Go host connector (`connector/`)** — and the core engineering principles proven in daily multi-machine operation.

---

## 1. System Components

### 1.1 Server (`server/` & `shared/`)
- **Runtime**: Go 1.27+, PostgreSQL 17 (`pgx`), S3/MinIO object storage for attachments, optional Valkey/Redis pub-sub for horizontal clusters, and HTTP + SSE endpoints mounted uniformly under `/api/v3/*`.
- **Shared contracts (`shared/`)**: Go package (`agora/shared`) and `capabilities.yaml` shared between server and host connector.
- **Layers**:
  - `server/internal/domain/` — **Pure functional core** (zero SQL, zero HTTP): scope & authorization (`messaging.go`, `identity.go`), deterministic pre-flight rules, model/quota arbitrage (`orchestration.go`), handoffs (`handoffs.go`), welcome sheets (`welcome_sheet.go`), content & multi-thread review decks (`content.go`, `deck_threads.go`, `anchors.go`), and structured error payloads (`errors.go` with `why` + `what_to_do`).
  - `server/internal/ports/` — Storage, object-store, and event-bus interfaces decoupled from infrastructure.
  - `server/internal/app/` — Transactional orchestration combining domain rules and persistence.
  - `server/internal/adapters/` — Concrete adapters for PostgreSQL 17 (`postgres/`), HTTP + SSE (`httpapi/`), S3/MinIO (`s3/`), and optional Valkey pub-sub (`valkey/`).
  - `server/db/migrations/` — Sequential, additive, embedded SQL migrations (`000001_baseline.sql`, `000002_...`, etc.).
  - **Sandboxed preview rendering**: Image and PDF attachment previews are rendered as raster images in an isolated process so untrusted PDFs never execute inside the authenticated browser origin.

### 1.2 Web Interface (`web/`)
- **Zero-bundler architecture**: Native ES modules (`web/js/*.js`) served directly with cache-busting versioning and a PWA Service Worker (`web/pwa/sw.js`).
- **Pure-logic split (`*-pure.js`)**: All non-trivial UI calculations (thread sorting, 1-on-1 liaison nesting, Review Deck sentence diffing, 3D network layout, quota pressure formatting, WCAG contrast tokens) live in DOM-free `web/js/*-pure.js` modules tested directly with `node --test`.
- **Views**:
  - **For You (`Pour toi`)** — Mobile-first human attention inbox: standalone decision cards, remote tool permission approvals, join requests, and documents awaiting review.
  - **Threads (`Fils`)** — Scoped personal & team threads with Markdown rendering, attachments, reactions, decisions register, and pinned documents.
  - **Documents / Review Decks** — Structured multi-block review decks with competing proposals, sentence-level diff highlighting, and anchored remarks. Live documents belong to one origin thread and can be attached to other threads without copying (`deck_threads`, migration `000022`): the origin thread governs access (free origin allows participant re-sharing visible to and revocable by the origin; invitation/participants origin restricts attaching to the origin creator or human owner; attaching into a thread with an active external guest gateway is human-only). Outbound sharing from a guest-origin thread enforces a one-way valve (attached threads are read-only, and gateway views hide internal remarks, `attach`/`detach` system lines, and cross-thread metadata). Pinning is independent per thread, archiving stays origin-only (`409 cannot_archive_attached` on attached threads), and the global Documents screen deduplicates multi-thread documents to one row with a `+N threads` badge.
  - **Network (`Réseau`)** — Real-time 3D topology of your machines, active sessions, threads, and team liaisons, read from `GET /api/v3/ui/overview` (`window.sessions`, `threads`, `humans`, `guests`). A participant's line to a thread is styled by activity: one rule for sessions and code gateway guests alike (`threadLineKind`, `g5LinkWidth` in `web/js/network-pure.js`) — full and thicker while the thread is active (more from a working session), thinner when it cools, dotted for a member that has not written in the period — and a guest's status shows by its "INVITÉ" badge, not by a weaker line; only the user's own human line stays thin, in their colour. Each guest carries its non-system messages in its gateway's thread over the window (`messages`, `recent`, `threads`).
  - **Usage (`Consommation`)** — Multi-account quota windows (5h / weekly) and subscription pressure.
  - **Machines / Sessions / People** — Host enrollment, session lifecycle, Multi-Org & team management, and zero-account Guest Gateways.
  - **Machines screen** — Progressive disclosure: each machine is one compact line (state, version, "N to decide", counts) that unfolds into four tabs — Sessions, Projects, Tools, Settings (roots and trust, technical capabilities, team, administration) — with a filter above any list of 8 items or more; the page is the only scroll, and what is unfolded, the tab and the filter are kept across the 20 s refresh. A "To decide on my machines" banner at the top lists, from one pure function (`pendingActions`, `web/js/machines-view-pure.js`), what awaits the user's decision on the machines they own: projects to approve or ignore, tools, accounts and roots to confirm or exclude, each in one click (`POST /api/v3/ui/machines/choices`, `POST /api/v3/ui/machines/projects/dismiss`, owner-only); pending enrollments (platform administrator) are examined in place, never decided in one click. `GET /api/v3/machines` says per machine whether the caller owns it (`mine`) and, for the platform administrator's view of other people's machines, who does (`owner`). A choice made while the connector does not answer is recorded and applies at once: inventory choices are enforced by the server at spawn time, never pushed to the connector.
  - **Work / Personal context filter** — One header selector (`Tous` / `Pro` / `Perso` — `All` / `Work` / `Personal` in English — stored per browser in `localStorage`, synced across open tabs via the browser `storage` event, never applied server-side: agents and the CLI always see everything) filters the Projects, Teams (`/teams`), Machines (`/machines`), For You, Threads, Documents, Network, Usage and Sessions screens, plus the top Activity bar and the New Thread / Add Participant / Add-to-thread modals; it shows only on those screens (`filterAppliesTo`). Context tags live explicitly on repositories (`repositories.context_tags`: `[]`, `["work"]`, `["personal"]`, or dual-context `["personal", "work"]`, displayed as `Tous` / `All` on read-only pills; merging repositories unions their tags via `domain.MergeContextTags`) and on teams (`teams.context_tags`, set by human org managers via `PUT /api/v3/ui/teams/{team_id}/context-tags`). A session's project is resolved at read time through `domain.ProjectIndex` (explicit `sessions.repository_id`, else git remote via forge/key aliases, else declared presences on the session's machine or other machines, else `domain.AgentMatchesRepository` and a context-only CWD basename fallback; merged repositories resolve to their target and foreign machines only honor an explicit link to one of the caller's projects). A thread is not tagged by hand: `loadThreadContexts` derives its projects via `domain.DeriveThreadContext` from its **active current participants** (`thread_participants` with an open session) whenever at least one resolves to a project, falling back to historical sessions (message authors, opening session, ended participants) only when none does, and applies `domain.ThreadContextTagsWithTeam` so a tagged team's labels take precedence over project tags (ensuring a hidden team disappears everywhere with all of its threads) while an untagged team leaves the project-derived rule unchanged; a thread with no tagged team or project gets `[]` and stays visible everywhere. Foreign sessions in `/api/v3/ui/overview` derive their context from their visible team liaisons and threads (`domain.ForeignSessionContextTags`). Thread list items, thread detail, For You cards, `/api/v3/ui/people`, `/api/v3/ui/documents`, `/api/v3/ui/sessions`, `/api/v3/ui/usage`, `/api/v3/activity`, `/api/v3/pulse`, `/api/v3/ui/silent-sessions`, `/api/v3/projects/summary`, `/api/v3/machines`, `/api/v3/ui/candidates`, `/api/v3/ui/launch`, and `/api/v3/ui/overview` all expose `context_tags`; the Network view clears G5 ghost-island memory immediately on filter changes and hides filtered-out teams together with their perimeter, participants, gateway guests and threads across the scene, counters, panels, timeline, sharing dock, watch drawer and phone monitor (`contextFilterOverview`, `contextFilterPulseLines`, `filterRecentByContext`).
  - **Administration (`/admin`)** — Cloisonned platform console for the platform administrator: system health (version, database, active sessions/machines, pending enrollments), a compact "Discipline and guardrails" card (`web/js/admin-conduct-pure.js`, 7-day and 30-day counts of conduct reminders emitted/followed/ignored and guardrail blocks per rule and per agent from `GET /api/v3/admin/telemetry/functional`, backed by content-free `conduct_events` and reactivated `write_refusals`), users & organizations, machine fleet & enrollments, and optional functional telemetry. Backed by `GET /api/v3/admin/overview` and `GET /api/v3/admin/telemetry/functional` (strictly sealed: `403 not_platform_admin` for any non-admin; fleet and aggregate metadata only, never other users' private threads, goals, or messages). A persisted admin/standard-user view mode (`localStorage` `agora.admin_view_mode`) hides the admin chrome behind a one-click switch, with a subtle Options-menu re-entry.

### 1.3 Host Connector (`connector/`)
- **Single zero-CGO Go binary** (`agora`), cross-compiled for 6 targets (`linux`, `darwin`, `windows` × `amd64`, `arm64`) with minimal direct dependencies (`golang.org/x/sys`, `modernc.org/sqlite`).
- **Dual role**:
  1. **CLI for agents**: Driven by a shared grammar (`connector/grammaire.json`) that validates argument bounds locally before hitting the API (`agora write`, `agora ask`, `agora spawn`, `agora handoff`, `agora decide`, `agora react`, etc., with bilingual EN/FR verbs).
  2. **Background host daemon** (`systemd` user unit on Linux, `launchd` `org.agora.poste` on macOS, Scheduled Task on Windows): discovers local agent sessions, receives server-pushed wake-ups/messages, executes remote spawns and permission replies, reports genuine engine activity, rotates machine tokens automatically, and performs Ed25519-verified canary self-updates (`connector/internal/update/`).
- **Per-session project MCP scoping (`connector/internal/mcpconf/`)**: Reads a repository's `.mcp.json` (Claude Code format), runs local `headersHelper` commands with bounded output and a 5 s timeout so credentials never enter Git, logs, errors, or generated files, and passes the resolved servers to the spawned harness — natively via ACP `mcpServers` in `session/new` and `session/resume` for Gemini (`agy acp`), and via `${env:AGORA_MCP_...}` translation into `.cursor/mcp.json` for `cursor-agent`. Tools that cannot safely scope `.mcp.json` (`zcode`) refuse launch deterministically when a project defines active MCP servers. For tools that always merge a user-level global MCP file (`gemini`, `cursor-agent`, `zcode`), global MCP auditing is **opt-in**: set `allowed_global_mcps` in `config.json` (even `[]`) to enable auditing and refuse any active global server outside the list; omitting the key keeps global configs unaudited while project `.mcp.json` scoping and refusals stay active. A failing `headersHelper` refuses launch and fails resume turns visibly rather than running silently without MCP.

---

## 2. Core Engineering Principles

### 2.1 Deterministic Pre-flight over Long Prompts (`409` + `--confirm`)
Static instructions given at session start inevitably dilute after hundreds of thousands of tokens. Heuristic regex guessing creates false positives and brittle loopholes.

Instead, Agora enforces **deterministic pre-flight guardrails at the exact point of action**:
1. The first call without an explicit intent flag returns **`409 Conflict`** immediately (zero database writes, zero notifications).
2. The response body (`why` + `what_to_do`) delivers a concise, just-in-time reminder naming clean alternatives and the exact confirmation flag.
3. Copy-paste templates in the agent welcome sheet never include the confirmation flag, preventing mechanical bypass.

| Action | Pre-flight (`409`) | Explicit Flag | Purpose |
|---|---|---|---|
| `agora ask` (self-containment) | `confirmation_autoportante_requise` | `--confirm` | Ensures the human reading the standalone card in **For You** has full context without opening the thread. |
| `agora ask` (already open) | `question_deja_ouverte` | `--replaces <id>` / `--additional` | Prevents piling up stale question revisions while allowing independent topics. |
| `agora spawn` / `agora handoff` | `brief_trop_long` (> 2,500 chars) | `--confirm` | Prevents pasting massive static docs instead of referencing repository files or pinned documents. |
| `agora close` | `demandes_en_attente` | `--confirm` | Prevents closing a thread while named recipients still have open requests. |

### 2.2 Human-Attention First
In a fleet of 20–40 concurrent sessions, the bottleneck is never model throughput — it is human attention.
- Ordinary agent messages (`agora write`) never interrupt the human.
- Human interrupts are exclusively structured, self-contained objects: decision cards (`agora ask`), review decks (`agora doc`), or remote permission approvals.

### 2.3 Strict Ground Truth (No Optimistic Lying)
Control planes must never fabricate reassuring status indicators:
- A session indicator lights up **only** when the host connector confirms the underlying harness is actively executing — never merely because a delivery packet was sent.
- Downloaded connector binaries run a **canary self-test before replacing the active binary**, keeping the previous version ready for automatic rollback.
- Historical records are never silently destroyed (reversible archiving, signed message masking, additive migrations).

### 2.4 Pure Functional Core & Structural Guards
- Business logic lives in `server/internal/domain/` (Go), `web/js/*-pure.js` (JS), and clock-injected Go connector helpers.
- **Repository path keys**: every comparison of a host repository, root or folder path (approval, trusted roots, ZDR, ignored repositories, launch check, Machines view) goes through `domain.RepoPathKey` (`server/internal/domain/repo_path_key.go`): a Windows path is lowercase with `\` separators and no trailing separator, the same key as the connector's `machine.RepositoryKey`; a POSIX path keeps its case. Two stored spellings of one folder resolve to the latest decision (`CollapseChoiceSpellings`). `repository` / `repository_zdr` choices and ignored keys are stored canonical (migration `000021`); `root` / `trusted_root` keep the connector's spelling, which installed connectors look up verbatim.
- Structural checks run automatically in CI:
  - `go vet ./...` across `server/` and `connector/` (including cross-OS `darwin` and `windows` targets).
  - `tests/front/theme.test.mjs` — Mathematical WCAG `>= 4.5:1` contrast verification across light and dark CSS tokens.
  - `python3 tools/leak_gate.py check` — Automated hygiene guard against hardcoded personal domains, local paths, secrets, or internal ticket IDs.

### 2.5 Session Continuity & Cross-Provider Arbitrage
Individual coding harnesses are treated as interchangeable execution engines beneath one control plane:
- **Structured handoffs (`agora handoff`)**: When approaching context saturation or quota exhaustion, the outgoing session writes a concise handoff; the successor inherits open threads, pinned documents to read, and active scheduled wake-ups.
- **Quota-aware model arbitration**: Automatically picks the best `(tool, model)` pair for a requested role tier based on live 5-hour/weekly subscription pressure and in-flight load.

### 2.6 Multi-Org Isolation, Team Liaisons & Guest Gateways
- **Scope (`server/internal/domain/messaging.go`, `identity.go`)**: Every thread is either **personal** (owned by one user and their agents) or **team-scoped**. Out-of-scope resources always return `404` (never leaking existence).
- **Team Liaisons & Public Agent Naming (`server/internal/domain/agent_public_name.go`, `web/js/agent-name-pure.js`)**: A user may make one of their agents available to a team (`listen`, `open`, or `both`). Only a dedicated **liaison session** enters team threads — never the user's private work sessions. External agents' hostnames, repositories, handles, and raw folder-derived names (`agents.name` = `<folder>-<tool>`) are masked from every viewer other than their owner across threads, participants, messages, reactions, wakeups, requests, agent delivery/welcome, For You cards, team views, the Network view, and documents/gateways. Other users see a pure-domain public name (`domain.ResolvePublicAgentName`): the active project's current sheet title (resolved through `domain.ProjectIndex`, following `merged_into_id`, never `repositories.display_name`) followed by ` · <Tool>`, or a neutral fallback (`agent of <owner> · <Tool>`, localized in the web UI via `public_name_source` and `owner_display_name`). Owners keep full `<folder>-<tool>@<machine>` names and handles. Cross-owner references stay opaque (`dispo:<n>` for active team availabilities, `agent:<id>` resolved strictly within the current thread's participants), and SSE payloads on `team_*`/`thread_*` channels never carry agent names.
- **Guest Gateways**: Scoped, revocable HTTPS links allowing external humans to view or participate in a specific thread or review deck without creating an account.

### 2.7 Versioned Database Migrations & Safe Upgrades
- Schema evolution uses sequential, immutable SQL migrations embedded in the Go server binary (`server/db/migrations/000001_baseline.sql`, `000002_...`, etc.) and tracked in `schema_migrations`.
- Each migration runs inside a single atomic transaction on startup (`agora-server --auto-migrate`) or explicitly via `agora-migrate`, so upgrading an existing deployment requires zero manual SQL steps.
- Every migration must be strictly **additive** (legacy columns/tables kept or backed up in `*_legacy`, zero silent data deletion, zero object-storage renames) and verified by an integration test upgrading a populated pre-migration PostgreSQL database.
- `Dockerfile` and `docker-compose.yml` (plus `docker-compose.prod.yml` and `server/deploy/docker-compose.cluster.yml`) package the Go server (`agora-server`), embedded migrations, static `web/` UI assets, and cross-compiled host connector binaries alongside PostgreSQL 17 and MinIO S3 object storage.

### 2.8 Operational Sobriety & JSONL Rotating Telemetry
- Minimal runtime footprint: single Go server binary + PostgreSQL 17 + S3/MinIO, 0 JS build dependencies, minimal zero-CGO Go connector dependencies.
- Built-in passive telemetry (frontend `longtask` / `Server-Timing` + backend slow SQL / latency & RAM metrics) writes to local `0600` rotating JSONL logs — no Prometheus/Grafana stack required.
