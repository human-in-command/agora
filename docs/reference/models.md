# Models and Levels

Odea picks a model by level: `basic` (monitoring, triage, simple checks, fixing an identified bug, implementing a clear and bounded spec in 1–3 files, docs, targeted tests, read-only audits), `standard`, `advanced`, `expert` or `max`. One JSON file per tool says which models serve which level. This guide explains how to change them. How a model is then chosen is in [architecture.md](architecture.md).

Three sources, line by line, the first one winning:

1. the owner's level settings, in the web app (scoped per `(tool, provider)`);
2. the files of your instance (`ODEA_MODELS_DIR`);
3. the files shipped with Odea (`server/models/<tool>.json` or `server/models/<tool>__<provider>.json`).

## A file

Its name is the tool's (`claude-code.json`, `codex.json`, `cursor-agent.json`, `gemini.json`, `zcode.json`…) or `<tool>__<provider>.json` when one tool serves multiple providers (`opencode__opencode.json`, `opencode__openrouter.json`, `opencode__kilo.json`, `opencode__requesty.json` — the suffix after `__` must match the file's `provider` field).

```json
{"provider": "cursor", "models": [
  {"model": "claude-sonnet-{version}-medium", "level": "standard"},
  {"model": "claude-opus-{version}-high", "level": "expert"}
]}
```

| Field | Meaning |
|---|---|
| `provider` | The account these lines draw on: a known provider, not necessarily the tool's native one — a file names a (tool, provider) pair |
| `model` | The model as the tool names it, lowercase and without a path |
| `level` | `basic`, `standard`, `advanced`, `expert` or `max` |
| `up_to` | Optional: upper level ceiling (`standard`, `advanced` or `expert`, strictly above `level` and never `max`) that the model also serves without a fallback warning |
| `effort` | Optional: the reasoning effort it is started with, `low`, `medium`, `high`, `xhigh` or `max` |

- `{version}` stands for a version number only, and takes the newest one your machines offer. It never matches `-fast`, `-thinking` or an effort.
- Between subscriptions equally full, the first line is picked first (within a tier, list the strongest suitable model first; placing a dedicated tier line before a lower-tier `up_to` line lets the dedicated model win when declared while the `up_to` model still covers the tier on plans that only expose it).
- A model no line matches is never picked automatically; it runs when someone names it.
- A line names a model without its path, and a machine's declaration completes it: when a tool declares its models, the line is offered there only as one of them. `opencode__openrouter.json` ranks OpenRouter's Free Models Router as `{"model": "free", "level": "basic", "up_to": "standard"}`; a machine offers it as `openrouter/openrouter/free`, which OpenCode takes as `--model`.
- Free models come and go within days. When a provider has a free router, its grid names only the router (OpenRouter, and Kilo Gateway as `kilo/kilo-auto/free`), so that a model withdrawn by the provider needs no change here.

## Automatic selection order

When a launch asks for a cognitive level without naming a tool or model, Odea evaluates eligible accounts across three billing families in strict order, preferring each tool's native provider first within a family:

1. **`local`** — local inference endpoints (`type: "local"` / `billing_tier: "local"`) that are reachable and have free capacity: the connector reports `available: true` (`status` neither `"offline"` nor `"busy"`), `available_slots > 0` when reported, and server-side active sessions (`ended_at IS NULL`) are strictly below `max_slots`. Endpoints with unknown availability are never picked automatically.
2. **`free`** — free-tier accounts (`effective_billing_tier: "free"`). Subscriptions **without a quota reading come first, each in turn**: the one launched least recently comes first, a never-launched one first of all (the date of the last launch is derived from the launches already recorded, never stored twice). Subscriptions **with a reading come after them**, ordered by the room left. Unmeasured free accounts participate by default (`auto_pick = true` when no choice row is stored) unless the owner opts out via **Allow in automatic selection** (`POST /api/v3/ui/tool-accounts/{id}/auto-pick`, writing `excluded`). A free provider that returns a quota refusal is paused automatically until its backoff expires.
3. **`paid`** — paid subscriptions (`effective_billing_tier: "paid"`), ordered by remaining quota pace and owner weight (`Less` / `Normal` / `More`). Unmeasured paid accounts never participate in automatic selection (`auto_pick` defaults to `false` and the toggle is hidden in the Subscriptions UI).

Within each family, a tool's native provider (for example `opencode` for OpenCode, `anthropic` for Claude Code) is preferred before third-party routers (such as `openrouter`).

Once the subscription and the model are chosen, several tools may be able to carry the launch. Odea takes the **preferred tool** set on the subscription, then the tool made for that provider, then the default order from the lightest tool to the heaviest: Pi, OpenCode, DeepSeek Harness (`server/internal/domain/tool_preference.go`).

## Local OpenAI-compatible server contract (`GET /v1/status`)

To let Odea monitor readiness and slot occupancy on a local OpenAI-compatible inference server (such as llama.cpp, vLLM, or a local proxy), expose a lightweight `GET /v1/status` endpoint returning `200 OK` with JSON:

```json
{
  "status": "ready",
  "warm": true,
  "max_slots": 4,
  "available_slots": 3,
  "models": ["qwen2.5-coder-32b"]
}
```

| Field | Type | Meaning |
|---|---|---|
| `status` | `"ready"` \| `"busy"` \| `"offline"` | Current server state. Any HTTP error, timeout, or unreachable host maps to `offline` (`available: false`). |
| `warm` | `boolean` (optional) | Whether model weights are already loaded in memory. `status: "ready"` with `warm: false` displays as **Cold** in the Subscriptions UI. |
| `max_slots` | `integer > 0` | Maximum concurrent inference slots served by this endpoint. |
| `available_slots` | `integer >= 0` | Currently free slots. When `0` (or when server-side active sessions reach `max_slots`), the endpoint displays as **Busy** and is skipped by automatic selection. |
| `models` | `string[]` (optional) | Model identifiers currently served by the endpoint. |

The host connector polls `GET /v1/status` and reports the resulting binding (`available`, `status`, `warm`, `max_slots`, `available_slots`, `models`) in `PUT /api/v3/connector/installations` under `accounts[]`. The Subscriptions screen displays the live state (**Ready** / **Cold** / **Busy** / **Offline**) and slot occupancy (`X/Y slots`).

## On your instance

Put your files in a directory, set `ODEA_MODELS_DIR` to it, and restart the server. Give only the lines you want to change:

- a line for the same model and effort replaces the shipped one;
- any other line is added, before the shipped ones;
- no line removes a shipped one: turn that model off in the level settings.

With Docker Compose, the `/data` volume is a convenient place:

```bash
docker compose cp ./models odea:/data/models
ODEA_MODELS_DIR=/data/models docker compose up -d
```

Keep the variable in `.env` so that the next start finds it. Later changes to the files need `docker compose restart odea`.

The server logs `instance model files loaded` with the tools it read. A file it cannot use is left out whole and logged as `instance model file ignored`, with the reason; the server starts anyway.

## In Odea itself

**A new model**: add its line to `server/models/<tool>.json`. Often there is nothing to do: a `{version}` line already covers the new version of a known family. A shipped file that cannot be read stops the server, and `TestShippedModelFiles` catches it first.

**A new tool**:

1. write its adapter ([CONTRIBUTING.md](../../.github/CONTRIBUTING.md#adding-a-coding-agent-adapter)); it must declare the models it offers;
2. add it to `providerOfTool`;
3. add `server/models/<tool>.json`. Without it the tool works, but is only used when named.
