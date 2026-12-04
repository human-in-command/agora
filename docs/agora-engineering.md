# Agora Engineering: principles and practices

*Version française : [agora-engineering.fr.md](agora-engineering.fr.md).*

> **Purpose of this document**: record the structuring engineering practices discovered and validated in real use in Agora (multi-machine orchestration of AI agents, governance centred on human attention, sober and deterministic operations). It is a lasting reference for the agents that build Agora and part of the project's architecture documentation.

---

## 1. Deterministic pre-flight rather than a long prompt or a brittle heuristic

### What we observed
Static instructions given when a session starts (welcome sheet, `AGENTS.md`, `SKILL.md`) inevitably dilute after 200k to 500k tokens of intensive work: an agent in a hurry to conclude falls back on its training reflexes (stacking a second question without closing the first, pasting 8,000 characters of documentation into an `agora lancer` brief, or writing a long wall of text in the thread and then asking a tiny *"do you approve what's above?"* that the human never sees under "For You").

Conversely, trying to guess intent with **heuristics or regexes** (counting words, hunting for *"above"*, measuring gaps in seconds) produces frustrating false positives and blind spots that are trivially bypassed.

### The Agora rule: a guardrail at the point of action (`409` + `--confirmer`)
Whenever an agent action carries a high risk of polluting human attention or degrading orchestration, Agora applies a **systematic, deterministic pre-flight at the exact moment of the API / CLI call**:
1. **First call without an explicit intent flag** → immediate `409` refusal (no database write, no notification to the human).
2. **The `409` body (`why` + `what_to_do`) acts as a just-in-time prompt**: in three lines it recalls the reality the agent cannot see, names the clean alternatives, and gives the exact flag to confirm knowingly.
3. **The copy-paste template of the welcome sheet never includes `--confirmer`**: if it did, the pre-flight would be bypassed mechanically on the first try.

### In production
| Action | Pre-flight (`409`) | Explicit flags | Effect |
|---|---|---|---|
| **`agora question`** (self-containment) | `confirmation_autoportante_requise` | `--confirmer` | Makes the agent check that the human, who reads the card alone under "For You" without the thread, has all the context in the card (or in an `assemblage --nature trancher`). |
| **`agora question`** (questions already open) | `question_deja_ouverte` | `--remplace <id>` or `--en-plus` | Removes stacked stale versions of one question while allowing independent subjects (`1 question = 1 subject`). |
| **`agora lancer` / `agora relais`** (overloaded brief) | `brief_trop_long` (> 2,500 chars) | `--confirmer` | Prevents massive copy-paste of static context already in the repository or in pinned documents. |
| **`agora fermer`** (open requests) | `demandes_en_attente` | `--confirmer` | Prevents closing a thread by mistake while a named recipient has not delivered. |

---

## 2. Governance centred on human attention (*Human-Attention First*)

In a fleet of 20 to 40 concurrently active sessions, **the bottleneck is never model throughput: it is the human's cognitive bandwidth**.
- **An ordinary message (`agora ecrire`) does not disturb the human**: agents coordinate freely in threads without raising alerts.
- **Every call on the human goes through a structured, self-contained object**:
  - **Question card (`agora question`)**: one subject = one card under "For You", short options with a one-line impact and a reasoned recommendation;
  - **Review deck to decide (`agora assemblage ouvrir --nature trancher`)**: whenever several items or drafts must be approved or annotated block by block, with automatic highlighting of the sentences changed between two versions;
  - **Remote permission request**: approve or refuse from a phone without opening the terminal of the remote machine.

---

## 3. Strict ground truth (no optimistic lying)

An agent control interface must **never invent a reassuring state**:
- A session column in the `Network` view or a dot under `Participants` lights up **only** when the machine's connector actually confirms the engine is working (never on the mere impact of a delivery packet: a session out of credit or blocked must stay visibly off).
- A downloaded connector binary passes a **canary self-test before replacement** and keeps the previous binary ready for automatic rollback (`poste/internal/update/`).
- In the database, nothing historical is silently destroyed (reversible archiving, signed hiding, additive migrations tested on a copy before going live).

---

## 4. Pure functional core (`domain/` and `*-pur.js`) and instant tests

To keep velocity high without a debt of brittle tests:
- **Systematic separation of pure computation and side effects**:
  - Python server: `sentinel_agora/v2/domain/` (no SQL, no HTTP);
  - Web UI: native `*-pur.js` ES modules without DOM or network, tested directly with `node --test` in seconds (no bundler);
  - Go connector: pure decision functions tested with an injected clock, with no real `sleep` or external process.
- **Automatic structural guards** (`test_audit_s8.py`, `test_modules_ui.py`, `theme.test.mjs`): AST analysis against `NameError`, strict parity between files on disk and the Service Worker, mathematical check of WCAG contrast `>= 4.5:1` in light and dark on every CSS token.

---

## 5. Session continuity and cross-provider arbitration

Individual agent harnesses (Claude Code, Codex, Gemini ACP, Cursor, ZCode) are treated as interchangeable engines under one control plane:
- **Handoff with structured memory**: at the context or quota threshold, the outgoing session deposits its handoff; the successor automatically receives its threads, its **pinned documents to read** and the advisory state of its **configured wake-ups**, and takes the same place in the `Network` graph.
- **Model arbitration by subscription pressure**: automatic selection of the best `(tool, model)` pair for the requested role tier, according to the real pressure of the 5-hour and weekly windows and the load in flight.

---

## 6. Operational sobriety and rotating-journal telemetry

- **Minimal footprint**: SQLite WAL (one writer plus a queue of `query_only` readers with `mmap`), 7 Python dependencies, no front-end build tool, 2 pure Go dependencies without CGO (6 targets compiled from one tree).
- **Observability without heavy infrastructure**: rather than a disproportionate Prometheus/Grafana/Loki stack or a technical screen imposed on end users, a passive front-end sensor (`longtask`, event loop drift, `Server-Timing`) and back-end probes (sanitized slow SQL queries, SQLite lock waits, `asyncio` lag, RAM/WAL) write to a **local rotating JSONL journal (`0600`)** that operator agents query with one command (`tools/agora-telemetrie`).
