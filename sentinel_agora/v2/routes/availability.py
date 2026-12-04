"""Availability routes. Interface only, on behalf of the signed-in user (like the "Personnes"
screen: making one's agent available is a human gesture, which the liaison itself does not
perform). Rules: `domain/availability.py`; gestures: `services/availability.py`. Out of
reach: 404 (rule 9).

- `GET    /v2/ui/availabilities`: the availabilities of one's agents.
- `POST   /v2/ui/availabilities` `{agent, team_id, direction, expires_at?,
  liaison?: launch|designate, session?, modele?}`: make available; `agent`: its handle
  `name@machine` or its number, among one's agents.
- `PATCH  /v2/ui/availabilities/{id}` `{direction?, expires_at?, liaison?, session?,
  modele?}`: modify (`expires_at: null` removes the expiry).
- `DELETE /v2/ui/availabilities/{id}`: withdraw, immediately.
- `GET    /v2/ui/teams/{team_id}/agents`: "Agents de l'equipe", for a team member: name,
  owner, listening; neither machine nor plan.
"""

from typing import Literal, Optional

from fastapi import APIRouter, Depends, Request
from pydantic import BaseModel, ConfigDict, Field, field_validator

from .. import actor, context
from ..compat import routes as v3
from ..auth import MachineAuth
from ..services import availability as svc
from .people import require_user

router = APIRouter()

Direction = Literal["listen", "open", "both"]
ModeLiaison = Literal["launch", "designate"]


def _session_as_text(v):
    """The designated session is given by its number, its code or its role; a number sent as a
    number (JSON) is worth the same as the text form (it used to be refused with 422).
    """
    return str(v) if isinstance(v, int) and not isinstance(v, bool) else v


class AvailabilityBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    agent: str = Field(..., max_length=130)
    team_id: int
    direction: Direction = "listen"
    expires_at: Optional[str] = Field(None, max_length=40)
    liaison: ModeLiaison = "launch"
    session: Optional[str] = Field(None, max_length=60)
    model: Optional[str] = Field(None, max_length=100)

    _session = field_validator("session", mode="before")(_session_as_text)


class EditBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    direction: Optional[Direction] = None
    expires_at: Optional[str] = Field(None, max_length=40)
    liaison: Optional[ModeLiaison] = None
    session: Optional[str] = Field(None, max_length=60)
    model: Optional[str] = Field(None, max_length=100)

    _session = field_validator("session", mode="before")(_session_as_text)


async def _human(db, u: MachineAuth):
    return await actor.interface_human(
        db, u, without="personne au nom de qui lancer la liaison", operation="met à disposition",
        what_to_do_text="Se connecter à l'interface avec son compte.")


@router.get("/api/v3/ui/availabilities", tags=["interface"])
async def list_availabilities(request: Request, u: MachineAuth = Depends(require_user)):
    """Les mises a disposition des agents de l'utilisateur."""
    return v3.contract("GET", "/api/v3/ui/availabilities",
                       await svc.my_availabilities(request.app.state.db, u.user_id))


@router.post("/api/v3/ui/availabilities", status_code=201, tags=["interface"])
async def create_availability(body: AvailabilityBody, request: Request,
                              u: MachineAuth = Depends(require_user)):
    """Mettre un de ses agents a disposition d'une de ses
    equipes ; la liaison est lancee (par defaut) ou designee."""
    db = request.app.state.db
    return v3.contract("POST", "/api/v3/ui/availabilities",
                       await svc.make_available(
        db, context.current(), await _human(db, u), u.user_id, agent=body.agent,
        team_id=body.team_id, direction=body.direction, expires_at=body.expires_at,
        liaison=body.liaison, session=body.session, modele=body.model))


@router.patch("/api/v3/ui/availabilities/{availability_id}", tags=["interface"])
async def update_availability(availability_id: int, body: EditBody, request: Request,
                              u: MachineAuth = Depends(require_user)):
    """Modifier le sens, l'expiration ou la liaison."""
    db = request.app.state.db
    return v3.contract("PATCH", "/api/v3/ui/availabilities/{availability_id}",
                       await svc.edit(
        db, context.current(), await _human(db, u), u.user_id, availability_id,
        direction=body.direction, expires_at=body.expires_at,
        expires_at_given="expires_at" in body.model_fields_set, liaison=body.liaison,
        session=body.session, modele=body.model))


@router.delete("/api/v3/ui/availabilities/{availability_id}", tags=["interface"])
async def delete_availability(availability_id: int, request: Request,
                              u: MachineAuth = Depends(require_user)):
    """Retirer, immediatement ; la liaison quitte les fils de
    l'equipe, et la reponse propose de l'arreter (`stop_liaison`)."""
    return v3.contract("DELETE", "/api/v3/ui/availabilities/{availability_id}",
                       await svc.remove(request.app.state.db, u.user_id, availability_id))


@router.get("/api/v3/ui/availabilities/{availability_id}/activity", tags=["interface"])
async def availability_activity(availability_id: int, request: Request,
                                u: MachineAuth = Depends(require_user)):
    """L'activite de l'agent dans l'equipe (annonces lancees
    ou prises : qui, quand, etat, lien), pour le proprietaire seul ; 404
    sinon."""
    return v3.contract("GET", "/api/v3/ui/availabilities/{availability_id}/activity",
                       await svc.activite(request.app.state.db, u.user_id, availability_id))


@router.get("/api/v3/ui/teams/{team_id}/agents", tags=["interface"])
async def team_agents(team_id: int, request: Request,
                      u: MachineAuth = Depends(require_user)):
    """« Agents de l'equipe », pour un membre de l'equipe."""
    return v3.contract("GET", "/api/v3/ui/teams/{team_id}/agents",
                       await svc.team_agents_list(request.app.state.db, u.user_id, team_id))
