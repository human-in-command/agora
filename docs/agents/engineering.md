# Engineering: Architecture, Layers and Tests

How code is organized in Odea, where each kind of logic belongs, and what to run before committing. The principles are in [axioms.md](axioms.md). The full system description is in [docs/architecture.md](../reference/architecture.md) and the Go server conventions in [go-engineering.md](go-engineering.md); this guide does not repeat them, it tells you which part to read and which rule to apply.

## Repository Layout

| Path | What it is | Read first |
|---|---|---|
| `server/` | Go HTTP + SSE API (`/api/v3/*`), embedded SQL migrations (`db/migrations/`), deploy files (`deploy/`) | [architecture §1.1](../reference/architecture.md), [go-engineering](go-engineering.md) |
| `connector/` | Zero-CGO `odea` CLI and host daemon, cross-compiled for Linux, macOS, Windows (`amd64`/`arm64`); tool adapters in `internal/tools/` | [architecture §1.3](../reference/architecture.md), [CONTRIBUTING: adapters](../../.github/CONTRIBUTING.md#adding-a-coding-agent-adapter) |
| `shared/` | Go package and `capabilities.yaml` shared by server and connector through `go.work` | — |
| `web/` | Zero-bundler ES modules (`js/`), CSS tokens (`odea.css`), PWA service worker (`pwa/sw.js`) | [architecture §1.2](../reference/architecture.md), [themes](../reference/themes.md), [web-engineering.md](web-engineering.md) |
| `tests/` | Frontend pure-logic and WCAG tests (`front/`), contract tests (`contract/`) | — |
| `tools/` | `leak_gate.py` (hygiene gate), `odea-publier` (connector signing), `install-git-hooks` | [release](release.md) |
| `site/` | Static showcase website (GitHub Pages) | — |
| `docs/` | Architecture, ADRs, engineering principles, themes | — |

## Where Logic Goes

- **Server business rule** → `server/internal/domain/` (pure: no SQL, no HTTP, no clock read; inject time). Ports in `internal/ports/`, transactions in `internal/app/`, infrastructure in `internal/adapters/{httpapi,postgres,s3,valkey}/`. Dependency direction and error handling: [go-engineering §1 and §5](go-engineering.md).
- **Non-trivial UI calculation** (sorting, filtering, layout, formatting) → a DOM-free `web/js/<name>-pure.js`, tested in `tests/front/`. The DOM module only renders.
- **Front architecture ratchet**: `tests/front/architecture.test.mjs` freezes SW/CSS parity, the `*-pure.js` boundary and per-file line caps; lower a frozen cap only by refactoring below it — see [web-engineering.md](web-engineering.md).
- **Connector logic** → clock- and filesystem-injected helpers; OS-specific code behind build tags, with all three OS targets vetted.
- **Guardrail on a human-facing or high-impact action** → a deterministic `409` in the domain (`why`, `what_to_do`, explicit flag); see [architecture §2.1](../reference/architecture.md). Never a prompt reminder.
- **Repository paths** → always compared through `domain.RepoPathKey`; see [architecture §2.4](../reference/architecture.md).
- **Schema change** → a new numbered migration (`00000N_<slug>.sql`): additive, idempotent, one transaction (no `CREATE INDEX CONCURRENTLY`), plus an upgrade test on a populated database. See [architecture §2.7](../reference/architecture.md).

## Model the Objects First

Before writing any feature, answer these questions in the ticket or the PR description. No clear answer means the feature is not ready to be coded.

1. **Which objects does it involve?** Name them with the words the operator uses. Reuse an existing domain type before adding one.
2. **Which object owns each new property?** Test it with a counter-example: if two values can exist for the same object, the property belongs to another one. Example: OpenCode uses one provider with an API key and another through a local address, so the way in belongs to the subscription, not to the tool.
3. **What are its possible values?** A closed list is a named Go type in `server/internal/domain/`, with its states and its allowed transitions.
4. **What is the single rule that uses it?** One pure function in the domain decides; screens, API and connector read its answer.

- **No special case by name**: code never branches on a tool, provider or model name to obtain a behavior. The tool or provider *declares* what it supports (sheet, capability, adapter interface), and the code reads the declaration.
- **An exception is a missing property**: when a case does not fit, extend the model instead of adding an `if`.

## What CI Runs, by Area Touched

Do not run test suites locally; CI runs them on the pull request ([development-workflow](development-workflow.md)). Run `python3 tools/leak_gate.py check` before pushing.

| Area touched | Command |
|---|---|
| `server/`, `shared/` | `cd server && go vet ./... && go test -short -count=1 ./...` |
| Go architecture gate (`server/`, `connector/`, `shared/`) | `cd server && go test -count=1 ./internal` (`server/internal/architecture_test.go`, no PostgreSQL needed) |
| SQL, migrations, `adapters/postgres/` | `cd server && go test -count=1 ./...` (needs PostgreSQL 17) |
| `connector/` | `cd connector && go vet ./... && go test -count=1 ./...` |
| `connector/` OS-specific code | `cd connector && GOOS=darwin GOARCH=arm64 go vet ./... && GOOS=windows GOARCH=amd64 go vet ./...` |
| `web/`, `tests/front/` | `node --test tests/front/*.test.mjs` (Node 22, no install) |
| a Go response type of `/api/v3` | `cd server && go run ./cmd/odea-webcontract`, then commit `tests/front/types/api.generated.d.ts` (CI checks it; see [web-engineering](web-engineering.md#generated-api-types)) |
| a route or a response field of `/api/v3` | `cd server && go run ./cmd/odea-webcontract -openapi api/openapi.v3.yaml` compares `server/api/openapi.v3.yaml` (written by hand) with the code; fix the spec, or delete the fixed lines of `server/api/openapi-differences.txt` and `untypable-routes.txt` (see [web-engineering](web-engineering.md#generated-api-types)); never add a line |
| anything, before a push | `python3 tools/leak_gate.py check` |

Testing rules: a pure function gets a unit test in milliseconds; inject clocks and fixtures instead of sleeping; a bug fix comes with a fast unit test that fails before the fix ([axiom 14](axioms.md#trust)). More in [go-engineering §8](go-engineering.md).

## Change Discipline

- **Read before editing**: the domain package, the port or contract (`server/internal/ports/`, `connector/internal/contract/`) and the nearby tests.
- **One concern per commit**: no unrelated refactor or formatting churn in the same diff.
- **Docs move with behavior**: an endpoint, CLI flag, migration or boundary change updates `docs/architecture.md` and any affected guide in the same change.
- **Fix gates at the root**: never silence a failing test, `go vet` warning, contrast check or leak-gate finding.
- **Comments explain why**, not what the code already says.
