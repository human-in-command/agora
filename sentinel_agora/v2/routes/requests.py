"""Requests and their statuses (§1.4, §2.4, §2.6, §3.1 of the design).

A request is a message (`kind = 'demande'`) written with the `request` field
(`POST /v2/threads/{id}/messages`, see `routes/messages.py`). It creates one
`request_statuses` row per recipient. After that, **no message** is added to the thread when
a status advances:

- **received**: set by the inbox acknowledgement (`POST /v2/sessions/{id}/receipts`), with
  its mode; this module only reads it;
- **in progress** (optional estimate) and **done** (mandatory result line):
  `POST /v2/requests/{mid}/status`, by the recipient. The recipient is a full identity: the
  targeted session (or the one that succeeded it by relaunch: its row is passed on to it), or
  any session of the agent for an agent-level row (rows older than v15, agent without an open
  session at the time of the request).

Rendering, one row per recipient, as JSON and as text (`line`), Paris times:
`lien-claude — recu 18:02 (poussee) · en cours 18:03 (≈10 min) · fini 18:15 : « tests verts »`.

Choices settled here, the design being silent [choice]:
- **done before in progress: accepted**. A short task should not need two calls; the line
  then says « fini » without « en cours » (`started_at` stays null);
- **in progress repeated** (before done): accepted, keeps the first time; a given estimate
  replaces the previous one, an omitted estimate keeps it;
- **done repeated**: 409 `deja_fini`, the first result is the authoritative one; **in
  progress after done**: 409 `retour_arriere` (§2.6);
- `eta_minutes` with `fini`, or `result` with `en_cours`: 422 `champ_invalide` (nothing is
  half set); `result` goes through the secret guard, without escape hatch;
- deleted request: its status no longer moves (409 `demande_supprimee`), and it leaves the
  "open" lists; closed or archived thread: the status can no longer be set (the user's
  decision: 409 `fil_ferme` or `fil_archive`, like writing);
- recipients: the author does not designate themselves (422 `champ_invalide`),
  `recipients: []` is refused (422 `champ_invalide`), a duplicate counts once;
  `question: true` targets a HUMAN of the thread: without `recipients`, the only human of the
  thread, 422 `destinataire_requis` (with the list) if there are several, 422 `sans_humain`
  if there is none; with `recipients`, a recipient who is not a human is refused (422
  `champ_invalide`); without `recipients`, all the other participants, and if there are none
  (the author is alone): 422 `sans_destinataire`. Resolved into sessions
  (`threads.in_thread`: `#code`, or the only open session covered by the participation, 409
  `session_a_preciser` if there are several, agent level if there is none); targeting a
  sister session is allowed, only one's own session is refused. Without `recipients`, each
  participation row of the others gives its identity (an agent-level row stays at agent
  level);
- the line renders the name (the user's form), the JSON the full handle; the time is `hh:mm`
  in Paris, preceded by `DD/MM` if it is not the same day;
- lists: chronological (the oldest has been waiting the longest), `state=ouvertes` by
  default, offset pagination.
"""

from typing import Literal, Optional

from fastapi import APIRouter, Depends, Query, Request, Response
from pydantic import BaseModel, ConfigDict, Field

from .. import clock, context
from ..pagination import PageParams, decode_offset, offset_page, page_params
from .. import actor
from ..domain.request_rules import decide_request_scope
from ..services import thread_access, requests
from ..auth import SessionAuth, require_session, require_session_or_operator
from .threads import readable
from types import SimpleNamespace
from ..compat import routes as v3

router = APIRouter()

# The state and lateness rules of a request (`state_of`, `late_of`, `request_block`,
# `questions_items`…) and the composed views (reads) live in `services/requests.py`: this
# route builds the actor, calls the service, returns the view.


async def _in_scope(db, thread_id: int, s: SessionAuth) -> bool:
    """The scope guard of a request's thread (`acces_fil.a_portee`)."""
    return await thread_access.in_scope(db, thread_id, s.agent_id, s.machine.user_id,
                                    s.session_id)


# -- re-read a request --------------------------------------------------------------------

