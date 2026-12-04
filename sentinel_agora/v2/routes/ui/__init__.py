"""The user's web interface: pulse, threads, requests, enrollments, machines.

Address: the root of the site, `http://localhost:7820/` on the local network,
`https://agora.example.com/` behind a reverse proxy; the screens are real paths
(`/fils/118`, `/sessions`…). The interface's JSON routes are declared under `/v2/ui/…` and
also served under `/api/ui/…` (the front calls `/api`): see `chemins.py`.

- `GET /ui` (and `/ui/`): redirects (301) to `/`. `GET /v2/ui[/]`: 301 to `/` (the browser
  keeps the fragment, the front converts `#fils/118`).
- The page: `/` and any screen path (fallback of `app.py`, `statique.page`). Its files
  under `/static/…`: `js/<module>`, `agora.css`, `vendor/agora-3d.js` (three.js & co for the
  « Réseau » view; built outside the instance, `static/vendor/`), `vendor/katex/…`,
  `vendor/mermaid/…`, `fonts/<file>`. The IBM Plex font is served by the instance: no
  external resource (CSP `'self'`).
- The PWA: `GET /static/manifest.webmanifest`, `GET /static/pwa/enregistrer.js` and
  `GET /static/icons/<name>` serve `static/pwa/` (closed list, like the fonts). The SW lives
  at `/sw.js`: its `/` scope covers all screens. `GET /v2/ui/sw.js` serves the removal of the
  old SW (scope `/v2/ui/`).
- `GET  /v2/ui/session`: `{authenticated, code_defined, locked_for_s}`, without
  authentication (the lock screen uses it).
- `POST /v2/ui/login` `{code}`: 200 + session cookie · 401 `code_faux` (`remaining`) · 429
  `verrouille` (`retry_after_s`) · 409 `code_non_defini`. Over HTTPS, cookie
  `__Host-agora_interface` (Secure, Path=/); 4 h from a public IP. Limit per IP, in the
  database; every attempt goes into the log.
- `POST /v2/ui/logout`: closes the session (« Verrouiller » button).
- `GET  /v2/ui/connexions?limit=`: the sign-in log (everything for the platform admin,
  their own lines for another user); `POST /v2/ui/connexions/{id}/vu`: the "new IP" alert is
  seen.
- `GET  /v2/ui/overview?froids=`: the watch view: fresh and lukewarm threads (plus cold
  ones if `froids=true`), each with its participants. The `/v2/threads` list only returns
  their number; reading each thread one by one would cost one call per thread at each
  refresh. Plus `links`: who wrote to whom over 24 h, each with `last_thread_id`, the thread
  of their last exchange (a click on an exchange opens that thread). Operator only.
  `?window_h=` (3 by default, 24, 168, 720 or 0) adds the `window` object of the overview: a
  single period, counters, sessions and threads that spoke, with grouped queries.
- `GET  /v2/ui/ariane?since_h=`: the recent signals of the Ariane thread, for the log of
  the « Réseau » view. Read only, operator only: no acknowledgement is set; the receipt stays
  with the agent (`GET /v2/ariane`, session inbox).
- `GET  /v2/ui/pour-toi`: what is waiting for the user: the open requests addressed to a
  human (with the body of the question), their threads and excerpts, the badge. Operator
  only.
- `GET  /v2/ui/consommation?fenetre=24h|7j`: the consumption of the user's sessions:
  tokens counted during the window (per-minute measurement), open sessions first, groupings
  by repository, thread, model and spawner. Read only, for the « Consommation » toggle of the
  Sessions view. Operator only.
- `GET  /v2/ui/quotas`: the accounts and their quota windows (the accounts view of
  « Postes », without the machines or sessions), for the compact indicator of the header.
  Operator only.
- `GET  /v2/ui/quotas/historique?depuis=`: the quota measurements received over the last
  `depuis` minutes (2 h by default), for the header's trend. Operator only.
- `POST /v2/ui/reponse` `{request_id, options?, texte?}`: the human's answer to a question:
  closes the request (the first result is the authoritative one), enters the thread as a
  message signed by the human. Operator only.
- `POST /v2/ui/requests/{id}/take` and `/release`: "I take it" / "I give it back" on an
  announcement, on behalf of the signed-in user, a team member; taken once (409
  `deja_prise`), only the taker gives it back. Operator only.
- `POST /v2/ui/message` `{thread_id, content, regarde_doc?, pour?}`: writes on behalf of
  the human agent, in their threads only. Operator only. `regarde_doc`: the document the
  remark looks at, a technical link, the content is not modified. `pour`: the thread's agent
  the message designates (handle), metadata visible to all, delivery does not filter. Or a
  session (`handle#code|role`).
- `POST /v2/ui/threads` `{agent, subject}`: opens on behalf of the human a closed 1:1
  thread with the agent designated by its handle: creator the human (without session), the
  targeted agent a member, opening system line and Ariane invitation. Operator only. The
  targeted agent is a session (`x@m#code`, or its only open session; 409
  `session_a_preciser` with the list if it has several). `modeles` (`{ref: value}`, optional)
  for each participant spawned at creation, same checks as `POST …/lancer`; `modes`, removed,
  is refused (422 `mode_retire`) if it sets a mode.
- `POST /v2/ui/threads/{thread_id}/participants/retrait` `{participant}`: the user removes
  a participant (the whole agent, or a session `x@m#code`), creator included; nothing wakes
  it up through this thread any more (participations, unreceived Ariane, open requests of the
  thread), a mandate it held is lifted, a system line traces the gesture. Refusals: archived
  thread, the human. Operator only.
- `GET  /v2/ui/threads/{thread_id}/candidats`: whom to invite: the open sessions that are
  not participants (name = role otherwise code, full address), then the agents without an
  open session (fallback: the whole agent), each with `avertissement` (will not be woken up,
  paused, without session). Operator only.
- `POST /v2/ui/threads/{thread_id}/participants` `{participant, history?}`: the user brings
  in a session (`x@m#code`) or an agent; the human signs if they are the only declared one,
  otherwise the operator. System line « X invité par H (par l'interface) », Ariane
  invitation; returns `avertissement`. Refusals: archived thread, already a participant.
  Operator only.
- `POST /v2/ui/threads/{thread_id}/join`: the human joins a thread: participant at agent
  level with the WHOLE history (`reads_from` 0), system line « <humain> s'est joint au fil ».
  Reserved to the operator without a session (an agent goes through a participant of the
  thread); idempotent (already a participant: 200, nothing written); refusals: archived
  thread, closed thread (the reopen door is quoted).
- `POST /v2/ui/question/{request_id}/cloture`: closes an outdated question: withdrawal
  signed by the human, system line in the thread. Operator only.
- `POST /v2/ui/sessions/{session_id}/compacter` `{thread_id?}`: "ask to compact" a
  session. No tool compacts from outside: the request goes to the user ("For You",
  `compactages`) and one line to the session (Ariane thread); traced in `actions`. An already
  open request is returned (`deja`). Operator only.
- `GET  /v2/ui/sessions`: the « Sessions » view: open ones and those ended less than 7 days
  ago, whatever their threads, with their way of ending (`processus`, `agora_seul`, `non`).
  Operator only.
- `POST /v2/ui/sessions/terminer` `{sessions: [id]}`: terminate in batches, one result per
  session. Operator only.
- `POST /v2/ui/sessions/relais` `{sessions: [id]}`: hand off in batches, one after the
  other, 10 sessions at most. Operator only.
- `GET|PUT /v2/ui/reglages/releve-auto` `{actif?, seuil?}` and
  `PUT /v2/ui/sessions/{id}/releve-auto` `{exclue}`: the automatic handoff above a context
  threshold (`releve_auto.py`).
- `POST /v2/ui/actions/{action_id}/cloture` `{etat: faite|annulee}`: the user closes a
  compaction request. Operator only. The measurement showing the context dropping also closes
  it.
- `POST /v2/ui/postes/parcourir` `{machine, outil, chemin?, relire?}`: the folder browser
  of "spawn…": the subfolders of a folder of the machine, under its roots only.
- `PUT  /v2/ui/reseau/couleur` `{repo, slot}`: sets the scene color of a repository in the
  « Réseau » view (palette slot 0 to 13), signed by the interface and timestamped; the
  automatic assignment lives in the database (`repo_colors`), no longer in the YAML. Or
  `{repo, couleur}`, a free color `#rrggbb` that takes precedence over the slot; a slot
  erases it. Operator only.

Everything else goes through the v2 API itself, with the cookie (`auth.require_machine`):
`GET /v2/pulse`, `/v2/threads`, `/v2/threads/{id}` (+ `/messages`, `/decisions`),
`/v2/admin/*`. The interface reads what the operator reads, approves or refuses a code,
revokes a machine; it writes on behalf of the human agent (questions, messages and thread
opening, see "For You" above), without ever declaring a session; on behalf of the signed-in
user (their human row, their login). The code, the cookie and the attempt limit:
`interface.py`. No token is served to the browser.

This module used to be a single file, split here into a package by responsibility:
- `statique.py`: the page, its JS modules, fonts, vendored libraries (KaTeX, Mermaid, 3D
  bundle) and the PWA;
- `acces.py`: the state of the lock, sign-in and sign-out;
- `lectures.py`: « Réseau » view, Ariane thread, "For You", recents, silent sessions,
  account quotas (header);
- `gestes.py`: answer, write or open a thread, participants, close, spawn and terminate a
  session;
- `_commun.py`: `load_thread`/`not_found_thread`, shared by `lectures` and `gestes`.
"""

from fastapi import APIRouter

from . import access, operations, reads, passkeys, auto_successor, static_files, telemetry

router = APIRouter()
router.include_router(static_files.router)
router.include_router(access.router)
router.include_router(passkeys.router)
router.include_router(reads.router)
router.include_router(operations.router)
router.include_router(auto_successor.router)
router.include_router(telemetry.router)
