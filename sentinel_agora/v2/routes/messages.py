"""A thread's messages: write, read, delete (§2.6, §3.1, §3.5 of the design).

- **Two body shapes**: `text/plain`, the whole body (UTF-8) is the `content`, without
  building JSON (accents, quotes, line breaks as is); `application/json`, the full model,
  optional fields (`summary`, `reply_to`, `request`, `evidence`) included. Any other shape:
  415 `content_type_non_accepte`. The guards are the same in both cases: the text body is
  validated by the same `PostBody`.
- **The author is carried by the platform**: it comes from the session (`require_session`),
  rendered on each message with its full identity
  `{handle, name, machine, agent_type, repo, session_id}`. The body only carries what is
  said: an `author` field (or any unknown field) is refused, the v1 identity headers are
  ignored.
- **Closed thread**: participants only (403 `non_participant`).
- **Reading** from `reads_from`: a participant who entered "without history" reads only
  what follows. Without a cursor, a session resumes after its last read of the thread
  (`received_upto`, the receipt of its inbox); `after=0` forces the beginning, `before`
  goes backwards.
- **Acknowledgements of a human's messages**: each rendered message whose author is of type
  `humain` carries `delivery` (`remis`, `lu`), derived from `thread_receipts` and the open
  inboxes (`db/delivery.py`). The operator without a session (the interface) additionally
  receives `delivery` at the head of the page: the digest of the last 20 human messages, to
  refresh the bubbles already displayed at the 5 s follow-up.
- **`reply_to`**: absent -> the last message from another author that the caller can read
  (`reply_to_defaulted`); explicit `null` -> none (distinguished through
  `model_fields_set`).
- **Inherited from v1**: `evidence`, `?allow_secret_like=true` (accepted, without effect
  since there is no secret guard any more), traced deletion with a mandatory reason. Now the
  human only (`POST /v2/ui/.../effacer`), for a secret; otherwise a message is hidden
  (`.../masquer`, `.../demasquer`, `DELETE` hides).

Choices settled here, the design being silent [choice]:
- default `reply_to`: "received" reads in the session's `thread_receipts` if it has an
  acknowledgement for this thread; without one (inbox and acknowledgements arrive later in
  the design), it is the last readable message from another author. System and deleted
  messages are never picked by default;
- a deletion already done keeps its first trace (200, `already_deleted`);
- the operator (token alone, without session) deletes under `operateur:<machine>`;
- `next_cursor` is returned in the parameter that produced it (`after` or `before`).

**"No writing without having received"** (§3.3). At POST time, the unreceived messages are
the agent messages with id > the session's `thread_receipts.received_upto` and >=
`reads_from`, excluding one's "own" messages (those of the session, and those of another
session of its agent written before it started) and excluding deleted ones.
- Effective mode `poussee` (push): 201; the acknowledgement set by the deliverer counts, no
  manual gesture. What is not delivered yet is returned in `pending_delivery` (one line
  each).
- Effective mode `sondage` (polling): 409 `non_recus`, short (one line per message, 10 at
  most), full text through `GET .../messages?after=`. Reading a thread by polling
  acknowledges what was served, in `sondage` mode.

Choices settled here for that rule [choice]:
- effective mode (§1.5): the mode set if a deliverer is listening (`waiting_until` in the
  future, or a pulse younger than `pulse.window_s`), otherwise `sondage`; derived by
  `domain/pulse.py`, as everywhere;
- "its own messages": those of the session, and those of another session of its agent
  written before it started (like the inbox: two sessions of the same repository talk to
  each other, the earlier history does not block). System messages do not count (otherwise
  reopening a thread would block the next write of whoever reopens it);
- `pending_delivery` lists only what the inbox will still deliver (id beyond the inbox
  cursor): the history from before the session is not "to deliver".

Hooks for the rest:
- `request` field (request, recipients validated here, state rows created with the
  message); `request` rendered on each message (null outside a request). Statuses and
  lists: `routes/requests.py`;
- `request.options` (one to six possible answers) and `request.recommandee` (the index of
  one of them): the body of the structured question, stored with the request (guards:
  `rq.check_question`);
- `reminders` (conduct reminders), 422 `resume_requis`, `journal_refuse`;
- `recipients_status`, the state of each recipient
  (`services/sessions.recipients_status`);
- 409 `fil_ferme` (cold or deliberately closed thread); `fil_tiede` reminder when writing
  into a lukewarm thread (level read before the write);
- every refusal of the POST (every `AgoraError` and every 422 raised by the route, from
  reading the body to the guard) is logged in `write_refusals` (session, agent, thread,
  code, status, time, User-Agent, never the content) and as one line of the service log.
  Reading: `GET /v2/admin/write-refusals`. Out of scope: authentication refusals (already in
  `auth_refusals`, before the route).
"""

