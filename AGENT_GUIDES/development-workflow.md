# Development Workflow: Branches, Worktrees, Merge and Publication

How a change travels from an idea to `main` and then to GitHub. Human contributors from outside the project follow the fork-and-PR process in [CONTRIBUTING.md](../CONTRIBUTING.md#pull-request-process); this guide covers the agent's side and the maintainers' local flow.

## Source of Truth

- GitHub (`human-in-command/agora`) is the single source of truth. Local `main` tracks `origin/main`; any other forge is a mirror.
- Before starting, sync: `git fetch origin && git switch main && git merge --ff-only origin/main`.
- Before planning or relaunching work, check it is not already done: `git log --oneline -20` and [CHANGELOG.md](../CHANGELOG.md) `Unreleased`.

## One Change, One Branch, One Worktree

- Create a local branch from up-to-date `main`, in its own worktree, so parallel sessions never share a checkout:

  ```bash
  git worktree add .worktrees/<topic> -b <topic> main
  ```

  `.worktrees/` is gitignored. Never switch the branch of the main checkout from a task session: other sessions may be using it.
- Branch names are short, English, kebab-case, and describe the change (`machines-filter`, `fix-windows-paths`).
- Commit as often as useful inside the branch. Messages are in English, say *why*, and cite a public GitHub issue (`GH #12`) when there is one, never a private tracker ID.
- Run the tests for the areas you touched ([engineering](engineering.md#tests-to-run-by-area-touched)) before each commit that you hand over.

## Merging

- **Maintainers and their agents** merge locally: fast-forward `main` onto the branch once it is reviewed and green (`git switch main && git merge --ff-only <topic>`; rebase the branch on `main` first if needed). No pull request is needed for this.
- A session working in a worktree does not merge into `main` itself unless its brief says so: it reports the branch and commit, and whoever launched it merges.
- **External contributors** open a pull request from a fork; it is reviewed and merged on GitHub.
- After a merge, remove the worktree and branch: `git worktree remove .worktrees/<topic> && git branch -d <topic>`.

## Publication Gate

Anything that leaves the machine — a push, a pull request, an issue, a comment, a release — is public and may be indexed for good.

- Enable the tracked hooks once per clone: `tools/install-git-hooks` (the pre-push hook runs the leak gate).
- `python3 tools/leak_gate.py check` must pass before every push. Fix findings at the root; extend `tools/leak-gate-allow.txt` only for a reviewed false positive.
- Before posting issue or PR text, reread it for personal names, hosts, IPs, paths and private IDs.
- An issue created from the command line joins the organization board: `gh issue create … --project Roadmap` (the web issue forms add it on their own).
- No unfixed vulnerability in public text: see [security](security.md).
- **Publication windows**: if `AGENT.local.md` restricts when public actions may happen (for example, no push during working hours), follow it: keep working, committing and merging locally, then publish in one batch when the window opens. Without such a rule, push when the change is ready.
- Never force-push `main`. Never push on behalf of a human without being asked to.
