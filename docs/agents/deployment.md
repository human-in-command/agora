# Deployment: Running and Upgrading an Odea Instance

Generic ways to run Odea on any host. The server is the only stateful component; connectors on workstations update themselves from it. Where *your* instance runs (host, paths, compose project, reverse proxy) belongs in `AGENT.local.md`, never here.

User-facing quickstart: [README › Quickstart](../../README.md#quickstart-docker-compose). Profiles (solo vs cluster): [go-engineering §4](go-engineering.md).

## Option A — Docker Compose (recommended)

| File | Use |
|---|---|
| `docker-compose.yml` | Quickstart: pulls the published image, generates secrets on first boot into the `agora-secrets` volume, binds `127.0.0.1:7820` |
| `deploy/docker-compose.prod.yml` | Builds the image from the checkout; secrets come from `.env` (`POSTGRES_PASSWORD`, `MINIO_ROOT_PASSWORD`, `ODEA_SECRET_KEY`) |
| `server/deploy/docker-compose.solo.yml` | Single server, PostgreSQL + MinIO, built from source |
| `server/deploy/docker-compose.cluster.yml` | Several servers behind Nginx, with Valkey for events and ephemeral state |

```bash
docker compose up -d                                        # quickstart
docker compose -f deploy/docker-compose.prod.yml up -d --build     # from source, secrets in .env
curl -fsS http://127.0.0.1:7820/healthz                     # health (port depends on the file)
```

- Expose it only over HTTPS through a reverse proxy forwarding `X-Forwarded-Proto: https`, and set `ODEA_PUBLIC_URL` and `ODEA_PASSKEY_RP_ID` (see [SECURITY.md](../../.github/SECURITY.md#security-architecture)).
- Set `ODEA_TIMEZONE` to the IANA name of your time zone (such as `America/Montreal`; default `UTC`): the server reads wake-up times and weekdays, and writes local times, in that zone. Every server of a cluster must share it. An unknown name stops the startup.
- Keep `ODEA_SECRET_KEY` stable (64 hex chars) across restarts: it encrypts stored secrets and signs download tokens. Losing it invalidates them.
- Volumes hold everything that matters: PostgreSQL data, MinIO objects, secrets, the instance signing key and the published connector binaries. Back them up before any upgrade, outside the repository.

## Option B — Binaries

Build and run the server directly, with your own PostgreSQL 17 and S3-compatible storage:

```bash
cd server && CGO_ENABLED=0 go build -trimpath -o ../dist/odea-server ./cmd/odea-server
ODEA_DATABASE_URL=postgres://odea:<password>@<db-host>:5432/odea \
ODEA_S3_ENDPOINT=<s3-host>:9000 ODEA_S3_ACCESS_KEY=... ODEA_S3_SECRET_KEY=... \
ODEA_SECRET_KEY=<64 hex> ODEA_STATIC_DIR=<checkout>/web ODEA_BINARIES_DIR=<binaries dir> \
ODEA_LISTEN_ADDR=127.0.0.1:8080 ODEA_AUTO_MIGRATE=true ./dist/odea-server
```

- Every setting is an `ODEA_*` environment variable read in `server/cmd/odea-server/main.go`; that file is the reference.
- `odea-migrate` (`server/cmd/odea-migrate`) applies migrations explicitly when `ODEA_AUTO_MIGRATE` is off.
- Run it under your service manager (systemd unit, container, etc.) with a restart policy.
- Connector binaries served to workstations live in `ODEA_BINARIES_DIR`; publish them with `tools/odea-publier` ([release](release.md#connector-binaries)).

## Upgrading an Instance

1. Read the [GitHub Releases](https://github.com/human-in-command/odea/releases) notes from your version up, especially `Breaking Changes`.
2. Back up the database and volumes.
3. Pull the new image or rebuild from the new commit; restart. Migrations are embedded and run in one transaction each at startup (or with `odea-migrate`); a failed migration leaves the schema unchanged.
4. Check `/healthz`, log in, and confirm connected machines report the expected version (Machines screen). Connectors update themselves, with a canary self-test and rollback.

## Rules for Agents

- Deploy only what is merged into `main`, and only where `AGENT.local.md` or the human says to. Never deploy to an instance you were not asked to touch.
- Never print, commit or paste secrets from `.env`, volumes or `/secrets`.
- Never delete a volume or database to "fix" an upgrade: restore from the backup and report.
- For a throwaway test instance, use a separate compose project name (`docker compose -p odea-test ...`) and its own volumes, then remove it.
