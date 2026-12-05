"""Working documents made of blocks (review decks), part 1: the routes.

Same conventions as documents (`routes/documents.py`) and the thread:

- **Writing** (open, add, modify, move, archive): an agent session participating in the
  thread, thread neither archived nor closed. Modifying or archiving a block: its owner
  (same agent); moving it: its owner or the document's.
- **Reading**: participant, or operator (the interface goes through its read rights, cookie
  + `X-Agora-Interface`).
- **Expected version mandatory** (`version`) on every write to an existing block: a
  mismatch is refused with 409 `version_perimee`, the body carries the block's current state
  (`bloc`).
- Nothing is erased: a block is archived, each write leaves its version
  (`GET .../blocs/{n}/versions`).
- No secret guard any more: `?allow_secret_like=true` is still accepted, without effect.

A block is designated by its thread and number (`/v2/threads/{id}/blocs/{n}`): an agent
edits it without knowing or redepositing the document.

Part 2: decision and remarks per block:

- **Status** (`a_voir`, `retenu`, `ecarte`, `a_refaire`): the human only, through the
  interface (`POST /v2/ui/threads/{id}/blocs/{n}/statut`, expected version mandatory); an
  agent gets 403 `statut_reserve_humain` (`POST .../blocs/{n}/statut`, or `statut` slipped
  into a modification).
- **Remark**: a participating agent (`POST .../blocs/{n}/remarques`) or the human
  (`POST /v2/ui/threads/{id}/blocs/{n}/remarques`). It reads with the block (`remarques` in
  the reading of the block and of the document).
- Both notify the block's author only (an Ariane entry); the response says who
  (`reveille`, their handle, or null).
- **Global remark**: same body `{texte}`, without a block,
  `POST .../travail/{d}/remarques` (agent) and
  `POST /v2/ui/threads/{id}/travail/{d}/remarques` (human). It notifies the document's
  author (handoff included). An archived document refuses, 409 `document_archive`.
- **Single list**: `GET .../travail/{d}/remarques` (the interface reads this same route,
  like the other GETs). All the document's remarks, global and per block, in chronological
  order.
- **Anchor**: optional `ancre` `{citation, avant, apres}` on a block remark, the targeted
  passage as rendered; refused on a global remark (422 `champ_invalide`). Each remark read
  carries `ancre`, `ancre_version` and `ancre_etat` (`domain/anchors.py`).
- **Resolved**: `POST .../remarques/{r}/resoudre` and `.../rouvrir`, without a body (agent
  door and `/v2/ui/`); the human, the remark's author or the block's owner (the document's,
  for a global one), otherwise 403 `pas_auteur`; already in the target state: 200,
  `deja: true`. Each remark read carries `resolue_le` and `resolue_par`.

A file deposited directly into the document, without a message in the thread:
`POST /v2/threads/{id}/travail/{d}/fichiers` (participating session,
`agora bloc ajouter <fil> <d> --fichier <path>`) and
`POST /v2/ui/threads/{id}/travail/{d}/fichiers` (the human, through the interface). RAW
body, one file per request, like an attachment (`routes/attachments.py`); `?nom=`, `?legende=`,
`?apres=` as parameters. The thread receives one grouped system line (`document` event,
`event_data.fichiers`) that wakes nobody up.

What changed since the human's visit: `POST /v2/ui/threads/{id}/travail/{d}/visite` (the
front calls it on opening; no GET marks) and `GET /v2/ui/documents` (the documents of all
the threads they see, filters `a_trancher`, `modifies`, `hier`; optional `thread_id`: that
thread only).

For whom: every document and review deck carries `destinataire` (`humain` or `agents`, a
note between agents), stated at opening or deduced (`humain` if the human takes part in
the thread, `trancher` always `humain`), read in `GET .../travail`,
`GET .../travail/{d}` and `GET /v2/ui/documents`. The human changes it through
`POST /v2/ui/threads/{id}/travail/{d}/destinataire`.

The human's list, theirs alone: each document there is `nouveau` (never opened), `ouvert`,
`modifie` (something new since their visit) or `range` (`comment`: `lu`, opened then
filed, not read to the end; `sans_ouvrir`; `tranche`; `office`: thread closed for more
than 3 days). Opening (`.../visite`) marks it "opened" without taking it off the list.
`POST /v2/ui/documents/ranger`, `.../deranger`, `.../nouveau` `{ids}`: in batches; filing
notifies the author through one Ariane signal grouped by author and thread, two minutes
later (an "Annuler" before then: nothing), never in the thread. `archiver {fini: true}`
files instead of archiving (« J'ai tranché »). `GET /v2/ui/documents?vue=` (`pour_moi`,
`a_trancher`, `notes`, `ranges`, `archives`, `tous`) and `comptes`. Agents read
`etat_humain` in `GET .../travail` and `GET .../travail/{d}`.

Part 3, sections and tidying:

- **Section**: a block `{type: "section", contenu}` (title, description), without a status
  (422 `sans_statut`). Each block read carries `section`, the section containing it;
  `GET .../travail/{d}?section=n` reads a section and its blocks.
- **Move with its blocks**: `avec_blocs` in `POST .../blocs/{n}/deplacer`, by the
  document's owner.
- **Restore** an archived block: `POST .../blocs/{n}/restaurer`, its owner.
- The human tidies: `POST /v2/ui/threads/{id}/blocs/{n}/deplacer` and
  `POST /v2/ui/threads/{id}/travail/{d}/sections`.

`choix` when opening a document to decide: the status set by the human is `a_voir` or the
key of one of those choices.

Part 4, proposals on someone else's block:

- **Propose**: `POST .../blocs/{n}/propositions` (`{version, contenu?, legende?,
  archiver?, motif?}`), a participating session other than the block's owner.
- **Read**: `GET .../travail/{d}/propositions?etat=`, `GET .../propositions/{p}` (with the
  diff). Each block read carries `propositions_ouvertes`, each version `proposition`.
- **Decide**: `POST .../propositions/{p}/accepter` and `.../refuser`, by the block's owner;
  `.../retirer`, by its author.
- The human: `POST /v2/ui/threads/{id}/blocs/{n}/propositions` (their correction applies
  right away), `.../propositions/{p}/accepter` and `.../refuser`.
"""

from typing import Literal, Optional, Union

from fastapi import APIRouter, Depends, Query, Request, Response
from pydantic import BaseModel, ConfigDict, Field

from .. import actor, clock, context
from ..compat import routes as v3
from ..domain import anchors as da
from ..domain import attachments as dpr
from ..domain import deck_reading as dlt
from ..domain.participant import reads_since
from ..domain import resolution as dr
from ..auth import MachineAuth, SessionAuth, require_operator, require_session, \
    require_session_or_operator
from ..errors import champ_invalide, field
from ..pagination import PageParams, decode_id_cursor, decode_offset, offset_page, page, \
    page_params
from ..services import display as saff
from ..services import deck_reading as slt
from ..services import decks as st
from .threads import load_thread, readable
from .ui._common import load_thread as ui_load_thread

router = APIRouter()


class ChoiceBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    label: str
    resume: bool = False


class OpenBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    title: str = Field(..., min_length=1)
    # `lire` or `trancher`; absent: `trancher`.
    nature: Optional[str] = None
    # Labels, or `{libelle, reprise}`; absent: the default choices.
    choices: Optional[list[Union[str, ChoiceBody]]] = None
    # `ligne` or `grand`; absent: the agent's default. Validated by `domain/affichage.valider`.
    display: Optional[str] = None
    # `humain` or `agents`; absent, `humain` if the human takes part in the thread, otherwise
    # `agents`; `trancher` is always `humain`.
    audience: Optional[str] = None
    # Pin right from the opening (`agora assemblage ouvrir --epingler`).
    pinned: bool = False


class RecipientBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # `humain` or `agents`; mandatory (domain/decks).
    audience: Optional[str] = None


class IdsBody(BaseModel):
    """Les documents d'un geste en lot."""
    model_config = ConfigDict(extra="forbid")
    ids: list[int] = Field(..., min_length=1, max_length=500)


class AddBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    type: str = "text"
    content: Optional[str] = None
    attachment: Optional[int] = Field(None, ge=1)
    caption: Optional[str] = None
    # Absent: at the end; 0: at the head; otherwise after this block.
    after: Optional[int] = Field(None, ge=0)
    # Add anyway to a review deck already decided.
    confirm: bool = False


class EditBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    version: int = Field(..., ge=1)
    content: Optional[str] = None
    caption: Optional[str] = None
    # Part 2: accepted in the shape so as to give a clear refusal (only the human decides the
    # status), never written.
    status: Optional[str] = None


class StatusBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    status: str
    version: int = Field(..., ge=1)
    silent: bool = False


class AnchorBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    quote: str = Field(..., min_length=1, max_length=da.QUOTE_MAX)
    before: str = Field("", max_length=da.CONTEXT_MAX)
    after: str = Field("", max_length=da.CONTEXT_MAX)


class RemarkBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    body: str = Field(..., min_length=1)
    # The targeted passage, as rendered; a block remark only (refused on a global remark).
    anchor: Optional[AnchorBody] = None
    # The remark of this block it replies to; it takes over its anchor (never with `ancre`).
    reply_ref: Optional[int] = Field(None, ge=1)


class RemarkUiBody(RemarkBody):
    """Passe silencieuse de l'humain (aucun reveil par clic)."""
    silent: bool = False
    auto_resume: bool = False


class FeedbackBody(BaseModel):
    """Sortie unifiee d'une passe sur un document."""
    model_config = ConfigDict(extra="forbid")
    action: Literal["send", "validate"]
    since_remark_id: Optional[int] = Field(None, ge=0)


def _anchor(body: RemarkBody) -> Optional[dict]:
    return body.ancre


def _globale(body: RemarkBody) -> RemarkBody:
    """`repond` targets a block remark; a global remark takes none."""
    if body.repond is not None:
        raise champ_invalide(
            why="repond: a global remark does not reply to a passage.",
            what_to_do="Reply on the remark's block: agora block remark <thread> "
                       f"<block> --reply-to {body.repond}.",
            fields=field("repond", "global remark"))
    return body


class MoveBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    version: int = Field(..., ge=1)
    after: int = Field(..., ge=0)
    # Part 3: a section and its blocks.
    with_blocks: bool = False


class ArchiveBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    version: int = Field(..., ge=1)


class SectionBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    content: str = Field(..., min_length=1)
    after: Optional[int] = Field(None, ge=0)


class ProposeBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    version: int = Field(..., ge=1)
    content: Optional[str] = None
    caption: Optional[str] = None
    archive: bool = False
    reason: Optional[str] = None


class RejectBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: Optional[str] = None


class EmptyBody(BaseModel):
    model_config = ConfigDict(extra="forbid")


class DoneBody(BaseModel):
    """`fini`, le geste « J'ai fini » de l'humain."""
    model_config = ConfigDict(extra="forbid")
    done: bool = False


def _cursor(raw: Optional[str]) -> Optional[int]:
    problem = f"unknown cursor ({raw!r})"
    return decode_id_cursor(raw, champ_invalide(
        why=f"after: {problem}",
        what_to_do="Pass the received `next_cursor` as is, or a deck id.",
        fields=field("after", problem)))


# -- documents ----------------------------------------------------------------------------


@router.post("/api/v3/threads/{thread_id}/decks", status_code=201, tags=["agents"])
async def open_up(thread_id: int, request: Request, body: OpenBody,
                 allow_secret_like: bool = Query(False),
                 s: SessionAuth = Depends(require_session)):
    """Ouvre un document de travail vide dans le fil (titre 1 a 200
    caracteres, espaces replies) ; ecrit la ligne « Document de travail « … »
    ouvert par … » dans le fil. `nature` : `lire` (a lire,
    sans statut a trancher) ou `trancher` (par defaut) ; une autre valeur,
    422 `champ_invalide`. `choix` (document a trancher) : 2 a
    6 libelles (`"Oui"`) ou `{libelle, reprise}` ; la cle de chacun est
    tiree du libelle (`je_ne_sais_pas`) ; `reprise` : le bloc repasse « a
    voir » quand son auteur le modifie. Absent : Retenu, A refaire
    (reprise), Ecarte. `affichage` : `ligne` ou `grand`, fige
    sur la ligne du fil ; absent, le defaut de l'agent, sinon `ligne`.
    `destinataire` : `humain` ou `agents` (une note de travail
    entre agents) ; absent, `humain` si une ligne humaine participe au fil,
    sinon `agents` ; un assemblage `trancher` est toujours `humain` (`agents`
    : 422 `champ_invalide`). Rend le document, sans bloc, avec sa `nature`,
    ses `choix`, `affichage` et `destinataire` (pourquoi :
    `destinataire_raison`, `demande`, `humain_dans_le_fil`, `sans_humain` ou
    `a_trancher` ; `destinataire_humain` : le nom de l'humain du fil, ou
    null)."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/decks", body)
    db = request.app.state.db
    aff = await saff.pour_agent(db, s.agent_id, body.affichage)
    t, me = await load_thread(db, thread_id, s)
    choix = None if body.choix is None else list(body.choix)
    doc_id, dest = await st.open_up(db, context.current(), actor.from_session(s), t, me,
                                   body.title, allow_secret_like, body.nature, choix, aff,
                                   body.destinataire, epingle=bool(body.epingle))
    return v3.contract("POST", "/api/v3/threads/{thread_id}/decks",
                       {**await st.read_one(db, t.id, doc_id, False), "affichage": aff,
            "destinataire_raison": dest["raison"], "destinataire_humain": dest["humain"]})


@router.get("/api/v3/threads/{thread_id}/decks", tags=["agents"])
async def list_all(thread_id: int, request: Request, response: Response,
                 p: PageParams = Depends(page_params),
                 archived: Optional[int] = Query(None),
                 s: SessionAuth = Depends(require_session_or_operator)):
    """Les documents de travail du fil, par ordre d'ouverture : id, titre,
    proprietaire, nombre de blocs vivants, derniere ecriture, `archive_le`,
    `archive_par`, `nature`, `destinataire`, `a_voir` (les blocs vivants
    encore a voir, hors en-tetes et blocs commentes par un humain ; rendu
    aussi pour un `lire`), `remarques` (le compte des
    messages du fil qui regardent le document, reponses en chaine comprises,
    calcule en SQL — le rail l'affiche sans relire le fil). Les archives
    restent (le front les masque). `?archives=0` : les omettre. Distinct de `GET .../travail/{d}?archives=true`,
    qui porte sur les blocs d'un document. L'interface lit cette meme route."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    rows, total, more, nxt = await st.page_documents(
        db, t.id, _cursor(p.after), p.limit, archived == 0, reads_since(me))
    states = await slt.human_states(db, t.id, {r["id"]: r["destinataire"] for r in rows})
    # Each row carries the document's remark count, computed in SQL: the rail no longer has to
    # re-read the thread.
    return v3.contract("GET", "/api/v3/threads/{thread_id}/decks",
                       page(response, [{**st.document_rendered(r), "remarques": r["remarques"],
                            "destinataire_humain": r["destinataire_humain"],
                            "etat_humain": states.get(r["id"])} for r in rows],
                total, more, nxt))


