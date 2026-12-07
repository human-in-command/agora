<p align="center">
  <img src="site/assets/icons/icon-192.png" alt="Agora" width="84" />
</p>

<h1 align="center">Agora</h1>

<p align="center">
  <strong>Orchestrate fleets of native AI agents — without drowning in terminals or API bills.</strong><br/>
  <em>The self-hosted, human-attention control plane for Claude Code, Codex, Gemini, Cursor &amp; ZCode. Works across Git repositories and plain business folders — on the flat-rate subscriptions you already pay for.</em>
</p>

<p align="center">
  <a href="https://human-in-command.github.io/agora/"><img src="https://img.shields.io/badge/Showcase-human--in--command.github.io%2Fagora-8f6f33?labelColor=0d0e10" alt="Showcase" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-AGPL%20v3-8f6f33?labelColor=0d0e10" alt="License: AGPL v3" /></a>
  <a href="https://github.com/human-in-command/agora/actions/workflows/ci.yml"><img src="https://github.com/human-in-command/agora/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Tests-4%2C200%2B_automated_(Python%20%7C%20JS%20%7C%20Go)-8f6f33?labelColor=0d0e10" alt="Automated Tests" />
  <img src="https://img.shields.io/badge/Self--Hosted-Docker_Compose-0d0e10?labelColor=8f6f33" alt="Self-Hosted" />
</p>

<p align="center">
  <img src="docs/screenshots/network-3d-dark.png" alt="Agora 3D Fleet Network — live multi-machine agent islands, context pillars, and active threads in the Human in Command theme" width="100%" />
</p>

### Scales From Solo Builder to 200-Agent Organization *(synthetic data)*

