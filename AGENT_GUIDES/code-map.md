# Code Map: Where Everything Is and Where Logic Goes

Which directory holds what, and where a new piece of logic belongs. The principles are in [axioms.md](axioms.md); the full system description is in [architecture.md](../docs/reference/architecture.md).

## Repository Layout

| Path | What it is | Read first |
|---|---|---|
| `server/` | Go HTTP + SSE API (`/api/v3/*`), embedded SQL migrations (`db/migrations/`), deploy files (`deploy/`) | [architecture §1.1](../docs/reference/architecture.md), [server](server.md) |
| `connector/` | Zero-CGO `odea` CLI and host daemon, cross-compiled for Linux, macOS, Windows (`amd64`/`arm64`); tool adapters in `internal/tools/` | [architecture §1.3](../docs/reference/architecture.md), [CONTRIBUTING: adapters](../.github/CONTRIBUTING.md#adding-a-coding-agent-adapter) |
| `shared/` | Go package and `capabilities.yaml` shared by server and connector through `go.work` | — |
| `web/` | Zero-bundler ES modules (`js/`), CSS tokens (`odea.css`), PWA service worker (`pwa/sw.js`) | [architecture §1.2](../docs/reference/architecture.md), [themes](../docs/reference/themes.md), [screens.md](screens.md) |
| `tests/` | Frontend pure-logic and WCAG tests (`front/`), contract tests (`contract/`) | — |
| `tools/` | `leak_gate.py` (hygiene gate), `no_bypass.py` (refuses a change that weakens a check), `odea-publier` (connector signing), `install-git-hooks` | [release](release.md) |
| `site/` | Static showcase website (GitHub Pages) | — |
| `docs/` | Architecture, ADRs, engineering principles, themes | — |

## Where Logic Goes

- **Server business rule** → `server/internal/domain/` (pure: no SQL, no HTTP, no clock read; inject time). Ports in `internal/ports/`, transactions in `internal/app/`, infrastructure in `internal/adapters/{httpapi,postgres,s3,valkey}/`. Dependency direction and error handling: [server](server.md).
- **Non-trivial UI calculation** (sorting, filtering, layout, formatting) → a DOM-free `web/js/<name>-pure.js`, tested in `tests/front/`. The DOM module only renders.
- **Front architecture ratchet**: `tests/front/architecture.test.mjs` freezes SW/CSS parity, the `*-pure.js` boundary and per-file line caps; lower a frozen cap only by refactoring below it — see [screens.md](screens.md).
- **Connector logic** → clock- and filesystem-injected helpers; OS-specific code behind build tags, with all three OS targets vetted.
- **Guardrail on a human-facing or high-impact action** → a deterministic `409` in the domain (`why`, `what_to_do`, explicit flag); see [architecture §2.1](../docs/reference/architecture.md). Never a prompt reminder.
- **Repository paths** → always compared through `domain.RepoPathKey`; see [architecture §2.4](../docs/reference/architecture.md).
- **Schema change** → a new numbered migration (`00000N_<slug>.sql`): additive, idempotent, one transaction (no `CREATE INDEX CONCURRENTLY`), plus an upgrade test on a populated database. See [architecture §2.7](../docs/reference/architecture.md).
