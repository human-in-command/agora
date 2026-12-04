"""A thread's scheduled wake-ups, part 1: the routes. The rules live in `domain/reveils.py`,
the gestures in `services/reveils.py`.

- `POST /v2/threads/{id}/reveils`: a participating session sets a wake-up
  (`agora reveil <fil> <texte> --dans 30m | --a 14:00 | --le 09/10 14:00
  [--toutes 20m] --jusqu-a <date|duration>`);
- `GET /v2/threads/{id}/reveils`: the thread's active wake-ups (`tous=true`: finished,
  withdrawn and stopped included), for whoever reads the thread;
- `DELETE /v2/threads/{id}/reveils/{n}`: a participating session withdraws it;
- `POST /v2/ui/threads/{id}/reveils`: the human sets one from the thread's panel, same
  rules, same body; they are its author;
- `DELETE /v2/ui/threads/{id}/reveils/{n}`: the human withdraws it from the thread's panel
  (interface; any thread they see);
- `POST /v2/ui/threads/{id}/reveils/apercu`: what a schedule would set, in plain words,
  without writing anything.
"""

from typing import Optional

from fastapi import APIRouter, Depends, Query, Request
from pydantic import BaseModel, ConfigDict, Field

from .. import actor, context
from ..auth import MachineAuth, SessionAuth, require_operator, require_session, \
    require_session_or_operator
from ..domain import wakeups as dr
from ..services import thread_access, wakeups
from ..services.thread_views import mes_agents
from .ui._common import load_thread as ui_load_thread

from ..compat import routes as v3

router = APIRouter()


class PreviewBody(BaseModel):
    """La programmation seule, sans texte (l'apercu de l'interface) : les mots de la commande, analyses par le serveur (heure de
    Paris). Une premiere echeance (`dans`, `a` ou `le`) ; `toutes` (toutes les
    N) ou `chaque` (des jours de la semaine, avec `a` pour l'heure) pour un
    reveil periodique, qui demande une fin : `jusqu_a` (date ou duree) OU
    `fois` (nombre d'occurrences). Tout champ nouveau se declare ici : le
    modele refuse l'inconnu."""
    model_config = ConfigDict(extra="forbid")
    # `in` is a Python keyword: the field is read and written under its alias.
    in_: Optional[str] = Field(None, alias="in", max_length=40)
    to: Optional[str] = Field(None, max_length=40)
    at: Optional[str] = Field(None, max_length=40)
    every_interval: Optional[str] = Field(None, max_length=40)
    until: Optional[str] = Field(None, max_length=40)
    every: Optional[str] = Field(None, max_length=80)
    times: Optional[int] = Field(None, ge=1, le=dr.FOIS_MAX)


class SetBody(PreviewBody):
    """Le corps d'une pose : la programmation (`ApercuBody`) et le texte, de
    1 caractere au plafond d'un message (`messages.content_max`, verifie par le
    service ; un preset y entre). Le modele ne borne que grossierement."""
    body: str = Field(..., max_length=dr.BODY_BASE_MAX)


def _stored(method: str, path: str, body: BaseModel) -> dict:
    """The body as the services read it."""
    return v3.stored_request(method, path, body.model_dump(by_alias=True))


@router.post("/api/v3/threads/{thread_id}/wakeups", status_code=201, tags=["agents"])
async def poser(thread_id: int, request: Request, body: SetBody,
                s: SessionAuth = Depends(require_session)):
    """Poser un reveil dans un fil ouvert ou l'on participe. A l'heure dite,
    Agora ecrit dans le fil « ⏰ Réveil n : <texte> », livre a TOUS les
    participants comme un message (la session qui l'a pose comprise), avec
    a qui il a ete livre. Periodique : sur la grille `premier + k x toutes`
    jusqu'a la fin (obligatoire, aussi lointaine qu'on veut). Refus : 422
    `champ_invalide` (le champ dit pourquoi), 409 `fil_ferme`, 403
    `non_participant`. Rend `reveil`, `ligne` (la phrase
    a afficher) et `system_message_id` (la ligne de pose)."""
    db = request.app.state.db
    t, me = await thread_access.load(db, thread_id, s.agent_id, s.session_id,
                                    user_id=s.machine.user_id)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/wakeups", await wakeups.poser(
        db, context.current(), actor.from_session(s), t, me,
        _stored("POST", "/api/v3/threads/{thread_id}/wakeups", body)))


