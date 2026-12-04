"""A thread's Markdown documents: deposit, list, read.

The document carries the long form, the thread stays short: the deposit writes one system
line (« Document « <titre> » deposé par <auteur> ») through the existing mechanism: the
participants are notified, the trace reads in the thread, and nothing else is written (no
register entry: see `db/documents.py`).

- **Deposit**: an agent session that PARTICIPATES in the thread, as for posting a message.
  Neither the human nor the operator deposits in v1: the operator has no session, and writing
  on behalf of the human remains that of messages.
- **Secret guard** removed: `?allow_secret_like=true` is still accepted, without effect.
- **Reading**: participant, or operator (the user's interface goes through the operator's
  read rights: cookie + `X-Agora-Interface`, as for `GET .../messages`).
- No in-place editing: a correction is a new version of the document
  (`POST .../documents/{n}/version`, its author only), which keeps its number, or a new
  document.
- **Deletion**: `DELETE` archives, like `POST .../archiver` (the document keeps its number).
  The real deletion, for a published secret:
  `POST /v2/ui/threads/{id}/documents/{n}/effacer` `{raison}`, the participating human only;
  the content is erased for good and the thread's system line says so.
"""

import json
from typing import Literal, Optional

from fastapi import APIRouter, Depends, Query, Request, Response
from pydantic import BaseModel, ConfigDict, Field

from .. import actor, context
from ..compat import routes as v3
from ..domain.participant import reads_since
from ..errors import AgoraError, champ_invalide, field
from ..pagination import PageParams, decode_id_cursor, page, page_params
from ..services import display as saff
from ..services import deposits as sdepots
from ..services import documents as sdocs
from ..services import deck_reading as slt
from ..auth import (MachineAuth, SessionAuth, require_operator, require_session,
                    require_session_or_operator)
from .threads import load_thread, readable
from .ui._common import load_thread as ui_load_thread
from ..views import identity

router = APIRouter()


def _bad_field(name: str, problem: str, what: str) -> AgoraError:
    return champ_invalide(why=f"{name} : {problem}", what_to_do=what, fields=field(name, problem))


class DepositBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    title: str = Field(..., min_length=1)
    content: str = Field(..., min_length=1)
    # `ligne` or `grand`; absent: the agent's default. Validated by `domain/affichage.valider`.
    display: Optional[str] = None
    # `humain` or `agents` (a note between agents); absent, `humain` if the human takes part in
    # the thread, otherwise `agents`. Validated by `domain/decks.valider_destinataire`.
    audience: Optional[str] = None
    # Pin right at the deposit (`agora deposer --epingler`).
    pinned: bool = False


def document_view(d: dict) -> dict:
    """A document's full shape (`content` included). The list returns the same shape without the
    content: `document_summary`.
    """
    author = identity({"name": d["author_name"], "machine": d["author_machine"],
                       "agent_type": d["author_type"], "repo": d["author_repo"]},
                      d["created_session"], d.get("author_session_code"),
                      d.get("author_session_role"))
    return {
        "id": d["id"], "thread_id": d["thread_id"], "title": d["title"],
        "content": d["content"], "author": author,
        "secret_like": json.loads(d["secret_like"]) if d["secret_like"] else [],
        "created_at": d["created_at"],
        # null while the document is alive.
        "archive_le": d.get("archive_le"), "archive_par": d.get("archive_par"),
        # Shared pin of the document in its thread.
        "epingle": d.get("epingle_le") is not None,
        "epingle_le": d.get("epingle_le"), "epingle_par": d.get("epingle_par"),
        # The `lire` working document that carries the text.
        "travail_id": d.get("travail_id"),
        # Intended for whom, `humain` or `agents` (a note between agents).
        "destinataire": d.get("destinataire"),
        # 1 at the deposit, +1 at each new version (`.../version`).
        "version": d.get("version"),
    }


def document_summary(d: dict) -> dict:
    out = document_view(d)
    out.pop("content")
    # The document's remark count, computed in SQL (`services.documents.page` sets it): the rail
    # card no longer has to re-read the thread to show it. 0 when the list did not carry it.
    out["remarques"] = d.get("remarques", 0)
    # The name of the thread's human (null: none), for the "for <name>" wording.
    out["destinataire_humain"] = d.get("destinataire_humain")
    return out


# -- deposit ---------------------------------------------------------------------------