@router.get("/api/v3/threads/{thread_id}/decks/{document_id}", tags=["agents"])
async def read_one(thread_id: int, document_id: int, request: Request,
               archived: bool = Query(False), section: Optional[int] = Query(None, ge=1),
               s: SessionAuth = Depends(require_session_or_operator)):
    """Le document et ses blocs dans l'ordre (`blocs`, chacun avec son
    numero, sa version, son texte ou sa piece, et `section` : la section
    qui le contient). `?archives=true` : les blocs archives aussi, a leur
    place. `?section=n` : cette section et ses blocs seulement (422
    si ce n'est pas une section vivante du document). `a_voir` : comme dans la liste, les archives n'y comptent jamais.
    `remarques_globales` : les remarques du document sans
    bloc, dans l'ordre (meme forme que `remarques` d'un bloc), section ou
    non. `etat_humain` : ou il en est dans la liste de l'humain
    du fil, null sans humain."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    out = await st.with_feedback(db, t.id, await st.read_one(db, t.id, document_id, archived, section,
                                                       reads_since(me)))
    states = await slt.human_states(db, t.id, {out["id"]: out["destinataire"]})
    return v3.contract("GET", "/api/v3/threads/{thread_id}/decks/{document_id}",
                       {**out, "etat_humain": states.get(out["id"])})


@router.post("/api/v3/threads/{thread_id}/decks/{document_id}/archive", tags=["agents"])
async def archive_one_document(thread_id: int, document_id: int, request: Request,
                            s: SessionAuth = Depends(require_session)):
    """Archive le document de travail entier. Tout participant. Les blocs
    restent ; les ecrire est refuse (409 `document_archive`) jusqu'a la
    restauration. Une ligne systeme le dit, sans reveiller personne. Deja
    archive : le document tel quel, sans nouvelle ligne. Rend le document
    (ses blocs vivants). Refus : 404 `inconnu`, 409 `fil_ferme`,
    409 `fil_archive`, 403 `non_participant`."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    await st.archive_one_document(db, actor.from_session(s), t, me, document_id)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/archive",
                       await st.read_one(db, t.id, document_id, False))


@router.post("/api/v3/threads/{thread_id}/decks/{document_id}/restore", tags=["agents"])
async def restore_document(thread_id: int, document_id: int, request: Request,
                             s: SessionAuth = Depends(require_session)):
    """Restaure un document de travail archive. Memes droits et memes refus.
    Deja vivant : le document tel quel, sans ligne."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    await st.restore_document(db, actor.from_session(s), t, me, document_id)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/restore",
                       await st.read_one(db, t.id, document_id, False))


@router.post("/api/v3/threads/{thread_id}/decks/{document_id}/pin", tags=["agents"])
async def pin_deck_document(thread_id: int, document_id: int, request: Request,
                                    s: SessionAuth = Depends(require_session)):
    """Épingle un assemblage ou document de travail vivant."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    await st.pin_document(db, actor.from_session(s), t, me, document_id)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/pin",
                       await st.read_one(db, t.id, document_id, False))


@router.post("/api/v3/threads/{thread_id}/decks/{document_id}/unpin", tags=["agents"])
async def unpin_deck_document(thread_id: int, document_id: int, request: Request,
                                       s: SessionAuth = Depends(require_session)):
    """Retire l'épingle d'un assemblage ou document de travail."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    await st.unpin_document(db, actor.from_session(s), t, me, document_id)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/unpin",
                       await st.read_one(db, t.id, document_id, False))


# -- blocks -------------------------------------------------------------------------------


@router.post("/api/v3/threads/{thread_id}/decks/{document_id}/blocks", status_code=201,
             tags=["agents"])
async def add_to(thread_id: int, document_id: int, request: Request, body: AddBody,
                  allow_secret_like: bool = Query(False),
                  s: SessionAuth = Depends(require_session)):
    """Ajoute un bloc : `{type: "texte", contenu}` (Markdown, 100 000
    caracteres au plus), `{type: "piece", piece, legende?}` (une piece
    jointe de ce fil) ou `{type: "section", contenu}` (le titre sur
    la premiere ligne, 200 au plus, `#` facultatifs ; une description de
    400 au plus en dessous ; sans statut) ; une section
    porte en plus une piece facultative (`piece`, et sa `legende`) — l'image
    du contexte, affichee a cote de son texte. `apres` : en fin par defaut,
    0 en tete, sinon apres ce bloc. Tout participant. Rend le bloc (version
    1). Assemblage a trancher dont l'humain a deja envoye ses retours : 409
    `assemblage_deja_tranche` — un nouvel assemblage est souvent plus
    lisible ; `confirmer: true` (ou la meme requete renvoyee) passe."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/blocks", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    bid = await st.add_to(db, context.current(), actor.from_session(s), t, me, document_id,
                           body.type, body.contenu, body.piece, body.legende, body.apres,
                           allow_secret_like, confirmer=body.confirmer)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/blocks",
                       await st.read_block(db, t.id, bid))


@router.get("/api/v3/threads/{thread_id}/blocks/{block_id}", tags=["agents"])
async def read_block(thread_id: int, block_id: int, request: Request,
                    s: SessionAuth = Depends(require_session_or_operator)):
    """Un bloc, avec sa version courante (a renvoyer dans `version` pour
    l'ecrire)."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    return v3.contract("GET", "/api/v3/threads/{thread_id}/blocks/{block_id}",
                       await st.read_block(db, t.id, block_id, reads_since(me)))


@router.get("/api/v3/threads/{thread_id}/blocks/{block_id}/versions", tags=["agents"])
async def versions(thread_id: int, block_id: int, request: Request,
                   s: SessionAuth = Depends(require_session_or_operator)):
    """L'historique d'un bloc : chaque version (geste, auteur, date, etat
    apres elle)."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    return v3.contract("GET", "/api/v3/threads/{thread_id}/blocks/{block_id}/versions",
                       await st.history(db, t.id, block_id, reads_since(me)))


