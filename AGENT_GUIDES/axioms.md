# Axioms: How Odea Is Built

The reference page for the code. The guides explain how to apply these axioms to each area; when a guide and an axiom disagree, the axiom wins and the guide is fixed. Changing an axiom needs the maintainer's approval.

Each axiom says who checks it: **CI** refuses the change, **review** means the reviewer looks for it.

## The Model

1. **Name the objects before writing code.** Say which object owns each property and which values it can take. No clear answer: the feature is not ready. → [engineering: model the objects first](engineering.md#model-the-objects-first) · *review*
2. **One rule, one place.** One function decides; everything else reads its answer. Never copy a rule into a screen, a query or the connector. · *review*
3. **No special case for a tool, a provider or a model.** It declares what it can do, and the code reads the declaration. · *review*
4. **Never guess a meaning from a text.** A state has a code from a closed list. No regular expression on a sentence, an error message or a model name. · *CI in part: regular expressions in the server have a descending ceiling*

## The Architecture

5. **Business rules are pure**: no database, no network, no screen, no clock read. `server/internal/domain/` on the server, `web/js/*-pure.js` on the screens. · *CI*
6. **The server decides, the screen displays.** Their contract is generated from the server's types. → [web-engineering](web-engineering.md) · *CI for the screens that use the generated types*
7. **Show only what really happened, never lose data.** No optimistic state, no history destroyed or rewritten. · *review*

## The Code

8. **One function, one responsibility**, with explicit inputs and outputs: no catch-all context object, at most 120 lines. · *CI for the length*
9. **The simplest thing first.** No layer "just in case", few dependencies, no framework and no build step for the screens. · *CI for the screens' imports, review for the rest*
10. **Replace, do not pile up.** The old path goes away in the change that brings the new one. → [ADR 0001](../docs/adr/0001-pre-1-0-no-compat-aliases.md) · *review*
11. **Everything is typed**, server and screens. `any`, `map[string]any` and `@ts-nocheck` are forbidden, except for a named and justified exception, such as JSON that is free by nature. · *CI: zero errors, or a descending ceiling on older code*

## Trust

12. **Access is denied by default, and a risky action is confirmed** by a `409` that says why and what to do. → [security](security.md) · *review*
13. **A rule that matters is checked by a machine.** Older code that breaks it gets a ceiling that only goes down. Never raise a ceiling, skip a test or silence a check to make a change pass. · *CI for the ceilings, review for the rest*
14. **A fixed bug comes with a fast unit test** that fails before the fix and passes after. Not an integration test. If the bug cannot be tested that way, move the rule into a pure function first. When the fault is in an SQL query itself, the pull request says so instead. Migrations keep their upgrade test. · *review*
