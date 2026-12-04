"""Answer a pending permission from Agora (`docs/conception-permissions.md`, part 2).

- the machine's connector: `PUT /v2/poste/permissions` (declare),
  `GET /v2/poste/permissions/{demande_id}/reponse` (long wait),
  `DELETE /v2/poste/permissions/{demande_id}` (withdraw), with the token of ITS machine;
- the human: `POST /v2/ui/permissions/{id}/reponse`, the interface ONLY (cookie of an
  authenticated human and the `X-Agora-Interface` header), never a machine, session or
  operator token;
- `GET /v2/ui/threads/{thread_id}/permissions`: what the thread displays while one of its
  sessions (belonging to the human) is waiting for a permission.
"""

from __future__ import annotations

from typing import Literal, Optional

from fastapi import APIRouter, Depends, Query, Request
from pydantic import BaseModel, ConfigDict, Field

from .. import auth, context
from ..compat import routes as v3
from ..auth import MachineAuth, require_machine, source_ip
from ..errors import AgoraError
from ..compat import values
from ..domain import permission_request as dpd
from ..services import thread_access
from ..services import permission_request as svc
from ..services import thread_permissions as thread_svc
from .machines import poste

router = APIRouter()


def _enabled() -> bool:
    return context.current().actions.reponse_permission


class PermissionRequestIn(BaseModel):
    """La demande que l'outil attend ; voir `domain/permission_request.lire_demande`."""
    model_config = ConfigDict(extra="forbid")
    session_id: int
    request_id: str = Field(..., max_length=64)
    type: Optional[Literal["tool", "sandbox", "other"]] = None
    tool: str = Field(..., max_length=200)
    # At most `ENTREE_MAX` bytes, checked by the domain; the bound here, in characters (the same
    # number), is only the format's safety net.
    input: str = Field(..., max_length=dpd.INPUT_MAX)
    input_truncated: bool = False
    input_sha256: str = Field(..., max_length=64)
    options: list[str] = Field(..., max_length=2)
    since: str = Field(..., max_length=40)
    expires_on: str = Field(..., max_length=40)


@router.put("/api/v3/connector/permissions", tags=["machines"])
async def declare(request: Request, body: PermissionRequestIn,
                   m: MachineAuth = Depends(require_machine)):
    """Le connecteur declare la permission qu'une session de SA machine attend
    (Claude Code : le hook `PermissionRequest`). `entree` : l'entree de
    l'outil en texte, `entree_sha256` son empreinte (sha-256 des octets
    UTF-8) ; `options` : ce que l'outil sait recevoir (`autoriser`,
    `refuser`) ; `expire_le` : l'echeance du hook (deux heures au plus). La
    commande montree a l'humain est tiree de l'entree par le serveur. Rejouee
    avec la meme `demande_id`, rend la demande deja posee. Refus : coupee
    (403 `reponse_permission_coupee`), session inconnue, d'une autre machine
    ou terminee, capacite `agora/session.permission.answer` non declaree,
    champ invalide (422)."""
    poste(m)
    path = "/api/v3/connector/permissions"
    result = await svc.declare(request.app.state.db, enabled=_enabled(), machine_id=m.machine_id,
                               machine=m.machine, user_id=m.user_id,
                               body=v3.stored_request("PUT", path, body.model_dump()))
    return v3.contract("PUT", path, result)


@router.get("/api/v3/connector/permissions/{request_id}/answer", tags=["machines"])
async def wait_answer(request: Request, request_id: str,
                      wait: float = Query(25, ge=0, le=svc.WAIT_MAX_S),
                           m: MachineAuth = Depends(require_machine)):
    """Attente longue du connecteur : `etat` de la demande (`ouverte`,
    `autorisee`, `refusee`, `expiree`, `repondue_ailleurs`, `retiree`) des
    qu'elle change, sinon `ouverte` au bout de `attendre` secondes. `decision`
    (`autoriser`, `refuser`) et `motif` seulement quand l'humain a repondu
    par Agora ; `entree_sha256` : l'entree a laquelle la reponse s'applique.
    Une demande d'une autre machine est inconnue (404)."""
    poste(m)
    result = await svc.wait_answer(request.app.state.db, machine_id=m.machine_id,
                                   demande_id=request_id[:64], wait_s=wait,
                                   is_disconnected=auth.deconnexion(request, m))
    return v3.contract("GET", "/api/v3/connector/permissions/{request_id}/answer", result)