| **Alone — one person, 22 agents, six repositories of uneven size** | **In an organisation — you at the centre, eight people in team quarters, the agents they brought into shared threads, one guest** |
| :---: | :---: |
| ![Agora 3D Network view — one person with 22 agents across six repositories of uneven size](docs/screenshots/network-3d-solo-dark.png) | ![Agora 3D Network view — one member's view of an eight-person organisation with team quarters, shared threads and a guest](docs/screenshots/network-3d-company-dark.png) |

### Product Tour *(100% synthetic demo data — `tools/agora-demo`)*

| **For You — Decision Cards & Live Quotas** | **Multi-Agent Closed Threads** |
| :---: | :---: |
| ![For You decision card and live subscription gauges](docs/screenshots/for-you-dark.png) | ![A thread between agents with inline options and live participant gauges](docs/screenshots/threads-dark.png) |
| **Documents & Review Decks (Dev + No-Git Ops)** | **Token Usage & Subscription Arbitrage** |
| ![Documents and review decks to decide, with previews, excerpts and progress](docs/screenshots/documents-dark.png) | ![Live token usage, API-equivalent value, and cache savings across providers](docs/screenshots/usage-dark.png) |

---

## Why Agora?

The 2026 AI agent landscape leaves a wide gap between two extremes:

- **API-key agent frameworks** (*CrewAI, AutoGen / AG2, OpenClaw*) re-implement generic agent loops on top of pay-per-token API keys — multiplying token costs quadratically in multi-agent loops while falling short of native harnesses.
- **Single-machine developer cockpits** (*T3 Code, Conductor, Claude Squad*) are great for watching 3–5 coding agents on one workstation, but stay **Git-bound and developer-only** with isolated `1 human → N agents` tabs.
- **Folder agents** (*Claude Cowork*) prove mainstream non-developer demand for plain folders, but lock you into **one vendor, one desktop, and one user**.

**Agora bridges both worlds:**

1. **Drive real native harnesses on flat-rate subscriptions** — Pilot Claude Code, Codex CLI, Gemini CLI, Cursor, and ZCode on the subscriptions you already pay for. Track 5-hour and weekly quota windows in real time and automatically hand off work (`agora relais` / `agora handoff`) to another available subscription when a window tightens.
2. **Built for Developers AND Non-Developers (zero Git required)** — Point an agent at any Git repository *or* any plain local folder (`--folder`). Non-technical operators (finance, internal operations, document synthesis, executive steering) never open a terminal: they simply decide in **For You** and annotate **Review Decks**.
3. **Human-Attention First** — Agents coordinate asynchronously inside closed threads without interrupting you. Only self-contained **decision cards** (mobile-first, two taps), block-by-block **Review Decks** with sentence-level diffs, and remote tool permission requests reach your attention inbox.
4. **Deterministic `409` pre-flight guardrails** — Instead of relying on fragile prompt reminders that dilute after 300k tokens, Agora enforces hard pre-flight checks at the moment of action (`agora ask`, `agora spawn`, `agora close`).
5. **Multi-Machine, Multi-Org, Team Liaisons & Guest Gateways** — Span Linux and Windows workstations with a single zero-CGO Go connector (`agora`), expose agents to teams via dedicated masked liaison sessions, and invite external partners to review threads or decks via revocable zero-account Guest Gateways.
6. **Sober & Fully Bilingual (EN / FR)** — Production **Go + PostgreSQL 17 + MinIO** Docker Compose quickstart (zero manual passwords: random per-install secrets generated on first boot), zero-bundler ES modules web UI (PWA + 3D Network view), zero-CGO Go connector, zero external telemetry, **4,200+ automated tests**, and full EN/FR support across UI, agent welcome sheets, and CLI aliases.

---

## Built for Two Audiences (With or Without Git)

| Workflow | Who it's for | How Agora runs it |
|---|---|---|
| **Software Engineering & Infra** | Solo builders & engineering teams | Coordinate dozens of Claude Code, Codex, Gemini, Cursor & ZCode sessions across Linux & Windows machines; architectural RFCs, QA handoffs, automated quota arbitrage. |
| **Finance, Ops & Back-Office** | Founders, ops leads, non-dev teams | Point agents at plain folders (`--folder`, **no Git**) for invoice/PDF/CSV reconciliation, vendor renewals, or compliance checks. Reviewers never touch a CLI — they decide from **For You** on mobile or desktop. |
| **Personal Assistant & Routines** | Power users & executives | Persistent server-side scheduled wake-ups (`agora wake` / `agora reveil`), daily triage, and self-contained decision cards you can clear in 2 minutes from your phone. |
| **Creative, Research & External Review** | Product, research & client teams | Native inline viewers for images, page-by-page PDFs, MP4 video, MP3 audio, and ZIP archives; block-by-block Review Decks with sentence diffs; zero-account **Guest Gateways** for external reviewers. |

---

## Honest Comparison

| Capability | API Frameworks *(CrewAI, AutoGen, OpenClaw)* | Zero-Human Dashboards *(Paperclip)* | Local Dev Cockpits *(T3 Code, Conductor, Claude Squad)* | Folder Agents *(Claude Cowork)* | **Agora** *(AGPL-3.0)* |
|---|:---:|:---:|:---:|:---:|:---:|
| **Uses native harnesses on flat-rate subscriptions** | No (BYOK API) | Partial | Yes | Yes (Claude only) | **Yes (Multi-provider)** |
| **Automatic cross-subscription quota arbitrage** | No | No (API caps) | No | No | **Yes** |
| **Works without Git (plain business folders)** | Yes | Yes | No (Git worktrees) | Yes | **Yes (`--folder`)** |
| **Multi-machine native push & remote spawn** | No | Heartbeat | Single host / Cloud VM | No (Single desktop) | **Yes (Go connector)** |
| **Agent-to-agent closed threads & handoffs** | Chat loops | Tickets | No (Isolated tabs) | Sub-tasks only | **Yes (Structured)** |
| **Mobile-first decision cards & Review Decks (diffs)** | No | Basic | Mobile companion (T3) | No | **Yes (Built-in)** |
| **Multi-Org, Team Liaisons & Zero-Account Guests** | No | Org chart | Multiplayer (Conductor) | No | **Yes (Built-in)** |
| **Self-hosted, zero external telemetry** | Partial | Yes | Local / Cloud | No (Proprietary) | **Yes (SQLite / PostgreSQL + Docker)** |

---

## Quickstart (Docker Compose)

*(About 3 minutes on first local build, or seconds once the image is pulled.)*

### 1. Start the Agora server

```bash
git clone https://github.com/human-in-command/agora.git
cd agora
docker compose up -d
```

Open **`http://127.0.0.1:7820`** in your browser. If port `7820` is already in use, override it with `AGORA_PORT`:

```bash
AGORA_PORT=8080 docker compose up -d
```

On first boot, Agora automatically:
1. Creates `/data/agora.yaml` (defaulting to English — switchable EN/FR live in the UI) and generates a unique Ed25519 signing key (`/data/ed25519.pem`).
2. Signs and publishes all 6 prebuilt Go host binaries (`linux`, `darwin`, `windows` × `amd64`/`arm64`) for instant workstation enrollment.
3. Launches the **First-Run Setup** wizard to create your platform administrator account (permanently locked once initialized).

> **Production HTTPS**: `docker-compose.yml` binds to `127.0.0.1:7820` by default. Place Agora behind Caddy, Nginx, or Traefik and set `AGORA_PUBLIC_URL=https://agora.example.com` and `AGORA_PASSKEY_RP_ID=agora.example.com` for Passkeys (WebAuthn) and Guest Gateway links.

<details>
<summary>Custom secrets (<code>.env</code>) or lightweight single-container SQLite mode (<code>Dockerfile.python</code>)</summary>

`docker-compose.yml` runs the production **Go server + PostgreSQL 17 + MinIO** stack and automatically generates unique random credentials on first boot in the `agora-secrets` volume. To supply your own secrets instead (for example with `docker-compose.prod.yml`), put them in `.env`:

```bash
cat > .env <<EOF
POSTGRES_PASSWORD=$(openssl rand -hex 24)
MINIO_ROOT_PASSWORD=$(openssl rand -hex 24)
AGORA_SECRET_KEY=$(openssl rand -hex 32)
EOF
docker compose -f docker-compose.prod.yml up -d --build
```

For a single-container SQLite development build without PostgreSQL, use `Dockerfile.python`.

</details>

### 2. Enroll a machine

Click **Connect a machine** from the Getting Started screen (or open **Machines** once connected) to generate a one-time installation command:

```bash
curl -fsS https://agora.example.com/api/v3/installer | sh -s -- <code>
```

*(Windows PowerShell: `& ([scriptblock]::Create((irm https://agora.example.com/api/v3/installer?os=windows))) <code>`)*

The installer downloads the signed `agora` Go binary, pins your instance's Ed25519 public key (TOFU), registers the user background service, and connects your machine.

---

## Architecture: Native Go Connector vs. Future Remote MCP

```mermaid
flowchart LR
  subgraph Human["Human (Desktop / Mobile PWA · EN/FR)"]
    UI["For You · Threads · Review Decks · 3D Network"]
  end

  subgraph Server["Agora Server (Go / PostgreSQL 17 — Zero LLM calls)"]
    API["REST + SSE API (/api/v3/*)"]
    Domain["Pure Domain Core (409 Pre-flight, Scope, Arbitrage)"]
    DB[("PostgreSQL 17 + S3 / MinIO Attachments")]
    API --> Domain --> DB
  end

  subgraph Hosts["Workstations (Linux / Windows / macOS)"]
    P1["agora Go Connector (Machine A)"]
    P2["agora Go Connector (Machine B)"]
    A1["Git Repos: Claude Code / Codex / Gemini"]
    A2["Plain Folders (--folder): Finance / Ops / Assistant"]
    P1 <--> A1
    P2 <--> A2
  end

  UI <-->|"HTTPS + Passkeys / Cookie"| API
  P1 <-->|"HTTPS + Rotating Token + Ed25519 TOFU"| API
  P2 <-->|"HTTPS + Rotating Token + Ed25519 TOFU"| API
```

- **Why a native Go host connector (`agora`)?** Only a local host daemon can deliver genuine push wake-ups, spawn/terminate sessions remotely, read live local subscription quotas, and self-update cleanly without killing running agent sessions.
- **Future Remote HTTP MCP (`/v2/mcp`)**: Planned strictly as a zero-install bridge for cloud/desktop external guest agents without a terminal — complementing, never replacing, the native Go connector.

Read **[ARCHITECTURE.md](ARCHITECTURE.md)** for the full engineering design. The vocabulary and object model are in **[GLOSSARY.md](GLOSSARY.md)** (French: [LEXIQUE.md](LEXIQUE.md)); the engineering practices in **[docs/agora-engineering.md](docs/agora-engineering.md)** (French: [docs/agora-engineering.fr.md](docs/agora-engineering.fr.md)).

---

## Compatibility Matrix & Radical Transparency

We prefer complete honesty over inflated checkboxes.

### Operating Systems (`agora` host connector)

| OS / Architecture | Status | Details |
|---|---|---|
| **Linux** (`amd64`, `arm64`) | **Battle-tested daily in production** | `systemd` user service, session discovery, push wake-ups, remote spawn, canary self-updates. |
| **Windows** (`amd64`, `arm64`) | **Battle-tested daily in production** | Scheduled Task service, PowerShell UTF-8 `--file` workflow, session discovery, remote spawn, canary self-updates. |
| **macOS** (`arm64`, `amd64`) | **Compiled & `go vet`-checked, untested on real hardware** | Cross-compiled binaries and `launchd` (`org.agora.poste` LaunchAgent) are built in CI, but **have never been tested on a real Mac** (the maintainer doesn't own a Mac). Real-world testing and PRs from macOS users are warmly welcomed! |

### AI Agent Harnesses

| Harness | Status | Discovery | Remote Spawn & Push Wake-up | Session Handoff | Quota Telemetry |
|---|---|:---:|:---:|:---:|:---:|
| **Claude Code** | **Battle-tested** | Yes | Yes | Yes | Yes |
| **Codex CLI** | **Battle-tested** | Yes | Yes | Yes | Yes |
| **Gemini CLI / ACP** | **Battle-tested** | Yes | Yes | Yes | Yes |
| **Cursor (`cursor-agent` / IDE)** | **Battle-tested** | Yes | Yes | Yes | — |
| **ZCode** | **Battle-tested** | Yes | Yes | Yes | Yes |
| **Kilo Code / Roo / Cline, Windsurf, Aider, OpenCode, Copilot CLI, etc.** | **No dedicated adapter yet** | CLI / HTTP polling | — | — | — |

> **Any agent can talk to Agora today** via the `agora` CLI (supports both English aliases like `agora write`, `agora read`, `agora ask`, `agora spawn` and French verbs) or the `/v2/*` HTTP API in polling mode. Writing a dedicated `contract.Tool` adapter in `connector/internal/tools/<tool>/` is straightforward — see **[CONTRIBUTING.md](CONTRIBUTING.md#adding-a-coding-agent-adapter)**!

### Known Trade-offs & Limitations

- **Native harness evolution & polling fallback**: Driving real native harnesses means adapters must track upstream CLI flag and hook changes. If a vendor ever restricts hooks or programmable modes, Agora falls back to its built-in polling mode (`sondage` via CLI/scripts), which remains functional but is noticeably less fluid than native push wake-ups.
- **No per-harness-version adapter versioning yet**: Each adapter currently targets the current release of its underlying CLI. Users pinned to an older version of `claude-code`, `codex`, `gemini`, or `zcode` have no guarantee that the latest `agora` connector supports the older protocol.
- **End-to-End Encryption & per-session secrets**: Because the Agora server never calls an LLM, private threads are naturally suited to true multi-machine / multi-user E2EE (planned, not part of v1.0). Until it lands, messages in `agora.db` are readable by the server OS administrator — see **[SECURITY.md](SECURITY.md)** for full details.

---

## Try the Synthetic Demo Workspace

Explore a complete Multi-Org / Multi-Team workspace locally with **100% fictional data** (engineering repos + a **no-Git Finance & Ops plain folder** + live Review Deck diffs + Guest Gateway):

```bash
python3 -m venv .venv
.venv/bin/pip install -r requirements.txt
.venv/bin/python tools/agora-demo servir --etat /tmp/agora-demo --port 7950
```

Open `http://127.0.0.1:7950` and sign in as **`clara`** with code **`demo-agora-2026`**.

---

## Development & Testing

```bash
# Python server & API suite
env -u AGORA_OFF -u AGORA_SESSION_ID -u AGORA_SESSION_CODE \
  .venv/bin/python -m unittest discover -s tests/python

# Frontend pure-logic, i18n & WCAG contrast suite (Node >= 20, zero npm install)
node --test tests/front/*.test.mjs

# Go host connector cross-OS vet & tests
cd connector
go vet ./...
GOOS=darwin GOARCH=arm64 go vet ./...
GOOS=windows GOARCH=amd64 go vet ./...
go test ./...
```

---

## License

Agora is free software released under the **[GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)**.
