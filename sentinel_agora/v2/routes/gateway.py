"""The code gateway: the guest's routes and the creator's. Rules: `domain/passerelle.py`,
gesture: `services/passerelles.py`.

- **Guest** (`/v2/passerelle/...`, without a machine token, like `enroll`/`health`):
  `activer` exchanges the code for the guest token; the other routes require that token in
  `X-Agora-Passerelle`. NO other route accepts this token: it is neither a machine token
  (`auth.require_machine` refuses it as `jeton_inconnu`) nor a cookie. HTTPS mandatory
  (outside the local network), per-IP call limit on activation (`limites.par_ip`, the one of
  enrollment).
- **Creator** (`/v2/threads/{id}/passerelles...`): a participant of the thread: the human
  through the interface (their human row participates), or a participating session (the
  `agora passerelle` command).
"""

from typing import Optional

from fastapi import APIRouter, Depends, Query, Request
from fastapi.responses import Response
from pydantic import BaseModel, ConfigDict, Field

from ..compat import routes as v3
from .. import actor, context, limits
from ..auth import SessionAuth, require_session_or_operator
from ..domain import gateway as dp
from ..domain import doc_gateway as pdoc
from ..errors import AgoraError
from ..services import messages as smsg
from ..services import gateways as svc
from .threads import readable
from .ui._common import load_thread as ui_load_thread
from .ui.static_files import CSP, fichier

router = APIRouter()

ACTIVATE = "/api/v3/gateway/activate"
THREAD = "/api/v3/gateway/thread"
WAIT = "/api/v3/gateway/wait"
MESSAGES = "/api/v3/gateway/messages"
DOCUMENTS = "/api/v3/gateway/documents"
DOCUMENT = "/api/v3/gateway/documents/{doc_id}"
GATEWAYS = "/api/v3/threads/{thread_id}/gateways"
REVOKE = "/api/v3/threads/{thread_id}/gateways/{pid}/revoke"
REARM = "/api/v3/threads/{thread_id}/gateways/{pid}/rearm"
EXTEND = "/api/v3/threads/{thread_id}/gateways/{pid}/extend"


# -- the guest's page ------------------------------------------------------------------


@router.get("/passerelle", include_in_schema=False, tags=["interface"])
async def guest_page():
    """La page minimale de l'invite (le code est dans le fragment du lien)."""
    return fichier("passerelle/index.html", "text/html; charset=utf-8")


def _doc_served(body_text: str, media: str) -> Response:
    """The guest's documentation, generic (no code, no name, no thread); never indexed, never
    cached (its only variable, the public address, comes from the request).
    """
    headers_doc = {"Cache-Control": "no-store", "X-Robots-Tag": "noindex, nofollow",
                   "X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff",
                   "Referrer-Policy": "no-referrer", "Content-Security-Policy": CSP}
    return Response(body_text, media_type=media, headers=headers_doc)


@router.api_route(pdoc.PATH, methods=["GET", "HEAD"], include_in_schema=False, tags=["interface"])
async def guest_doc(request: Request):
    """The guest's guide (HTML): the link the inviter sends along with the code."""
    svc.check_https(request)
    return _doc_served(pdoc.page(svc.public_base(request)), "text/html; charset=utf-8")


@router.api_route(pdoc.PATH_MD, methods=["GET", "HEAD"], include_in_schema=False, tags=["interface"])
async def guest_doc_text(request: Request):
    """The same guide as raw Markdown (text), for an agent reading it with curl."""
    svc.check_https(request)
    return _doc_served(pdoc.public_doc(svc.public_base(request)), "text/plain; charset=utf-8")


@router.get("/static/passerelle/passerelle.js", include_in_schema=False, tags=["interface"])
async def script_guest():
    return fichier("passerelle/passerelle.js", "text/javascript; charset=utf-8")


@router.get("/static/passerelle/passerelle.css", include_in_schema=False, tags=["interface"])
async def guest_stylesheet():
    return fichier("passerelle/passerelle.css", "text/css; charset=utf-8")


# -- guest -----------------------------------------------------------------------------


class ActivateIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    code: str = Field(..., min_length=4, max_length=80)


class MessageIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    content: str = Field(..., min_length=1, max_length=40000)
    answer_to: Optional[int] = None


class DocumentIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    title: str = Field(..., min_length=1, max_length=400)
    content: str = Field(..., min_length=1)


def _token(request: Request) -> str:
    return request.headers.get(dp.HEADER, "")


@router.post(ACTIVATE, tags=["passerelle"])
async def activate(request: Request, body: ActivateIn):
    """Echange le code (usage unique) contre le jeton d'invite, rendu UNE
    fois : le garder pour tous les appels suivants (`X-Agora-Passerelle`)."""
    svc.check_https(request)
    limits.by_ip(request)
    db = request.app.state.db
    p, token = await svc.activate(db, body.code)
    base = svc.public_base(request)
    return v3.contract("POST", ACTIVATE, {"jeton": token, "entete": dp.HEADER,
                                          **await svc.lire(db, p, 0, base)})


@router.get(THREAD, tags=["passerelle"])
async def lire(request: Request, after: int = Query(0, ge=0)):
    """Le fil (messages d'id > `apres`, 100 au plus) et ses documents."""
    svc.check_https(request)
    db = request.app.state.db
    p = await svc.guest(db, _token(request))
    return v3.contract("GET", THREAD, await svc.lire(db, p, after, svc.public_base(request)))


