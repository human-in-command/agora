## Linked issue

<!-- `Fixes #N` closes the issue on merge; `Refs #N` keeps it open. -->

## What changes

<!-- What and why, in a few lines. -->

## Breaking

<!-- Required when the PR title uses `!` (e.g. `feat!: ...`): state what callers or operators must change. Omit or leave empty otherwise. -->

## Dependency

<!-- Required when the diff adds a Go module or a GitHub Action: name it, say why it is needed and its license. Omit otherwise. -->

## Test changes

<!-- Required when the diff removes more tests than it adds (without removing the code they cover) or adds a test skip or linter silencer, for example a Windows-only `t.Skip`: say which and why. Omit otherwise. -->

## Checklist

- [ ] PR title follows `<type>[!]: <summary> (#<issue>)` (`type` in `feat`, `fix`, `perf`, `refactor`, `docs`, `ci`, `chore`, `test`; issue required for `feat`, `fix`, `perf`)
- [ ] `python3 tools/leak_gate.py check` passes (nothing private in the diff or this text)
- [ ] CI is green (read `gh pr checks` and fix from the log; no local test run required)
