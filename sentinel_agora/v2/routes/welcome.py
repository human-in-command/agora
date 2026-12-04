"""A session's welcome sheet (§2.4 and §3.6 of the design).

`GET /v2/sessions/{id}/welcome` returns a short text, made to go as is into the context of
a starting agent (Claude Code's `SessionStart` hook prints it); `?format=json` returns the
same data structured, plus the text. `?court=true` (the Claude hook, outside startup:
resume, `/clear`, compaction) returns the same sheet without the command list, with a
pointer in its place: reinjecting it cost at each resume (~25,000 characters with the
spec). The served rules, a few lines, stay (after `/clear`, the session no longer has those
from startup).

Beyond ~10,000 characters, Claude Code only shows a 2 KB preview of the hook's output. The
sheet fits in `presentation/fiche.FICHE_MAX`, both `commande` and `api` (guard:
`test_fiche_legere.py`).

Content, in order:
- who I am for Agora (identity, session, wake-up mode: DEDUCED from what delivers to the
  session, `domain/pulse.reveil`, with the reason when it is polling). The only identity line
  of the welcome (the connector no longer prefixes its own to a received sheet), so it
  carries the session number and the tool's label;
- the birth (`services/accueil._naissance`), right after: « Naissance : lancée par X depuis
  le fil F …, modèle M (sa source) », a session's handoff, the resumption of a conversation,
  or « ouverte à la main ». A spawned session is attached at its declaration (`action`): its
  sheet already knows it;
- a session opened by hand without a role (and only that one: never a spawned session or a
  successor) has, instead of the birth, a block (« ta session n'a pas de role, c'est ton nom
  dans Agora ») with the exact command to set it (and `AGORA_ROLE` for later startups). It
  comes AFTER the identity line (before, the order to rename went out before the session
  knew who it was); then my declared presence, only when stated;
- the gesture "ask the user a question", with the command ready to copy (reminded eleven
  times in four days: the form was nowhere within reach of a starting agent);
- no more relaunch question (removed on the user's decision);
- a section with nothing to say does not appear (no more « Fils frais : aucun. », « Ce qui
  t'attend : rien. », « Fil d'Ariane : rien de nouveau. », « Ta présence : non dite »);
- the threads whose invitation was waiting for my first session (« le fil #N t'attend
  depuis JJ/MM HH:MM (invité par X) »): the session entered them at its declaration;
- my open threads, as an orientation view: the **fresh** ones first (`palier_of`, with their
  mandate), then the other open ones I take part in, compact; then « À lire »: one line with
  the messages not yet received in each thread, all levels together, with the command that
  reads them. It replaces the « N non reçus » of the threads, the mini-state and the « Ce qui
  t'attend » count (requests · inbox · unread), which the agents of welcome trial no. 2 did
  not tell apart; the inbox arrives on its own, it is no longer mentioned;
- the open requests addressed to me, with my status; the sheet marks them received;
- my unreceived Ariane entries; consulting them marks them received;
- the conduct rules (`rules.md`): only those marked `[fiche]`, the others being reminded at
  the gesture; those marked `[socle]` (who is in charge, in order) on one line, after the
  birth;
- the pointer to the condensed API spec (`GET /v2/capabilities.md`, generated from the code
  by `selfdoc.markdown`) and to its schemas (`GET /v2/openapi.json`). The spec is no longer
  embedded (it brought the sheet to 55,000 characters, which ZCode's hook cut at 32,768
  bytes: it received an empty sheet); the watch line, the only conduct that cannot be derived
  from the routes, stays next to the pointer, once;
- access: headers, reading, and the ready-to-use "write" command in raw text (heredoc,
  token read from its file, session by its code), then the JSON form for optional fields.

`?acces=commande`: the session has the `agora` command (its machine's connector answers;
the hook checks it before asking for the sheet). Each gesture is said there as a command
(`agora role`, `agora question`, `agora statut`…), the list of main commands generated from
their grammar (`selfdoc.commandes_principales`) replaces the pointer to the spec, and the
access section has neither token nor curl any more. `api` (default) remains the sheet of a
machine without the command (no connector, or older client).

Choices settled here, the design being silent [choice]:
- a session only reads its own sheet (`{id}` = `X-Agora-Session`, otherwise 403
  `autre_session`, like the inbox);
- listed threads: participant, open thread (a deliberately closed thread, even fresh, is
  closed: its conclusion is in the register); at most `SHOWN` threads shown in all, fresh
  first then other open ones, the rest as a number with the route that lists everything;
- inbox count: the acknowledged cursors **of this session** (the semantics of the inbox,
  not of the agent), read after the sheet's own effects: the listed Ariane entries are
  acknowledged by the read, the inbox will not deliver them again;
- unreceived: at the agent's scale (all its sessions), see `db/welcome.py`;
- listed requests and Ariane entries: marked received in the session's **effective mode**
  (§1.5: its deduced wake-up mode if a deliverer is listening, otherwise `sondage`; read at
  that instant). For a starting session, its deliverer is not there yet: it is `sondage`,
  and that is true, the agent pulled its sheet. The first receipt is the authoritative one
  (set the same way as the inbox acknowledgement, `db/delivery.py`);
- listed Ariane entries: the inbox's Ariane cursor advances to the last one listed (never
  backwards): the deliverer (the connector) that takes the session right after does not push
  them a second time. The message cursor is not touched: a listed request can still be pushed
  by the deliverer, its receipt remains the first;
- times in Paris time; "ago" durations rounded.

The reads and writes of acknowledgements live in `services/accueil.py`, the text rendering
in `presentation/fiche.py`: this route only keeps the authentication dependency, the
reading of query parameters and the assembly of the response. It no longer touches `..db`.

`GET /v2/sessions/{id}/accueil` returns the welcome the session received, as its machine's
connector served it to the tool and pushed it
(`PUT /v2/poste/sessions/{id}/accueil`, `routes/postes.py`), not a recomposed sheet:
`agora fiche --servie`.
"""

