"""Sessions: declaration, detachment, and pulse `GET /v2/pulse` (§1.5 and §2.4 of the design).
The relaunch question and its route (`POST /v2/sessions/{id}/relaunch`) are gone (the
user's decision); after a crash, the session is re-invited into its threads.

- `POST /v2/sessions` (token alone): the 4-field identity is declared here, once. The
  machine is the token's one; a contrary machine announced by the client (`X-Agora-Machine`
  or `machine` in the body) is refused with 409 `machine_contraire` [choice]: the identity
  catches the mistake, it does not silently correct it. The other v1 identity headers are
  ignored. Optional `systeme` `{os, version, noyau, arch, wsl, shell}`: the system is set on
  the machine (the last declarer wins), the shell on the session; unreadable, it is discarded
  (`ignored`), never refused. Optional `action`, the number of the spawn action the session
  is born from (the connector knows it before the key, which the machine only returns with
  the result). The session is attached to it right at its declaration (the spawn's role,
  entry into the originating thread, takeover of the old one for a handoff) if the action
  gives birth to it (`domain/lancement.raison_naissance`); otherwise `action` is ignored (a
  line in the server log), and the attachment happens through the key, as before.
- **Deduced wake-up mode** ("the wake-up comes from the delivered client, not from the
  configuration"). `agent_types` now only says which types are admitted: a disabled type
  (`false`) is refused (422 `type_coupe`), an absent type too (422 `type_inconnu`). At
  declaration, the server SETS a mode (`wake_mode`, `domain/pulse.mode_a_la_declaration`):
  `sondage` (polling) for an application machine or a client that reads by itself (adapter
  `sondage`, `api`), `poussee` (push) otherwise: the client that declares brings a deliverer
  (the machine's connector serves it, and only does so on `poussee`; it takes the mode of its
  acknowledgements from it). Views, pulse and welcome sheet show the DEDUCED mode
  (`domain/pulse.reveil`: the connector's declaration, otherwise a beating deliverer,
  otherwise the set mode), with `reveil` (source, means or reason). The mode is not
  announced; a re-attachment (same `session_key`, open session) never changes the adapter or
  the mode already set.
- **Name derived by Agora** (decision): for every type except `application`, the name is
  `<repo>-<tool>` (`naming.nom_derive`); a different announced name is **ignored** and
  reported in `ignored`. The `application` type keeps a free, mandatory name.
- `require_session`: the dependency of every route that acts on behalf of a session
  (`X-Agora-Token` + `X-Agora-Session`). `SessionAuth` and `require_session*` live in
  `auth.py` (authentication base, just like `MachineAuth`); this route imports them like the
  others. The business sequence of each gesture (declaration, patch, candidates, detachment,
  pulse, `recipients_status`) lives in `services/sessions.py`; this route validates the
  input, builds the authorization and returns the view; it no longer touches `..db`.
- **The operator has no session**: a declaration with an operator token is refused (403
  `operateur_sans_session`), and a session is never used with an operator token. So no agent
  identity carries the operator right. The routes where the operator has a right (read
  everything, delete) take `require_session_or_operator`: operator token alone, or agent
  session as everywhere.
- `DELETE /v2/sessions/{id}`: a session only acts on itself (`{id}` = `X-Agora-Session`,
  otherwise 403 `autre_session`) [choice].
- **A session's code and role**: each session receives at creation a short pronounceable
  code (5 letters, unique across the whole database); `X-Agora-Session` accepts the number OR
  the code. The role (one line, 60 characters at most, secret guard without escape hatch) is
  set at declaration (`role`) or changed by the session itself
  (`PATCH /v2/sessions/{id} {"role": ...}`, `null` erases it). A session that no longer
  knows which one it is calls `GET /v2/sessions/candidates` (machine token, no session): its
  living sisters, with their codes, roles and 3 latest messages.
- **The role, the session's everyday name**: unique among the OPEN sessions of the same
  agent, compared without case or accents (`identities.normaliser_role`). `PATCH` of a role
  carried by a sister: 409 `role_deja_pris`, which names the session carrying it. At
  declaration, a taken role is not set and the response says so in `ignored` (the declaration
  never fails because of a role: the hook must not leave the session without an identity); a
  re-attachment does not replace the role the session gave itself. The role serves as an
  address: `handle#role` (see `db/threads.resolve_participant_ref`).
- **Declared presence**: `PATCH /v2/sessions/{id}
  {"presence": "disponible"|"occupee"|"absente", "presence_note": "…"}`: `presence: null`
  erases everything, `presence_note: null` erases the note; the note fits on one line, 120
  characters at most, secret guard without escape hatch. The time it was set (`presence_at`)
  is returned. Exposed in the pulse, a thread's view (participants) and the welcome sheet;
  never passed on to a takeover or a handoff.
- `GET /v2/pulse`: machines -> agents -> open sessions, with the derived state of each
  session (`domain/pulse.py`: `a_l_ecoute`, `occupee`, `injoignable`, `inactive`), its
  deduced wake-up mode (`reveil`) and effective mode, its last read (`last_read_at`: inbox
  served or acknowledgement), its last pulse and the number of threads it listens to.
  Paginated by agent. Readable by an agent session or by the operator without a session (the
  user's interface). Also returns the window (`window_s`), the expiry delay
  (`expire_after_h`) and the thresholds per type (`sessions_by_type`). No more `now`: it
  changed at each read, so the 304 of pulse reads was dead; the interface reads the server's
  time in the `Date` header of each response (`noyau-pur.js`, `noterHorlogeServeur`) and
  derives from it the age of each sign of life.
- `recipients_status`: the state of each recipient of a message, returned at write time
  (`routes/messages.py`); now lives in `services/sessions.py`.

Choices settled here for the pulse, the design being silent [choice]:
- an agent's state (`state`) is the best of its open sessions, and `sans_session` if it has
  none; ended sessions are only counted (`sessions_ended`), the tree only shows open ones;
- a session that is not listening has `last_seen_at`, its last call, as sign of life;
  without a call beyond the threshold of its type (`sessions.by_type`; whatever its mode),
  it is `inactive`, the last of the states: probably closed without saying so;
- `recipients_status[].live`: true if a session of the agent is listening (the message is
  delivered to it now). A polling agent is not `live`: it will read at its next call. A
  human recipient is never `live` (they have no session), but their `interface` state and
  their line tell the truth: they will read in "For You", their messages are not left
  hanging;
- recipients: those of the request if there is one, otherwise all the other participants of
  the thread;
- the threads a session listens to are those of its agent (non-archived, of which it is a
  participant): the number is the same for each.
"""