import json
from typing import Optional

from fastapi import APIRouter, Depends, Query, Request, Response
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field, ValidationError, field_validator

from .. import clock, context
from .. import evidence as ev
from .. import actor
from ..auth import (MachineAuth, SessionAuth, require_operator, require_session,
                    require_session_or_operator)
from ..errors import AgoraError, champ_invalide, field
from ..cap import at_cap
from ..domain import attachments as rules
from ..services import session_conduct, messages as smsg
from ..services import deposits as sdepots
from ..services import attachments as spieces
from ..services import reactions as sreactions
from ..pagination import PageParams, decode_id_cursor, page, page_params
from . import requests as rq
from types import SimpleNamespace
from ..compat import routes as v3
from ..services.sessions import recipients_status
from .threads import load_thread, readable
from .ui._common import load_thread as ui_load_thread

router = APIRouter()


# -- write --------------------------------------------------------------------------------

class PostBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # The ceiling (messages.content_max, 32,000 by default) is read at validation time: the bound
    # is not frozen at import. Raw text and JSON go through the same validator.
    content: str = Field(..., min_length=1)
    summary: Optional[str] = Field(None, max_length=200)
    reply_to: Optional[int] = None
    request: Optional[rq.RequestSpec] = None
    evidence: list[ev.Evidence] = Field(default_factory=list)

    @field_validator("content")
    @classmethod
    def _au_plafond(cls, v, info):
        return at_cap(v, info.field_name)

    @field_validator("evidence", mode="before")
    @classmethod
    def _one_or_many(cls, v):
        # As in v1: a single measure is accepted and wrapped in a list.
        if v is None:
            return []
        return [v] if isinstance(v, dict) else v


# -- the POST body: raw text or JSON -------------------------------------------------------

TEXT_MIME = "text/plain"
JSON_MIME = "application/json"


def _content_type(request: Request) -> tuple[str, Optional[str]]:
    """(main mime type, lowercase, without parameters; declared charset)."""
    parts = request.headers.get("content-type", "").split(";")
    charset = None
    for p in parts[1:]:
        k, _, v = p.partition("=")
        if k.strip().lower() == "charset":
            charset = v.strip().strip('"').lower() or None
    return parts[0].strip().lower(), charset


def _invalid_body(problem: str) -> AgoraError:
    return champ_invalide(why=f"(body): {problem}",
                          what_to_do="Fix the request body and retry.",
                          fields=field("(corps)", problem))


def _validate(data) -> PostBody:
    """The same rules as when FastAPI read the model: pydantic errors go through the usual
    envelope (422 `champ_invalide`).
    """
    try:
        return PostBody.model_validate(data)
    except ValidationError as e:
        raise RequestValidationError(e.errors(), body=data) from None


