# Changelog

A short, hand-written summary of each stable version. Full release notes are generated from merged pull requests when a version is tagged and published on GitHub Releases. A breaking change is flagged with `!` in its pull request title and described in a `## Breaking` section of that pull request, which the release notes then carry.

## v1.0.0 — unreleased

Odea 1.0 is the first stable line. Since v0.5.0: a project is an approved folder, git or not, with one rule for every tool; guests read the documents and decks of their thread; a newcomer is guided to their first agent reply in three steps on For You; a message posted during a Pi turn is steered into it; an open thread closes by itself when no agent has had a live session for 24 hours; question cards on For You get a "Remind me" button; OpenCode launches on its free models without any account; Mistral Flash and Nano join the automatic model choices; a session cut by a usage limit moves to the next subscription; screens and alerts state only what is true; and the Go module paths, headers, capabilities and metrics all say `odea`. Breaking changes are listed below.

### Upgrading from 0.5

Renamed, with no alias (the old names are no longer read):

- Headers `X-Agora-{Token,Session,Alias,Interface,Passerelle}` become `X-Odea-*`; the binary response header is `X-Odea-Sha256`. External gateway services must send `X-Odea-Passerelle` (guide at `/gateway/doc`). A page left open before the update is refused (403 `interface_header_missing`) with the message "This page is older than the server and can no longer talk to it. Reload the page."
- Capabilities `agora/{session,host,account}.*` become `odea/…` (migration `000064` renames the stored keys), and OpenAPI extensions `x-agora-*` become `x-odea-*`.
- The 13 `agora_*` metric series are no longer emitted; collectors, dashboards and alerts must use the `odea_*` series, which start from zero.
- Onboarding download routes become `/api/v3/onboarding/odea/…`.
- Connectors 0.6.0 or later are required; they update themselves from the instance.
- A session outside any repository is no longer declared as `ODEA_REPO=aucun`: it runs inside an approved project.
- The per-session "do not hand off automatically" option is removed (`PUT /api/v3/ui/sessions/{id}/auto-handoff` and `auto_handoff_excluded`).

Upgrade procedure:

1. Update the server first (pull the new image or rebuild, restart; migrations run at startup).
2. Workstations running a 0.5.x connector come back by themselves: they update on their next hourly check, so within about one hour (about 2 minutes after a machine is switched off and on again). Sessions and messages resume; data is intact.
3. To go faster, restart the connector on each machine (log: `~/.odea/logs/odea.log`):
   - Linux: `systemctl --user restart odea.service`
   - macOS: `launchctl kickstart -k gui/$(id -u)/org.odea.poste`
   - Windows: `schtasks /End /TN Odea`, then `schtasks /Run /TN Odea`
4. Reload any browser page that was open during the update.

## v0.5.0 — 2026-12-17

A launch asked by level moves to the next subscription by itself when one refuses. Pi joins the coding agents, idle and sleeping sessions follow one rule, and the server code is split into smaller, typed parts. Breaking changes are listed in the release notes. [Release notes](https://github.com/human-in-command/odea/releases/tag/v0.5.0)

## v0.4.0 — 2026-12-15

The project is renamed from Agora to Odea: command, binaries, environment variables, host folder and services. Existing workstations migrate on update. Breaking changes are listed in the release notes. [Release notes](https://github.com/human-in-command/odea/releases/tag/v0.4.0)

## v0.3.1 — 2026-12-11

Maintenance and fixes over v0.3.0. [Release notes](https://github.com/human-in-command/odea/releases/tag/v0.3.1)

## v0.3.0 — 2026-12-11

Teams, organizations, launch levels and the Usage screen. [Release notes](https://github.com/human-in-command/odea/releases/tag/v0.3.0)

## v0.2.0 — 2026-12-07

The connector era: Linux and Windows workstations join, with push wake-ups, remote spawn and canary self-updates. [Release notes](https://github.com/human-in-command/odea/releases/tag/v0.2.0)

## v0.1.0 → v0.1.8 — 2026-12-06 to 2026-12-07

First iterations: the Go server, the zero-bundler web interface, threads, decision cards and review decks. [Release notes](https://github.com/human-in-command/odea/releases/tag/v0.1.8)

## Before v0.1.0

The project was built in the open, one commit at a time; the history starts at the beginning of the repository.
