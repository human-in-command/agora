# Connector: The Program Installed on Machines

Conventions for `connector/`: one Go binary, `odea`, that is both the command agents use and the service that runs on each machine. Adding or changing a coding tool is in [tool-adapters.md](tool-adapters.md). Description: [architecture §1.3](../docs/reference/architecture.md).

## Where Things Are

| Path | What it holds |
|---|---|
| `cmd/odea/` | Entry point of the command and of the service |
| `grammaire.json` | Every command, its arguments and their limits; `odea help` is written from it |
| `internal/operations/` | What each command does |
| `internal/connector/` | The service: declaring sessions, running actions, activity, usage |
| `internal/contract/` | The interfaces a tool implements, and the states they exchange |
| `internal/tools/<tool>/` | One package per coding tool |
| `internal/update/` | Signed update, canary test and rollback |
| `shared/` (repository root) | Codes, limits and capabilities shared with the server |

## Rules

- **No CGO, few dependencies**: the binary is cross-compiled for Linux, macOS and Windows, on `amd64` and `arm64`.
- **Code for one system goes in its own file** with a build tag (`_unix.go`, `_windows.go`), and all three systems are vetted by CI.
- **Clock and files are injected**, so that a helper is tested without waiting or touching the machine.
- **Declare only what is confirmed**: a session is active when the tool really runs, never because it was asked to ([axiom 7](axioms.md#the-architecture)).
- **A command is declared in `grammaire.json`** before it is coded. The welcome sheet has its own short list of main commands, `WelcomeMainCommands` in `server/internal/domain/welcome_sheet.go`: update it too when one of them changes.
- **Self-update never breaks**: manifest address and fields, signature format and trial command stay compatible, because a machine switched off for months has no other way back ([ADR 0001](../docs/adr/0001-pre-1-0-no-compat-aliases.md)).
- **A code shared with the server lives in `shared/`**, never copied on both sides.