from typing import Literal

from fastapi import APIRouter, Depends, Query, Request
from fastapi.responses import PlainTextResponse

from .. import context
from ..compat import routes as v3
from ..actor import from_session
from ..auth import SessionAuth, own_session, require_session
from ..services import welcome as welcome_svc
from ..services import served_welcomes as welcomes_svc
from ..presentation import welcome_sheet as welcome_sheet_mod

router = APIRouter()

SHEET = "/api/v3/sessions/{session_id}/welcome"
SERVED = "/api/v3/sessions/{session_id}/served-welcome"


@router.get(SHEET, tags=["clients"])
async def welcome(session_id: int, request: Request,
                  format: Literal["text", "json"] = Query("text"),
                  short: bool = Query(False),
                  access: Literal["api", "command"] = Query("api"),
                  lang: Literal["fr", "en"] | None = Query(None),
                  s: SessionAuth = Depends(require_session)):
    """La fiche d'accueil de SA session : identite, le geste « poser une question
    à un humain », fils ouverts (frais puis autres), ce qui est a lire, demandes, regles, renvoi a la spec de l'API
    (`GET /v2/capabilities.md`, plus embarquee), acces.
    `?court=true` : sans la liste des commandes (reprise, compactage : la
    session l'a recue au demarrage), un renvoi a sa place ; les regles
    servies y restent.
    `?acces=commande` : les gestes par la commande `agora` (le connecteur de
    la machine) et la liste des commandes au lieu du renvoi a la spec et des
    curl ; `api` (defaut) : une machine sans la commande.
    `?lang=en|fr` : langue de la fiche (defaut : `interface.lang`).
    `?format=json` rend en plus les donnees structurees."""
    own_session(session_id, s)
    court, acces = short, v3.stored_value("welcome.access", access)
    cfg = context.current()
    # `lang` stays accepted (older callers pass it): the sheet is written in
    # English whatever it says.
    data = await welcome_svc.build(
        request.app.state.db, cfg, from_session(s), s.row, court, acces,
        str(request.base_url).rstrip("/"))
    text = welcome_sheet_mod.text(data, court, acces)
    if format == "json":
        return v3.contract("GET", SHEET, {**data, "text": text})
    return PlainTextResponse(text)


@router.get(SERVED, tags=["clients"])
async def served_welcome(session_id: int, request: Request,
                        s: SessionAuth = Depends(require_session)):
    """L'accueil que SA session a recu a son demarrage, a l'octet
    pres — le texte que le connecteur de sa machine a servi a l'outil (la
    fiche, ou la courte, ou une ligne si meme la courte depassait le plafond
    de l'outil), pas la fiche recomposee maintenant (`GET
    /v2/sessions/{id}/welcome`). Rend `texte`, `outil`, `source`,
    `caracteres`, `octets`, `plafond_caracteres`, `plafond_octets` (0 :
    inconnu), `courte` et `servi_le`. Une session ne lit que le sien (403
    `autre_session`) ; 404 `accueil_non_servi` si le connecteur n'en a pas
    pousse. Cote commande : `agora fiche --servie`."""
    own_session(session_id, s)
    return v3.contract("GET", SERVED, await welcomes_svc.of_session(request.app.state.db, session_id))