@router.post("/api/v3/threads/{thread_id}/documents", status_code=201, tags=["agents"])
async def deposit_document(thread_id: int, request: Request, body: DepositBody,
                           allow_secret_like: bool = Query(False),
                           s: SessionAuth = Depends(require_session)):
    """Depose un document Markdown rattache au fil. Corps JSON `{title,
    content}` ; le titre est nettoye (espaces replies, 1 a 200 caracteres),
    le contenu plafonne a 100 000 caracteres (refus, pas de troncature). Ecrit
    la ligne systeme du depot dans le meme geste et un document de travail
    `lire` d'un bloc. `affichage` : `ligne` ou `grand`, fige
    sur la ligne du fil ; absent, le defaut de l'agent, sinon `ligne`.
    `destinataire` : `humain` ou `agents` (une note de travail
    entre agents) ; absent, `humain` si une ligne humaine participe au fil,
    sinon `agents` ; une autre valeur, 422 `champ_invalide`. Rend le
    document complet, plus `travail_id`, `affichage`, `destinataire`
    (pourquoi : `destinataire_raison`, `demande`, `humain_dans_le_fil` ou
    `sans_humain` ; `destinataire_humain` : le nom de l'humain du fil, ou
    null)."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/documents", body)
    db = request.app.state.db
    title, content = sdocs.clean_title(body.title), sdocs.check_content(body.content)
    aff = await saff.pour_agent(db, s.agent_id, body.affichage)
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service (`document` event).
    doc_id, dest = await sdocs.deposit(db, context.current(), actor.from_session(s), t,
                                       me, title, content, allow_secret_like, aff,
                                       body.destinataire, epingle=bool(body.epingle))
    return v3.contract("POST", "/api/v3/threads/{thread_id}/documents",
                       {**document_view(await sdocs.fetch(db, thread_id, doc_id)), "affichage": aff,
            "destinataire_raison": dest["raison"], "destinataire_humain": dest["humain"]})


class VersionBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # Absent, the title stays.
    title: Optional[str] = Field(None, min_length=1)
    content: str = Field(..., min_length=1)
    # Optional: pin or unpin along with the version.
    pinned: Optional[bool] = None


@router.post("/api/v3/threads/{thread_id}/documents/{document_id}/version", tags=["agents"])
async def replace_document(thread_id: int, document_id: int, request: Request,
                           body: VersionBody, s: SessionAuth = Depends(require_session)):
    """Une nouvelle version du document, qui garde son numero.
    Corps JSON `{content, title?}` : le texte devient la version suivante du
    bloc du document (`blocs_versions`) ; `title` absent, le titre reste.
    Seul l'auteur du document (meme agent, toutes ses sessions) : sinon 403
    `pas_proprietaire`. Un document archive : 409 `document_archive`. Le fil
    recoit une ligne systeme « X a mis a jour « titre » (vN) », muette,
    regroupee pour les mises a jour d'un meme auteur a quelques minutes
    d'intervalle. Meme titre et meme texte : rien d'ecrit, `inchange` vrai.
    Rend le document complet, plus `version`, `inchange`, `ligne`
    (`{id, regroupee}`, null si `inchange`) et `destinataire_humain`."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/documents/{document_id}/version", body)
    db = request.app.state.db
    content = sdocs.check_content(body.content)
    title = None if body.title is None else sdocs.clean_title(body.title)
    t, me = await load_thread(db, thread_id, s)
    done = await sdocs.replace(db, context.current(), actor.from_session(s), t, me,
                                 document_id, title, content, epingle=body.epingle)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/documents/{document_id}/version",
                       {**document_view(done["document"]), "version": done["version"],
            "inchange": done["inchange"], "ligne": done["ligne"],
            # The name of the thread's human (null: none), for the "<name> will see it" wording.
            "destinataire_humain": await sdocs.human_name(db, thread_id)})


# -- read ---------------------------------------------------------------------------------


def _cursor(raw: Optional[str]) -> Optional[int]:
    problem = f"curseur inconnu ({raw!r})"
    return decode_id_cursor(raw, _bad_field(
        "after", problem, "Rendre tel quel le `next_cursor` recu, ou un id de document."))