@router.patch("/api/v3/threads/{thread_id}/blocks/{block_id}", tags=["agents"])
async def edit(thread_id: int, block_id: int, request: Request, body: EditBody,
                   allow_secret_like: bool = Query(False),
                   s: SessionAuth = Depends(require_session)):
    """Remplace le texte (`contenu`, bloc texte) ou la legende (`legende`,
    bloc piece ; vide l'efface). `version` : la version lue, obligatoire —
    409 `version_perimee` avec l'etat courant si elle a change. Le
    proprietaire du bloc seul (403 `pas_proprietaire`). `statut` : refuse,
    403 `statut_reserve_humain` (l'humain seul le decide) ; un bloc « a
    refaire » ainsi repris repasse « a voir ». Rend le bloc."""
    body = v3.stored_body("PATCH", "/api/v3/threads/{thread_id}/blocks/{block_id}", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    if body.statut is not None:
        st.reject_status(t, block_id)
    await st.edit(db, context.current(), actor.from_session(s), t, me, block_id,
                      body.version, body.contenu, body.legende, allow_secret_like)
    return v3.contract("PATCH", "/api/v3/threads/{thread_id}/blocks/{block_id}",
                       await st.read_block(db, t.id, block_id))


@router.post("/api/v3/threads/{thread_id}/blocks/{block_id}/move", tags=["agents"])
async def move(thread_id: int, block_id: int, request: Request, body: MoveBody,
                   s: SessionAuth = Depends(require_session)):
    """Place le bloc apres le bloc `apres` du meme document (0 : en tete).
    `version` obligatoire. Le proprietaire du bloc ou du document. Une
    section deplacee seule laisse ses blocs : ils rejoignent la section
    d'avant. `avec_blocs` : la section et ses blocs, apres la
    section `apres` et ses blocs (0 : avant la premiere section), par le
    proprietaire du document seul (403 `pas_proprietaire`) ; le bloc doit
    etre une section, `apres` une autre section ou 0 (422). Rend le bloc."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/move", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    await st.move(db, actor.from_session(s), t, me, block_id, body.version, body.apres,
                      body.avec_blocs)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/move",
                       await st.read_block(db, t.id, block_id))


@router.post("/api/v3/threads/{thread_id}/blocks/{block_id}/restore", tags=["agents"])
async def restore(thread_id: int, block_id: int, request: Request, body: ArchiveBody,
                    s: SessionAuth = Depends(require_session)):
    """Rend vivant un bloc archive, a sa place (geste
    `restauration`). `version` obligatoire. Le proprietaire du bloc seul
    (403 `pas_proprietaire`). Deja vivant : le bloc tel quel, sans version
    de plus. Document archive : 409 `document_archive`. Rend le bloc."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/restore", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    await st.restore(db, actor.from_session(s), t, me, block_id, body.version)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/restore",
                       await st.read_block(db, t.id, block_id))


@router.post("/api/v3/threads/{thread_id}/blocks/{block_id}/archive", tags=["agents"])
async def archiver(thread_id: int, block_id: int, request: Request, body: ArchiveBody,
                   s: SessionAuth = Depends(require_session)):
    """Archive le bloc : il sort de la lecture par defaut, garde son texte,
    sa place et son historique, et ne s'ecrit plus. `version` obligatoire.
    Le proprietaire du bloc seul. Rend le bloc."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/archive", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    await st.archiver(db, actor.from_session(s), t, me, block_id, body.version)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/archive",
                       await st.read_block(db, t.id, block_id))


# -- status and remarks (part 2) -----------------------------------------------------------


@router.post("/api/v3/threads/{thread_id}/blocks/{block_id}/status", tags=["agents"])
async def status_agent(thread_id: int, block_id: int, request: Request,
                       s: SessionAuth = Depends(require_session)):
    """Toujours refuse a un agent : 403 `statut_reserve_humain`. Le statut
    d'un bloc (a_voir, retenu, ecarte, a_refaire) est decide par l'humain
    seul, depuis l'interface ; l'agent donne son avis par une remarque."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    await st.get_block(db, t.id, block_id, reads_since(me))
    st.reject_status(t, block_id)


@router.post("/api/v3/threads/{thread_id}/blocks/{block_id}/remarks", status_code=201,
             tags=["agents"])
async def remark_on(thread_id: int, block_id: int, request: Request, body: RemarkBody,
                    allow_secret_like: bool = Query(False),
                    s: SessionAuth = Depends(require_session)):
    """Une remarque sur le bloc (texte, 4 000 caracteres au plus), d'une
    session participante, fil ni archive ni ferme ; bloc non archive. Elle
    se rattache au bloc (rien n'est ecrit dans le fil) et previent l'auteur
    du bloc seul, par Ariane. `ancre` facultatif :
    `{citation (1 a 1 000), avant, apres (0 a 120)}`, le passage vise tel
    que rendu a l'ecran, jamais refuse faute d'etre retrouve dans la source.
    `repond` facultatif : le n° d'une remarque de ce bloc ; la
    reponse en reprend l'ancre, copiee par le serveur (sans ancre si la
    visee n'en a pas) ; 422 `champ_invalide` avec `ancre`, ou si la
    remarque est d'un autre bloc ; 404 `inconnu` hors du fil.
    Rend `{remarque, bloc_id, reveille, repond_a, ancre_reprise, rappel}`
    (`reveille` : le handle de l'auteur prevenu, null si c'est vous ou s'il
    a quitte le fil ; `rappel` : `{code, texte, remarques, en_attente}`
    quand une remarque sans ancre laisse des remarques ancrees de l'humain
    sans reponse sur leur passage, null sinon)."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/remarks", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    r, warned, continuation = await st.remark_on(db, context.current(), actor.from_session(s), t,
                                           me, block_id, body.texte, allow_secret_like,
                                           _anchor(body), body.repond)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/remarks",
                       {"remarque": r, "bloc_id": block_id, "reveille": warned, **continuation})


async def _human(db, op, thread_id: int, operation: str, what_to_do_text: str):
    return await actor.interface_human(
        db, op, without=f"{operation} se signe d'une identite humaine", operation=operation,
        what_to_do_text=what_to_do_text, thread_id=thread_id)


@router.post("/api/v3/ui/threads/{thread_id}/blocks/{block_id}/status", tags=["interface"])
async def ui_status(thread_id: int, block_id: int, request: Request, body: StatusBody,
                    op: MachineAuth = Depends(require_operator)):
    """L'humain decide du statut du bloc (`a_voir`, ou la cle d'un des
    `choix` du document : `retenu`, `a_refaire`, `ecarte` par defaut), en un
    geste, sur tout fil ouvert qu'il voit. `version` : la version lue,
    obligatoire — 409 `version_perimee` avec l'etat courant (`bloc`) si elle
    a change. Le statut s'ecrit dans l'historique (geste `statut`) et
    previent l'auteur du bloc (sauf `silencieux`). Le meme statut
    ne change rien. Refus : 422 `champ_invalide`, 422 `sans_statut` (une
    section), 409 `bloc_archive`, `fil_ferme`, `pas_d_humain`,
    `humain_ambigu`. Rend `{bloc, reveille}`."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/status", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "le statut d'un bloc",
                        "Le statut d'un bloc se decide depuis l'interface, par l'humain.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    warned = await st.set_status(db, who, t, block_id, body.version, body.statut,
                                    silencieux=body.silencieux)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/status",
                       {"bloc": await st.read_block(db, t.id, block_id), "reveille": warned})


@router.post("/api/v3/ui/threads/{thread_id}/blocks/{block_id}/remarks", status_code=201,
             tags=["interface"])
async def ui_remarquer(thread_id: int, block_id: int, request: Request, body: RemarkUiBody,
                       allow_secret_like: bool = Query(False),
                       op: MachineAuth = Depends(require_operator)):
    """L'humain pose une remarque sur le bloc (tout fil ouvert qu'il voit) ;
    elle previent l'auteur du bloc seul (sauf `silencieux`). Memes
    bornes et memes refus que celle d'un agent, meme `ancre` facultatif (le
    passage selectionne). `auto_reprise` passe un bloc `a_voir` en reprise.
    Rend `{remarque, bloc_id, reveille, bloc?}`."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/remarks", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "une remarque",
                        "Poser la remarque depuis une session : agora bloc remarque.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    r, warned, continuation = await st.remark_on(
        db, context.current(), who, t, None, block_id, body.texte, allow_secret_like,
        _anchor(body), body.repond, silencieux=body.silencieux,
        auto_resume=body.auto_reprise)
    out = {"remarque": r, "bloc_id": block_id, "reveille": warned}
    if "bloc" in continuation:
        out["bloc"] = continuation["bloc"]
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/remarks",
                       out)


@router.post("/api/v3/ui/threads/{thread_id}/blocks/{block_id}/move", tags=["interface"])
async def ui_deplacer(thread_id: int, block_id: int, request: Request, body: MoveBody,
                      op: MachineAuth = Depends(require_operator)):
    """L'humain range : meme corps que la porte agent (`version`,
    `apres`, `avec_blocs`), sur tout fil ouvert qu'il voit, quel que soit le
    proprietaire du bloc ou du document. Rend le bloc."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/move", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "le rangement d'un assemblage",
                        "Deplacer depuis une session : agora bloc deplacer.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    await st.move(db, who, t, None, block_id, body.version, body.apres, body.avec_blocs)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/move",
                       await st.read_block(db, t.id, block_id))


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/sections", status_code=201,
             tags=["interface"])
