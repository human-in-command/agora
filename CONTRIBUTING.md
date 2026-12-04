# Contributing to Agora

Thank you for your interest in contributing to **Agora**!

## Development Setup

### Prerequisites
- **Python 3.12+**
- **Node.js 20+** (for frontend pure-logic tests — no `npm install` or bundler needed)
- **Go 1.27+** (for the `connector/` host connector)

### Local environment

```bash
python3 -m venv .venv
.venv/bin/pip install -r requirements.txt
```

### Run the synthetic demo workspace locally

```bash
.venv/bin/python tools/agora-demo servir --etat /tmp/agora-demo --port 7950
```

Sign in at `http://127.0.0.1:7950` with user `clara` and code `demo-agora-2026`.

---

## Running the Test Suites

Please run the relevant test suites before opening a pull request:

```bash
# 1. Python server & API tests
env -u AGORA_OFF -u AGORA_SESSION_ID -u AGORA_SESSION_CODE \
  .venv/bin/python -m unittest discover -s tests/python

# 2. Frontend pure-logic & WCAG theme tests
node --test tests/front/*.test.mjs

# 3. Go host connector vet (all OS targets) & tests
cd connector
go vet ./...
GOOS=darwin GOARCH=arm64 go vet ./...
GOOS=windows GOARCH=amd64 go vet ./...
go test ./...
```

---

## Coding Conventions

1. **Keep business rules pure**:
   - Server domain rules go in `sentinel_agora/v2/domain/` (no SQL, no HTTP).
   - Frontend calculations go in `sentinel_agora/v2/static/js/*-pur.js` (no DOM, no `fetch`) with matching unit tests in `tests/front/*.test.mjs`.
2. **Keep frontend modules registered**:
   - Any new JS file in `sentinel_agora/v2/static/js/` must be registered in both `sentinel_agora/v2/routes/ui/statique.py` and `sentinel_agora/v2/static/pwa/sw.js` (`test_modules_ui.py` enforces strict parity).
3. **Zero personal or environment-specific assumptions**:
   - Never hardcode hostnames, LAN IPs, local file paths, or cryptographic keys.
   - `tests/python/test_open_source_hygiene.py` checks these invariants automatically.
4. **Versioned, additive database migrations**:
   - All PostgreSQL schema changes live as sequential, immutable SQL files in `server/db/migrations/` (`000001_baseline.sql`, `000002_...`, etc.), tracked in `schema_migrations` and applied automatically on startup (`--auto-migrate`) or via `agora-migrate`.
   - **Never modify a migration that has already been released.** Always add a new numbered migration (`00000N_<slug>.sql`) that is additive, idempotent, and safe inside a single transaction (no `CREATE INDEX CONCURRENTLY`), preserving existing data and backward compatibility.
   - Every schema change must include a PostgreSQL integration test seeding pre-migration data, running the migration, and asserting invariants (`go test ./internal/adapters/postgres/...`).
5. **Respect WCAG contrast**:
   - Both light and dark themes must pass `tests/front/theme.test.mjs` (`>= 4.5:1`).

---

## Adding a Coding Agent Adapter

Any agent can already interact with Agora out of the box via the `agora` CLI or `/v2/*` HTTP API in polling mode.

To give a coding agent first-class integration (automatic session discovery, push wake-ups, remote spawning, live activity/permission forwarding, context/quota telemetry), implement a Go adapter under `connector/internal/tools/<tool>/`:

1. **Implement the mandatory `contract.Tool` interface** (`connector/internal/contract/tools.go`):
   - `Name()`, `ShortName()`, `Label()`
   - `DetectInstallation()`
   - `LocalSession(ref)`
   - `Version(s)`
2. **Opt in to optional capability interfaces** in `connector/internal/contract/tools.go` as the tool supports them:
   - `contract.Delivers` — push wake-up / message delivery (`agora/session.wake.push`)
   - `contract.ReadsActivity` / `contract.ReadsTurnState` — ground-truth execution & permission-wait reporting
   - `contract.ReadsContext` / `contract.ReadsModel` — live context window & active model
   - `contract.ReportsExhaustedPlan` — real-time 429 / quota exhaustion reporting
3. **Register the adapter** in `connector/internal/tools/tools.go` and add unit tests with injected clocks/fixtures.

> **A word of honesty on connector quality**: scaffolding a new `contract.Tool` adapter is quick, but making it rock-solid takes real daily iterations on tricky edge cases (session resume, nested sub-shells, hooks, process trees, quota parsing). The ideal contributor is someone who uses that tool (or **macOS**, which is compiled and `go vet`-checked in CI but untested on real Apple hardware) in their daily workflow. If there is strong demand for a specific Linux/Windows coding tool (Kilo Code, Roo, Cline, Aider, OpenCode, Windsurf, Copilot CLI, etc.), open an issue — we are glad to collaborate and test it together.

---

## Pull Request Process

1. Fork the repository and create a focused branch from `main`.
2. Add or update unit tests covering your changes.
3. Verify all three test suites (`python`, `node --test`, `go test`) pass cleanly.
4. Keep commits clear and concise, describing *why* the change is needed.
5. By submitting a contribution, you agree that your work will be licensed under the project's **AGPL-3.0** license.