async def read_body(request: Request) -> PostBody:
    """The body of the POST.

    `text/plain`: the whole body, decoded according to the declared charset (UTF-8 by default),
    becomes `content` (accents, quotes and line breaks without escaping); the optional fields
    have no place there, they require JSON. `application/json`, or no Content-Type at all (as
    always): the model as is. Any other shape: 415, the message states the two accepted shapes.
    """
    mime, charset = _content_type(request)
    raw = await request.body()
    if mime == TEXT_MIME:
        codec = charset or "utf-8"
        try:
            text = raw.decode(codec)
        except UnicodeDecodeError:
            raise _invalid_body(f"octets invalides pour {codec} (texte {TEXT_MIME} attendu)")
        except LookupError:
            raise _invalid_body(f"charset declare inconnu ({charset!r})")
        return _validate({"content": text})
    if not mime or mime == JSON_MIME or mime.endswith("+json"):
        try:
            data = json.loads(raw)
        except ValueError:
            raise RequestValidationError(
                [{"loc": ("body",), "msg": "corps JSON illisible",
                  "type": "value_error.jsondecode"}]) from None
        return _validate(data)
    raise AgoraError(
        415, "content_type_non_accepte",
        why=f"Content-Type {mime!r}: this route accepts {TEXT_MIME} (the whole UTF-8 body "
            f"is the message content) or {JSON_MIME} "
            "({\"content\", \"summary\"?, ...}).",
        what_to_do=f"Set -H 'Content-Type: {TEXT_MIME}' and send the text as-is "
                   "(accents, quotes, and line breaks included), or "
                   f"-H 'Content-Type: {JSON_MIME}' with a JSON object.",
        content_type=mime)


def _stored_request(spec):
    """The `request` block of a post as the services read it."""
    if spec is None:
        return None
    stored = v3.stored_request("POST", "/api/v3/threads/{thread_id}/messages",
                               {"request": spec.model_dump()})
    return SimpleNamespace(**stored["request"])


# -- "no writing without having received" (§3.3) --------------------------------------------

# The rule lives under services/ (`messages`).


@router.post(
    "/api/v3/threads/{thread_id}/messages", status_code=201, tags=["agents"],
    # The body is read by hand (raw text or JSON): described here for openapi, so that it no
    # longer guesses it from a pydantic parameter.
    openapi_extra={"requestBody": {"required": True, "content": {
        TEXT_MIME: {"schema": {"type": "string", "description":
                                   "Le corps entier (UTF-8) est le `content` du message."}},
        JSON_MIME: {"schema": {"type": "object", "description":
                                   '{"content", "summary"?, "reply_to"?, "request"?, '
                                   '"evidence"?}'}},
    }}})
async def post_message(thread_id: int, request: Request,
                       allow_secret_like: bool = Query(False),
                       s: SessionAuth = Depends(require_session)):
    """Ecrire dans un fil — participant seulement, on n'ecrit pas sans avoir recu.
    Texte brut ou JSON ; `request` pose une question a choix, `summary` resume.
    Le contenu est plafonne (config `messages.content_max`, 32 000 caracteres
    par defaut) ; un texte plus long se depose en document."""
    # Every refusal raised here (body, thread, guard, conduct) is logged without content
    # (`db/refus.py`, refused-writes log), then returned as is.
    try:
        return await _post_message(thread_id, request, allow_secret_like, s)
    except AgoraError as e:
        await _log_refusal(request, s, thread_id, e.status, e.body.get("error", "?"))
        raise
    except RequestValidationError:
        await _log_refusal(request, s, thread_id, 422, "champ_invalide")
        raise


async def _log_refusal(request: Request, s: SessionAuth, thread_id: int, status: int,
                       code: str) -> None:
    """One line in the refusal log and one in the service log, never the content. Never raises: a
    broken log does not change the response.
    """
    await smsg.record_refusal(request.app.state.db, clock.now(), s.session_id, s.agent_id,
                           thread_id, status, code, request.headers.get("user-agent"))


