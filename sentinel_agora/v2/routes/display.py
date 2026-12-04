"""The sender's display default: what they attach, deposit or open in a thread shows there as
one line (`ligne`) or full size (`grand`), unless a choice is made at sending time
(`affichage` in the body of `POST .../documents` and `POST .../travail`, `?affichage=` on
`POST .../pieces`, whose body is the file).

- **The human**: `GET`/`PUT /v2/ui/moi/affichage` `{affichage}`, the preference of the
  signed-in user (cookie and `X-Agora-Interface`).
- **An agent**: `GET`/`PUT /v2/moi/affichage` `{affichage}`, the default of the session's
  agent, for all its sessions (`agora affichage`).

Without a default set: `ligne`. Refusal: 422 `champ_invalide` (missing or unknown value).
"""

from typing import Any

from fastapi import APIRouter, Depends, Request
from pydantic import BaseModel, ConfigDict

from ..auth import MachineAuth, SessionAuth, require_operator, require_session
from ..services import display as saff
from ..compat import routes as v3

router = APIRouter()

OF_USER = "/api/v3/ui/me/display"
OF_AGENT = "/api/v3/me/display"


class DisplayBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # Validated by the domain (422 refusal in Agora's shape).
    display: Any = None


@router.get(OF_USER, tags=["interface"])
async def ui_read(request: Request, op: MachineAuth = Depends(require_operator)):
    """Le defaut d'affichage de l'utilisateur connecte : `{affichage}`."""
    return v3.contract("GET", OF_USER,
                       await saff.default_human(request.app.state.db, op.user_id))


@router.put(OF_USER, tags=["interface"])
async def ui_set(body: DisplayBody, request: Request,
                   op: MachineAuth = Depends(require_operator)):
    """Pose le defaut d'affichage de l'utilisateur connecte, `ligne` ou
    `grand` ; il vaut pour ce qu'il envoie ensuite. Rend `{affichage}`."""
    stored = v3.stored_body("PUT", OF_USER, body)
    return v3.contract("PUT", OF_USER, await saff.set_human(
        request.app.state.db, op.user_id, stored.affichage))


@router.get(OF_AGENT, tags=["agents"])
async def lire(request: Request, s: SessionAuth = Depends(require_session)):
    """Le defaut d'affichage de l'agent de la session : `{affichage}`."""
    return v3.contract("GET", OF_AGENT,
                       await saff.default_agent(request.app.state.db, s.agent_id))


@router.put(OF_AGENT, tags=["agents"])
async def poser(body: DisplayBody, request: Request,
                s: SessionAuth = Depends(require_session)):
    """Pose le defaut d'affichage de l'agent de la session (`agora
    affichage ligne|grand`), pour toutes ses sessions. Rend `{affichage}`."""
    stored = v3.stored_body("PUT", OF_AGENT, body)
    return v3.contract("PUT", OF_AGENT, await saff.set_agent(
        request.app.state.db, s.agent_id, stored.affichage))