async def ui_add_section(thread_id: int, document_id: int, request: Request,
                             body: SectionBody, allow_secret_like: bool = Query(False),
                             op: MachineAuth = Depends(require_operator)):
    """L'humain ajoute une section : `contenu` (titre sur la
    premiere ligne, description en dessous), `apres` comme pour un bloc.
    Memes bornes et memes refus que `POST .../travail/{d}/blocs`. Rend la
    section (version 1)."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/sections", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "une section",
                        "Ajouter la section depuis une session : agora bloc ajouter --section.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    bid = await st.add_to(db, context.current(), who, t, None, document_id, "section",
                           body.contenu, None, None, body.apres, allow_secret_like)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/sections",
                       await st.read_block(db, t.id, bid))


# -- proposals (part 4) --------------------------------------------------------------------


def _cursor_proposal(raw: Optional[str]) -> Optional[int]:
    problem = f"unknown cursor ({raw!r})"
    return decode_id_cursor(raw, champ_invalide(
        why=f"after: {problem}",
        what_to_do="Pass the received `next_cursor` as is, or a proposal id.",
        fields=field("after", problem)))


@router.post("/api/v3/threads/{thread_id}/blocks/{block_id}/proposals", status_code=201,
             tags=["agents"])
async def propose(thread_id: int, block_id: int, request: Request, body: ProposeBody,
                   allow_secret_like: bool = Query(False),
                   s: SessionAuth = Depends(require_session)):
    """Propose de changer le bloc d'un autre : `contenu` (le texte complet
    d'un bloc texte ou d'une section), `legende` (bloc piece, vide pour
    l'effacer) ou `archiver`. `version` : la version lue, obligatoire (409
    `version_perimee`). `motif` facultatif (500 caracteres au plus). Une
    session participante autre que le proprietaire du bloc (422
    `c_est_ton_bloc` : il modifie directement) ; bloc vivant, document non
    archive. Remplace la proposition encore ouverte du meme proposant sur ce
    bloc. Previent l'auteur du bloc. Rend `{proposition, reveille}`."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/proposals", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    p, warned = await st.propose(db, context.current(), actor.from_session(s), t, me,
                                   block_id, body.version, body.contenu, body.legende,
                                   body.archiver, body.motif, allow_secret_like)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/proposals",
                       {"proposition": p, "reveille": warned})


@router.get("/api/v3/threads/{thread_id}/proposals/{proposal_id}", tags=["agents"])
async def read_proposal(thread_id: int, proposal_id: int, request: Request,
                           s: SessionAuth = Depends(require_session_or_operator)):
    """Une proposition, avec en plus ce qu'elle propose (`contenu`,
    `legende`) et son `diff` unifie contre la version du bloc qu'elle a lue
    (null pour un archivage)."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    return v3.contract("GET", "/api/v3/threads/{thread_id}/proposals/{proposal_id}",
                       await st.read_proposal(db, t.id, proposal_id, reads_since(me)))


@router.post("/api/v3/threads/{thread_id}/proposals/{proposal_id}/accept", tags=["agents"])
async def accept(thread_id: int, proposal_id: int, request: Request,
                   body: Optional[EmptyBody] = None,
                   s: SessionAuth = Depends(require_session)):
    """Le proprietaire du bloc accepte la proposition : elle devient une
    version du bloc (geste `modification` ou `archivage`, signee de lui,
    `proposition` dans l'historique) ; un bloc « a refaire » repasse « a
    voir ». Son auteur est prevenu. Refus : 403 `pas_proprietaire`, 409
    `proposition_perimee` (le bloc a change depuis : `bloc` porte l'etat
    courant), 409 `proposition_close`, 409 `document_archive`. Rend
    `{proposition, bloc, reveille}`."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/proposals/{proposal_id}/accept",
                       await st.accept(db, actor.from_session(s), t, me, proposal_id))


@router.post("/api/v3/threads/{thread_id}/proposals/{proposal_id}/reject", tags=["agents"])
async def reject(thread_id: int, proposal_id: int, request: Request,
                  body: Optional[RejectBody] = None,
                  s: SessionAuth = Depends(require_session)):
    """Le proprietaire du bloc refuse la proposition, `raison` facultative
    (500 caracteres au plus) ; son auteur est prevenu. Refus : 403
    `pas_proprietaire`, 409 `proposition_close`. Rend `{proposition,
    reveille}`."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/proposals/{proposal_id}/reject", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/proposals/{proposal_id}/reject",
                       await st.reject(db, actor.from_session(s), t, me, proposal_id,
                            body.raison if body else None))


@router.post("/api/v3/threads/{thread_id}/proposals/{proposal_id}/withdraw", tags=["agents"])
async def remove(thread_id: int, proposal_id: int, request: Request,
                  body: Optional[EmptyBody] = None,
                  s: SessionAuth = Depends(require_session)):
    """Son auteur retire la proposition ; personne n'est prevenu. Refus :
    403 `pas_auteur`, 409 `proposition_close`. Rend `{proposition}`."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/proposals/{proposal_id}/withdraw",
                       await st.remove(db, actor.from_session(s), t, me, proposal_id))


@router.post("/api/v3/ui/threads/{thread_id}/blocks/{block_id}/proposals", status_code=201,
             tags=["interface"])
async def ui_corriger(thread_id: int, block_id: int, request: Request, body: ProposeBody,
                      allow_secret_like: bool = Query(False),
                      op: MachineAuth = Depends(require_operator)):
    """L'humain corrige un bloc (meme corps qu'une proposition) : la
    correction s'applique tout de suite, tracee comme une proposition
    acceptee (une version du bloc la porte), et l'auteur du bloc est
    prevenu. Tout fil ouvert qu'il voit, quel que soit le proprietaire du
    bloc. Refus : 409 `version_perimee`, `bloc_archive`,
    `document_archive`, 422 `champ_invalide`. Rend `{proposition, bloc,
    reveille}`."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/proposals", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "une correction de bloc",
                        "Proposer depuis une session : agora bloc proposer.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/proposals",
                       await st.correct(db, context.current(), who, t, block_id, body.version,
                             body.contenu, body.legende, body.archiver, body.motif,
                             allow_secret_like))


@router.post("/api/v3/ui/threads/{thread_id}/proposals/{proposal_id}/accept",
             tags=["interface"])
async def ui_accepter(thread_id: int, proposal_id: int, request: Request,
                      body: Optional[EmptyBody] = None,
                      op: MachineAuth = Depends(require_operator)):
    """L'humain accepte la proposition d'un agent, sur tout bloc. Memes
    refus et meme reponse que la porte agent, sans 403."""
    db = request.app.state.db
    who = await _human(db, op, thread_id, "une decision sur une proposition",
                        "Le proprietaire du bloc decide : agora proposition accepter.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/proposals/{proposal_id}/accept",
                       await st.accept(db, who, t, None, proposal_id))


@router.post("/api/v3/ui/threads/{thread_id}/proposals/{proposal_id}/reject",
             tags=["interface"])
async def ui_reject(thread_id: int, proposal_id: int, request: Request,
                     body: Optional[RejectBody] = None,
                     op: MachineAuth = Depends(require_operator)):
    """L'humain refuse la proposition d'un agent, `raison` facultative."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/proposals/{proposal_id}/reject", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "une decision sur une proposition",
                        "Le proprietaire du bloc decide : agora proposition refuser.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/proposals/{proposal_id}/reject",
                       await st.reject(db, who, t, None, proposal_id, body.raison if body else None))