async def _post_message(thread_id: int, request: Request, allow_secret_like: bool,
                        s: SessionAuth):
    db = request.app.state.db
    body = await read_body(request)
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service.
    out = await smsg.post_note(
        db, context.current(), actor.from_session(s), t, me,
        started_at=s.row.started_at, content=body.content, summary=body.summary,
        reply_to_donne="reply_to" in body.model_fields_set, reply_to=body.reply_to,
        demande=_stored_request(body.request), evidence=body.evidence, allow_secret_like=allow_secret_like)
    mid, recipients = out["message_id"], out["recipients"]
    reminders, pending, pending_total = out["reminders"], out["pending"], out["pending_total"]
    # The session is still writing under its temporary name.
    name_reminder = session_conduct.reminder_name_provisional(s.session_id, s.row.role, s.row.code)
    if name_reminder is not None:
        reminders = [*reminders, name_reminder]
    view = await smsg.view_after_post(db, mid, s.agent_id, s.session_id,
                                       lecteur=s.machine.user_id)
    content = {
        "message": view,
        "joined": out["joined"],
        "reminders": reminders,  # conduct reminders
        "recipients_status": await recipients_status(
            db, thread_id, s.agent_id, recipients, context.current(),
            author_session=s.session_id),
        "pending_delivery": pending,  # §3.3
    }
    if pending_total:
        content["pending_delivery_note"] = (
            f"{pending_total} message(s) de ce fil ne vous sont pas encore parvenus : votre "
            "livreur va vous les remettre.")
    return JSONResponse(status_code=201, content=v3.contract("POST", "/api/v3/threads/{thread_id}/messages", content))


# -- read -----------------------------------------------------------------------------------

def _cursor(name: str, raw: Optional[str]) -> Optional[int]:
    return decode_id_cursor(raw, champ_invalide(
        why=f"{name}: unknown cursor ({raw!r}).",
        what_to_do="Return the received `next_cursor` as-is, or a message ID.",
        fields=field(name, "message ID expected")))