@router.get("/api/v3/threads/{thread_id}/documents", tags=["agents"])
async def list_documents(thread_id: int, request: Request, response: Response,
                         p: PageParams = Depends(page_params),
                         order: Optional[Literal["recent"]] = Query(None),
                         archived: Optional[int] = Query(None),
                         s: SessionAuth = Depends(require_session_or_operator)):
    """Les documents `lire` du fil par ordre de depot — id (l'ancien numero),
    titre, auteur, date, `archive_le`, `archive_par`, `travail_id`,
    `destinataire`, `remarques` (le compte des messages du fil qui
    regardent le document, calcule en SQL) : le contenu
    ne se lit que par
    `GET .../documents/{id}`. Les archives restent dans la liste (le front
    les masque). `?archives=0` : les omettre, pour un agent
    qui fait le menage. `?ordre=recent` : les plus recents
    d'abord, le curseur reprenant vers les plus anciens. L'interface lit
    cette meme route (cookie + `X-Agora-Interface`). `etat_humain` : ou en est le document dans la liste de l'humain du fil
    (`etat` : `nouveau`, `ouvert`, `modifie`, `range` ; `comment` : `lu`,
    `sans_ouvrir`, `tranche`, `office` ; `ouvert_le`, `range_le`, `humain`),
    null sans humain."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    rows, total, more, nxt = await sdocs.page(
        db, t.id, _cursor(p.after), p.limit, order == "recent", archived == 0,
        reads_since(me))
    states = await slt.human_states(db, t.id, {r["travail_id"]: r["destinataire"]
                                               for r in rows if r.get("travail_id")})
    return v3.contract("GET", "/api/v3/threads/{thread_id}/documents",
                       page(response, [dict(document_summary(r), **{"etat_humain": states.get(r.get("travail_id"))})
                           for r in rows], total, more, nxt))


@router.get("/api/v3/threads/{thread_id}/documents/{document_id}", tags=["agents"])
async def get_document(thread_id: int, document_id: int, request: Request,
                       s: SessionAuth = Depends(require_session_or_operator)):
    """Un document complet : titre, contenu Markdown, auteur, date.
    `etat_humain` : comme dans la liste."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    d = await sdocs.fetch(db, t.id, document_id, reads_since(me))
    states = (await slt.human_states(db, t.id, {d["travail_id"]: d["destinataire"]})
             if d.get("travail_id") else {})
    return v3.contract("GET", "/api/v3/threads/{thread_id}/documents/{document_id}",
                       dict(document_view(d), **{"etat_humain": states.get(d.get("travail_id"))}))


# -- delete: archive ----------------------------------------------------------------------


class EraseBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: str = Field(..., max_length=500)


@router.delete("/api/v3/ui/threads/{thread_id}/documents/{document_id}", tags=["interface"])
async def ui_delete_document(thread_id: int, document_id: int, request: Request,
                                op: MachineAuth = Depends(require_operator)):
    """L'humain archive un document de son fil (comme `.../archiver`).
    La vraie suppression, pour un secret : `POST .../effacer`."""
    db = request.app.state.db
    who = await _human(db, op, thread_id)
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("DELETE", "/api/v3/ui/threads/{thread_id}/documents/{document_id}",
                       document_view(await sdocs.archiver(db, who, t, None, document_id)))


@router.post("/api/v3/ui/threads/{thread_id}/documents/{document_id}/erase", tags=["interface"])
async def ui_erase_document(thread_id: int, document_id: int, request: Request,
                              body: EraseBody, op: MachineAuth = Depends(require_operator)):
    """La vraie suppression d'un document, pour un secret publie : l'humain
    participant seul, `raison` obligatoire (422 `motif_requis`). Le contenu
    est efface pour de bon, l'ancien numero meurt, la ligne « Document « … »
    supprimé par … » le dit. Irreversible : l'interface demande confirmation
    avant. Rend `{id, thread_id, title, deleted}`."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/documents/{document_id}/erase", body)
    db = request.app.state.db
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    among = [h["id"] for h in await actor.humans_of(db, op)]
    who = await sdepots.deleting_human(db, t, among)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/documents/{document_id}/erase",
                       await sdocs.remove_item(db, who, t, document_id, body.raison))


# -- archive / restore --------------------------------------------------------------------


async def _human(db, op, thread_id: int):
    return await actor.interface_human(
        db, op, without="archiver un document se signe d'une identite humaine",
        operation="l'archivage",
        what_to_do_text="Archiver depuis une session participante, ou depuis l'interface "
                        "avec une seule identite humaine.",
        thread_id=thread_id)


@router.post("/api/v3/threads/{thread_id}/documents/{document_id}/archive", tags=["agents"])
async def archive_one_document(thread_id: int, document_id: int, request: Request,
                            s: SessionAuth = Depends(require_session)):
    """Archive le document Markdown. Tout participant, fil ni archive ni
    ferme. Rien n'est efface ; une ligne systeme le dit, sans reveiller
    personne. Deja archive : le document tel quel, sans nouvelle ligne.
    Rend le document. Refus : 404 `inconnu`, 409 `fil_ferme`, 409 `fil_archive`,
    403 `non_participant`."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/documents/{document_id}/archive",
                       document_view(await sdocs.archiver(db, actor.from_session(s), t, me, document_id)))


