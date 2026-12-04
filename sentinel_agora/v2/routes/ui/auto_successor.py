"""The automatic handoff above a context threshold, interface side:

- `GET  /v2/ui/reglages/releve-auto`: the signed-in user's setting
  `{actif, seuil, defaut, min, max, proposes, outils, aujourdhui}`: the header's switch, its
  threshold and the day's automatic handoffs;
- `PUT  /v2/ui/reglages/releve-auto` `{actif?, seuil?}`: set it (422 `champ_invalide`:
  `actif` not a boolean, `seuil` outside 150,000 - 900,000, or nothing to change); returns the
  setting;
- `PUT  /v2/ui/sessions/{id}/releve-auto` `{exclue}`: a session's « Ne pas relever
  automatiquement » exception (⋯ menu of Sessions); 404 for someone else's session.

Operator only (the interface).
"""

from typing import Any

from fastapi import APIRouter, Depends, Request
from pydantic import BaseModel, ConfigDict

from ... import actor
from ...compat import routes as v3
from ...auth import MachineAuth, require_operator
from ...services import auto_successor as svc

router = APIRouter()


def _served(method: str, path: str, result):
    return v3.contract(method, "/api/v3/ui" + path, result)



class SettingBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # Validated by `domain/releve_auto.valider_reglage` (422 refusal in Agora's shape, not
    # pydantic's).
    active: Any = None
    threshold: Any = None
    on_quota: Any = None


class ExcludedBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    excluded: Any = None


@router.get("/api/v3/ui/settings/auto-handoff", tags=["interface"])
async def ui_read(request: Request, op: MachineAuth = Depends(require_operator)):
    """Le reglage de la releve automatique de l'utilisateur connecte : `{actif, seuil, defaut, min, max, proposes, outils,
    aujourdhui}`."""
    return _served("GET", "/settings/auto-handoff", await svc.setting(request.app.state.db, op.user_id))


@router.put("/api/v3/ui/settings/auto-handoff", tags=["interface"])
async def ui_set(body: SettingBody, request: Request,
                   op: MachineAuth = Depends(require_operator)):
    """Met en marche ou arrete la releve automatique, ou change son seuil : `{actif?, seuil?, on_quota?}` (`on_quota` : bascule vers un
    autre outil quand le quota s'epuise). Rend le reglage."""
    return _served("PUT", "/settings/auto-handoff", await svc.set_setting(request.app.state.db, op.user_id, body.active, body.threshold,
                                                                          body.on_quota))


@router.put("/api/v3/ui/sessions/{session_id}/auto-handoff", tags=["interface"])
async def ui_exclude(session_id: int, body: ExcludedBody, request: Request,
                     op: MachineAuth = Depends(require_operator)):
    """« Ne pas relever automatiquement » : `{exclue: true}` pose
    l'exception sur la session, `false` la leve. Rend `{session_id,
    exclue}`."""
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    return _served("PUT", "/sessions/{session_id}/auto-handoff", await svc.exclure(db, qui, session_id, body.excluded, user_id=op.user_id))