@router.delete("/api/v3/connector/permissions/{request_id}", tags=["machines"])
async def withdraw(request: Request, request_id: str,
                   reason: Literal["withdrawn", "expired", "answered_elsewhere"] = Query(
                       "withdrawn"),
                  m: MachineAuth = Depends(require_machine)):
    """Le connecteur retire sa demande : `repondue_ailleurs` (le terminal a
    repondu), `expiree` (l'echeance du hook) ou `retiree`. Une demande deja
    fermee reste comme elle est ; rend son `etat`."""
    poste(m)
    result = await svc.withdraw(request.app.state.db, machine_id=m.machine_id,
                                demande_id=request_id[:64],
                                raison=values.to_old("permission.state", reason))
    return v3.contract("DELETE", "/api/v3/connector/permissions/{request_id}", result)


@router.get("/api/v3/ui/threads/{thread_id}/permissions", tags=["interface"])
async def of_thread(request: Request, thread_id: int, m: MachineAuth = Depends(require_machine)):
    """Les permissions qu'attendent, en ce moment, les sessions de
    l'utilisateur qui participent au fil — ce que le fil affiche au-dessus de
    la saisie, tant que le blocage dure (« Vu » dans « Pour toi » ne l'en
    retire pas). `items` : les cartes de « Pour toi », memes champs :
    `type: permission_demande` (Autoriser / Refuser par
    `POST /v2/ui/permissions/{id}/reponse`) ou `permission_attente` (la
    commande et `consigne`, ou repondre). Seulement les sessions du lecteur :
    les sessions d'autrui dans un fil partage n'y sont jamais. L'interface
    seule (403 `interface_seulement`) ; un fil hors de sa portee : 404."""
    if m.kind != "interface":
        raise AgoraError(403, "interface_seulement",
                         why="Pending permissions can only be read from a human's interface: "
                             "they carry their sessions' commands.",
                         what_to_do="Read them in the interface (the thread, or \"For You\").")
    db = request.app.state.db
    await thread_access.load(db, thread_id, None, None, user_id=m.user_id)
    items = await thread_svc.of_thread(db, thread_id, user_id=m.user_id, enabled=_enabled())
    return v3.contract("GET", "/api/v3/ui/threads/{thread_id}/permissions",
                       {"thread_id": thread_id, "items": items})


class AnswerIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    decision: Literal["allow", "deny"]
    reason: Optional[str] = Field(None, max_length=2000)
    input_sha256: str = Field(..., max_length=64)


@router.post("/api/v3/ui/permissions/{action_id}/answer", tags=["interface"])
async def answer(request: Request, action_id: int, body: AnswerIn,
                   m: MachineAuth = Depends(require_machine)):
    """L'humain autorise (cette fois-ci, cette commande) ou refuse (motif
    facultatif, transmis a l'outil) une permission qu'une de SES sessions
    attend. L'interface seule : 403 `interface_seulement` pour tout jeton
    (machine, session, operateur). `entree_sha256` : l'empreinte de l'entree
    affichee ; changee depuis, 409 `entree_changee`. La premiere reponse fait
    foi (409 `deja_fermee`) ; echue, 409 `expiree`. Jamais « toujours
    autoriser » : aucune regle permanente, aucun changement de mode."""
    if m.kind != "interface":
        raise AgoraError(403, "interface_seulement",
                         why="Only a human, from their interface, can answer a permission: "
                             "never an agent, session, or machine token.",
                         what_to_do="Answer from \"For You\", or in the session's terminal.")
    result = await svc.answer(request.app.state.db, action_id, enabled=_enabled(),
                              user_id=m.user_id, by=m.user_login or m.machine,
                              ip=source_ip(request),
                              decision=values.to_old("permission.decision", body.decision),
                              motif=body.reason, entree_sha256=body.input_sha256)
    return v3.contract("POST", "/api/v3/ui/permissions/{action_id}/answer", result)
