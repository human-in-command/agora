"""Delivery through the machine's connector: a single stream per machine. Thin routes; the
gesture lives in `services/connector_delivery.py`, the pure sorting in `domain/connector_delivery.py`.

The connector, with the token of ITS machine, never the operator's:
- `POST /v2/poste/sessions/{id}/livreur` `{livreur: connecteur}`: claim a session of its
  machine (it holds its delivery lock);
- `POST /v2/poste/attendre`: the long poll over all its sessions;
- `POST /v2/poste/accuses`: the acknowledgements, in batches;
- `POST /v2/poste/sessions/{id}/attente` (the ⏳ line of a message held back by a turn in
  progress) and `.../attente/{ligne}/remise` (✅).

A session is served by the connector that claimed it (`sessions.livreur`).
"""

from __future__ import annotations

from typing import Literal, Optional

from fastapi import APIRouter, Depends, Request, Response
from pydantic import BaseModel, ConfigDict, Field

from .. import auth, context
from ..compat import routes as v3
from ..auth import MachineAuth, require_machine
from ..services import turn_wait as turn_wait_svc
from ..services import connector_delivery as svc
from .inbox import item_view
from .machines import poste

router = APIRouter()


class DelivererIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    deliverer: Literal["connector"]


@router.post("/api/v3/connector/sessions/{session_id}/delivery", tags=["machines"])
async def claim(session_id: int, request: Request, body: DelivererIn,
                      m: MachineAuth = Depends(require_machine)):
    """Le connecteur revendique une session ouverte de SA machine
    (`connecteur` : il la sert desormais, par son flux). A n'appeler qu'en
    tenant le verrou de livraison de la session sur le poste. 404 inconnue, 403 autre
    machine, 409 `session_terminee` (avec `successor`)."""
    poste(m)
    path = "/api/v3/connector/sessions/{session_id}/delivery"
    stored = v3.stored_request("POST", path, body.model_dump())
    result = await svc.claim(request.app.state.db, m.machine_id, session_id,
                                   stored["livreur"])
    return v3.contract("POST", path, result)


class StreamSessionIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    session_id: int
    # The session's delivery is blocked by a definitive refusal of the connector's guard (the
    # reason); empty string: lifted; absent or null: unchanged (older connectors do not send it).
    blocked: Optional[str] = Field(None, max_length=200)
    # The connector's delivery cursor for this session (what it has already handed over);
    # absent: the last one acknowledged on Agora's side.
    after: Optional[str] = Field(None, max_length=40)
    listening: bool = True
    state: Literal["alive_idle", "alive_busy"] = "alive_idle"


class StreamIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    wait: float = Field(25, ge=0)
    sessions: list[StreamSessionIn] = Field(default_factory=list, max_length=200)
    limit: Optional[int] = Field(None, ge=1, le=svc.MAX_LIMIT)


@router.post("/api/v3/connector/wait", tags=["machines"])
async def attendre(request: Request, body: StreamIn, m: MachineAuth = Depends(require_machine)):
    """Long-poll de TOUTES les sessions que le connecteur sert : par session,
    les messages et entrees d'Ariane qui lui sont dus (la boite de la session,
    a l'identique : participant, rien en pause de
    poussee), au-dela de `apres` (sinon du dernier accuse). Une session qui
    `ecoute` est dite a l'ecoute pendant l'attente et bat a chaque appel
    (`etat`). Refusees, une par une : `inconnue` (aussi d'une autre machine),
    `terminee` (avec `successeur`), `non_revendiquee`,
    `curseur_invalide`. Revient tout de suite (`a_relire`) quand une session
    de la machine vient d'etre revendiquee hors de la demande."""
    poste(m)
    stored = v3.stored_request("POST", "/api/v3/connector/wait", body.model_dump())
    r = await svc.attendre(request.app.state.db, context.current(), m.machine_id,
                           m.machine, stored, auth.deconnexion(request, m), item_view)
    if r is None:
        return Response(status_code=204)
    return v3.contract("POST", "/api/v3/connector/wait", r)


class AckIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    session_id: int
    up_to: str = Field(..., min_length=3, max_length=40)


class AcksIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    acks: list[AckIn] = Field(..., max_length=500)


@router.post("/api/v3/connector/acks", tags=["machines"])
async def acknowledge_message(request: Request, body: AcksIn, m: MachineAuth = Depends(require_machine)):
    """Les accuses du connecteur, par lot : pour chaque session de SA machine,
    le curseur de boite du dernier element depose (ZCode : entre pour de
    vrai) — il avance, jamais en arriere, dans le mode de reveil de la
    session. Chacun pris (`curseur`) ou refuse (`inconnue` (aussi d'une autre machine),
    `terminee`, `curseur_invalide`, `curseur_futur`)."""
    poste(m)
    stored = v3.stored_request("POST", "/api/v3/connector/acks", body.model_dump())
    result = await svc.acknowledge_message(request.app.state.db, m.machine_id, stored["accuses"])
    return v3.contract("POST", "/api/v3/connector/acks", result)


class WaitIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    message_ids: list[int] = Field(..., min_length=1, max_length=turn_wait_svc.MESSAGES_MAX)
    since: str = Field(..., min_length=3, max_length=40)


@router.post("/api/v3/connector/sessions/{session_id}/pending", tags=["machines"])
async def announce_wait(session_id: int, request: Request, body: WaitIn,
                           m: MachineAuth = Depends(require_machine)):
    """Des messages deposes a une session de SA machine attendent
    sur le poste la fin d'un tour en cours (commence a `depuis`, ISO 8601) :
    la ligne ⏳ du fil de ces messages (un seul fil, ou la session
    participe), muette. Rend `ligne` (None : fil ferme, rien d'ecrit). 404
    inconnue ou message hors de ses fils, 403 autre machine, 409
    `session_terminee`."""
    poste(m)
    result = await turn_wait_svc.announce_message(request.app.state.db, machine_id=m.machine_id,
                                          user_id=m.user_id, session_id=session_id,
                                          message_ids=body.message_ids, depuis=body.since)
    return v3.contract("POST", "/api/v3/connector/sessions/{session_id}/pending", result)


@router.post("/api/v3/connector/sessions/{session_id}/pending/{line_id}/delivered", tags=["machines"])
async def delivered_wait(session_id: int, line_id: int, request: Request,
                         m: MachineAuth = Depends(require_machine)):
    """Les messages de la ligne ⏳ sont entres dans la session —
    elle y reagit ✅ (`pose` faux : deja fait). 404 : pas une ligne d'attente
    de cette session."""
    poste(m)
    result = await turn_wait_svc.put_back(request.app.state.db, machine_id=m.machine_id,
                                          user_id=m.user_id, session_id=session_id,
                                          row_id=line_id)
    return v3.contract(
        "POST", "/api/v3/connector/sessions/{session_id}/pending/{line_id}/delivered", result)
