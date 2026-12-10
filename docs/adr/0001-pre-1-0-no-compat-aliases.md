# ADR 0001: No Compatibility Aliases Before 1.0

- **Date**: 2026-12-08
- **Status**: Accepted

## Context

Agora is still pre-1.0 (`0.x`) and evolving rapidly across its Go server API (`/api/v3/*`), Go host connector CLI (`agora`), shared capabilities schema, and web interface. Keeping legacy flags, duplicate endpoints, or dual-named fields during pre-1.0 development accumulates dead branches, complicates documentation, and confuses both humans and AI agents.

## Decision

Before `1.0.0`, Agora does **not** add CLI or API compatibility aliases when renaming, reshaping, or removing an interface:

1. **Atomic updates**: Every rename or removal is applied atomically in the same change across the server, connector, web UI, tests, and documentation.
2. **Explicit breaking notice**: Breaking interface changes are flagged with `!` in the PR title (for example `feat!:`) and documented in a `## Breaking` section of the PR description with concise migration guidance; generated release notes highlight them under `Breaking Changes`.
3. **Persisted state uses forward migrations only**: Existing PostgreSQL schemas (`server/db/migrations/`) and persisted configuration files use deterministic forward migrations to upgrade cleanly — never dual-read or dual-write compatibility shims in application code.

**One exception**: a connector's self-update is the only interface that never breaks (manifest address and fields, signature format, trial command), because a machine switched off for months has no other way back.

## Consequences

- **Positive**: The codebase, CLI grammar, API surface, and agent welcome sheets stay small, single-path, and unambiguous.
- **Positive**: Upgrades of deployed databases remain safe because persisted state still migrates forward transactionally.
- **Trade-off**: Pre-1.0 operators upgrading across breaking releases must update server and connector binaries together and follow the migration notes in the GitHub release notes.
