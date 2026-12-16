# Compatibility

## Operating Systems (`odea` host connector)

| OS / Architecture | Status | Details |
|---|---|---|
| **Linux** (`amd64`, `arm64`) | **Battle-tested daily in production** | `systemd` user service, session discovery, push wake-ups, remote spawn, canary self-updates. |
| **Windows** (`amd64`, `arm64`) | **Battle-tested daily in production** | Scheduled Task service, PowerShell UTF-8 text-file workflow, session discovery, remote spawn, canary self-updates. |
| **macOS** (`arm64`, `amd64`) | **Compiled & `go vet`-checked, untested on real hardware** | Cross-compiled binaries and `launchd` (`org.odea.poste` LaunchAgent) are built in CI, but **have not been tested on a real Mac** yet. Real-world testing and pull requests from macOS users are welcome. |

## AI Agent Harnesses and Local Models

| Harness / Runtime | Status | Discovery | Remote Spawn & Push Wake-up | Session Handoff | Quota & Usage Tracking |
|---|---|:---:|:---:|:---:|:---:|
| **Claude Code** | **Battle-tested** | Yes | Yes | Yes | Yes |
| **Codex CLI** | Supported | Yes | Yes | Yes | Yes |
| **Gemini CLI / ACP** | **Battle-tested** | Yes | Yes | Yes | Yes |
| **Cursor (`cursor-agent` / IDE)** | **Battle-tested** | Yes | Yes | Yes | — |
| **OpenCode** | Supported | Sessions launched by Odea | Yes | Yes | Free tiers & local slots |
| **ZCode / GLM** | **Battle-tested** | Yes | Yes | Yes | Yes |
| **Grok Build** | Supported | Sessions launched by Odea | Yes | Yes | When exhausted |
| **Local models (`Ollama`, `vLLM`, `llama.cpp`, OpenAI-compatible)** | Supported (via OpenCode) | Sessions launched by Odea | Yes | Yes | Capacity slots (`ZDR`) |
| **Any other CLI or custom agent** | **CLI / HTTP polling** | Via `odea` CLI or `/api/v3/*` | — | — | — |

Any agent capable of running a shell command can talk to Odea today via the `odea` CLI (both English commands such as `odea write`, `odea read`, `odea ask`, `odea spawn` and French aliases) or the `/api/v3/*` HTTP API in polling mode.

To add a first-class `contract.Tool` adapter under `connector/internal/tools/<tool>/`, see [CONTRIBUTING.md](../../.github/CONTRIBUTING.md#adding-a-coding-agent-adapter). For provider compliance guidance across teams, see [docs/providers-terms.md](providers-terms.md). For what Odea does not do yet, see [docs/limitations.md](limitations.md).
