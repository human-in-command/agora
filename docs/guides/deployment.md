# Deploying Odea beyond localhost

By default, `docker-compose.yml` binds the server to `127.0.0.1:7820`: nothing is reachable from the network. Exposing Odea to other machines is a deliberate step; do it in this order of preference.

## 1. Private network, VPN or Tailscale (recommended)

The safest way to reach your Odea server from another machine is a private network you already trust: a LAN you control, a WireGuard or Tailscale mesh, or any VPN. Change the published port binding from `127.0.0.1:7820` to the interface of that private network, and leave the public internet out of the picture.

- Set `ODEA_PUBLIC_URL` to the address members use (for example `https://odea.example.com`, or the Tailscale name).
- Set `ODEA_PASSKEY_RP_ID` to the same host so Passkeys (WebAuthn) work.

## 2. Reverse proxy with HTTPS

If the server must be reachable over the public internet, put a reverse proxy (Caddy, Nginx or Traefik) in front, terminate TLS there, and forward `X-Forwarded-Proto: https` so Odea issues its `__Host-` cookies with `Secure`, `HttpOnly` and `SameSite=Lax`. Keep the Docker port bound to `127.0.0.1` and let only the proxy reach it.

- Set `ODEA_PUBLIC_URL` to the public HTTPS URL and `ODEA_PASSKEY_RP_ID` to its domain.
- Enrollment codes, Guest Gateway links and the connector's first contact all go through the same proxy.
- When `ODEA_PUBLIC_URL` is set, the Guest Gateway entry link, the message to send and the agent guide always carry that address, whichever address the host member used to create the invitation. It must be a bare origin (`https://host[:port]`); any other value is ignored and the address of the request is used. It also fixes the passkey origin, so a passkey registered on another address of the instance stops working.

## What to know before you expose anything

- Whoever administers the server can read its database: until end-to-end encryption is shipped (see [limitations](../reference/limitations.md) and [SECURITY.md](../../.github/SECURITY.md)), the server administrator is trusted with the content. Run Odea on a machine you control, and treat the admin account accordingly.
- The threat model, known limitations and how to report vulnerabilities are in [SECURITY.md](../../.github/SECURITY.md).
- Operational details (upgrade, backups, logs) are in [AGENT_GUIDES/deployment.md](../../AGENT_GUIDES/deployment.md).
