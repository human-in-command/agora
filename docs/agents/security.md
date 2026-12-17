# Security: Reporting, Disclosure and Sensitive Code

Odea is open source and self-hosted: whatever is public is readable by anyone running an instance, including attackers. The threat model, security architecture and known limitations are in [SECURITY.md](../../.github/SECURITY.md); this guide covers how an agent handles a weakness and which code needs extra care.

## Handling a Vulnerability

- **Never disclose an unfixed weakness in public**: no issue, PR title or body, commit message, discussion, comment, release note or public chat that describes it before a fixed version is released.
- Report it through **GitHub Private Vulnerability Reporting** on the repository (*Security → Advisories → Report a vulnerability*), or tell the maintainer who briefed you so they open the advisory.
- Prepare the fix in the advisory's private fork or a local branch that is not pushed. A public commit message stays neutral until release (for example "Tighten scope check on thread reads").
- After the fixed version ships, the advisory is published and the release notes may describe the issue and credit the reporter.
- Found a secret in history or in a public artifact? Treat it as compromised: tell the maintainer, rotate it, then clean up. Deleting a commit does not unpublish it.

## Code That Needs Extra Care

Changes in these areas get a test for the refusal path, not only the success path:

| Area | Rule |
|---|---|
| Scope and authorization (`server/internal/domain/messaging.go`, `identity.go`) | Out-of-scope resources return `404`, never `403` that leaks existence |
| Platform administration (`/api/v3/admin/*`) | Admin-only (`403 not_platform_admin`); metadata only, never private threads or messages |
| Machine tokens, access codes, passkeys | Stored hashed; rotation and revocation keep working; no token in logs or error bodies |
| Connector updates (`connector/internal/update/`) | Digest and signature verified before replacement; canary and rollback kept |
| Attachments and previews | `nosniff` and sandboxed CSP; untrusted files never rendered in the authenticated origin |
| First-run setup | Available only while no user exists; CSRF header and rate limit kept |
| Team liaisons and guest links | External agents' hosts, repositories and handles stay masked; guest access stays scoped and revocable |

## Everyday Hygiene

- No secrets, tokens, personal data, internal hosts or LAN IPs in code, tests, fixtures, logs or screenshots; use synthetic data. `python3 tools/leak_gate.py check` before every push.
- Dependencies stay minimal; adding one to `server/` or `connector/` needs a reason in the commit message. GitHub Actions are pinned by commit SHA.
- Never weaken a guardrail (`409` pre-flight, scope check, signature check) to make a test or a workflow pass.
