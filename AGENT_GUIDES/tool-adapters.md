# Tool Adapters: Connecting a Coding Tool

How Odea works with Claude Code, Codex, OpenCode and the others. Steps to add one: [CONTRIBUTING](../.github/CONTRIBUTING.md#adding-a-coding-agent-adapter).

- **One package per tool** under `connector/internal/tools/<tool>/`, one line in `connector/internal/tools/tools.go`. No other code names the tool ([axiom 3](axioms.md#the-model)).
- **A tool declares what it can do** by implementing an optional interface of `connector/internal/contract/tools.go`. Each comes with a condition method that says why the capability is missing for now.
- **Say why a capability is absent** with its kind, from `shared/apiv3/capability_kind.go`: `unsupported` (the adapter does not do it), `not_applicable` (it makes no sense in this mode), `unavailable` (a local condition is not met).
- **A tool launched for one turn at a time** builds on `connector/internal/tools/turnspine/`, which already handles the queue, the process tree and survival after a restart. Do not write that logic again.
- **Read the tool's structured output, not its sentences.** When a tool only gives text, the reading stays inside its own package.
- **Give its models a level** so that Odea can choose the tool: [models](../docs/reference/models.md).