@router.post("/api/v3/threads/{thread_id}/documents/{document_id}/restore", tags=["agents"])
async def restore_document(thread_id: int, document_id: int, request: Request,
                             s: SessionAuth = Depends(require_session)):
    """Restaure un document Markdown archive. Memes droits et memes refus
    que l'archivage. Deja vivant : le document tel quel, sans ligne."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/documents/{document_id}/restore",
                       document_view(await sdocs.restore(db, actor.from_session(s), t, me, document_id)))


@router.post("/api/v3/ui/threads/{thread_id}/documents/{document_id}/archive", tags=["interface"])
async def ui_archive_document(thread_id: int, document_id: int, request: Request,
                               op: MachineAuth = Depends(require_operator)):
    """L'humain participant archive un document Markdown (cookie et
    `X-Agora-Interface`). Meme reponse et memes refus que la porte agent ;
    403 `humain_non_participant` s'il n'est pas du fil."""
    db = request.app.state.db
    who = await _human(db, op, thread_id)
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/documents/{document_id}/archive",
                       document_view(await sdocs.archiver(db, who, t, None, document_id)))


@router.post("/api/v3/ui/threads/{thread_id}/documents/{document_id}/restore", tags=["interface"])
async def ui_restore_document(thread_id: int, document_id: int, request: Request,
                                op: MachineAuth = Depends(require_operator)):
    """L'humain participant restaure un document Markdown."""
    db = request.app.state.db
    who = await _human(db, op, thread_id)
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/documents/{document_id}/restore",
                       document_view(await sdocs.restore(db, who, t, None, document_id)))


# -- pin / unpin --------------------------------------------------------------------------


@router.post("/api/v3/threads/{thread_id}/documents/{document_id}/pin", tags=["agents"])
async def pin_document(thread_id: int, document_id: int, request: Request,
                            s: SessionAuth = Depends(require_session)):
    """Épingle le document Markdown dans le fil (section dédiée de
    l'interface et mention impérative à chaque passation). Tout participant, fil
    ouvert et non archivé, document vivant."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/documents/{document_id}/pin",
                       document_view(await sdocs.pin(db, actor.from_session(s), t, me, document_id)))


@router.post("/api/v3/threads/{thread_id}/documents/{document_id}/unpin", tags=["agents"])
async def unpin_document(thread_id: int, document_id: int, request: Request,
                               s: SessionAuth = Depends(require_session)):
    """Retire l'épingle d'un document Markdown."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/documents/{document_id}/unpin",
                       document_view(await sdocs.unpin(db, actor.from_session(s), t, me, document_id)))


@router.post("/api/v3/ui/threads/{thread_id}/documents/{document_id}/pin", tags=["interface"])
async def ui_pin_document(thread_id: int, document_id: int, request: Request,
                               op: MachineAuth = Depends(require_operator)):
    """L'humain participant épingle un document Markdown."""
    db = request.app.state.db
    who = await _human(db, op, thread_id)
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/documents/{document_id}/pin",
                       document_view(await sdocs.pin(db, who, t, None, document_id)))


@router.post("/api/v3/ui/threads/{thread_id}/documents/{document_id}/unpin", tags=["interface"])
async def ui_unpin_document(thread_id: int, document_id: int, request: Request,
                                  op: MachineAuth = Depends(require_operator)):
    """L'humain participant retire l'épingle d'un document Markdown."""
    db = request.app.state.db
    who = await _human(db, op, thread_id)
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/documents/{document_id}/unpin",
                       document_view(await sdocs.unpin(db, who, t, None, document_id)))
