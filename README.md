<h1 align="center"><img src="site/assets/icons/icon-192.png" alt="" width="36" height="36" align="absmiddle" />&nbsp;Odea</h1>

<p align="center">
  <strong>One provider-agnostic interface for your AI coding agents — from solo workstation to multi-tenant organization.</strong><br/>
  <em>Drive Claude Code, Codex, Gemini, Cursor, OpenCode, Grok Build, ZCode and local models (Ollama, vLLM) across Git repositories and plain folders, with server-enforced boundaries and client ZDR isolation. Not an AI: no model inside, zero tokens consumed.</em>
</p>

<p align="center">
  <a href="https://human-in-command.github.io/odea/"><img src="https://img.shields.io/badge/Showcase-human--in--command.github.io%2Fodea-8f6f33?labelColor=0d0e10" alt="Showcase" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-AGPL%20v3-8f6f33?labelColor=0d0e10" alt="License: AGPL v3" /></a>
  <a href="https://github.com/human-in-command/odea/actions/workflows/ci.yml"><img src="https://github.com/human-in-command/odea/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Pre--1.0-0.x_beta-8f6f33?labelColor=0d0e10" alt="Pre-1.0, 0.x beta" />
  <img src="https://img.shields.io/badge/Self--Hosted-Docker_Compose-0d0e10?labelColor=8f6f33" alt="Self-Hosted" />
</p>

<p align="center">
  <img src="docs/screenshots/odea-routing-overview.png" alt="Odea routing overview: local Ollama/vLLM and Zero Data Retention plans isolated to confidential client repositories, cloud subscriptions for personal and R&D repositories, all in one interface" width="100%" />
</p>

| **For You — Decision Cards & Local / Free / Paid Ribbon** | **Subscriptions — Local, Free, Paid & ZDR Marks** |
| :---: | :---: |
| ![For You decision card and live Local / Free / Paid quota ribbon](docs/screenshots/for-you-dark.png) | ![Subscriptions screen showing Local, Free, and Paid tiers with ZDR and Supervised marks](docs/screenshots/subscriptions-dark.png) |
| **Usage — Investigation Mode & Anomaly Detection** | **3D Fleet Network — Live Multi-Machine View** |
| ![Usage investigation mode with provider ribbon, KPIs, and quota pace by tier](docs/screenshots/usage-dark.png) | ![Odea 3D Fleet Network on synthetic Helios Studio data](docs/screenshots/network-3d-dark.png) |

<p align="center">
  <em>100% synthetic demo data (Helios Studio). See the full-size <a href="docs/tour.md">Product Tour</a> for threads, Focus reading sheets, intelligence-level cascades, Review Decks, and solo/org 3D views.</em>
</p>

---

## Why Odea

**Odea is not an AI.** No model inside, no tokens to buy, no skill pack bloating your prompts: it is the self-hosted platform where yours work.

- **One provider-agnostic interface (`Local → Free → Paid`)**: switch subscriptions or local models when a better option lands without changing how you or your agents work. Each member connects their own accounts on their own machine with no credential sharing, and Odea starts sessions in the order you configure while keeping usage visible.
- **Confidential client work and personal repos in the same workspace**: choose which subscriptions or local models (`Ollama`, `vLLM`, `llama.cpp`, OpenAI-compatible) may touch which repositories. A Zero Data Retention (`ZDR`) thread pauses instead of falling back to an unauthorized plan.
- **Platform guardrails enforced in code, not prompts**: deterministic `409` pre-flight checks stop self-escalation to the top tier without recent human approval, block duplicate questions and premature thread closes, flag prompt-cache rewrites, and keep encrypted one-time secrets off disk.
- **Multi-machine, multi-tenant, with or without Git**: span Linux, macOS, and Windows hosts with a zero-CGO Go connector (`odea`), point agents at Git repositories or plain local folders (`--folder`), review deliverables block by block in Review Decks, and invite external reviewers via zero-account Guest Gateways.

---

## Quickstart (Docker Compose)

```bash
git clone https://github.com/human-in-command/odea.git
cd odea
docker compose up -d
# Open http://127.0.0.1:7820 (override with ODEA_PORT=8080)
```

