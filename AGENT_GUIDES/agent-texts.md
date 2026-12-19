# Agent Texts: What Odea Tells the Agents

Texts written for a model: the welcome sheet, the launch brief, command help, refusals and news.

## Where They Are

| Text | Source |
|---|---|
| Welcome sheet | `server/internal/domain/welcome_sheet*.go` |
| Launch brief | `server/internal/domain/launch_brief.go` |
| Commands and their help | `connector/grammaire.json` |
| Refusals (`code`, `why`, `what_to_do`) | `server/internal/domain/errors.go`, `shared/apiv3/refusals.go` |
| News for open sessions | `server/internal/domain/agent_news.go` |

## Rules

- **A rule the code can enforce is a refusal, not a sentence** ([axiom 13](axioms.md#trust)). A refusal says why, and the exact command to run next.
- **Every word is read by every session**: say it once, in the shortest form, and remove what no longer helps.
- **Never advise a command or a route that does not exist.**

## Announcing a Change to Agents

A change that makes an open agent session act differently (a command, an option, a rule, a refusal) appends one line to `server/internal/domain/agent_news.go` in the same PR: written for an agent, saying what to do now, and naming the newer connector when it needs one. Never edit the ID, order or presence of an existing entry. A fix with no effect on agents adds none.