# -- global remark and the document's list -------------------------------------------------


def _cursor_remark(raw: Optional[str]) -> Optional[int]:
    problem = f"unknown cursor ({raw!r})"
    return decode_id_cursor(raw, champ_invalide(
        why=f"after: {problem}",
        what_to_do="Pass the received `next_cursor` as is, or a remark id.",
        fields=field("after", problem)))


@router.get("/api/v3/threads/{thread_id}/decks/{document_id}/remarks", tags=["agents"])
async def list_remarks(thread_id: int, document_id: int, request: Request, response: Response,
                           p: PageParams = Depends(page_params),
                           s: SessionAuth = Depends(require_session_or_operator)):
    """Toutes les remarques du document, globales et de bloc, dans l'ordre
    chronologique (`id`). Chaque item : `id`, `bloc` (l'id du bloc, ou null
    si la remarque est globale), `auteur` (l'auteur affiche, meme forme que
    les autres auteurs), `created_at`, `texte`, `ancre`, `ancre_version`,
    `ancre_etat` (`intact`, `retrouve` ou `modifie` ; null
    sans ancre), `resolue_le` et `resolue_par` (null : ouverte). Les
    remarques n'ont pas de
    reponses. L'interface lit cette meme route (cookie +
    `X-Agora-Interface`), comme `GET .../travail` et `GET .../documents`.
    Page : `items`, `total`, `has_more`, `next_cursor`."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    rows, total, more, nxt = await st.page_remarks(
        db, t.id, document_id, _cursor_remark(p.after), p.limit, reads_since(me))
    return v3.contract("GET", "/api/v3/threads/{thread_id}/decks/{document_id}/remarks",
                       page(response, [st.remark_thread_view(r) for r in rows], total, more, nxt))


@router.post("/api/v3/threads/{thread_id}/decks/{document_id}/remarks", status_code=201,
             tags=["agents"])
async def remark_on_document(thread_id: int, document_id: int, request: Request,
                             body: RemarkBody, allow_secret_like: bool = Query(False),
                             s: SessionAuth = Depends(require_session)):
    """Une remarque globale sur le document (texte, 4 000 caracteres au plus),
    sans bloc, d'une session participante, fil ni archive ni ferme. Un
    document archive est refuse (409 `document_archive`). Elle previent
    l'auteur du document seul, par Ariane, releve comprise ;
    personne si c'est lui qui la pose. Rend `{remarque, document_id,
    reveille}` (`remarque.bloc` est null ; `reveille` : le handle prevenu,
    ou null)."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/remarks", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    _globale(body)
    r, warned = await st.remark_on_document(
        db, context.current(), actor.from_session(s), t, me, document_id, body.texte,
        allow_secret_like, _anchor(body))
    return v3.contract("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/remarks",
                       {"remarque": r, "document_id": document_id, "reveille": warned})


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/remarks", status_code=201,
             tags=["interface"])
async def ui_remarquer_document(thread_id: int, document_id: int, request: Request,
                                body: RemarkUiBody, allow_secret_like: bool = Query(False),
                                op: MachineAuth = Depends(require_operator)):
    """L'humain pose une remarque globale sur le document (tout fil ouvert
    qu'il voit) ; elle previent l'auteur du document seul (sauf `silencieux`). Memes bornes et memes refus que celle d'un agent, dont 409
    `document_archive`. Rend `{remarque, document_id, reveille}`."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/remarks", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "une remarque",
                        "Poser la remarque depuis une session : "
                        "POST /v2/threads/<fil>/travail/<assemblage>/remarques.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    _globale(body)
    r, warned = await st.remark_on_document(
        db, context.current(), who, t, None, document_id, body.texte, allow_secret_like,
        _anchor(body), silencieux=body.silencieux)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/remarks",
                       {"remarque": r, "document_id": document_id, "reveille": warned})


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/feedback", tags=["interface"])
async def ui_feedback_document(thread_id: int, document_id: int, request: Request,
                              body: FeedbackBody, op: MachineAuth = Depends(require_operator)):
    """Sortie unifiee d'une passe sur un document (`envoyer`
    poste un seul recapitulatif dans le fil et reveille les agents une seule
    fois ; `valider` resout les remarques et range le document)."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/feedback", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "les retours sur un document",
                        "Valider ou envoyer les retours depuis l'interface, par l'humain.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/feedback",
                       await slt.finalize_pass(
        db, context.current(), who, op.user_id, await _self(db, op), t, document_id,
        body.action, body.depuis_remarque_id))


# -- resolved remark ------------------------------------------------------------------------


async def _resolve(request: Request, thread_id: int, remarque_id: int, operation: str,
                    s: SessionAuth) -> dict:
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return await st.resolve_remark(db, actor.from_session(s), t, me, remarque_id, operation)


@router.post("/api/v3/threads/{thread_id}/remarks/{remark_id}/resolve", tags=["agents"])
async def resolve_remark(thread_id: int, remark_id: int, request: Request,
                            body: Optional[EmptyBody] = None,
                            s: SessionAuth = Depends(require_session)):
    """Resout la remarque (de bloc ou globale), sans corps : une session
    participante, fil ni archive ni ferme, document non archive (409
    `document_archive`) ; l'auteur de la remarque ou le proprietaire du bloc
    vise (du document, pour une globale), sinon 403 `pas_auteur`. Deja
    resolue : 200, `deja: true`, rien ne change. Personne n'est prevenu.
    Rend `{remarque, deja}` (meme forme que la liste du document,
    `resolue_le` et `resolue_par` compris)."""
    return v3.contract("POST", "/api/v3/threads/{thread_id}/remarks/{remark_id}/resolve",
                       await _resolve(request, thread_id, remark_id, dr.RESOLVE, s))


@router.post("/api/v3/threads/{thread_id}/remarks/{remark_id}/reopen", tags=["agents"])
async def rouvrir_remark(thread_id: int, remark_id: int, request: Request,
                           body: Optional[EmptyBody] = None,
                           s: SessionAuth = Depends(require_session)):
    """Rouvre la remarque : memes droits et memes refus que `resoudre` ;
    deja ouverte : 200, `deja: true`. Rend `{remarque, deja}`."""
    return v3.contract("POST", "/api/v3/threads/{thread_id}/remarks/{remark_id}/reopen",
                       await _resolve(request, thread_id, remark_id, dr.REOPEN, s))


async def _ui_resolve(request: Request, thread_id: int, remarque_id: int, operation: str,
                       op: MachineAuth) -> dict:
    db = request.app.state.db
    who = await _human(db, op, thread_id, "la résolution d'une remarque",
                        f"Depuis une session : agora bloc {operation}.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return await st.resolve_remark(db, who, t, None, remarque_id, operation)


@router.post("/api/v3/ui/threads/{thread_id}/remarks/{remark_id}/resolve", tags=["interface"])
async def ui_resolve_remark(thread_id: int, remark_id: int, request: Request,
                               body: Optional[EmptyBody] = None,
                               op: MachineAuth = Depends(require_operator)):
    """L'humain resout toute remarque, sur tout fil ouvert qu'il voit. Memes
    refus (sans 403) et meme reponse que la porte agent ; `resolue_par` :
    son nom affiche."""
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/remarks/{remark_id}/resolve",
                       await _ui_resolve(request, thread_id, remark_id, dr.RESOLVE, op))


@router.post("/api/v3/ui/threads/{thread_id}/remarks/{remark_id}/reopen", tags=["interface"])
async def ui_rouvrir_remark(thread_id: int, remark_id: int, request: Request,
                              body: Optional[EmptyBody] = None,
                              op: MachineAuth = Depends(require_operator)):
    """L'humain rouvre toute remarque. Memes refus et meme reponse."""
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/remarks/{remark_id}/reopen",
                       await _ui_resolve(request, thread_id, remark_id, dr.REOPEN, op))


# -- file deposited into the document --------------------------------------------------------


def _declared_size(request: Request) -> None:
    """Refuse before reading the body when its size is announced (like an attachment)."""
    announcement = request.headers.get("content-length", "")
    if announcement.isdigit():
        dpr.check_taille(max(int(announcement), 1), getattr(context.current(), "pieces").taille_max)


@router.post("/api/v3/threads/{thread_id}/decks/{document_id}/files", status_code=201,
             tags=["agents"])
async def deposit_file(thread_id: int, document_id: int, request: Request,
                          name: Optional[str] = Query(None, max_length=500),
                          caption: Optional[str] = Query(None, max_length=2000),
                          after: Optional[int] = Query(None, ge=0),
                          allow_secret_like: bool = Query(False),
                          confirm: bool = Query(False),
                          s: SessionAuth = Depends(require_session)):
    """Depose un fichier directement dans le document : une piece SANS
    message porteur et son bloc `piece` (« a voir », version 1) — `agora
    bloc ajouter <fil> <d> --fichier <chemin>`. Corps brut (le fichier),
    `?nom=` son nom d'origine, `?legende=` (500 caracteres au plus apres
    repli des espaces), `?apres=` (en fin par defaut, 0 en tete, sinon apres
    ce bloc). Memes types, plafond et garde (nom, legende) qu'une piece
    jointe : 415 `type_refuse`, 413 `piece_trop_grosse`, 422 `piece_vide`.
    Gardes d'un depot : participant, fil ni archive ni ferme. Le fil recoit
    une seule ligne « X a ajouté N fichiers à « T » », mise a jour par les
    ajouts suivants du meme auteur au meme document (quelques minutes,
    `pieces.regroupement_s`), qui ne reveille personne. La piece se lit
    comme les autres (`GET /v2/threads/{id}/pieces/{n}`, `agora piece`).
    Rend `{bloc, ligne: {id, regroupee}}`. Assemblage deja tranche : 409
    `assemblage_deja_tranche` avant de lire le corps ; `?confirmer=true`
    (ou la meme requete renvoyee) passe."""
    _declared_size(request)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/files",
                       await st.deposit_file(db, context.current(), actor.from_session(s), t, me,
                                    document_id, request.stream(), name,
                                    request.headers.get("content-type"), caption, after,
                                    allow_secret_like, confirmer=confirm))


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/files", status_code=201,
             tags=["interface"])
async def ui_deposit_file(thread_id: int, document_id: int, request: Request,
                             name: Optional[str] = Query(None, max_length=500),
                             caption: Optional[str] = Query(None, max_length=2000),
                             after: Optional[int] = Query(None, ge=0),
                             allow_secret_like: bool = Query(False),
                             op: MachineAuth = Depends(require_operator)):
    """L'humain depose un fichier (glisse ou colle) dans le document, sur
    tout fil ouvert qu'il voit : memes regles, memes refus et meme reponse
    que le depot d'un agent ; la ligne du fil est signee de son nom."""
    _declared_size(request)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "un fichier dans un assemblage",
                        "Deposer le fichier depuis une session : agora bloc ajouter "
                        "--fichier.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/files",
                       await st.deposit_file(db, context.current(), who, t, None, document_id,
                                    request.stream(), name, request.headers.get("content-type"),
                                    caption, after, allow_secret_like))


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/archive", tags=["interface"])
async def ui_archive_document(thread_id: int, document_id: int, request: Request,
                               body: Optional[DoneBody] = None,
                               op: MachineAuth = Depends(require_operator)):
    """L'humain participant archive un document de travail (cookie et
    `X-Agora-Interface`). Meme reponse et memes refus que la porte agent.
    `{fini: true}` (le bouton « J'ai fini ») — la ligne du
    fil dit « a fini avec », et l'auteur de l'assemblage et ceux de ses
    blocs recoivent un signe d'Ariane avec le decompte des decisions ;
    `reveilles` : leurs handles. `fini` n'archive plus, il
    range chez l'humain seul (`services/deck_reading.terminer`) — « J'ai
    tranché » pour un assemblage a trancher (ligne et signe ci-dessus), un
    rangement « lu » pour un document a lire (signe groupe a l'auteur deux
    minutes plus tard, rien dans le fil)."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/archive", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "un assemblage",
                        "Archiver depuis une session participante.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    if body and body.fini:
        await st.get_document(db, t.id, document_id)
        warned_ones = await slt.terminate(db, who, op.user_id, await _self(db, op), t, document_id)
    else:
        warned_ones = await st.archive_one_document(db, who, t, None, document_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/archive",
                       {**await st.read_one(db, t.id, document_id, False), "reveilles": warned_ones})


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/audience",
             tags=["interface"])
async def ui_reclasser(thread_id: int, document_id: int, request: Request,
                       body: RecipientBody, op: MachineAuth = Depends(require_operator)):
    """L'humain classe un document ou un assemblage de tout fil
    qu'il voit, `humain` (il le lira) ou `agents` (une note entre agents).
    Un assemblage a trancher reste pour lui (422 `champ_invalide`), comme une
    valeur absente ou inconnue. Si la valeur change, l'auteur recoit un signe
    d'Ariane d'une ligne (« <nom> a classé « … » en note ») ; le fil
    n'ecrit rien. Le meme classement ne change rien. Rend le document avec
    `reveille` : le handle prevenu, ou null. Refus : 404 `inconnu`,
    `pas_d_humain`, `humain_ambigu`."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/audience", body)
    db = request.app.state.db
    who = await _human(db, op, thread_id, "le classement d'un document",
                        "Un document se classe depuis l'interface, par l'humain.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    warned = await st.reclassify(db, who, t, document_id, body.destinataire)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/audience",
                       {**await st.read_one(db, t.id, document_id, False), "reveille": warned})


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/restore", tags=["interface"])
async def ui_restore_document(thread_id: int, document_id: int, request: Request,
                                op: MachineAuth = Depends(require_operator)):
    """L'humain participant restaure un document de travail."""
    db = request.app.state.db
    who = await _human(db, op, thread_id, "un assemblage",
                        "Restaurer depuis une session participante.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    await st.restore_document(db, who, t, None, document_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/restore",
                       await st.read_one(db, t.id, document_id, False))


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/pin", tags=["interface"])
async def ui_pin_deck_document(thread_id: int, document_id: int, request: Request,
                                       op: MachineAuth = Depends(require_operator)):
    """L'humain participant épingle un document ou un assemblage."""
    db = request.app.state.db
    who = await _human(db, op, thread_id, "l'épinglage d'un document",
                        "Épingler depuis une session participante.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    await st.pin_document(db, who, t, None, document_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/pin",
                       await st.read_one(db, t.id, document_id, False))


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/unpin", tags=["interface"])
async def ui_unpin_deck_document(thread_id: int, document_id: int, request: Request,
                                          op: MachineAuth = Depends(require_operator)):
    """L'humain participant retire l'épingle d'un document ou assemblage."""
    db = request.app.state.db
    who = await _human(db, op, thread_id, "le désépinglage d'un document",
                        "Désépingler depuis une session participante.")
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    await st.unpin_document(db, who, t, None, document_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/unpin",
                       await st.read_one(db, t.id, document_id, False))


# -- visit and Documents view ---------------------------------------------------------------


async def _self(db, op) -> set[int]:
    return {h["id"] for h in await actor.humans_of(db, op)}


@router.post("/api/v3/ui/threads/{thread_id}/decks/{document_id}/visit", tags=["interface"])
async def ui_visiter(thread_id: int, document_id: int, request: Request,
                     op: MachineAuth = Depends(require_operator)):
    """L'humain ouvre le document : sa visite est marquee (corps vide). Tout
    fil qu'il voit, ferme ou non ; document archive compris. Rend
    `{document_id, thread_id, vu_le, nouveautes}` : `nouveautes`
    (`ajoutes`, `modifies`, `remarques`, `reponses`) est ce qui etait
    nouveau AVANT cette visite ; la lecture suivante rend des zeros jusqu'au
    prochain geste d'autrui. Marque aussi « ouvert »
    (`ouvert_le`), sans sortir le document de la liste ; un document range
    qui avait change depuis y revient. Refus : 404 `inconnu` (fil hors de
    vue, document absent du fil), 409 `pas_d_utilisateur`."""
    db = request.app.state.db
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    await st.get_document(db, t.id, document_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/visit",
                       await slt.visit(db, op.user_id, await _self(db, op), t.id, document_id))


@router.get("/api/v3/ui/documents", tags=["interface"])
async def ui_documents(request: Request, response: Response,
                       p: PageParams = Depends(page_params),
                       to_decide: bool = Query(False), modified: bool = Query(False),
                       yesterday: bool = Query(False),
                       thread_id: Optional[int] = Query(None),
                       view: Optional[str] = Query(None),
                       op: MachineAuth = Depends(require_operator)):
    """Les documents de travail de tous les fils que voit l'utilisateur (ni
    le fil ni le document archive), du plus recemment actif au plus ancien
    (`activite_le` : creation, derniere ecriture d'un bloc, derniere
    remarque ; puis l'id). Filtres cumules : `a_trancher` (`nature`
    `trancher` et `a_voir` > 0), `modifies` (un compteur au moins depuis sa visite), `hier`
    (derniere activite hier, jour de Paris), `thread_id` (ce fil seul ; hors
    de vue ou inexistant : page vide, pas de 404). Sans `thread_id`, tous
    les fils vus. Chaque item : `id`, `thread_id`, `thread_subject`,
    `title`, `nature`, `destinataire`, `a_voir` (comme `GET .../travail`),
    `blocs` (ses blocs non archives, sections comprises,
    comme `nb_blocs` de `GET .../travail`), `activite_le`, `vu_le` (null : jamais visite),
    `nouveautes` (`ajoutes`, `modifies`, `remarques`, `reponses`). Lecture
    seule : aucune visite n'est marquee. Page : `items`, `total`,
    `has_more`, `next_cursor`. Alias : `GET /api/ui/documents`.

    Chaque item porte aussi `etat` (`nouveau`, `ouvert`,
    `modifie`, `range`), `comment` (range : `lu`, `sans_ouvrir`, `tranche`,
    `office`), `ouvert_le`, `range_le`, `archive_le` ; `auteur` (l'agent),
    `auteur_role` (le role de sa session), `thread_state`, `created_at`. `vue` : `pour_moi`
    (pour l'humain, a lire, pas range), `a_trancher` (pas range), `notes`
    (entre agents, pas rangees), `ranges`, `archives` (archives pour tous),
    `tous` (le vivant, ranges compris : la carte du fil) ; sans vue, le
    vivant sauf les ranges. `comptes` : le nombre de chaque vue exclusive
    et `nouveaux` (pour l'humain, jamais ouverts : le badge du menu), sur
    les memes fils, sans les filtres. Une autre vue : 422."""
    view = v3.stored_value("inbox.view", view)
    db = request.app.state.db
    if view is not None and view not in dlt.VIEWS:
        raise champ_invalide(why=f"vue: unknown {view!r}",
                             what_to_do=f"One of: {', '.join(dlt.VIEWS)}, or none.",
                             fields=field("vue", f"one of {', '.join(dlt.VIEWS)}"))
    start = decode_offset(p.after)
    items, accounts = await slt.listing(db, op.user_id, await _self(db, op), clock.now_dt(),
                                     vue=view, a_trancher=to_decide, modifies=modified,
                                     hier=yesterday, thread_id=thread_id)
    page_items = await slt.attach_previews(db, items[start:start + p.limit])
    return v3.contract("GET", "/api/v3/ui/documents",
                       {**offset_page(response, page_items, len(items), start),
            "comptes": accounts})


# -- file away, in batches -------------------------------------------------------------------


@router.post("/api/v3/ui/documents/file", tags=["interface"])
async def ui_file(request: Request, body: IdsBody,
                    op: MachineAuth = Depends(require_operator)):
    """L'humain range ces documents chez lui seul : ils sortent de sa liste,
    les agents les voient toujours vivants. `lu` s'il les a ouverts,
    `sans_ouvrir` sinon. L'auteur d'un document pour l'humain recoit, deux
    minutes plus tard, un signe d'Ariane groupe par auteur et par fil (une
    note : rien) ; rien ne s'ecrit dans le fil. Deja ranges : rien. Rend
    `{ranges, deja, inconnus, le}`. Refus : 404 `inconnu` (aucun dans un fil
    qu'il voit), 409 `pas_d_utilisateur`, 422."""
    body = v3.stored_body("POST", "/api/v3/ui/documents/file", body)
    db = request.app.state.db
    return v3.contract("POST", "/api/v3/ui/documents/file",
                       await slt.file(db, op.user_id, await _self(db, op), body.ids))


@router.post("/api/v3/ui/documents/unfile", tags=["interface"])
async def ui_unfile(request: Request, body: IdsBody,
                      op: MachineAuth = Depends(require_operator)):
    """Sort ces documents des ranges (« Annuler », « sortir de Rangés »),
    ranges d'office compris : ils reviennent dans sa liste. Un signe qui
    attendait ne part pas ; aucun signe. Rend `{faits, deja, inconnus, le}`."""
    body = v3.stored_body("POST", "/api/v3/ui/documents/unfile", body)
    db = request.app.state.db
    return v3.contract("POST", "/api/v3/ui/documents/unfile",
                       await slt.unfile(db, op.user_id, await _self(db, op), body.ids))


@router.post("/api/v3/ui/documents/new", tags=["interface"])
async def ui_new(request: Request, body: IdsBody,
                     op: MachineAuth = Depends(require_operator)):
    """Remet ces documents « nouveau » (jamais ouverts), hors des ranges.
    Aucun signe. Rend `{faits, deja, inconnus, le}`."""
    body = v3.stored_body("POST", "/api/v3/ui/documents/new", body)
    db = request.app.state.db
    return v3.contract("POST", "/api/v3/ui/documents/new",
                       await slt.set_new_again(db, op.user_id, await _self(db, op), body.ids))
