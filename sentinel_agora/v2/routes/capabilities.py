"""Capabilities: the vocabulary, the machines, and a session's capabilities.

Thin routes: request reading and the Pydantic shape here, the rest in
`services/capabilities.py`, the pure computation in `domain/capabilities.py`.

- `GET /v2/capacites`: the vocabulary (identifier, label, level, scope, contract method that
  carries it), with no per-tool value any more.
- `GET /v2/postes`: machines -> connector, machine capabilities, inventory, installations ->
  open sessions, with the effective capabilities of each session; accounts and quotas.
- `GET /v2/sessions/{id}/capacites`: a session's effective capabilities.

Only the machine's connector declares capabilities and measurements, through its machine
routes (`routes/postes.py`); a session declares nothing about itself.
"""

from __future__ import annotations

from fastapi import APIRouter, Depends, Request

from .. import context
from ..compat import routes as v3
from ..auth import MachineAuth, SessionAuth, require_machine, require_session_or_operator
from ..services import capabilities as svc

router = APIRouter()


@router.get("/api/v3/capabilities", tags=["agents"])
async def read_catalog(m: MachineAuth = Depends(require_machine)):
    """Le vocabulaire des capacites (fichier versionne du depot) : pour chacune,
    `id`, `libelle`, `niveau` (machine, outil, fournisseur), `portee` (session,
    installation, machine, compte) et `methode` (la methode du contrat des
    connecteurs qui la porte). Ce qu'un outil sait faire, c'est le connecteur
    de sa machine qui le declare, par introspection de ses adaptateurs."""
    return v3.contract("GET", "/api/v3/capabilities",
                       svc.vocabulary_value().vue())


@router.get("/api/v3/machines", tags=["agents"])
async def read_hosts(request: Request,
                      s: SessionAuth = Depends(require_session_or_operator)):
    """Les postes : leur connecteur (version, vivant), les capacites de la
    machine, leur inventaire (outils, racines, comptes : `detecte`,
    `confirme`, `exclu`), leurs installations et leurs sessions ouvertes, avec
    les capacites effectives de chaque session (`oui`, ou `non` avec la raison
    et la portee qui a tranche) ; les depots de chaque poste et leur case
    (`depots`, `depots_a_cocher`) ; les comptes et leurs quotas.
    Chaque installation et chaque outil de l'inventaire porte
    `famille`, `niveau` (lancer 4, terminer 2) et `deprecie`, dans l'ordre :
    non deprecie d'abord, niveau decroissant, nom. Chaque
    session porte `color_slot`, la case de couleur de son depot (celle de
    la vue Reseau, 0 a 13), null si elle n'est pas calculable ;
    et `color_hex`, la couleur libre du depot (`#rrggbb`, qui l'emporte sur
    la case), null sans couleur libre. Dans
    le catalogue d'une installation (`declaration.modeles`), `defaut` marque
    le defaut de l'OUTIL ; `modele_agora`, sur l'installation, est le defaut
    d'Agora pour l'outil (`actions.modeles_par_defaut`) s'il est a ce
    catalogue, sinon null : c'est lui qui part sans `--modele`, et le defaut
    de l'outil quand il est null. L'operateur le lit aussi, sans session.
    Seulement les machines et les comptes d'outil de l'utilisateur au nom de
    qui l'appelant agit."""
    return v3.contract("GET", "/api/v3/machines",
                       await svc.hosts(request.app.state.db, context.current(),
                            user_id=s.machine.user_id))


@router.get("/api/v3/sessions/{session_id}/capabilities", tags=["agents"])
async def capabilities_of_session(session_id: int, request: Request,
                            s: SessionAuth = Depends(require_session_or_operator)):
    """Les capacites effectives d'une session : `source` vaut `connecteur` si
    le connecteur de sa machine l'a declaree (sinon null : tout est « non
    declaree »). La session d'un autre utilisateur repond 404, comme une
    session inconnue. `lancees`, les sessions qu'elle (ou la
    lignee qu'elle releve) a lancees et qui vivent encore — `action_id`,
    `session_id` et `code` (null tant qu'elle ne s'est pas declaree),
    `role`, `fil` (`id`, `sujet`), `depuis` (la demande), `declaree`,
    `derniere_activite` (message ecrit ou tour, a defaut son debut)."""
    return v3.contract("GET", "/api/v3/sessions/{session_id}/capabilities",
                       await svc.of_the_session(request.app.state.db, session_id,
                                   user_id=s.machine.user_id))
