"""A thread's attachments, part 1: deposit from the interface, read according to the thread's
scope. Pattern: the documents (`routes/documents.py`).

- **Deposit**: `POST /v2/ui/threads/{id}/pieces`, interface operator, on behalf of its
  human, in their threads (guards of the interface message). RAW body, one file per request
  (no multipart: `python-multipart` is not in the venv, and one file does not need it);
  `?nom=` the original name, `Content-Type` the announced type; neither decides: the type is
  read from the first bytes. Writes the carrier message
  (« 1 pièce jointe : … — `agora piece <fil> <n>` ») in the same gesture; participants
  receive it through the existing delivery. Returns the carrier message and the attachment.
- **Deposit by an agent**: `POST /v2/threads/{id}/pieces`, a participating session
  (`agora joindre <fil> <path>`), same rules and same body as the interface deposit; guards
  of a session's write (non-participant 403, archived thread, closed thread 409). The
  carrier message is signed by the session. The accompanying text is not here: the connector
  then writes it as an ordinary message (like the interface: attachments first, then the
  text).
- **Display**: `?affichage=ligne|grand` on both deposits (the body is the file), frozen on
  the carrier message; absent, the sender's default (`routes/affichage.py`), otherwise
  `ligne`.
- **List**: `GET /v2/threads/{id}/pieces`, same scope; the attachments of an erased message
  are not in it.
- **Reading**: `GET /v2/threads/{id}/pieces/{n}`, participant or operator (`readable()`,
  like documents): the connector with its machine token and the session (`agora piece`), the
  interface with its cookie and `X-Agora-Interface`. The bytes, with a type fixed by the
  server, `nosniff`, a `sandbox` CSP without any source, image, video and audio inline, PDF
  and ZIP archive as download; Starlette answers partial requests (`Range`, 206), which
  seeking in a video requires. `?jeton=` opens the same read to the interface's `<video>`
  tag (token signed by `GET .../{n}/jeton`, 2 h at most, specific to the attachment: no
  header requirement is relaxed); the `<audio>` tag reads the same way.
- **Preview and thumbnail**: `GET .../pieces/{n}/apercu` (pages of a PDF, dimensions of an
  image, list of an archive read from its index) and
  `GET .../pieces/{n}/vignette?taille=s|m|l&page=k` (image or PDF page rendered in a
  subprocess); same scope as reading, computed on demand and cached
  (`services/previews.py`).
- **Archiving** (replaces deletion): `POST .../pieces/{n}/archiver` and `.../restaurer`: a
  participating session, for the attachment it deposited (same agent); the same under
  `/v2/ui/` for the participating human, any attachment. `DELETE` archives too. The file
  stays, the attachment can still be read.
- **Real deletion**: `POST /v2/ui/threads/{id}/pieces/{n}/effacer` `{raison}`, the human
  only, for a published secret. The file is removed from disk, the carrier message shows
  « pièce supprimée : <raison> ».
"""

from typing import Literal, Optional

from fastapi import APIRouter, Depends, Query, Request, Response
from fastapi.responses import FileResponse
from pydantic import BaseModel, ConfigDict, Field

from .. import actor, context
from ..compat import routes as v3
from ..auth import (MachineAuth, SessionAuth, require_machine, require_operator,
                    require_session, require_session_or_operator)
from ..domain import attachments as rules
from ..domain.participant import reads_since
from ..errors import AgoraError, champ_invalide, field
from ..pagination import PageParams, decode_id_cursor, page, page_params
from ..services import display as saff
from ..services import previews as sapercus
from ..services import deposits as sdepots
from ..services import messages as smsg
from ..services import attachments as spieces
from ..views import identity
from .threads import load_thread as fetch_thread
from .threads import readable
from .ui._common import load_thread

router = APIRouter()


async def session_or_attachment_token(request: Request) -> Optional[SessionAuth]:
    """The scope of an attachment read: ordinary authentication (`require_session_or_operator`),
    OR an attachment token: signed, 2 h at most, specific to THIS thread and THIS attachment,
    requested from the authenticated API (`GET .../jeton`). It is the one of the interface's
    `<video>` tag, which carries neither the `X-Agora-Interface` header nor a machine token.
    Nothing is relaxed: without a token, the cookie without the header remains refused as
    before; a token is good for one attachment only, until it expires. Returns None (read by
    token: the scope was admitted when it was issued).
    """
    try:
        return await require_session_or_operator(request, await require_machine(request))
    except AgoraError:
        token = request.query_params.get("token", "")
        try:
            tid, pid = int(request.path_params["thread_id"]), int(request.path_params["attachment_id"])
        except (KeyError, TypeError, ValueError):
            raise
        if token and spieces.token_valid(token, tid, pid):
            return None
        raise


