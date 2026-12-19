# Development Workflow: Branches, Pull Requests, CI and Publication

Odea is developed trunk-based: every change travels on a short-lived branch and a pull request, GitHub CI is the gate, and the product owner (PO) reviews and merges on GitHub. `main` is protected: nobody pushes to it directly. External contributors follow the same cycle from a fork ([CONTRIBUTING.md](../../.github/CONTRIBUTING.md#pull-request-process)).

## Source of Truth

- GitHub (`human-in-command/odea`) is the single source of truth. Local `main` tracks the GitHub remote's `main`; any other forge is a mirror.
- Before starting, sync: `git fetch <remote> && git switch main && git merge --ff-only <remote>/main` (the only local merge allowed: syncing a read-only `main`).
- Before planning or relaunching work, check it is not already done: `git log --oneline -20` and open or recently merged pull requests.

## One Change, One Branch, One Worktree

- Create a local branch from up-to-date `main`, in its own worktree, so parallel sessions never share a checkout:

  ```bash
  git worktree add .worktrees/<topic> -b <topic> main
  ```

  `.worktrees/` is gitignored. Never switch the branch of the main checkout from a task session: other sessions may be using it.
- Branch names are short, English, kebab-case, and describe the change (`machines-filter`, `fix-windows-paths`).
- Commit as often as useful inside the branch. Messages are in English, say *why*, and cite a public GitHub issue (`GH #12`) when there is one, never a private tracker ID.
- **Do not run any test suite locally.** CI runs them; you fix from its log (see below). Reading code and running `python3 tools/leak_gate.py check` is enough before pushing.

## Delivery Cycle

1. Worktree and short branch from up-to-date `main` (above); commit inside it.
2. `python3 tools/leak_gate.py check` passes.
3. Push the branch: `git push -u <remote> <branch>`. Never push to `main`.
4. Open the pull request: `gh pr create`, using the PR title convention `<type>[!]: <summary> (#<issue>)` (see [release](release.md#pr-titles-and-release-notes)), filling [the template](../../.github/pull_request_template.md) (including `## Breaking` when using `!`), and linking the issue with `Fixes #N` (or `Refs #N` when the issue must stay open).
5. Watch CI: `gh pr checks <pr> --watch`. On failure, read the failing job with `gh run view <run-id> --log-failed`, fix in the branch, push again, repeat until green.
6. Stop there. **An agent never merges** a pull request and never enables auto-merge; it reports the PR URL to whoever launched it.
7. The PO reviews and, once everything is green, squash-merges on GitHub. The branch is deleted.
8. Clean up: `git worktree remove .worktrees/<topic> && git branch -D <topic>` (squash merges leave the branch unmerged from Git's view, so `-d` refuses).

If `main` moved while the PR is open, rebase or merge `main` into the branch and push again; never force-push anything but your own PR branch.

## Publication Gate

Anything that leaves the machine — a push, a pull request, an issue, a comment, a release — is public and may be indexed for good.

- Enable the tracked hooks once per clone: `tools/install-git-hooks` (the pre-push hook runs the leak gate).
- `python3 tools/leak_gate.py check` must pass before every push. Fix findings at the root; extend `tools/leak-gate-allow.txt` only for a reviewed false positive.
- Before posting issue or PR text, reread it for personal names, hosts, IPs, paths and private IDs.
- **Describe the code, never the instance.** Issue, PR and commit text says what the code does wrong and what it should do. It carries no measurement of a real deployment: no counts of users, sessions, rows or documents; no call rates, usage patterns, load or observed latencies; no EXPLAIN output or figures from a real database; no mention of production data. Use generic terms ("under load", "one query per item", "dominated by JIT compilation") or numbers from a synthetic benchmark or a test fixture. Code constants (thresholds, timeouts, limits) are fine. Real figures stay on the operator's side.
- **What becomes an issue**: a confirmed bug, or an enhancement, initiative or study the maintainer has approved. Ideas are not issues: outside ideas go to GitHub Discussions (Ideas); ideas from agents or watchers go to the product owner, who puts each one to the maintainer before anything is published. A study carries the `study` label and opens no branch or pull request until it is decided.
- **Every issue carries its level**, set by the PO when it is created: `level:basic` (one precise place, little context), `level:standard` (well-defined work that follows an existing example), `level:advanced` (design choices, or access, data and the connector), `level:expert` (architecture, or a design not settled yet). The session that takes it is launched at that level.
- **Split for parallel work**: one issue, one developer, files that no other open issue touches. When several issues share a file or a function, a small issue handles the shared part first and frees the others. Write what remains as "Blocked by #N" in the issue.
- **Issues follow the organization's forms**: a new issue reproduces the `###` headings of one of the org forms (`human-in-command/.github`: Bug report, Feature or task, Epic). The `issue-template` workflow enforces it on opened and edited issues: a non-conforming issue gets the `needs-template` label and one comment listing its missing sections; bots and epics are exempt, `Task`-typed and `study`-labeled issues follow the Feature form.
- **Odea stays generic**: no feature specific to code hosting (branches, pull requests, checks, per-project owner roles). Such workflows are built by users with threads, wake-ups and agents.
- **Assigning issues**: before starting an issue, check that nobody is assigned to it and that no pull request already handles it, then assign it to the project account (agents share it, so the PO keeps track of which agent is on which issue). Release it if the work stops. An issue assigned to someone outside the team is never touched. An outside request to take a free issue is answered by assigning it right away, for 14 days; taking an issue back from someone after that needs the maintainer's agreement.
- **Simple issues left aside are offered to contributors**: an issue that is not handled right away gets a label when it is created, by level. Basic (one precise place, little context): `good first issue`. Standard (doable from outside with some context): `help wanted`. Above that, urgent, or touching security, access or data: no label, the team keeps it. Never create an issue only to have a beginner task; what can be done now is done now. A labeled issue stands on its own: the problem, the files to look at, the expected result and how to check it. Before the team takes a labeled issue itself, check that nobody outside has opened a pull request or said they are on it, then remove the label; if someone is on it, leave it to them.
- An issue that enters the product board is added explicitly: `gh issue create … --project Odea`. Nothing joins it automatically.
- No unfixed vulnerability in public text: see [security](security.md).
- **Publication windows**: if `AGENT.local.md` restricts when public actions may happen (for example, no push during working hours), follow it: keep working and committing locally, then push and open the pull request when the window opens. Without such a rule, push when the change is ready.
- Never push to `main`. Never push on behalf of a human without being asked to.