@router.get("/api/v3/requests/{message_id}", tags=["agents"])
async def get_request(message_id: int, request: Request,
                      s: SessionAuth = Depends(require_session_or_operator)):
    """Une demande precise, par l'id de son message : le message (meme vue que
    dans le fil) avec son bloc `request` — une ligne d'etat par destinataire —
    et le fil qui la porte. Lecture seule, memes droits que la lecture du fil.
    Le corps de la question (`options`, `recommandee`), sa `reponse` (choix,
    texte, heure, auteur — la premiere fait foi) et son `retrait` (raison,
    heure, auteur) s'y lisent, null tant qu'ils ne sont pas. Une demande
    supprimee se relit (sa tombe)."""
    db = request.app.state.db
    what = ("Lister les demandes d'un fil : GET /v2/threads/<id>/requests, "
            "ou les siennes : GET /v2/me/requests.")
    m = await requests.load(db, message_id, what_to_do=what)
    # Out of reach, the request is unknown (not « Aucun fil N »).
    decide_request_scope(message_id, await _in_scope(db, m.thread_id, s), what_to_do=what)
    t, me = await readable(db, m.thread_id, s)
    return v3.contract("GET", "/api/v3/requests/{message_id}", await requests.full_view(db, m, t, me, s.agent_id, s.session_id,
                                       lecteur=s.machine.user_id))


# -- a request's recipients (called by POST .../messages) ---------------------------------

class RequestSpec(BaseModel):
    model_config = ConfigDict(extra="forbid")
    recipients: Optional[list[str]] = None
    # A question to a human of the thread. Without `recipients`, the human is the only one of the
    # thread (several: 422 `destinataire_requis`); with them, the recipients must be humans.
    question: bool = False
    # Structured question asked to a human, optional. The number (6 at most) is guarded by
    # `check_question`, which says it in French with the number received.
    options: Optional[list[str]] = None
    recommended: Optional[int] = None
    # An announcement: the request targets the whole team of the team thread, without
    # `recipients` or `question`; only the liaison of an opening availability may post it (403
    # `annonce_ecoute_seule` for a listen-only liaison).
    announcement: bool = False
    # Pre-flight when an open question already exists in the thread for the targeted human: the
    # agent explicitly chooses to replace one or more old questions (`remplace`) or to add up
    # (`en_plus`).
    replaces: Optional[list[int]] = None
    additional: bool = False
    # Systematic self-containedness pre-flight on `agora question` (`question: true`): the agent
    # explicitly confirms that its question stands on its own outside the thread
    # (`confirmer: true`).
    confirm: bool = False


# The bounds and guards of a request live under services/ (`demandes`).


# -- set in progress / done ---------------------------------------------------------------

class StatusBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    state: Literal["in_progress", "done"]
    eta_minutes: Optional[int] = Field(None, gt=0, le=100000)
    result: Optional[str] = Field(None, max_length=300)


@router.post("/api/v3/requests/{message_id}/status", tags=["agents"])
async def set_status(message_id: int, request: Request, body: StatusBody,
                     s: SessionAuth = Depends(require_session)):
    """Dire ou j'en suis d'une demande adressee : `en_cours` ou `fini`, par le destinataire seulement.
    `en_cours` prend `eta_minutes`, `fini` une ligne de `result`. Une demande adressee a une
    session ne se pose que depuis elle (ou celle qui lui a succede par relance)."""
    body = v3.stored_body("POST", "/api/v3/requests/{message_id}/status", body)
    db = request.app.state.db
    # Scope before `pas_destinataire`: a request of an out-of-reach thread is unknown.
    decide_request_scope(message_id, await _in_scope(
        db, (await requests.load(db, message_id)).thread_id, s))
    # The gesture lives in the service.
    m, mine = await requests.set_status_value(db, context.current(),
                                          actor.from_session(s), message_id, body.state,
                                          body.eta_minutes, body.result)
    status, block = await requests.status_view_of(db, message_id, mine["id"], s.agent_id,
                                              s.session_id, lecteur=s.machine.user_id)
    return v3.contract("POST", "/api/v3/requests/{message_id}/status",
                       {"request_id": message_id, "thread_id": m.thread_id, "status": status,
                        "request": block})


# -- lists ---------------------------------------------------------------------------------

ListState = Literal["open", "all"]


def open_ones_only(state: ListState) -> bool:
    """The list filter of a request: `open` (default) or `all`, shared by the thread and
    "my requests".
    """
    return state == "open"