from typing import Literal, Optional

from fastapi import APIRouter, Body, Depends, Query, Request, Response
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field

from .. import actor, context, doc_declaration
from ..compat import routes as v3
from ..auth import (MachineAuth, SessionAuth, operator_without_session, own_session,
                    require_machine, require_session, require_session_or_operator)
from ..pagination import PageParams, decode_offset, offset_page, page_params
from ..services import launch as launch_svc
from ..services import sessions as sessions_svc
from ..services.sessions import recipients_status  # noqa: F401 -- re-export (routes/messages.py)

router = APIRouter()

# `SessionAuth`, `require_session`, `require_session_or_operator`,
# `operator_without_session`, `own_session` (formerly `_own`) and `SESSION_HEADER` live in
# `auth.py`, the authentication base, just like `MachineAuth` (imported above). The business
# sequence of each gesture lives in `services/sessions.py` (imported above).
MACHINE_HEADER = "X-Agora-Machine"


# -- declaration ---------------------------------------------------------------

class DeclareBody(BaseModel):
    # The complete body example, read by openapi.
    model_config = ConfigDict(json_schema_extra={"examples": [doc_declaration.EXEMPLE]})
    # The 3 declared fields are optional for pydantic: their absence is a business refusal
    # (`identite_incomplete`, with `missing`), not a `champ_invalide`.
    agent_type: Optional[str] = None
    name: Optional[str] = None
    repo: Optional[str] = None
    session_key: Optional[str] = Field(None, min_length=1, max_length=200)
    adapter: Optional[str] = Field(None, max_length=40)
    # What the session is working on, in one short line.
    role: Optional[str] = Field(None, max_length=500)
    # Push pause. Absent: nothing changes; true: set it (the `PreCompact` hook shim,
    # `agora cale claude pause`); false: lift it (the `SessionStart` hook passes it at each
    # session start: resume, compaction; resuming after compaction is automatic).
    push_paused: Optional[bool] = None
    pid: Optional[int] = Field(None, ge=1)
    cwd: Optional[str] = Field(None, max_length=4096)
    # Normalized primary git remote (`host/owner/repo`) and main git root path
    # (for linked worktrees, the main repository root). Optional and informative.
    remote: Optional[str] = Field(None, max_length=512)
    repo_root: Optional[str] = Field(None, max_length=1024)
    # Never a source: only compared with the token's machine.
    machine: Optional[str] = None
    # The machine's system (set on the machine) and the session's shell. Informative: unreadable,
    # it is discarded (`ignored`), never refused.
    system: Optional[dict] = None
    # The number of the spawn action the session is born from, when the connector knows it. It is
    # attached to it right at declaration (role, originating thread) if the action gives birth to
    # it; otherwise ignored, never refused.
    action: Optional[int] = Field(None, ge=1)


