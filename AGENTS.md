# AGENTS.md — Contributor Guide for AI Coding Agents

This file defines repository layout, verification commands, and non-negotiable engineering rules for AI coding agents working on **Agora**. For system design, see [docs/architecture.md](docs/architecture.md); for human contributor setup and PR workflow, see [CONTRIBUTING.md](CONTRIBUTING.md).

## Repository Layout

- `server/` — Go 1.27 HTTP + SSE API server (`/api/v3/*`), pure domain core (`internal/domain/`), ports (`internal/ports/`), transactional app layer (`internal/app/`), adapters (`internal/adapters/{httpapi,postgres,s3,valkey}/`), and embedded SQL migrations (`db/migrations/`).
- `connector/` — Go 1.27 zero-CGO CLI and host daemon (`agora`), cross-compiled for `linux`, `darwin`, and `windows` (`amd64`/`arm64`). Agent harness adapters live in `connector/internal/tools/`.
- `shared/` — Go shared package (`agora/shared`) and `capabilities.yaml` shared between `server/` and `connector/` via the root `go.work` workspace.
- `web/` — Zero-bundler vanilla ES modules (`web/js/`), CSS design tokens (`web/agora.css`), and PWA Service Worker (`web/pwa/sw.js`).
- `docs/` — Architecture ([docs/architecture.md](docs/architecture.md)), ADRs ([docs/adr/](docs/adr/)), engineering principles ([docs/agora-engineering.md](docs/agora-engineering.md)), theme guide ([docs/themes.md](docs/themes.md)), and screenshots.
- `site/` — Static showcase website (GitHub Pages).
- `tools/` — Repository tooling, including `leak_gate.py` (pre-push and CI hygiene gate) and `agora-publier` (signed connector release publisher).
- `tests/` — Frontend pure-logic & WCAG contrast tests (`tests/front/`) and contract tests (`tests/contract/`).

## Build, Vet & Test Commands

Run the commands matching the areas you touched before committing:

```bash
# Fast Go server unit tests (no Docker / PostgreSQL required)
cd server && go vet ./... && go test -short -count=1 ./...

# Full Go server test suite (requires PostgreSQL 17)
cd server && go test -count=1 ./...

# Go connector vet (host + cross-OS targets) and tests
cd connector && go vet ./... && go test -count=1 ./...
cd connector && GOOS=darwin GOARCH=arm64 go vet ./... && GOOS=windows GOARCH=amd64 go vet ./...

# Frontend pure-logic, i18n, and WCAG contrast tests (Node 20+, zero npm install)
node --test tests/front/*.test.mjs

# Repository leak & hygiene gate (secrets, personal data, host-specific paths)
python3 tools/leak_gate.py check
```

## Non-Negotiable Rules

1. **English-only public code and docs**: Write all new identifiers, comments, docstrings, error slugs, and documentation in English (French is limited to `*.fr.md` docs and UI i18n catalogs) — keeps the codebase accessible to every contributor.
2. **Pre-1.0, no compatibility aliases**: Never add CLI or API compatibility aliases when renaming or removing an interface; update all callers, docs, and tests atomically and record breaking changes in [CHANGELOG.md](CHANGELOG.md) — avoids permanent legacy drag before 1.0 (see [docs/adr/0001-pre-1-0-no-compat-aliases.md](docs/adr/0001-pre-1-0-no-compat-aliases.md)).
3. **Pure domain and pure UI logic**: Put server business rules in `server/internal/domain/` (zero SQL, zero HTTP) and non-trivial UI calculations in DOM-free `web/js/*-pure.js` modules tested with `node --test` — keeps core logic deterministic and testable in milliseconds.
4. **Deterministic `409` pre-flight guardrails**: Protect human attention and high-impact orchestration actions with deterministic `409 Conflict` pre-flight checks (`why` + `what_to_do` + explicit confirmation flag) instead of prompt reminders or regex heuristics — prompts dilute over long sessions while server guardrails never do.
5. **Strict ground truth**: Never fabricate optimistic UI states; mark a session active only when the host connector confirms real engine execution, and never silently destroy historical records — control planes must remain trustworthy.
6. **Zero-bundler `web/` discipline**: Do not introduce bundlers, `node_modules`, or build steps for `web/`. Register every new ES module in `web/pwa/sw.js` and keep all colors in CSS tokens passing `tests/front/theme.test.mjs` (`>= 4.5:1` WCAG contrast in light and dark) — keeps deployment sober and accessible.
7. **Immutable, additive database migrations**: Never edit a released migration under `server/db/migrations/`. Add a new numbered SQL file (`00000N_<slug>.sql`) that is additive, idempotent, and safe inside one transaction (no `CREATE INDEX CONCURRENTLY`), paired with a PostgreSQL upgrade test — ensures zero-downtime, data-preserving upgrades.
8. **Zero secrets, personal data, or internal ticket IDs**: Never commit credentials, LAN IPs, personal names, internal hostnames, or private tracker IDs; always pass `python3 tools/leak_gate.py check` — the repository is published directly as open source.
9. **Host-specific rules stay out of Git**: Keep local machine instructions, deployment notes, or operator preferences in `AGENT.local.md` (gitignored) — keeps the public repository portable and free of operator-specific state.

## Change & Review Discipline

- **Read before editing**: Inspect existing domain packages, interfaces (`server/internal/ports/`, `connector/internal/contract/`), and nearby tests before writing code.
- **Keep diffs atomic and minimal**: Address one concern per commit; do not mix unrelated refactors or formatting churn.
- **Cross-OS connector safety**: Keep `connector/` zero-CGO (`CGO_ENABLED=0`) and verify `GOOS=darwin` and `GOOS=windows` with `go vet ./...` whenever touching OS-specific code.
- **Update docs with behavior**: When changing an endpoint, CLI flag, migration, or architectural boundary, update the matching section in `docs/architecture.md`, `CHANGELOG.md`, and relevant guides in the same change.
- **Never bypass gates**: Fix failing tests, `go vet` warnings, WCAG contrast checks, or `leak_gate.py` findings at the root rather than suppressing them.

## Further Reading

- [docs/architecture.md](docs/architecture.md) — System components, package layers, and core engineering principles.
- [docs/adr/](docs/adr/) — Architecture Decision Records (starting with [ADR 0001](docs/adr/0001-pre-1-0-no-compat-aliases.md)).
- [docs/agora-engineering.md](docs/agora-engineering.md) — Field-validated orchestration patterns (French: [docs/agora-engineering.fr.md](docs/agora-engineering.fr.md)).
- [docs/themes.md](docs/themes.md) — CSS design tokens and theme validation (French: [docs/themes.fr.md](docs/themes.fr.md)).
- [CONTRIBUTING.md](CONTRIBUTING.md) — Human contributor setup, agent adapter guide, and PR workflow.
- [SECURITY.md](SECURITY.md) — Security architecture, threat boundaries, and vulnerability reporting.
- [CHANGELOG.md](CHANGELOG.md) — Notable and breaking changes across releases.
