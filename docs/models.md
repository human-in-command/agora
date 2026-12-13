# Models and Levels

Agora picks a model by level: `basic`, `standard`, `advanced`, `expert` or `max`. One JSON file per tool says which models serve which level. This guide explains how to change them. How a model is then chosen is in [architecture.md](architecture.md).

Three sources, line by line, the first one winning:

1. the owner's level settings, in the web app;
2. the files of your instance (`AGORA_MODELS_DIR`);
3. the files shipped with Agora (`server/models/<tool>.json`).

## A file

Its name is the tool's: `claude-code.json`, `codex.json`, `cursor-agent.json`, `gemini.json`, `opencode.json`, `zcode.json`…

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
| `effort` | Optional: the reasoning effort it is started with, `low`, `medium`, `high`, `xhigh` or `max` |

- `{version}` stands for a version number only, and takes the newest one your machines offer. It never matches `-fast`, `-thinking` or an effort.
- Between subscriptions equally full, the first line is picked first.
- A model no line matches is never picked automatically; it runs when someone names it.
- A line names a model without its path, and a machine's declaration completes it: when a tool declares its models, the line is offered there only as one of them. `opencode.json` ranks OpenRouter's Free Models Router as `{"model": "free", "level": "standard"}`; a machine offers it as `openrouter/openrouter/free`, which OpenCode takes as `--model`.

## On your instance

Put your files in a directory, set `AGORA_MODELS_DIR` to it, and restart the server. Give only the lines you want to change:

- a line for the same model and effort replaces the shipped one;
- any other line is added, before the shipped ones;
- no line removes a shipped one: turn that model off in the level settings.

With Docker Compose, the `/data` volume is a convenient place:

```bash
docker compose cp ./models agora:/data/models
AGORA_MODELS_DIR=/data/models docker compose up -d
```

Keep the variable in `.env` so that the next start finds it. Later changes to the files need `docker compose restart agora`.

The server logs `instance model files loaded` with the tools it read. A file it cannot use is left out whole and logged as `instance model file ignored`, with the reason; the server starts anyway.

## In Agora itself

**A new model**: add its line to `server/models/<tool>.json`. Often there is nothing to do: a `{version}` line already covers the new version of a known family. A shipped file that cannot be read stops the server, and `TestShippedModelFiles` catches it first.

**A new tool**:

1. write its adapter ([CONTRIBUTING.md](../CONTRIBUTING.md#adding-a-coding-agent-adapter)); it must declare the models it offers;
2. add it to `providerOfTool`;
3. add `server/models/<tool>.json`. Without it the tool works, but is only used when named.