@router.post("/api/v3/sessions", tags=["agents", "clients"], description=doc_declaration.description())
async def declare_session(request: Request, body: DeclareBody,
                          m: MachineAuth = Depends(require_machine)):
    """Declarer SA session, avec le seul jeton de la machine (jamais l'operateur).
    Identite a 4 champs ; le nom derive par Agora, le reveil fixe par type ; `session_key` rattache la session existante."""
    if m.is_operator:
        raise operator_without_session(m)
    body = v3.stored_body("POST", "/api/v3/sessions", body)
    status, content = await sessions_svc.declare_value(
        request.app.state.db, context.current(), m.machine_id, m.machine, m.kind,
        body, request.headers.get(MACHINE_HEADER, ""))
    return JSONResponse(status_code=status,
                        content=v3.contract("POST", "/api/v3/sessions", content))


# -- a session's settings (role; push pause) -------------------------------------------

class SessionPatchBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    role: Optional[str] = Field(None, max_length=500)
    # true sets the push pause, false lifts it.
    push_paused: Optional[bool] = None
    # Declared presence; null erases (with its note).
    presence: Optional[Literal["available", "busy", "away"]] = None
    # One line, 120 characters at most; null erases it.
    presence_note: Optional[str] = Field(None, max_length=500)


@router.patch("/api/v3/sessions/{session_id}", tags=["agents"])
async def patch_session(session_id: int, request: Request, body: SessionPatchBody,
                        s: SessionAuth = Depends(require_session)):
    """Regle SA session ; un champ absent ne change rien, un corps sans champ
    changeable est refuse.
    - `role` : le nom d'usage de la session, son adresse `handle#role` ; une
      ligne, 60 caracteres au plus, unique parmi les sessions ouvertes de
      l'agent, sans casse ni accents (sinon 409 `role_deja_pris`), garde
      anti-secrets sans echappatoire ; `null` ou vide l'efface.
    - `push_paused` : true suspend la poussee (les messages s'accumulent sans
      etre accuses), false la leve ; le prochain demarrage de la conversation
      la leve aussi.
    - `presence` (`disponible`, `occupee`, `absente` ; `null` l'efface avec sa
      note) et `presence_note` (une ligne, 120 caracteres au plus) : montrees
      dans le pouls, les fils et la fiche, jamais transmises a une releve."""
    own_session(session_id, s)
    stored = v3.stored_body("PATCH", "/api/v3/sessions/{session_id}", body)
    stored.model_fields_set = body.model_fields_set
    return v3.contract("PATCH", "/api/v3/sessions/{session_id}", await sessions_svc.patch_row(
        request.app.state.db, context.current(), session_id, s.row.handle, stored))


class SessionEffortBody(BaseModel):
    """Le nouveau niveau de raisonnement de SA session — même
    champ que le lancement (`LancerIn.raisonnement`), obligatoire (un
    changement sans niveau ne veut rien dire)."""

    model_config = ConfigDict(extra="forbid")
    reasoning: str = Field(..., min_length=1, max_length=40)


@router.post("/api/v3/sessions/{session_id}/effort", tags=["agents"])
async def put_effort(session_id: int, request: Request, body: SessionEffortBody,
                       s: SessionAuth = Depends(require_session)):
    """Change l'effort de SA session (brique D), pris au tour
    suivant : une action `agora/session.effort.set` part au poste de la
    session, la ligne du fil dit le changement sans réveiller personne, et
    la pastille suit au tour rendu. ZCode seulement à chaud (l'outil vérifie
    le niveau contre le modèle servi) ; claude-code le pose à son lancement,
    cursor le tient au modèle (422 `raisonnement_non_permis`). Refus : 403
    `autre_session` (le geste ne vise qu'elle-même), 409 `session_close`,
    `actions_coupees`, `pas_de_poste`. Rend l'action
    (`{id, etat, session_id}`)."""
    own_session(session_id, s)
    return v3.contract("POST", "/api/v3/sessions/{session_id}/effort", await launch_svc.changer_effort(
        request.app.state.db, context.current(), actor.from_session(s), session_id,
        body.reasoning))