@router.post("/api/v3/ui/threads/{thread_id}/attachments", status_code=201, tags=["interface"])
async def ui_deposit_attachment(thread_id: int, request: Request,
                           name: Optional[str] = Query(None, max_length=500),
                           allow_secret_like: bool = Query(False),
                           display: Optional[str] = Query(None, max_length=10),
                           op: MachineAuth = Depends(require_operator)):
    """Joint une image (PNG, JPEG, GIF, WebP), un PDF ou une archive ZIP
    (Office compris) au fil, au nom de l'humain. Corps brut
    (le fichier), `?nom=` son nom d'origine, `?affichage=ligne|grand`
    (absent : la preference de l'utilisateur, sinon `ligne`),
    fige sur le message porteur. Refus :
    415 `type_refuse` (type lu sur le contenu), 413 `piece_trop_grosse`
    (`pieces.taille_max`, 100 Mo), 422 `piece_vide`, et ceux d'un message de
    l'interface (non participant, fil archive ou ferme, nom pris pour un
    secret). Rend `{message, piece}`."""
    display = v3.stored_value("agents.affichage", display)
    db, config = request.app.state.db, context.current()
    announcement = request.headers.get("content-length", "")
    if announcement.isdigit():
        # Refuse before reading the body when its size is announced.
        rules.check_taille(max(int(announcement), 1), getattr(config, "pieces").taille_max)
    aff = await saff.for_human(db, op.user_id, display)
    t, _ = await load_thread(db, thread_id, user_id=op.user_id)
    among = [h["id"] for h in await actor.humans_of(db, op)]
    pid, mid = await spieces.deposit(db, config, t, request.stream(), name,
                                     request.headers.get("content-type"),
                                     allow_secret_like, among, aff)
    vue = await smsg.view_for(db, mid)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/attachments",
                       {"message": vue, "piece": vue.get("piece") or {"id": pid}})


@router.post("/api/v3/threads/{thread_id}/attachments", status_code=201, tags=["agents"])
async def upload_attachment(thread_id: int, request: Request,
                        name: Optional[str] = Query(None, max_length=500),
                        allow_secret_like: bool = Query(False),
                        display: Optional[str] = Query(None, max_length=10),
                        s: SessionAuth = Depends(require_session)):
    """Une session participante joint une image, un PDF ou
    une archive ZIP (Office compris) au fil — `agora joindre`. Corps brut
    (le fichier), `?nom=` son nom d'origine, `?affichage=ligne|grand`
    (`--affichage` ; absent : le defaut de son agent, sinon
    `ligne`), fige sur le message porteur ; memes regles et memes refus
    que le depot de l'interface (415 `type_refuse`, 413 `piece_trop_grosse`,
    422 `piece_vide`, nom pris pour un secret), gardes de l'ecriture d'une
    session (403 non participant, fil archive, 409 `fil_ferme`). Rend
    `{message, piece}`."""
    display = v3.stored_value("agents.affichage", display)
    db, config = request.app.state.db, context.current()
    announcement = request.headers.get("content-length", "")
    if announcement.isdigit():
        # As in the interface: refuse before reading the body when its size is announced.
        rules.check_taille(max(int(announcement), 1), getattr(config, "pieces").taille_max)
    aff = await saff.pour_agent(db, s.agent_id, display)
    t, me = await fetch_thread(db, thread_id, s)
    pid, mid = await spieces.deposit_agent(db, config, actor.from_session(s), t, me,
                                           request.stream(), name,
                                           request.headers.get("content-type"),
                                           allow_secret_like, aff)
    vue = await smsg.view_for(db, mid)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/attachments",
                       {"message": vue, "piece": vue.get("piece") or {"id": pid}})


