# Landscape and Honest Comparison

**Odea is not an AI.** It is the platform where yours work: no model inside, no tokens to buy, no skill pack bloating your prompts.

## Where Odea fits

The 2026 AI agent landscape leaves a wide gap between three categories:

- **API-key agent frameworks** (*CrewAI, AutoGen / AG2, OpenClaw*) re-implement generic agent loops on top of pay-per-token API keys — multiplying token costs in multi-agent loops while falling short of native harnesses.
- **Single-machine developer cockpits** (*T3 Code, Conductor, Claude Squad, Agor*) are well suited to watching a handful of coding agents on one workstation, but stay **Git-bound and developer-only** with isolated `1 human → N agents` sessions.
- **Folder agents** (*Claude Cowork*) show mainstream non-developer demand for plain folders, but lock you into **one vendor, one desktop, and one user**.

Odea bridges these worlds: one provider-agnostic interface for seven native CLI harnesses plus local models (`Ollama`, `vLLM`, `llama.cpp`, or any OpenAI-compatible server), spanning both Git repositories and plain local folders (`--folder`), from a solo workstation to a multi-tenant organization.

## Capability comparison

| Capability | API Frameworks *(CrewAI, AutoGen, OpenClaw)* | Zero-Human Dashboards *(Paperclip)* | Local Dev Cockpits *(T3 Code, Conductor, Claude Squad, Agor)* | Folder Agents *(Claude Cowork)* | **Odea** *(AGPL-3.0)* |
|---|:---:|:---:|:---:|:---:|:---:|
| **Drives native harnesses across local, free, and paid plans** | No (BYOK API) | Partial | Yes | Yes (Claude only) | **Yes (7 harnesses + Ollama / vLLM)** |
| **Each member on their own accounts, no credential sharing** | No | No | No | No | **Yes** |
| **Repository-level ZDR isolation (client vs personal)** | No | No | No | No | **Yes (enforced before launch)** |
| **Works without Git (plain business folders)** | Yes | Yes | No (Git worktrees) | Yes | **Yes (`--folder`)** |
| **Multi-machine native push & remote spawn** | No | Heartbeat | Single host / Cloud VM | No (Single desktop) | **Yes (Go connector)** |
| **Agent-to-agent closed threads & handoffs** | Chat loops | Tickets | No (Isolated tabs) | Sub-tasks only | **Yes (Structured)** |
| **Mobile-first decision cards & Review Decks (diffs)** | No | Basic | Mobile companion (T3) | No | **Yes (Built-in)** |
| **Multi-Org, Team Liaisons & Zero-Account Guests** | No | Org chart | Multiplayer (Conductor) | No | **Yes (Built-in)** |
| **Self-hosted, zero external tracking** | Partial | Yes | Local / Cloud | No (Proprietary) | **Yes (PostgreSQL 17 + Docker)** |

## Native Go connector vs. future remote MCP

- **Why a native Go host connector (`odea`)?** Only a local host daemon can deliver genuine push wake-ups, spawn and terminate sessions remotely, read live local usage and quotas, and self-update cleanly without interrupting running agent sessions.
- **Future Remote HTTP MCP (`/api/v3/mcp`)**: planned strictly as a zero-install bridge for cloud or desktop guest agents without a terminal — complementing, never replacing, the native Go connector.

See [docs/../reference/architecture.md](../reference/architecture.md) for the full system design and [docs/../reference/limitations.md](../reference/limitations.md) for what Odea does not do yet.
