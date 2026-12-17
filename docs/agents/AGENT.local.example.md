# AGENT.local.md — Local Rules for This Machine (example)

Copy this file to `AGENT.local.md` at the root of your main checkout (it is gitignored) and adapt it. Agents read it after [../../AGENTS.md](../../AGENTS.md). Keep here only what is specific to this machine or operator: it may add constraints, never relax a rule from `AGENTS.md`. Every value below is a placeholder.

## Operator

- Language for chat with the operator: English (the repository itself stays in English).
- Who may approve merges, deployments and releases: the operator only.

## Publication Window

- On weekdays from 08:00 to 20:00 (local time), do not publish anything on GitHub: no push, pull request, issue, comment or release.
- During the day, work locally as usual (worktrees, commits, local merges into `main`, tests, local deployment); publish in one batch in the evening or at the weekend.
- Exception only with the operator's explicit approval for that case.

## Deployment Target

- Instance: Docker Compose project `odea` in `<path to the deployment directory>`, served at `https://odea.example.com`.
- Deploy after a merge into `main`: `docker compose -f deploy/docker-compose.prod.yml up -d --build` from that directory.
- Backups: `<backup directory outside the repository>`, before every upgrade.

## Connector Publication

- Signing key: `<path to the private key, mode 0600>`.
- Published binaries directory: `<ODEA_BINARIES_DIR of the instance>`.
- Canary machines: `<machine names>`.

## Test Instances and Data

- Throwaway instance: `docker compose -p odea-test ...` on port `<port>`; remove it afterwards.
- Never query the production database except read-only, and never paste its content into public text.

## Local Tooling

- Extra test or capture tools available on this machine, and where they live.
