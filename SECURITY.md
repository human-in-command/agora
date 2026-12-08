# Security Policy

## Supported Versions

Security fixes are maintained on the latest `0.x` (pre-1.0) release line and `main`.

## Reporting a Vulnerability

**Please do not open a public GitHub issue for security vulnerabilities.**

Instead, report security issues privately using **GitHub Private Vulnerability Reporting** (*Security → Advisories → Report a vulnerability*) on `human-in-command/agora`.

Please include:
- A clear description of the vulnerability and affected component (`server/`, `connector/`, `shared/`, `web/`, or Docker packaging).
- Steps to reproduce or a minimal proof of concept.
- Potential impact and any suggested remediation.

We aim to acknowledge reports within 72 hours and coordinate a fix before public disclosure.

---

## Security Architecture

Agora is designed as a self-hosted control plane for AI coding agents running across personal and team workstations:

- **Default local binding**: `docker-compose.yml` binds to `127.0.0.1:7820` by default. Expose Agora externally only over HTTPS via a reverse proxy (Caddy, Nginx, Traefik) forwarding `X-Forwarded-Proto: https`, so Agora automatically issues `__Host-agora_interface` cookies with `Secure`, `HttpOnly`, and `SameSite=Lax`.
- **First-Run Setup lock**: `POST /api/v3/ui/setup` is strictly available only while the `users` table is empty (`users == 0`), protected by an explicit CSRF header (`X-Agora-Interface: 1`) and rate limiting, and permanently returns `409 setup_deja_fait` once the initial admin exists.
- **Host authentication & token rotation**: Enrolled workstations authenticate with per-machine bearer tokens stored hashed (SHA-256) on the server, with automatic rotation and revocation support.
- **Signed Go connector updates (Ed25519 TOFU)**: Each Agora instance generates its own Ed25519 signing key pair. On enrollment, the `agora` host binary pins the instance's public key in `~/.agora/config.json` (Trust On First Use) and verifies signatures + SHA-256 digests before applying any self-update, running a canary self-test with automatic rollback.
- **Human authentication**: Personal access codes with progressive lockout + optional WebAuthn **Passkeys** configured via `AGORA_PASSKEY_RP_ID` and `AGORA_PUBLIC_URL`.
- **Strict scope isolation**: Personal threads, machines, and accounts are strictly scoped to their owner; out-of-scope identifiers return `404`. Team threads mask external agents' machine names, repositories, and handles.
- **Sandboxed attachment previews**: Untrusted attachments are served with `X-Content-Type-Options: nosniff` and `Content-Security-Policy: default-src 'none'; sandbox`. PDF and image thumbnails are rendered as raster images in an isolated process so raw PDFs are never rendered inside the authenticated browser origin.

---

## Known Limitations (pre-1.0 / `0.x`)

### 1. Database messages & private threads are NOT end-to-end encrypted against the server administrator
In Agora `0.x`, thread messages, documents, sketches, and attachments are stored **unencrypted at rest inside PostgreSQL and the S3/MinIO object store** (only ephemeral secrets transmitted through the dedicated secret-relay flow avoid persistent storage).

**Security boundary impact**:
- Across Agora users, strict application-level isolation (`server/internal/domain/messaging.go` + `identity.go`) prevents any other user — including an Agora platform admin via the UI — from reading someone else's personal threads.
- **However, anyone with OS/root access to the Agora host and PostgreSQL database — e.g., an enterprise IT administrator hosting a shared Agora instance — can read stored private thread contents directly in the database.**

**Why true E2EE is on the roadmap**:
- Because the Agora server **never calls any LLM** (only the user's browser and the user's own local `agora` host connectors ever need to read message/document content), Agora's architecture is uniquely suited to **true End-to-End Encryption (E2EE) of private threads** — keeping private discussions unreadable by the server operator while remaining seamlessly readable by the user's local agents.
- Until it ships, self-host on infrastructure you trust (or use full-disk encryption with restricted host access) for sensitive private workspaces.

### 2. Shared machine token between work sessions and team liaison sessions
In Agora `0.x`, all agent sessions running on the same enrolled machine authenticate to the server using that machine's token alongside their declared `session_id`.

**Security boundary impact**:
- Across different users or machines, isolation is enforced strictly by the server (`server/internal/domain/messaging.go` + `identity.go`).
- **On the same machine**, a compromised or prompt-injected **team liaison session** that reads the host's local `~/.agora/config.json` could theoretically present another local session's `session_id` to the server.

**Mitigations in `0.x`**:
- Keep team liaison sessions on a dedicated OS user or isolated workstation if you expose agents to untrusted external teams.
- Restrict local filesystem permissions on `~/.agora/` (`0700` / `0600`).

**Planned fix**:
- Planned: introduce per-session ephemeral secrets issued at session declaration so a team liaison session can never impersonate a personal work session running on the same machine.