@router.get("/api/v3/threads/{thread_id}/attachments", tags=["agents"])
async def list_attachments(thread_id: int, request: Request, response: Response,
                        p: PageParams = Depends(page_params),
                        order: Optional[Literal["recent"]] = Query(None),
                        archived: bool = Query(False),
                        s: SessionAuth = Depends(require_session_or_operator)):
    """Les pieces jointes du fil par ordre de depot (`?ordre=recent`,
    les plus recentes d'abord) — id, message porteur,
    nom, type, taille, auteur, date ; jamais les octets (`GET .../{n}`).
    Meme portee que les documents (participant ou operateur) ; les pieces
    dont le message porteur est efface n'y figurent pas ;
    les archivees seulement avec `?archives=true`."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    problem = f"unknown cursor ({p.after!r})"
    apres = decode_id_cursor(p.after, champ_invalide(
        why=f"after: {problem}", fields=field("after", problem),
        what_to_do="Return the received `next_cursor` as-is, or an attachment ID."))
    rows, total, more, nxt = await spieces.page(db, t.id, apres, p.limit, order == "recent",
                                                archived, reads_since(me))
    items = [{**rules.summary(r), "author": identity(
        {"name": r["author_name"], "machine": r["author_machine"],
         "agent_type": r["author_type"], "repo": r["author_repo"]}, None)} for r in rows]
    # A video attached before it was recognized stays generic; its type is recomputed (and set)
    # here too: the thread's « Fichiers » grid then shows it with its player (mirror of
    # messages.py).
    for item in items:
        if item.get("type") == rules.GENERIC:
            await spieces.recompute_type(db, context.current(), item)
    return v3.contract("GET", "/api/v3/threads/{thread_id}/attachments",
                       page(response, items, total, more, nxt))


@router.get("/api/v3/threads/{thread_id}/attachments/{attachment_id}", tags=["agents"])
async def read_attachment(thread_id: int, attachment_id: int, request: Request,
                     s: Optional[SessionAuth] = Depends(session_or_attachment_token)):
    """Les octets d'une piece jointe du fil : participant, operateur — ou
    jeton de piece (`?jeton=…` : la balise `<video>` de
    l'interface). 404 `inconnu` (absente ou d'un autre fil), 410
    `piece_retiree` (message porteur efface). L'image et la video se servent
    en ligne ; Starlette repond aux requetes partielles (`Range`, 206) —
    sans elles, pas d'avance dans la video, et Safari refuse de la lire."""
    db, config = request.app.state.db, context.current()
    since = None
    if s is not None:  # by token: the scope was admitted when it was issued
        t, me = await readable(db, thread_id, s)
        since = reads_since(me)
    file, header_map = await spieces.read_one(db, config, thread_id, attachment_id, since)
    return FileResponse(file, media_type=header_map["Content-Type"], headers=header_map)


@router.get("/api/v3/threads/{thread_id}/attachments/{attachment_id}/token", tags=["agents"])
async def attachment_token(thread_id: int, attachment_id: int, request: Request,
                      s: SessionAuth = Depends(require_session_or_operator)):
    """Un jeton de lecture pour cette piece (2 h au plus),
    demande par l'interface pour sa balise `<video>` — l'en-tete
    `X-Agora-Interface` ne passe pas dans une URL. Portee et refus de la
    lecture (la piece doit exister et se lire) ; rend `{jeton}`."""
    db, config = request.app.state.db, context.current()
    t, me = await readable(db, thread_id, s)
    await spieces.read_one(db, config, thread_id, attachment_id, reads_since(me))
    return v3.contract("GET", "/api/v3/threads/{thread_id}/attachments/{attachment_id}/token",
                       {"jeton": spieces.token_for(thread_id, attachment_id)})


@router.get("/api/v3/threads/{thread_id}/attachments/{attachment_id}/preview", tags=["agents"])
async def preview_attachment(thread_id: int, attachment_id: int, request: Request,
                       s: SessionAuth = Depends(require_session_or_operator)):
    """Ce qu'Agora sait montrer d'une piece sans l'ouvrir —
    `pdf` (pages, format de la page 1), `image` (dimensions, animee), `zip`
    (liste lue dans l'index, jamais decompressee ; `office` pour un fichier
    Office). `etat` : `pret`, ou `indisponible` avec sa `raison`. Calcule a
    la premiere demande, garde en cache. Portee et refus de la lecture."""
    db, config = request.app.state.db, context.current()
    t, me = await readable(db, thread_id, s)
    return v3.contract("GET", "/api/v3/threads/{thread_id}/attachments/{attachment_id}/preview",
                       await sapercus.preview(db, config, t.id, attachment_id, reads_since(me)))


@router.get("/api/v3/threads/{thread_id}/attachments/{attachment_id}/thumbnail", tags=["agents"])
async def vignette_attachment(thread_id: int, attachment_id: int, request: Request,
                         size: str = Query("m", max_length=2),
                         page: Optional[int] = Query(None, ge=1),
                         s: SessionAuth = Depends(require_session_or_operator)):
    """La vignette d'une image ou d'une page de PDF (« Lire le
    PDF » montre les pages ainsi : aucun PDF n'atteint le navigateur).
    `taille` s, m, l (240, 480, 1200 px de cote le plus long) ; `page` pour un
    PDF (1 par defaut). JPEG, ou PNG pour une image transparente ; `ETag`,
    304 si `If-None-Match` correspond. 404 `vignette_indisponible` (avec
    `raison`), 422 `champ_invalide`, et les refus de la lecture."""
    db, config = request.app.state.db, context.current()
    t, me = await readable(db, thread_id, s)
    file, header_map = await sapercus.vignette(db, config, t.id, attachment_id, size, page,
                                               reads_since(me))
    if request.headers.get("if-none-match") == header_map["ETag"]:
        return Response(status_code=304, headers={k: header_map[k] for k in (
            "ETag", "Cache-Control", "X-Content-Type-Options")})
    return FileResponse(file, media_type=header_map["Content-Type"], headers=header_map)


class EraseBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: str = Field(..., max_length=500)


async def _archived_agent(request: Request, s: SessionAuth, thread_id: int, piece_id: int,
                         archiver: bool) -> dict:
    db = request.app.state.db
    t, me = await fetch_thread(db, thread_id, s)
    who = actor.from_session(s)
    await sdepots.deleting_agent(db, t, me, who)
    return await spieces.archiver(db, who, t, piece_id, archiver)


async def _human_archive(request: Request, op: MachineAuth, thread_id: int, piece_id: int,
                          archiver: bool) -> dict:
    db = request.app.state.db
    t, _ = await load_thread(db, thread_id, user_id=op.user_id)
    among = [h["id"] for h in await actor.humans_of(db, op)]
    who = await sdepots.deleting_human(db, t, among)
    return await spieces.archiver(db, who, t, piece_id, archiver)


@router.post("/api/v3/threads/{thread_id}/attachments/{attachment_id}/archive", tags=["agents"])
async def archive_attachment(thread_id: int, attachment_id: int, request: Request,
                         s: SessionAuth = Depends(require_session)):
    """Une session participante archive une piece
    qu'elle a jointe (`agora archiver-depot <fil> piece <n>`). Rien n'est
    efface : elle se lit toujours, la liste la cache sauf `?archives=true`.
    Rend `{id, thread_id, nom, archive_le, archive_par, deja}`. Refus :
    403 `pas_deposant` (la piece d'un autre), 403 `non_participant`,
    404 `inconnu`, 409 `piece_de_document`, fil archive."""
    return v3.contract("POST", "/api/v3/threads/{thread_id}/attachments/{attachment_id}/archive",
                       await _archived_agent(request, s, thread_id, attachment_id, True))


@router.post("/api/v3/threads/{thread_id}/attachments/{attachment_id}/restore", tags=["agents"])
async def restore_attachment(thread_id: int, attachment_id: int, request: Request,
                          s: SessionAuth = Depends(require_session)):
    """La piece archivee revient dans la liste (`agora restaurer-depot`).
    Memes droits et memes refus que l'archivage."""
    return v3.contract("POST", "/api/v3/threads/{thread_id}/attachments/{attachment_id}/restore",
                       await _archived_agent(request, s, thread_id, attachment_id, False))


@router.post("/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/archive", tags=["interface"])
async def ui_archive_attachment(thread_id: int, attachment_id: int, request: Request,
                            op: MachineAuth = Depends(require_operator)):
    """L'humain participant archive une piece de son fil (la sienne ou celle
    d'un agent). Meme reponse et memes refus que la porte agent."""
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/archive",
                       await _human_archive(request, op, thread_id, attachment_id, True))


@router.post("/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/restore", tags=["interface"])
async def ui_restore_attachment(thread_id: int, attachment_id: int, request: Request,
                             op: MachineAuth = Depends(require_operator)):
    """L'humain participant restaure une piece archivee."""
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/restore",
                       await _human_archive(request, op, thread_id, attachment_id, False))


@router.delete("/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}", tags=["interface"])
async def ui_delete_attachment(thread_id: int, attachment_id: int, request: Request,
                             op: MachineAuth = Depends(require_operator)):
    """Archive, comme `POST .../archiver`. La vraie suppression,
    pour un secret : `POST .../effacer`."""
    return v3.contract("DELETE", "/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}",
                       await _human_archive(request, op, thread_id, attachment_id, True))


@router.post("/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/erase", tags=["interface"])
async def ui_erase_attachment(thread_id: int, attachment_id: int, request: Request, body: EraseBody,
                           op: MachineAuth = Depends(require_operator)):
    """La vraie suppression d'une piece, pour un secret publie : l'humain
    participant seul, `raison` obligatoire (422 `motif_requis`). Le fichier
    est retire du disque, le message porteur rend « pièce supprimée : <raison> ».
    Vaut aussi pour une piece deposee dans un document. Irreversible :
    l'interface demande confirmation avant. Rend `{id, thread_id, nom,
    deleted, fichier_retire}`."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/erase", body)
    db, config = request.app.state.db, context.current()
    t, _ = await load_thread(db, thread_id, user_id=op.user_id)
    among = [h["id"] for h in await actor.humans_of(db, op)]
    who = await sdepots.deleting_human(db, t, among)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/erase",
                       await spieces.erase(db, config, who, t, attachment_id, body.raison))
