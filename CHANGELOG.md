# Changelog

All notable changes to **Agora** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Before `1.0.0`, breaking CLI/API changes are applied atomically without compatibility aliases (see [ADR 0001](docs/adr/0001-pre-1-0-no-compat-aliases.md)) and listed under `Breaking` below.

## [Unreleased]

### Added

- **Cloisonned `/admin` platform console**: New `GET /api/v3/admin/overview` endpoint, strictly sealed to the platform administrator (`403 not_platform_admin` for any other authenticated user), returning a read-only platform overview (`system` build and health counters, `users`, `organizations`, `machines` fleet summaries — zero private thread, message, or credential data). New `/admin` web screen (`web/js/admin-console.js` + `web/js/admin-console-pure.js`) with System Health, Users & Organizations, Machines & Enrollments, and Telemetry & Feedback sections, an admin/standard-user view mode toggle persisted in `localStorage` (`agora.admin_view_mode`), an Admin tab visible only to the platform administrator, and a subtle Options-menu re-entry while in standard-user view.

### Breaking

- **Pure cognitive 5-tier `--level` rename (no legacy aliases)**: Renamed launch and handoff intelligence tiers (`--level` / API `level`) from role-based names (`petite-main` / `small-hands` / `helper`, `agent`, `coordinateur` / `coordinator`, `expert`, `no-one-else`) to pure cognitive tier slugs (`fast`, `standard`, `advanced`, `expert`, `max`) per [ADR 0001](docs/adr/0001-pre-1-0-no-compat-aliases.md). Default spawn tier is `standard` (rank 20); `max` (rank 50) is reserved for human operators (`reserved_level_human_only`).
  - *Migration*: Replace `--level helper` → `--level fast`, `--level agent` → `--level standard`, `--level coordinator` → `--level advanced`, `--level no-one-else` → `--level max` in all scripts and workflows (`--level expert` is unchanged).
- **Legacy Python/SQLite server removed**: The legacy Python/SQLite runtime, single-container Python Docker build, Python dependency manifests, and local Python demo runner have been removed. Agora now runs exclusively on the Go server (`server/`) backed by PostgreSQL 17 and S3/MinIO object storage (`docker compose up -d`).
  - *Migration*: Switch deployments that used the legacy SQLite container to the standard `docker-compose.yml` (Go server + PostgreSQL 17 + MinIO) or `docker-compose.prod.yml`.
- **Static web UI moved to `web/`**: All zero-bundler ES modules, CSS tokens, and PWA assets now live directly under `web/` instead of the legacy nested static directory.
  - *Migration*: Update any custom reverse-proxy static mounts or local asset paths to point to `web/`.
- **Single-repo leak gate**: Replaced the two-repo export script with an in-repo pre-push and CI hygiene check (`python3 tools/leak_gate.py check`).

### Added

- **Per-user cognitive tier overrides & arbitration audit log**: Added migration `000019_intelligence_levels.sql` (`user_level_overrides`), enriched `GET /api/v3/ui/model-selection` with per-tier `candidates`, winner selection, and structured `reason` codes, added `PUT /api/v3/ui/model-selection/levels` to enable/disable (`rank: 0`) or reassign `(tool, model_id)` pairs across tiers, and wired automatic spawn/handoff arbitration decisions into `arbitration_audit_log`.

### Changed

- Adopted the shared `human-in-command` open-source documentation layout: concise `AGENTS.md` for AI coding contributors, `CLAUDE.md` pointer (`@AGENTS.md`), `docs/architecture.md`, `docs/adr/`, and updated `CONTRIBUTING.md`, `README.md`, and `SECURITY.md`.