@router.get("/api/v3/threads/{thread_id}/requests", tags=["agents"])
async def thread_requests(thread_id: int, request: Request, response: Response,
                          state: ListState = Query("open"),
                          p: PageParams = Depends(page_params),
                          s: SessionAuth = Depends(require_session_or_operator)):
    """Les demandes du fil, chacune avec une ligne par destinataire. Memes droits
    que la lecture du fil, a partir de `reads_from`."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    offset = decode_offset(p.after)
    items, total = await requests.thread_listing(db, thread_id, me.reads_from if me else 0,
                                               open_ones_only(state), offset, p.limit,
                                               s.agent_id, s.session_id,
                                               lecteur=s.machine.user_id)
    return v3.contract("GET", "/api/v3/threads/{thread_id}/requests", offset_page(response, items, total, offset))


@router.get("/api/v3/me/requests", tags=["agents"])
async def my_requests(request: Request, response: Response,
                      state: ListState = Query("open"),
                      p: PageParams = Depends(page_params),
                      s: SessionAuth = Depends(require_session)):
    """Les demandes qui attendent cette session (les siennes, plus celles
    adressees a son agent entier ; pas celles d'une session soeur), avec leur
    statut ; `mine` : sa propre ligne."""
    db = request.app.state.db
    offset = decode_offset(p.after)
    items, total = await requests.my_listing(db, s.agent_id, open_ones_only(state), offset,
                                              p.limit, s.session_id,
                                              lecteur=s.machine.user_id)
    return v3.contract("GET", "/api/v3/me/requests", offset_page(response, items, total, offset))


# -- questions to humans, withdrawal --------------------------------------------------------


class RemovalBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: str = Field(..., max_length=300)


@router.post("/api/v3/requests/{message_id}/withdraw", tags=["agents"])
async def retire_request(message_id: int, request: Request, body: RemovalBody,
                         s: SessionAuth = Depends(require_session)):
    """Retirer SA demande, avec une raison obligatoire : depuis la session qui
    l'a ecrite, ou celle qui lui a succede par relance ou reprise ; pas une
    session soeur. La demande ne compte plus comme ouverte, son statut ne
    bouge plus, et une ligne systeme previent le fil."""
    db = request.app.state.db
    body = v3.stored_body("POST", "/api/v3/requests/{message_id}/withdraw", body)
    # The gesture lives in the service (untyped system line: no event for it in the closed list).
    m, raison, now, mid = await requests.withdraw_demand(
        db, context.current(), actor.from_session(s), message_id, body.raison)
    return v3.contract("POST", "/api/v3/requests/{message_id}/withdraw", {
        "request_id": message_id, "thread_id": m.thread_id,
        "retrait": {"raison": raison, "retire_a": now,
                    "retire_par": await requests.identity_of(db, s.agent_id)},
        "system_message_id": mid})


# -- announcement: take, give back ----------------------------------------------------------


@router.post("/api/v3/requests/{message_id}/take", tags=["agents"])
async def take_announcement(message_id: int, request: Request,
                            s: SessionAuth = Depends(require_session)):
    """Se porter volontaire pour une annonce (`request.announcement.state` :
    `open`, a prendre) : la liaison a l'ecoute de l'equipe. La prise est
    unique : la seconde recoit 409 `deja_prise` (« deja prise par … ») ;
    une liaison en ouverture seule, 403 `annonce_ouverture_seule` ; hors de
    l'equipe, 404. Rend `{request_id, thread_id, announcement}`."""
    return v3.contract("POST", "/api/v3/requests/{message_id}/take",
                       await requests.announcements.prendre(request.app.state.db, actor.from_session(s),
                                           message_id, lecteur=s.machine.user_id))


@router.post("/api/v3/requests/{message_id}/release", tags=["agents"])
async def release_announcement(message_id: int, request: Request,
                               s: SessionAuth = Depends(require_session)):
    """Rendre sa prise : l'annonce redevient a prendre. Le preneur seul (409
    `pas_preneur`) ; une annonce a prendre ne se rend pas (409 `a_prendre`)."""
    return v3.contract("POST", "/api/v3/requests/{message_id}/release",
                       await requests.announcements.rendre(request.app.state.db, actor.from_session(s),
                                          message_id, lecteur=s.machine.user_id))
