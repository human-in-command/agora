"""Agora's telemetry routes:

- `POST /v2/ui/telemetrie` `{evenements}`: silently receives the anomalies of the front
  sensor (`longtask`/loop freezes, slow calls, slow renders, `delai_poll`) and writes them
  into the server's rotating log (`telemetrie.jsonl`);
- `GET  /v2/ui/telemetrie`: full in-memory snapshot (reserved to the platform
  administrator or the operator tool, no UI screen any more);
- `POST /v2/ui/telemetrie/reinitialiser`: resets the in-memory counters (platform admin
  only).
"""

from typing import Any

from fastapi import APIRouter, Depends, Request
from pydantic import BaseModel, ConfigDict

from ... import clock, telemetry
from ...compat import routes as v3
from ...auth import MachineAuth, require_operator
from ...db.people import is_platform_admin
from ...errors import AgoraError

router = APIRouter()


def _served(method: str, path: str, result):
    return v3.contract(method, "/api/v3/ui" + path, result)



async def _require_platform_admin(request: Request, op: MachineAuth) -> None:
    """Same rule as the admin routes: the caller (web interface or operator
    token) must act for the platform admin."""
    if not await is_platform_admin(request.app.state.db, op.user_id):
        raise AgoraError(
            403,
            "pas_admin_plateforme",
            why="Reading server telemetry is restricted to the platform administrator.",
            what_to_do="Inspect the rotating log on the server via tools/agora-telemetrie.",
        )


class FrontBatchIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    events: Any = None


@router.get("/api/v3/ui/telemetry", tags=["interface"])
async def ui_read_telemetry(request: Request,
                            op: MachineAuth = Depends(require_operator)):
    """Photographie en mémoire des performances Back-end, SQLite et Front."""
    await _require_platform_admin(request, op)
    return telemetry.CURRENT.etat(clock.now())


@router.post("/api/v3/ui/telemetry", status_code=202, tags=["interface"])
async def ui_post_telemetry(body: FrontBatchIn,
                               op: MachineAuth = Depends(require_operator)):
    """Reçoit un lot borné d'anomalies du capteur Front et l'écrit au journal rotatif."""
    kept_items = telemetry.CURRENT.record_front(body.events, clock.now())
    return _served("POST", "/telemetry", {"accepted": kept_items})


@router.post("/api/v3/ui/telemetry/reset", tags=["interface"])
async def ui_reset_telemetry(request: Request,
                             op: MachineAuth = Depends(require_operator)):
    """Remet à zéro le registre mémoire de télémétrie."""
    await _require_platform_admin(request, op)
    telemetry.CURRENT.reset_all()
    return telemetry.CURRENT.etat(clock.now())
