# AGENTS.md — Entry Point for AI Coding Agents

Entry point for any AI coding agent (Claude Code, Codex, Gemini CLI, Cursor, or any CLI-capable agent) contributing to **Odea**, on any machine. It holds the rules that always apply and routes each task to a topic guide in [`AGENT_GUIDES/`](AGENT_GUIDES/). Humans start with [README.md](README.md) and [.github/CONTRIBUTING.md](.github/CONTRIBUTING.md); system design lives in [docs/reference/architecture.md](docs/reference/architecture.md).

**Local rules**: if an `AGENT.local.md` exists at the root of the main checkout (gitignored), read it too: it holds what is specific to one machine or operator (deployment target, publication hours, local paths). It complements this file and never weakens a rule below. From a worktree: `"$(dirname "$(git rev-parse --path-format=absolute --git-common-dir)")/AGENT.local.md"`. Template: [AGENT_GUIDES/AGENT.local.example.md](AGENT_GUIDES/AGENT.local.example.md).

## Non-Negotiable Rules

The principles behind the code are the 14 [axioms](AGENT_GUIDES/axioms.md): read them before writing any. The rules below always apply.

1. **English-only public code and docs**: identifiers, comments, error slugs, commit messages and docs are in English; French is limited to `*.fr.md` docs and UI i18n catalogs. → [engineering](AGENT_GUIDES/engineering.md)
2. **Pre-1.0, no compatibility aliases**: a renamed or removed CLI/API interface is replaced everywhere in the same change (callers, docs, tests), flagged with `!` in the PR title and documented in a `## Breaking` section of the PR description ([ADR 0001](docs/adr/0001-pre-1-0-no-compat-aliases.md)). → [release](AGENT_GUIDES/release.md)
3. **Pure domain and pure UI logic**: server business rules in `server/internal/domain/` (zero SQL, zero HTTP); non-trivial UI calculations in DOM-free `web/js/*-pure.js` tested with `node --test`. Every feature starts by naming its objects, who owns each property and its closed list of values; never a special case by tool, provider or model name. → [engineering](AGENT_GUIDES/engineering.md)
4. **Deterministic `409` pre-flight guardrails**: protect human attention and high-impact actions with a `409 Conflict` (`why` + `what_to_do` + explicit confirmation flag), never with prompt reminders or regex heuristics. → [engineering](AGENT_GUIDES/engineering.md)
5. **Strict ground truth**: no optimistic UI state; a session is active only when the host connector confirms real execution; historical records are never silently destroyed. → [engineering](AGENT_GUIDES/engineering.md)
6. **Zero-bundler `web/`**: no bundler, `node_modules` or build step; every new ES module registered in `web/pwa/sw.js`; every color a CSS token passing `tests/front/theme.test.mjs` (WCAG `>= 4.5:1`, light and dark). → [engineering](AGENT_GUIDES/engineering.md)
7. **Immutable, additive migrations**: never edit a released file under `server/db/migrations/`; add a new numbered, additive, idempotent, single-transaction migration with a PostgreSQL upgrade test. → [engineering](AGENT_GUIDES/engineering.md)
8. **Nothing private in Git or in public text**: no credentials, personal names, LAN IPs, internal hostnames or private tracker IDs; `python3 tools/leak_gate.py check` passes before every push. → [development-workflow](AGENT_GUIDES/development-workflow.md)
9. **No unfixed weakness in public**: a vulnerability is reported and discussed through a private GitHub security advisory, never in an issue, PR, commit message or discussion before the fix ships. → [security](AGENT_GUIDES/security.md)
10. **Host-specific state stays out of Git**: machine paths, hosts, deployment notes and operator preferences go in `AGENT.local.md`. → [AGENT_GUIDES/AGENT.local.example.md](AGENT_GUIDES/AGENT.local.example.md)

## Autonomy & Maintenance

- **Factual update in scope**: when your own change modifies a documented fact (path, command, link), update it in the same PR and note it.
- **Out-of-scope discrepancy**: never silently overwrite docs — notify the maintainer first to decide whether the doc is stale or the code drifted.
- **Maintainer approval required**: adding, modifying, tightening, loosening, or removing a rule; editing Non-Negotiable Rules or this autonomy clause; pruning/splitting a guide over its ceiling; removing an orphan agent file.
- **Anti-bloat**: propose newly discovered pitfalls at the end of a task (never add silently); never edit frozen/archive documents.
- **Local overrides**: `AGENT.local.md` (optional, gitignored) never weakens Non-Negotiable Rules.

## Verification

- GitHub CI is the gate: `server/`, `connector/` (Linux/macOS/Windows), `tests/front/*.test.mjs`, `tools/leak_gate.py`.
- Before every push: `python3 tools/leak_gate.py check`.
- Per-area test commands live in [CONTRIBUTING.md](.github/CONTRIBUTING.md#running-the-test-suites) and [AGENT_GUIDES/engineering.md](AGENT_GUIDES/engineering.md#tests-to-run-by-area-touched); follow `AGENT.local.md` when a host defers test runs to CI.

## Guides: Read Before Working

Before a task, pick the guides that apply and read them first.

| Guide (`AGENT_GUIDES/`) | Read when… |
|---|---|
| [axioms.md](AGENT_GUIDES/axioms.md) | always before writing or reviewing code: the 14 principles every change follows |
| [engineering.md](AGENT_GUIDES/engineering.md) | always before writing code: layers, where logic goes, tests to run per area |
| [go-engineering.md](AGENT_GUIDES/go-engineering.md) | Go server conventions: hexagonal layers, errors, concurrency, observability, Definition of Done |
| [development-workflow.md](AGENT_GUIDES/development-workflow.md) | you create a branch or worktree, commit, merge, push, or open an issue or PR |
| [deployment.md](AGENT_GUIDES/deployment.md) | you run, upgrade or troubleshoot an Odea instance (Docker Compose or binaries) |
| [release.md](AGENT_GUIDES/release.md) | you title a PR, flag a breaking change, cut a version, or publish connector binaries |
| [security.md](AGENT_GUIDES/security.md) | you touch auth, scope, tokens, signing or attachments, or you find a vulnerability |
| [web-engineering.md](AGENT_GUIDES/web-engineering.md) | you touch `web/` (zero-bundler, `sw.js`, `index.html`, `*-pure.js` boundary, CSS tokens, refresh) — rules #3, #6 |

## Reference Documents

| Document | Contents |
|---|---|
| [docs/reference/architecture.md](docs/reference/architecture.md) | Components, package layers, engineering principles, per-screen behavior |
| [docs/guides/odea-engineering.md](docs/guides/odea-engineering.md) | Field-validated orchestration patterns (French: [`.fr.md`](docs/guides/odea-engineering.fr.md)) |
| [docs/reference/themes.md](docs/reference/themes.md) | CSS design tokens and theme validation (French: [`.fr.md`](docs/reference/themes.fr.md)) |
| [docs/adr](docs/adr) | Architecture Decision Records |
| [.github/CONTRIBUTING.md](.github/CONTRIBUTING.md) | Human setup, test suites, adding a coding-agent adapter, pull requests |
| [.github/SECURITY.md](.github/SECURITY.md) | Security architecture, known limitations, private reporting |
