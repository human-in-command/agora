# Changelog

All notable changes to **Agora** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Before `1.0.0`, breaking CLI/API changes are applied atomically without compatibility aliases (see [ADR 0001](docs/adr/0001-pre-1-0-no-compat-aliases.md)) and listed under `Breaking` below.

## [Unreleased]

### Added

- **Machines screen "To decide" banner (GH #3)**: at the top of the Machines screen, what awaits a decision on the user's own machines — projects to approve or ignore, tools, accounts and roots to confirm or exclude — each with its one-click gesture on the line, five lines then "See the N others"; pending enrollment codes (platform administrator) unfold their full card in place ("Examine"). Each machine card carries an "N to decide" badge that brings the banner back into view. `GET /api/v3/machines` gains `mine` (the caller owns the machine) and, on other people's machines seen by the platform administrator, `owner` (their login); those never enter the banner, since inventory choices are accepted from the owner only. Gestures stay enabled when the connector no longer answers (the choice is recorded and enforced server-side at once) and are disabled, with a stated reason, only without a connector.

- **Work / Personal project tags and context filter**: Migration `000020_project_context_tags.sql` adds `repositories.context_tags` (`work`, `personal`, both, or none; explicit assignment only, never derived from disk paths). Project DTOs (`GET /api/v3/projects`, `/api/v3/projects/{id}`, `/api/v3/ui/projects`) and For You project alerts return `context_tags`; new operator-only `PUT /api/v3/ui/projects/{id}/context-tags` validates, deduplicates and sorts (`422` on unknown tags). The web UI gains `Pro` / `Perso` (`Work` / `Personal`) pills on project cards and two header switches persisted in `localStorage` (`agora.context_filter`, both on by default, never both off) that filter the Projects and For You views (`web/js/context-filter-pure.js`).

- **Cloisonned `/admin` platform console**: New `GET /api/v3/admin/overview` endpoint, strictly sealed to the platform administrator (`403 not_platform_admin` for any other authenticated user), returning a read-only platform overview (`system` build and health counters, `users`, `organizations`, `machines` fleet summaries — zero private thread, message, or credential data). New `/admin` web screen (`web/js/admin-console.js` + `web/js/admin-console-pure.js`) with System Health, Users & Organizations, Machines & Enrollments, and Telemetry & Feedback sections, an admin/standard-user view mode toggle persisted in `localStorage` (`agora.admin_view_mode`), an Admin tab visible only to the platform administrator, and a subtle Options-menu re-entry while in standard-user view.

### Fixed

- **Machines screen keeps what the user is doing across its refresh (GH #3)**: the view is no longer rebuilt when the answer of `/api/v3/machines` (and of the administration and enrollment reads) is unchanged (for at most 5 minutes, so relative times stay fresh); a beat waits at most 60 s while a list filter is being typed in (3 beats of 20 s, 1 beat of 120 s with the event stream); otherwise the rebuild restores, by stable key, field values and caret, open folds, opened confirmation boxes and the keyboard focus (`web/js/machines-view-pure.js`). A list filter is marked `data-poll-free`: `busy()` (state.js) no longer lets its text or focus stop the view's beat without limit; the other fields (an enrollment's name or refusal reason) still do.
- **Enrollment "denied" tag readable in dark Editorial**: a warning tag on the translucent Editorial tag ground kept the dark `--on-accent` text (1.02:1); it now takes `--warn`.

- **Machines screen text keeps WCAG contrast (GH #3)**: excluded, missing and unticked inventory lines no longer lower text with `opacity` (which fell to 3.0–4.35:1 with `--muted` × 0.6 in every palette); they use `--muted` at full opacity with a non-colour cue (weight, italics, dashed box). The "Exclude" action of a confirmed line is now always visible as a quiet text button instead of appearing on hover only. `tests/front/theme.test.mjs` gains a static check: no `opacity` below 1 on text under `#view-postes`, `.inv-` or `.dp-` (disabled controls and text-less decorations excepted).

### Changed

- **Machines screen in progressive disclosure (GH #3)**: the flat card with three always-visible columns, each scrolling on its own, is replaced by one compact line per machine (system, connector state and version, "N to decide", counts of tools, projects and sessions) that unfolds into four tabs: **Sessions** (states, the bar per project with a one-line legend, sessions grouped per project), **Projects** (to approve — with the same box, ZDR and Ignore as the Projects screen —, active, others, ignored), **Tools** (tools then accounts, those to confirm first) and **Settings** (roots and "Trust new projects", technical capabilities, team, administration). A filter (accents and case ignored) stands above any list of 8 items or more. With more than three active machines, only those with something to decide unfold by default; the user's choices (unfolded, tab, filter) are kept for the browser session. The tabs follow the ARIA tablist pattern (arrows, Home, End).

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
