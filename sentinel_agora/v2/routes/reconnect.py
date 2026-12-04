"""« Reconnecter » a tool that got disconnected on a machine, from the « Pour toi » card
(`domain/reconnect.py` for the rule, `services/reconnect.py` for the state, in memory
only).

- the human, owner of the machine, in the interface ONLY (cookie and `X-Agora-Interface`
  header; never a machine, session or operator token: an agent neither starts nor concludes
  this flow):
  `POST /v2/ui/reconnexions` `{carte}` (start), `GET /v2/ui/reconnexions/{id}` (where it
  stands: the link to open, the outcome), `POST /v2/ui/reconnexions/{id}/code` `{code}` (the
  code of the sign-in page), `POST /v2/ui/reconnexions/{id}/annuler`;
- the machine's connector, with the token of ITS machine: `GET /v2/poste/reconnexion` (long
  wait) and `POST /v2/poste/reconnexion/{id}` (return a step).

The code only goes in a request body (never the address, which the proxy logs) and is never
sent back to the interface.
"""

from __future__ import annotations

from typing import Literal, Optional

from fastapi import APIRouter, Depends, Query, Request
from pydantic import BaseModel, ConfigDict, Field

from .. import auth
from ..compat import routes as v3
from ..compat import values
from ..auth import MachineAuth, require_machine
from ..errors import AgoraError
from ..services import reconnect as svc
from .machines import poste

router = APIRouter()


def _human(m: MachineAuth) -> MachineAuth:
    if m.kind != "interface" or m.user_id is None:
        raise AgoraError(403, "interface_seulement",
                         why="Only the human owner of the host, from their UI, can reconnect a "
                             "tool: never an agent, session, or machine token.",
                         what_to_do="Do it from the For you card.")
    return m


def _connector(m: MachineAuth) -> MachineAuth:
    poste(m)
    if m.kind == "interface":
        raise AgoraError(403, "connecteur_seulement",
                         why="This route is for the host connector.",
                         what_to_do="Use the /v2/ui/reconnexions routes.")
    return m


class StartIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    card: int


@router.post("/api/v3/ui/reconnects", tags=["interface"])
async def start(request: Request, body: StartIn, m: MachineAuth = Depends(require_machine)):
    """Lancer la reconnexion de l'outil coupe que montre la carte `carte`
    (« Pour toi », `deconnexions[].id`). Rend le flux : `etape` (`demande`,
    `lien`, `code`, `verification`, puis `fait`, `echoue`, `expire`,
    `annule`), `url` a ouvrir, `attend_code`, `message`, `expire_le`. Un seul
    flux a la fois par poste (409 `reconnexion_en_cours`) ; un connecteur
    qui ne sait pas le faire : 409 `reconnexion_impossible`."""
    _human(m)
    result = await svc.start(request.app.state.db, user_id=m.user_id, carte=body.card)
    return v3.contract("POST", "/api/v3/ui/reconnects", result)


@router.get("/api/v3/ui/reconnects/{stream_id}", tags=["interface"])
async def read_one(stream_id: str, m: MachineAuth = Depends(require_machine)):
    """Ou en est la reconnexion (jamais le code)."""
    _human(m)
    return v3.contract("GET", "/api/v3/ui/reconnects/{stream_id}",
                       svc.read_one(user_id=m.user_id, flux_id=stream_id[:40]))


class CodeIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # Wide bound here (a format refusal would state the length, not the code); the fine rule is
    # `domain/reconnect.code_lisible`.
    code: str = Field(..., max_length=4096)


@router.post("/api/v3/ui/reconnects/{stream_id}/code", tags=["interface"])
async def paste(stream_id: str, body: CodeIn, m: MachineAuth = Depends(require_machine)):
    """Le code affiche par la page de connexion de l'outil, pour le login en
    cours sur le poste : garde en memoire jusqu'a sa prise par le
    connecteur, puis oublie ; jamais en base, jamais au journal."""
    _human(m)
    return v3.contract("POST", "/api/v3/ui/reconnects/{stream_id}/code",
                       svc.paste(user_id=m.user_id, flux_id=stream_id[:40], code=body.code))


@router.post("/api/v3/ui/reconnects/{stream_id}/cancel", tags=["interface"])
async def cancel(stream_id: str, m: MachineAuth = Depends(require_machine)):
    """Annuler la reconnexion en cours : le connecteur abandonne le login."""
    _human(m)
    return v3.contract("POST", "/api/v3/ui/reconnects/{stream_id}/cancel",
                       svc.cancel(user_id=m.user_id, flux_id=stream_id[:40]))


@router.get("/api/v3/connector/reconnect", tags=["machines"])
async def wait_connector(request: Request, wait: float = Query(25, ge=0, le=svc.WAIT_MAX_S),
                         known: Optional[str] = Query(None, max_length=80),
                   m: MachineAuth = Depends(require_machine)):
    """Attente longue du connecteur : le flux de reconnexion de SON poste,
    `{flux: {id, outil, etape[, code]}}`, des qu'il differe de `connu`
    (`<id>:<etape>`) ; `{flux: null}` sans flux. A l'etape `code`, le code
    est rendu une seule fois (puis `verification`)."""
    _connector(m)
    # What the connector says it knows is `<id>:<step>`.
    stream_id, _, step = (known or "").rpartition(":")
    if stream_id:
        known = f"{stream_id}:{values.backward('reconnect.step').get(step, step)}"
    result = await svc.wait_connector(m.machine_id, connu=known, wait_s=wait,
                                      is_disconnected=auth.deconnexion(request, m))
    return v3.contract("GET", "/api/v3/connector/reconnect", result)


class HandedBackIn(BaseModel):
    model_config = ConfigDict(extra="ignore")
    step: Literal["link", "done", "failed"]
    url: Optional[str] = Field(None, max_length=4096)
    user_code: Optional[str] = Field(None, max_length=32)
    awaiting_code: bool = False
    message: Optional[str] = Field(None, max_length=300)


@router.post("/api/v3/connector/reconnect/{stream_id}", tags=["machines"])
async def hand_back(stream_id: str, body: HandedBackIn, m: MachineAuth = Depends(require_machine)):
    """Le connecteur rend une etape : `lien` (`url` a ouvrir, verifiee : https
    sur un hote de l'outil ; `attend_code` : il faut recopier un code ;
    `code_utilisateur` : celui a taper dans le navigateur), `fait` ou
    `echoue` (`message`). Jamais un jeton ni une adresse e-mail."""
    _connector(m)
    result = svc.hand_back_connector(
        m.machine_id, stream_id[:40], etape=values.to_old("reconnect.step", body.step),
        url=body.url, code_utilisateur=body.user_code, attend_code=body.awaiting_code,
        message=body.message)
    return v3.contract("POST", "/api/v3/connector/reconnect/{stream_id}", result)