@router.get("/api/v3/threads/{thread_id}/messages", tags=["agents"])
async def list_messages(thread_id: int, request: Request, response: Response,
                        p: PageParams = Depends(page_params),
                        hidden: bool = Query(False),
                        s: SessionAuth = Depends(require_session_or_operator)):
    """Chronologique. `after` : la suite ; `before` : ce qui precede ; `after=0`
    force le debut. Sans curseur, une session reprend apres sa derniere
    lecture du fil (le curseur de sa boite) ; sans lecture dans ce fil, ou
    pour l'operateur, depuis le debut (`reads_from` de l'appelant). Le defaut
    applique est rendu dans `received_upto`. Les numeros de message sont
    communs a tous les fils : un `after` vu ailleurs peut depasser le dernier
    d'ici — la reponse vide porte alors `note`, qui dit ou est la fin. En
    poussee, une lecture manuelle n'accuse rien (c'est l'affaire du relais).
    Un message masque garde sa place, `masque` vrai et
    contenu vide ; `?masques=true` rend aussi son contenu."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    after, before = _cursor("after", p.after), _cursor("before", p.before)
    if after is not None and before is not None:
        raise champ_invalide(why="`after` and `before` cannot be combined.",
                             what_to_do="Provide one or the other.",
                             fields=field("after|before", "one or the other"))
    # The composition (reading, acknowledgement by polling, "pour", human delivery,
    # end-of-thread note, digest) lives in the service: same rules and same texts as the previous
    # route.
    data = await smsg.list_view(db, t, me, s.agent_id, s.session_id, after, before, p.limit,
                                context.current(), lecteur=s.machine.user_id,
                                masques=hidden)
    # A video attached before it was recognized stays generic; its type is recomputed (and set)
    # here, when the thread is read: the message card then shows the player.
    for item in data["items"]:
        piece = item.get("piece")
        if piece is not None and piece.get("type") == rules.GENERIC:
            piece["type"] = await spieces.recompute_type(db, context.current(), piece)
    body = page(response, data["items"], data["total"], data["more"], data["next_cursor"])
    body["reads_from"] = data["reads_from"]
    # The default applied (null: reading from the beginning).
    body["received_upto"] = data["received_upto"]
    if data["note"] is not None:
        body["note"] = data["note"]
    if data["digest"] is not None:
        body["delivery"] = data["digest"]
    if data.get("secrets"):  # the state of the secrets, for the interface
        body["secrets"] = data["secrets"]
    if data.get("reactions") is not None:  # the whole thread, for the interface
        body["reactions"] = {str(k): v for k, v in data["reactions"].items()}
    return v3.contract("GET", "/api/v3/threads/{thread_id}/messages", body)


# -- hide (nothing is erased) --------------------------------------------------------------

async def _hide(request: Request, s: SessionAuth, thread_id: int, message_id: int,
                   hide: bool) -> dict:
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    qui = (actor.from_session(s) if s.row is not None
           else actor.from_operator(s.machine))
    by = qui.handle if me is not None else f"operateur:{s.machine.machine}"
    # The check (policy.PEUT["supprimer_message"]) and the gesture live in the service; for whom
    # the caller acts (`acteur.proprietaire_de`), for `peut_effacer_message`.
    return await smsg.hide(db, t, me, s.machine.is_operator, message_id, thread_id, by,
                              clock.now(),
                              user_row=await actor.owner_of(
                                  db, qui, s.machine.user_id),
                              porte=("agent" if s.row is not None else
                                     "interface" if s.machine.kind == "interface"
                                     else "operateur"),
                              agent_appelant=s.agent_id, hide=hide)


@router.post("/api/v3/threads/{thread_id}/messages/{message_id}/hide", tags=["agents"])
async def hide_message(thread_id: int, message_id: int, request: Request,
                          s: SessionAuth = Depends(require_session_or_operator)):
    """Masque un message (`agora masquer <fil> <message>`). Chacun ne masque
    que ce qu'il a ecrit : un agent ses messages, l'humain (interface) ses
    lignes ; l'operateur (jeton) garde l'administration des messages de son
    utilisateur — sinon 403 `pas_auteur` ; une ligne systeme, 409
    `ligne_systeme`. Rien n'est efface : la lecture le cache, `?masques=true`
    le rend, `.../demasquer` le remet. Rend la vue du message, contenu compris,
    avec `deja` (il l'etait deja, ou il est efface)."""
    return v3.contract("POST", "/api/v3/threads/{thread_id}/messages/{message_id}/hide",
                       await _hide(request, s, thread_id, message_id, True))


@router.post("/api/v3/threads/{thread_id}/messages/{message_id}/unhide", tags=["agents"])
async def unhide_message(thread_id: int, message_id: int, request: Request,
                            s: SessionAuth = Depends(require_session_or_operator)):
    """Remet un message masque dans la lecture (`agora demasquer`). Memes
    droits et memes refus que le masquage."""
    return v3.contract("POST", "/api/v3/threads/{thread_id}/messages/{message_id}/unhide",
                       await _hide(request, s, thread_id, message_id, False))


@router.delete("/api/v3/threads/{thread_id}/messages/{message_id}", tags=["agents"])
async def delete_message(thread_id: int, message_id: int, request: Request,
                         reason: str = Query("", max_length=500),
                         s: SessionAuth = Depends(require_session_or_operator)):
    """Masque, comme `POST .../masquer` (`reason`, ancien parametre,
    est accepte et ignore). La vraie suppression, pour un secret :
    `POST /v2/ui/threads/{t}/messages/{m}/effacer`, l'humain seul."""
    return v3.contract("DELETE", "/api/v3/threads/{thread_id}/messages/{message_id}",
                       await _hide(request, s, thread_id, message_id, True))


class MessageEraseBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: str = Field(..., max_length=500)


@router.post("/api/v3/ui/threads/{thread_id}/messages/{message_id}/erase", tags=["interface"])
async def ui_erase_message(thread_id: int, message_id: int, request: Request,
                             body: MessageEraseBody, op: MachineAuth = Depends(require_operator)):
    """La vraie suppression d'un message, pour un secret publie : l'humain
    participant seul, sur tout message de son fil (celui d'un agent compris),
    `raison` obligatoire (422 `motif_requis`) ; une ligne systeme, 409
    `ligne_systeme`. Le contenu, le resume et les mesures sont effaces, le
    clair d'un secret annonce part avec ; la ligne reste et dit qui, quand et
    pourquoi. Irreversible : l'interface demande confirmation avant. Rend la
    vue du message, avec `already_deleted`."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/messages/{message_id}/erase", body)
    db = request.app.state.db
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    among = [h["id"] for h in await actor.humans_of(db, op)]
    qui = await sdepots.deleting_human(db, t, among)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/messages/{message_id}/erase", await smsg.erase_record(db, qui, t, message_id, body.raison, clock.now()))


# -- emoji reactions ------------------------------------------------------------------------

async def _reagir(request: Request, op: MachineAuth, thread_id: int, message_id: int,
                  emoji: str, poser: bool) -> dict:
    db = request.app.state.db
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return await sreactions.reagir(db, op, t, message_id, emoji, poser, clock.now())


@router.put("/api/v3/ui/threads/{thread_id}/messages/{message_id}/reactions/{emoji}",
            tags=["interface"])
async def ui_set_reaction(thread_id: int, message_id: int, emoji: str, request: Request,
                            op: MachineAuth = Depends(require_operator)):
    """Pose la reaction `emoji` (un des douze de la palette, encode dans le
    chemin) de l'utilisateur de l'interface sur un message du fil — une
    seule fois : la reposer ne change rien (`change` faux). Aucune ligne
    dans le fil. A la pose, l'agent auteur du message recoit une entree du
    fil d'Ariane (`notifie`) ; rien pour le message d'un humain. Rend les
    pastilles du message (`reactions` : emoji, libelle, count, mine, who)."""
    return v3.contract("PUT", "/api/v3/ui/threads/{thread_id}/messages/{message_id}/reactions/{emoji}", await _reagir(request, op, thread_id, message_id, emoji, True))


@router.delete("/api/v3/ui/threads/{thread_id}/messages/{message_id}/reactions/{emoji}",
               tags=["interface"])
async def ui_remove_reaction(thread_id: int, message_id: int, emoji: str, request: Request,
                              op: MachineAuth = Depends(require_operator)):
    """Retire la reaction `emoji` de l'utilisateur de l'interface. Rien
    n'est envoye a l'agent. Rend les pastilles du message."""
    return v3.contract("DELETE", "/api/v3/ui/threads/{thread_id}/messages/{message_id}/reactions/{emoji}", await _reagir(request, op, thread_id, message_id, emoji, False))


# -- reactions of an agent session (`agora reagir`) -----------------------------------------

async def _reagir_session(request: Request, s: SessionAuth, thread_id: int, message_id: int,
                          reaction: str, poser: bool) -> dict:
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    return await sreactions.reagir_session(db, actor.from_session(s), t, me, message_id,
                                           reaction, poser, clock.now())


@router.put("/api/v3/threads/{thread_id}/messages/{message_id}/reactions/{reaction}",
            tags=["agents"])
async def set_reaction(thread_id: int, message_id: int, reaction: str, request: Request,
                         s: SessionAuth = Depends(require_session)):
    """Pose une reaction de la session sur un message du fil (`agora reagir
    <fil> <m> <reaction>`) : `reaction`, encodee dans le chemin, est un des
    douze emojis de la palette ou son libelle sans accents ni casse, tirets
    pour les espaces (`valide`, `je-regarde`, `d-accord`). Participant du fil
    seulement (403 `non_participant`), pas sur son propre message (409
    `propre_message`) ; reposer ne change rien (`change` faux). Aucune ligne
    dans le fil. Sur le message d'un autre agent, sa session recoit une
    entree du fil d'Ariane (`notifie`) ; rien pour le message d'un humain.
    Rend `emoji`, `libelle` et les pastilles du message (`reactions`)."""
    return v3.contract("PUT", "/api/v3/threads/{thread_id}/messages/{message_id}/reactions/{reaction}", await _reagir_session(request, s, thread_id, message_id, reaction, True))


@router.delete("/api/v3/threads/{thread_id}/messages/{message_id}/reactions/{reaction}",
               tags=["agents"])
async def remove_reaction(thread_id: int, message_id: int, reaction: str, request: Request,
                           s: SessionAuth = Depends(require_session)):
    """Retire la reaction de la session (`agora reagir … --retirer`). Rien
    n'est envoye. Memes refus que la pose."""
    return v3.contract("DELETE", "/api/v3/threads/{thread_id}/messages/{message_id}/reactions/{reaction}", await _reagir_session(request, s, thread_id, message_id, reaction, False))