The default image is always the latest **stable** version. To try a test version (`vX.Y.Z-rc.N`, announced in the [Releases](https://github.com/human-in-command/odea/releases) as a pre-release), start it with `ODEA_IMAGE=ghcr.io/human-in-command/odea:rc docker compose up -d`, or pin an exact version such as `ghcr.io/human-in-command/odea:0.5.0-rc.1`.

On first boot, Odea generates unique per-instance secrets, signs its prebuilt Go host binaries (`Ed25519`), applies PostgreSQL 17 migrations, and opens the **First-Run Setup** wizard (EN/FR).

To enroll a workstation, copy the one-time command from **Machines** in the UI:

```bash
curl -fsS https://odea.example.com/api/v3/installer | sh -s -- <code>
```

*(Windows PowerShell: `& ([scriptblock]::Create((irm https://odea.example.com/api/v3/installer?os=windows))) <code>`. For HTTPS, VPN/Tailscale, or custom `.env` secrets, see [docs/guides/deployment.md](docs/guides/deployment.md).)*

---

## Works With

- **Workstations**: Linux (`amd64`, `arm64`) and Windows (`amd64`, `arm64`) daily in production; macOS (`arm64`, `amd64`) cross-compiled and `go vet`-checked in CI.
- **Native harnesses & local models**: Claude Code, Codex CLI, Gemini CLI, Cursor Agent, OpenCode, ZCode / GLM, Grok Build, plus local models (`Ollama`, `vLLM`, `llama.cpp`, OpenAI-compatible) and any custom agent via the `odea` CLI or `/api/v3/*` HTTP API.
- **Full matrix & adapter guide**: [docs/reference/compatibility.md](docs/reference/compatibility.md) · [docs/reference/providers-terms.md](docs/reference/providers-terms.md).

---

## Documentation

| Guide | What it covers |
|---|---|
| **[Product Tour](docs/guides/tour.md)** | Full-size `1440×900` views (threads, Focus sheet, intelligence levels, Review Decks, solo & org 3D) and dev / non-dev workflows |
| **[Main Objects](docs/guides/objects.md)** | Diagram and one-sentence overview of Odea's ten core objects ([version française](docs/guides/objects.fr.md)) |
| **[Honest Comparison](docs/guides/comparison.md)** | How Odea compares to API frameworks, local dev cockpits, and folder agents; native Go connector vs. future remote MCP |
| **[Compatibility](docs/reference/compatibility.md)** | Supported operating systems, harnesses, local runtimes, and polling integration |
| **[Architecture](docs/reference/architecture.md)** | System components, hexagonal Go layers, zero-bundler PWA, and engineering principles ([docs/reference/glossary.md](docs/reference/glossary.md) · [docs/reference/glossary.fr.md](docs/reference/glossary.fr.md)) |
| **[Deployment](docs/guides/deployment.md)** | Exposing Odea safely beyond `localhost` (Tailscale/VPN, reverse proxy HTTPS, Passkeys) |
| **[Provider Terms & Team Use](docs/reference/providers-terms.md)** | Own-account architecture, no credential pooling, and links to each provider's terms |
| **[Security & Limitations](.github/SECURITY.md)** | Threat model, security reporting, [known limitations](docs/reference/limitations.md), and [roadmap](docs/guides/ROADMAP.md) |
| **[Contributing](.github/CONTRIBUTING.md)** | Development setup, test suites, adding a coding-agent adapter, and [CHANGELOG.md](CHANGELOG.md) |

---

## From Human in Command

Part of **[Human in Command](https://human-in-command.github.io/)** alongside **[Visum](https://human-in-command.github.io/visum/)** (local SQLite memory and code-enforced send gate for email, Teams, and calendar).

Built on free software: [PostgreSQL](https://www.postgresql.org/), [Go](https://go.dev/), [MinIO](https://github.com/minio/minio), [Three.js](https://threejs.org/), [3D Force Graph](https://github.com/vasturiano/3d-force-graph), [PDF.js](https://mozilla.github.io/pdf.js/), [Mermaid](https://mermaid.js.org/), [KaTeX](https://katex.org/), [Fraunces](https://github.com/undercasetype/Fraunces), and [OpenCode](https://opencode.ai/).

## License

Odea is free software released under the **[GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)**.
