"""A secret entrusted from the interface: `POST /v2/ui/threads/{id}/secrets`. The service:
`services/secrets.py`.

Only a human signed in to the interface (cookie and interface header) sends it: a machine's
operator token is refused (403 `reserve_a_l_interface`), an agent session does not have
this door. The body has no length bound declared to Pydantic: a format refusal would not
copy the secret (`errors._probleme` only returns Pydantic's text), but the bounds are
checked in the domain, whose refusals never copy it (`domain/secrets.valider_secret`).
"""

from typing import Optional

from fastapi import APIRouter, Depends, Request
from pydantic import BaseModel, ConfigDict

from .. import actor, context
from ..compat import routes as v3
from ..auth import MachineAuth, require_operator
from ..errors import AgoraError
from ..services import messages as smsg
from ..services import secrets as ssecrets
from .ui._common import load_thread

router = APIRouter()


class UiSecretBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    secret: str
    note: Optional[str] = None


@router.post("/api/v3/ui/threads/{thread_id}/secrets", status_code=201, tags=["interface"])
async def ui_confier_secret(thread_id: int, body: UiSecretBody, request: Request,
                            op: MachineAuth = Depends(require_operator)):
    """Confie un secret (cle, jeton, mot de passe) aux sessions des agents du
    fil, au nom de l'humain connecte, dans ses fils. Le fil n'en garde que
    « 🔒 Secret confie par <humain> — <note> » ; le clair est livre aux
    sessions destinataires (figees a l'envoi) avec la consigne fixe, puis
    efface de la base des que toutes l'ont recu, au plus tard 24 h apres.
    La garde anti-secrets ne lit pas le secret ; la note, visible, si.
    Refus : 403 `reserve_a_l_interface`, 422 `secret_vide` ou
    `champ_invalide` (`secret`, `note`), 409
    `aucun_destinataire`, et ceux d'un message de l'interface (non
    participant, fil archive ou ferme). Rend `{message}` (masque)."""
    body = v3.stored_body("POST", "/api/v3/ui/threads/{thread_id}/secrets", body)
    if op.kind != "interface":
        raise AgoraError(403, "reserve_a_l_interface",
                         why="A secret can only be entrusted from the UI by the signed-in human.",
                         what_to_do="Open the thread in the Agora UI and use the Secret button.")
    db = request.app.state.db
    t, _ = await load_thread(db, thread_id, user_id=op.user_id)
    among = [h["id"] for h in await actor.humans_of(db, op)]
    mid = await ssecrets.entrust(db, context.current(), t, body.secret, body.note, among)
    return v3.contract("POST", "/api/v3/ui/threads/{thread_id}/secrets",
                       {"message": await smsg.view_for(db, mid)})