@router.get("/api/v3/threads/{thread_id}/wakeups", tags=["agents"])
async def list_all(thread_id: int, request: Request, all_: bool = Query(False, alias="all"),
                 s: SessionAuth = Depends(require_session_or_operator)):
    """Les reveils du fil, par numero : actifs seulement, ou tous (`tous`)."""
    db = request.app.state.db
    t, _ = await thread_access.check_readable(db, thread_id, s.agent_id, s.session_id,
                                   s.machine.is_operator, user_id=s.machine.user_id)
    my = await mes_agents(db, s.machine.user_id)
    return v3.contract("GET", "/api/v3/threads/{thread_id}/wakeups",
                       {"thread_id": t.id, "items": await wakeups.list_all(db, t, my, all_)})


@router.delete("/api/v3/threads/{thread_id}/wakeups/{number}", tags=["agents"])
async def retirer(thread_id: int, number: int, request: Request,
                  s: SessionAuth = Depends(require_session)):
    """Withdraw an active wake-up from the thread: either the session that set it or any other
    participant. Refusals: 404 not_found, 409 wake_finished, 403 not_participant."""
    db = request.app.state.db
    t, me = await thread_access.load(db, thread_id, s.agent_id, s.session_id,
                                    user_id=s.machine.user_id)
    return v3.contract("DELETE", "/api/v3/threads/{thread_id}/wakeups/{number}", await wakeups.retirer(
        db, actor.from_session(s), t, me, number))


@router.delete("/api/v3/ui/threads/{thread_id}/wakeups/{number}", tags=["interface"])
async def ui_remove(thread_id: int, number: int, request: Request,
                     op: MachineAuth = Depends(require_operator)):
    """Withdraw a wake-up from the thread panel (operator interface)."""
    db = request.app.state.db
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("DELETE", "/api/v3/ui/threads/{thread_id}/wakeups/{number}", await wakeups.retirer(
        db, await actor.from_interface(db, op), t, None, number))


@router.post("/api/v3/ui/threads/{thread_id}/wakeups", status_code=201, tags=["interface"])
async def ui_set(thread_id: int, request: Request, body: SetBody,
                   op: MachineAuth = Depends(require_operator)):
    """L'humain pose un reveil depuis la fiche du fil : memes
    regles et meme corps que la commande `agora reveil`, tout fil ouvert
    qu'il voit (participant ou non : le reveil reveille les agents du fil).
    Le poseur est sa ligne humaine (409 `pas_d_humain` / `humain_ambigu`
    sinon) ; la ligne de pose le signe de son nom. Memes refus que la
    commande : 422 `champ_invalide`, 409 `fil_ferme`."""
    db = request.app.state.db
    qui = await actor.interface_human(
        db, op, without="un réveil a besoin d'un poseur", operation="pose le réveil",
        what_to_do_text="Poser un réveil par une session : agora reveil <fil> <texte> --dans 30m.",
        thread_id=thread_id)
    t, _ = await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/wakeups", await wakeups.poser(
        db, context.current(), qui, t, None, _stored("POST", "/api/v3/ui/threads/{thread_id}/wakeups", body)))


@router.post("/api/v3/ui/threads/{thread_id}/wakeups/preview", tags=["interface"])
async def ui_preview(thread_id: int, request: Request, body: PreviewBody,
                    op: MachineAuth = Depends(require_operator)):
    """Le resume en clair d'une programmation avant de la valider : `resume` (« chaque lundi à 09:00, de 12/10 09:00 à 30/11
    23:59 (8 fois au plus) »), `premier`, `fin`, `nombre`. Memes regles et
    memes refus que la pose (422 `champ_invalide`, le champ nomme) ; rien n'est
    ecrit, le fil doit seulement etre visible."""
    db = request.app.state.db
    await ui_load_thread(db, thread_id, user_id=op.user_id)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/wakeups/preview",
                       wakeups.preview(_stored("POST", "/api/v3/ui/threads/{thread_id}/wakeups/preview", body)))