@router.get(WAIT, tags=["passerelle"])
async def attendre(request: Request, after: int = Query(0, ge=0),
                   wait_s: float = Query(svc.WAIT_MAX_S, ge=0, le=svc.WAIT_MAX_S)):
    """L'attente longue : rend des qu'un message d'id > `apres` arrive, sinon
    au bout de `attente_s` (50 s au plus). Relancer en boucle."""
    svc.check_https(request)
    db = request.app.state.db
    return v3.contract("GET", WAIT, await svc.attendre(
        db, _token(request), after, wait_s, svc.public_base(request), request.is_disconnected))


@router.post(MESSAGES, status_code=201, tags=["passerelle"])
async def write_message(request: Request, body: MessageIn):
    svc.check_https(request)
    db = request.app.state.db
    p = await svc.guest(db, _token(request))
    data = v3.stored_body("POST", MESSAGES, body)
    mid = await svc.write_message(db, context.current(), p, data.contenu, data.reponse_a)
    return {"id": mid}


@router.post(DOCUMENTS, status_code=201, tags=["passerelle"])
async def deposit(request: Request, body: DocumentIn):
    svc.check_https(request)
    db = request.app.state.db
    p = await svc.guest(db, _token(request))
    data = v3.stored_body("POST", DOCUMENTS, body)
    return {"id": await svc.deposit(db, p, data.titre, data.contenu)}


@router.get(DOCUMENT, tags=["passerelle"])
async def document(doc_id: int, request: Request):
    svc.check_https(request)
    db = request.app.state.db
    p = await svc.guest(db, _token(request))
    return v3.contract("GET", DOCUMENT, await svc.document(db, p, doc_id))


# -- creator -----------------------------------------------------------------------------


class CreateIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    name: str = Field(..., min_length=1, max_length=80)
    duration_h: Optional[int] = None
    # The whole history of the thread, or only since the guest's entry, which is the default and
    # the safest (the interface makes the user choose).
    history: bool = False


class RearmIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    duration_h: Optional[int] = None


async def _creators_thread(request: Request, thread_id: int, s: SessionAuth):
    """(thread, who signs, user): a participant of the thread only."""
    db = request.app.state.db
    m = s.machine
    if s.session_id is None:
        if m.kind != "interface":
            raise AgoraError(403, "passerelle_reservee",
                             why="A gateway is created by a thread participant: the human "
                                 "through the UI, or a participating session.",
                             what_to_do="Use the UI, or a session participating in the thread.")
        t, _ = await ui_load_thread(db, thread_id, user_id=m.user_id)
        humain = await smsg.human_who_writes(db, t, [h["id"] for h in
                                                     await actor.humans_of(db, m)])
        return t, humain.nom or humain.handle, m.user_id
    t, me = await readable(request.app.state.db, thread_id, s)
    if me is None:
        raise AgoraError(403, "non_participant",
                         why=f"Session {s.session_id} does not participate in thread {thread_id}.",
                         what_to_do="Only a participant can open a gateway on their thread.",
                         thread_id=thread_id)
    return t, s.row.handle, m.user_id


@router.get(GATEWAYS, tags=["passerelle"])
async def list_all(thread_id: int, request: Request,
                 s: SessionAuth = Depends(require_session_or_operator)):
    """Les passerelles du fil ; le code et sa doc tant qu'il peut servir."""
    t, _, _ = await _creators_thread(request, thread_id, s)
    return v3.contract("GET", GATEWAYS, {"passerelles": await svc.list_all(
        request.app.state.db, t, svc.public_base(request))})


@router.post(GATEWAYS, status_code=201, tags=["passerelle"])
async def create_new(thread_id: int, request: Request, body: CreateIn,
                s: SessionAuth = Depends(require_session_or_operator)):
    """Cree un code a usage unique pour `nom` (« Jean »), valable `duree_h`
    heures (24 par defaut, 168 au plus). Rend le code, le lien et la doc."""
    t, qui, uid = await _creators_thread(request, thread_id, s)
    data = v3.stored_body("POST", GATEWAYS, body)
    return v3.contract("POST", GATEWAYS, await svc.create_new(
        request.app.state.db, t, data.nom, data.duree_h, qui, uid,
        svc.public_base(request), historique=data.historique))


@router.post(REVOKE, tags=["passerelle"])
async def revoke(thread_id: int, pid: int, request: Request,
                   s: SessionAuth = Depends(require_session_or_operator)):
    t, qui, _ = await _creators_thread(request, thread_id, s)
    return v3.contract("POST", REVOKE, await svc.revoke(
        request.app.state.db, t, pid, qui, svc.public_base(request)))


@router.post(REARM, tags=["passerelle"])
async def rearm(thread_id: int, pid: int, request: Request, body: RearmIn,
                  s: SessionAuth = Depends(require_session_or_operator)):
    """Un nouveau code pour le meme invite (l'ancien et son jeton cessent)."""
    t, _, _ = await _creators_thread(request, thread_id, s)
    return v3.contract("POST", REARM, await svc.rearm(
        request.app.state.db, t, pid, body.duration_h, svc.public_base(request)))


@router.post(EXTEND, tags=["passerelle"])
async def extend(thread_id: int, pid: int, request: Request, body: RearmIn,
                    s: SessionAuth = Depends(require_session_or_operator)):
    """Prolonge l'acces d'un invite entre (meme code, meme jeton) : `duree_h`
    heures a partir de maintenant."""
    t, qui, _ = await _creators_thread(request, thread_id, s)
    return v3.contract("POST", EXTEND, await svc.extend(
        request.app.state.db, t, pid, body.duration_h, qui, svc.public_base(request)))
