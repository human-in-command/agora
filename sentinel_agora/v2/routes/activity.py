"""Session activity and tokens: what the machine's connector sends, and the reading side
(now, the timeline).
"""

from __future__ import annotations

from typing import Optional

from fastapi import APIRouter, Depends, Query, Request
from pydantic import BaseModel, ConfigDict, Field

from ..auth import MachineAuth, SessionAuth, require_machine, require_session_or_operator
from .. import context, responses
from ..compat import routes as v3
from ..services import activity as svc
from .machines import poste

router = APIRouter()


class PermissionIn(BaseModel):
    """Ce que l'outil demande (`outil`, `description` : la
    commande), coupe par le serveur ; voir `docs/conception-permissions.md`."""
    model_config = ConfigDict(extra="forbid")
    tool: Optional[str] = Field(None, max_length=200)
    description: Optional[str] = Field(None, max_length=4000)


class ActivityIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    state: str = Field(..., max_length=20)
    detail: Optional[str] = Field(None, max_length=40)
    since: Optional[str] = Field(None, max_length=40)
    permission: Optional[PermissionIn] = None


class TokensIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    input: int
    output: int
    cache_read: int
    cache_write: int
    requests: Optional[int] = None


class SessionActiviteIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    session_id: int
    activity: Optional[ActivityIn] = None
    tokens: Optional[TokensIn] = None


class HostActivityIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    sessions: list[SessionActiviteIn] = Field(..., max_length=200)


@router.put("/api/v3/connector/activity", tags=["machines"])
async def host_activity(request: Request, body: HostActivityIn,
                            m: MachineAuth = Depends(require_machine)):
    """Le connecteur pousse, pour des sessions de SA machine, ce qu'elles font
    (`activite` : `etat` parmi `travaille`, `attend`, `inactif`, `inconnu`,
    `detail` court, `depuis`) et leurs tokens CUMULES depuis leur debut
    (`tokens` : `entree` hors cache, `sortie`, `cache_lu`, `cache_ecrit`,
    `requetes` facultatif). Un bloc absent laisse la valeur precedente. Chaque
    element est pris ou refuse, explicitement (`pris: false`, `code`,
    `raison`) : session inconnue, d'une autre machine ou terminee, bloc sans
    sa capacite (`agora/session.activity.read`, `agora/session.tokens.read`)
    declaree presente pour la session (`capacite_non_declaree`), valeur
    illisible (`champ_invalide`). Pris : `base` vrai quand les tokens refont
    la base (premier envoi, compteur qui recule) — aucun ecart compte.
    `activite.permission` (`outil`, `description`), facultatif,
    quand la session attend une permission ; au-dela de
    `sessions.permission_attente_min`, une carte « Pour toi » au proprietaire
    (`permission_attente`), fermee d'elle-meme a la reprise."""
    poste(m)
    items = v3.stored_body("PUT", "/api/v3/connector/activity", body).sessions
    return v3.contract("PUT", "/api/v3/connector/activity",
                       await svc.of_host(request.app.state.db, m.machine_id, items,
                              proprietaire=m.user_id, machine=m.machine,
                              permission_threshold_min=context.current().sessions.permission_attente_min))


@router.get("/api/v3/activity", tags=["agents"])
async def activite(request: Request, machine: Optional[str] = Query(None, max_length=63),
                   s: SessionAuth = Depends(require_session_or_operator)):
    """Maintenant : par poste, les sessions ouvertes de l'utilisateur au nom de
    qui l'appelant agit, avec leur activite (`etat`, `detail`, `depuis`,
    `age_s`, `fiabilite` de la capacite declaree ; trop vieille, `inconnu`
    et `perimee`), leurs tokens cumules et leur derniere heure (`travail_s`
    et tokens). `pourquoi_pas` : la raison de l'outil quand il ne sait pas
    dire l'activite ou les tokens."""
    return v3.contract("GET", "/api/v3/activity",
                       await svc.now_value(request.app.state.db, user_id=s.machine.user_id,
                                machine=machine))


@router.get("/api/v3/activity/history", tags=["agents"])
async def activity_history(request: Request,
                              since: int = Query(480, ge=1, le=7 * 24 * 60),
                              step: int = Query(5, ge=1, le=60),
                              machine: Optional[str] = Query(None, max_length=63),
                              s: SessionAuth = Depends(require_session_or_operator)):
    """La frise des `depuis` dernieres minutes, par tranches de `pas` minutes :
    pour chaque session de l'utilisateur qui y a travaille ou consomme
    (ouverte ou terminee depuis), le temps travaille (`travail_s`) et les
    tokens de chaque tranche, les tranches vides omises."""
    return responses.direct(v3.contract(
        "GET", "/api/v3/activity/history",
        await svc.history(request.app.state.db, user_id=s.machine.user_id,
                          since_min=since, step_min=step, machine=machine)))