# -- "who am I" -------------------------------------------------------------------------

@router.get("/api/v3/sessions/candidates", tags=["agents"])
async def who_am_i(request: Request, response: Response,
                   agent_type: Optional[str] = Query(None, max_length=40),
                   repo: Optional[str] = Query(None, max_length=100),
                   p: PageParams = Depends(page_params),
                   m: MachineAuth = Depends(require_machine)):
    """Les sessions vivantes (non closes) de cette machine — filtrees par
    `agent_type` et `repo` (normalise comme a la declaration) —, les plus
    recentes d'abord, avec leur code, leur role, leur adapter et leurs 3
    derniers messages : de quoi se reconnaitre quand on ne sait plus quelle
    session on est. Jeton machine, sans session : l'operateur n'a pas
    d'identite, il ne voit rien."""
    offset = decode_offset(p.after)
    items, total = await sessions_svc.list_candidates(
        request.app.state.db, context.current(), m.machine_id, agent_type, repo,
        p.limit, offset)
    return v3.contract("GET", "/api/v3/sessions/candidates",
                       offset_page(response, items, total, offset))


# -- handoff -----------------------------------------------------------------------------

class HandoffNoteBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # The served ceiling (`relais.passation_max`) is checked by the service, with a refusal that
    # states the length; this one is only the wide guard.
    note: str = Field(..., max_length=200_000)


@router.post("/api/v3/sessions/{session_id}/handoff-note", tags=["agents"])
async def handoff_note(session_id: int, request: Request, body: HandoffNoteBody,
                    s: SessionAuth = Depends(require_session)):
    """Deposer SA passation quand un relais l'attend :
    Markdown, borne (`messages.content_max` moins la consigne de la releve),
    garde anti-secrets. La releve est lancee aussitot. Rend `{relais,
    ligne}` ; si la releve ne peut plus partir, `relais.etat` est
    `abandonne` (la passation est gardee). Refus : 404 `pas_de_relais`, 409
    `passation_deposee`, `relais_abandonne`, `relais_fait`, 422
    `passation_vide`, `champ_invalide`."""
    own_session(session_id, s)
    from ..services import handoffs as handoff_svc
    return v3.contract("POST", "/api/v3/sessions/{session_id}/handoff-note", await handoff_svc.deposit(
        request.app.state.db, context.current(), session_id, body.note, s.row.handle))


# -- detachment ----------------------------------------------------------------------------

class DetachBody(BaseModel):
    reason: Optional[str] = Field(None, max_length=200)


@router.delete("/api/v3/sessions/{session_id}", tags=["clients"])
async def detach(session_id: int, request: Request,
                 body: Optional[DetachBody] = Body(None),
                 s: SessionAuth = Depends(require_session)):
    """Terminer SA session, motif facultatif (rendu, pas stocke).
    Une session n'agit que sur elle-meme."""
    own_session(session_id, s)
    return v3.contract("DELETE", "/api/v3/sessions/{session_id}", await sessions_svc.detach_session(
        request.app.state.db, context.current(), session_id,
        body.reason if body else None))


# -- pulse ----------------------------------------------------------------------------------

@router.get("/api/v3/pulse", tags=["agents"])
async def pulse(request: Request, response: Response,
                machine: Optional[str] = Query(None), agent: Optional[str] = Query(None),
                p: PageParams = Depends(page_params),
                s: SessionAuth = Depends(require_session_or_operator)):
    """Le pouls : machines -> agents -> sessions ouvertes, avec l'etat de chaque
    session (`a_l_ecoute`, `occupee`, `injoignable`, `inactive`), son mode de
    reveil (deduit de ce qui la livre, detail dans `reveil`) et son mode
    effectif, sa presence, sa derniere lecture et son dernier pouls. Pagine par
    agent (tri : machine, puis nom). L'operateur le lit aussi, sans session.
    Seulement les agents de l'utilisateur au nom de qui l'appelant agit (ceux
    de ses machines, et sa ligne humaine)."""
    offset = decode_offset(p.after)
    items, total, extra = await sessions_svc.pulse_list(
        request.app.state.db, context.current(), machine, agent,
        p.limit, offset, user_id=s.machine.user_id)
    body = offset_page(response, items, total, offset)
    body.update(extra)
    return v3.contract("GET", "/api/v3/pulse", body)
