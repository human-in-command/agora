"""Spawn a session from a thread, and terminate it.

Thin routes; the gesture lives in `services/lancement.py`, the pure guards in
`domain/lancement.py`.

The machine's connector (the service of the `agora` client), with the token of ITS machine,
never the operator's:
- `PUT /v2/poste/installations`: its machine (machine-scope capabilities such as the
  browser, roots, inventory: tools, roots, accounts, each `detecte` | `confirme` | `exclu`,
  the connector's contract and version), its tools (version, state, installation-scope
  capabilities computed by introspection, allowed repositories, permission mode, model
  catalog, outdated files, the tool's deviations); and `systeme` (the machine's OS, version,
  architecture, set on the machine);
- `GET /v2/poste/actions?attendre=25`: long poll; the actions aimed at it, taken
  (`en_cours`);
- `POST /v2/poste/actions/{id}/resultat`: `{statut: fait|refuse|echoue|
  non_pris_en_charge, detail, donnees: {session_key, job, pid, nom, url}}`.
- `GET /v2/poste/dossiers`: the folders where sessions have already run on this machine
  (source of repository discovery);
- `PUT /v2/poste/comptes`: the quotas of the machine's accounts, figures only; served by
  `GET /v2/postes`.
- `GET /v2/poste/sessions`: the open sessions of ITS machine, enough to recognize them on
  the machine (type, key, pid);
- `PUT /v2/poste/sessions/mesures`: per session of ITS machine, its session-scope
  capabilities (wake-up, pause on compaction, measurements, compaction) and the measurement.
- `GET /v2/poste/configuration`: what the user confirmed or excluded in THEIR inventory
  (tools, roots, accounts), their repository checkboxes, with a version; the actions long
  poll returns as soon as it changes.
- `PUT /v2/poste/choix`: the choices made at installation (`agora installer`), kept like
  those of the « Postes » view, traced « par l'installation ».

The user's interface (operator):
- `POST /v2/ui/postes/choix`: confirm or exclude a tool, a root, an account of a machine,
  check or uncheck a repository;
- `POST /v2/ui/comptes/{id}/rattacher`: an account local to the machine is the same as
  another one; `POST /v2/ui/comptes/{id}/detacher` undoes it.

An agent session (any actor can spawn):
- `POST /v2/threads/{id}/sessions` `{machine, outil, depot, role, brief}`;
- `POST /v2/sessions/lancer`: the same body plus `nouveau_fil: {sujet, but}`, which opens
  the closed thread and then spawns in it;
- `POST /v2/sessions/{ref}/terminer` (number, code or role);
  `POST /v2/actions/{id}/terminer` (a spawn that never declared itself).
  The user's interface has its own doors in `routes/ui.py`.
"""

from __future__ import annotations

import time
from typing import Annotated, Literal, Optional, Union

from fastapi import APIRouter, Depends, Query, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field, field_validator

from ..compat import routes as v3
from ..compat import wiring
from .. import actor as act
from .. import shutdown, auth, clock, context
from ..auth import MachineAuth, SessionAuth, require_machine, require_operator, require_session
from ..domain import capabilities as dc
from ..db import served_welcomes as asdb
from ..db import capabilities as cdb
from ..domain import client as dclient
from ..domain import guard
from ..domain import launch as dl
from ..domain import gaps as of
from ..domain import stale as dp
from ..domain.thread_rules import GOAL_MAX
from ..errors import AgoraError, champ_invalide
from ..cap import at_cap
from ..routes.installation import current_manifest
from ..services import capabilities as capsvc
from ..services import tool_connection as tool_connection_svc
from ..services import machines as mach_svc
from ..services import launch as svc
from ..services import served_welcomes as welcomes_svc
from ..services import metrics as msvc

State = Literal["detected", "confirmed", "excluded"]
Reliability = Literal["official", "observed", "assumed"]
ChoiceState = Literal["confirmed", "excluded"]

router = APIRouter()

# The paths served here; each one also names its rule in `compat.routes`.
INSTALLATIONS = "/api/v3/connector/installations"
FOLDERS = "/api/v3/connector/folders"
ACTIONS = "/api/v3/connector/actions"
CONFIG = "/api/v3/connector/config"
REVOKE = "/api/v3/connector/revoke"
ROTATION = "/api/v3/connector/rotation"
RESULT = "/api/v3/connector/actions/{action_id}/result"
ACCOUNTS = "/api/v3/connector/tool-accounts"
OUT_OF_CREDIT = "/api/v3/connector/out-of-credit"
CONNECTIONS = "/api/v3/connector/tool-connections"
SESSIONS = "/api/v3/connector/sessions"
METRICS = "/api/v3/connector/sessions/metrics"
WELCOME = "/api/v3/connector/sessions/{session_id}/welcome"
CHOICES = "/api/v3/connector/choices"
LAUNCH_NEW = "/api/v3/sessions/launch"
LAUNCH = "/api/v3/threads/{thread_id}/sessions"
TERMINATE = "/api/v3/sessions/{session_ref}/terminate"
HANDOFF = "/api/v3/sessions/{session_ref}/handoffs"
TERMINATE_LAUNCH = "/api/v3/actions/{action_id}/terminate"
OWNER_CHOICE = "/api/v3/ui/machines/choices"
# Ignoring a project a machine proposes. The former address (which said
# "repositories") stays answered by the same handler.
DISMISS = "/api/v3/ui/machines/projects/dismiss"
FORMER_DISMISS = "/api/v3/ui/machines/repositories/dismiss"
ATTACH = "/api/v3/ui/tool-accounts/{account_id}/attach"
DETACH = "/api/v3/ui/tool-accounts/{account_id}/detach"
MANUAL_ONLY = "/api/v3/ui/tool-accounts/{account_id}/manual-only"

WAIT_MAX = 55
# During the actions long poll, the version of the owner's choices is checked at this pace: a
# click in the « Postes » view reaches the connector within seconds, without waiting for the
# end of the wait.
CONFIGURATION_STEP_S = 3.0


def poste(m: MachineAuth) -> MachineAuth:
    if m.is_operator:
        raise AgoraError(403, "operateur",
                         why="The host service speaks with ITS machine's token, not "
                             "the operator's.",
                         what_to_do="Start the agora service with the machine token "
                                    "(~/.agora/jeton).")
    return m


class RepositoryIn(BaseModel):
    """Un depot decouvert (ou configure) par le poste."""
    model_config = ConfigDict(extra="forbid")
    name: str = Field(..., min_length=1, max_length=100)
    path: Optional[str] = Field(None, max_length=dl.PATH_MAX)
    source: Optional[Literal["configuration", "session", "root"]] = None
    to_approve: bool = False


class ModelIn(BaseModel):
    """Un modele du catalogue que le poste declare pour son
    outil — une chaine seule (le cas courant) dit l'identifiant tout seul.
    Une entree decrite peut porter sa fenetre de contexte
    (lue par le connecteur a la source de l'outil), entiere bornee."""
    model_config = ConfigDict(extra="forbid")
    id: str = Field(..., min_length=1, max_length=100)
    # The short label the interface displays (otherwise the last segment of the identifier), and
    # the tool's default (at most one, the first wins).
    label: Optional[str] = Field(None, min_length=1, max_length=dl.LABEL_MODEL_MAX)
    default: bool = False
    # The declared context window: an integer, 1 token to FENETRE_MODELE_MAX, the same
    # reasonable bound as the ceiling of context measurements. Strict: a boolean is not a window
    # (the domain silently discards it; the route refuses it).
    window: Optional[int] = Field(None, strict=True, ge=1, le=dl.MODEL_WINDOW_MAX)


class CapabilityConnectorIn(BaseModel):
    """Une capacite presente, telle que le connecteur la calcule."""
    model_config = ConfigDict(extra="forbid")
    via: Optional[str] = Field(None, max_length=dc.TEXTE_MAX)
    reliability: Optional[Reliability] = None
    precision: Optional[str] = Field(None, max_length=dc.TEXTE_MAX)
    # Sub-capabilities (`agora/session.terminate`: `cle`, `pid`), validated by
    # `domain/capabilities.lire_declaration`; forgotten here, the connector's whole declaration was
    # refused with a 422.
    modes: Optional[list[str]] = Field(None, max_length=8)


class StaleIn(BaseModel):
    """Un fichier de l'ancien Agora que le connecteur a
    trouve — un skill que l'outil lit, ou un guide d'un de ses depots. Le
    chemin, les lignes ou un motif apparait et les motifs ; jamais le
    contenu."""
    model_config = ConfigDict(extra="forbid")
    kind: Literal["skill", "guide"]
    path: str = Field(..., min_length=1, max_length=dp.PATH_MAX)
    # For a guide: the root of the repository through which it was found.
    repository: Optional[str] = Field(None, max_length=dp.PATH_MAX)
    lines: list[Annotated[int, Field(strict=True, ge=1)]] = Field(
        default_factory=list, max_length=dp.LINES_MAX)
    reasons: list[Annotated[str, Field(min_length=1, max_length=dp.REASON_MAX)]] = Field(
        default_factory=list, max_length=dp.REASONS_MAX)


class GapIn(BaseModel):
    """Une consigne de l'outil qui contredit Agora, et ce
    qu'en dit Agora — les textes de l'adaptateur du connecteur (le serveur
    n'en a aucun). `quand` : `toujours`, ou `lancee` (une session lancee ou
    une releve)."""
    model_config = ConfigDict(extra="forbid")
    instruction: str = Field(..., min_length=1, max_length=of.FIELD_MAX)
    reading: str = Field(..., min_length=1, max_length=of.FIELD_MAX)
    when: Literal["always", "launched"]


class InstallationIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    tool: str = Field(..., min_length=1, max_length=40)
    version: Optional[str] = Field(None, max_length=40)
    # The tool's state in the machine's inventory.
    state: Optional[State] = None
    present: dict[str, CapabilityConnectorIn] = Field(default_factory=dict)
    missing: dict[str, str] = Field(default_factory=dict)
    # Names (older connector) or objects {nom, chemin, source, a_approuver}.
    repositories: list[Union[str, RepositoryIn]] = Field(default_factory=list, max_length=500)
    permission: Optional[str] = Field(None, max_length=40)
    # The tool's model catalog: identifiers in its dialect (« claude-opus-5-5 »,
    # « providerId/modelId »), a described entry possibly carrying a short label, the default and
    # its context window. Forgotten here (extra=forbid), the whole declaration was refused with
    # a 422, the same incident as `modes`, hence the route test.
    models: list[Union[Annotated[str, Field(min_length=1, max_length=100)],
                       ModelIn]] = Field(default_factory=list, max_length=dl.MODELS_MAX)
    # The files of the old Agora that the tool reads, for the welcome sheet. Forgotten here
    # (extra=forbid), the whole declaration would be refused with a 422, the same incident again.
    stale: list[StaleIn] = Field(default_factory=list, max_length=dp.STALE_MAX)
    # What the tool says differently from Agora, for the welcome sheet. Same trap
    # (extra=forbid): the server accepts it BEFORE a connector sends it.
    gaps: list[GapIn] = Field(default_factory=list, max_length=of.GAPS_MAX)


class MachineDeclIn(BaseModel):
    """Les capacites de portee machine (le navigateur)."""
    model_config = ConfigDict(extra="forbid")
    present: dict[str, CapabilityConnectorIn] = Field(default_factory=dict)
    missing: dict[str, str] = Field(default_factory=dict)


class ConnectorIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    version: Optional[str] = Field(None, max_length=20)
    fingerprint: Optional[str] = Field(None, max_length=20)


class HostIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    installations: list[InstallationIn] = Field(..., max_length=20)
    # The machine's system {os, version, noyau, arch, wsl, python}.
    system: Optional[dict] = None
    # The connector's contract and version, what it declares about its machine, its roots
    # (browser), its inventory.
    contract: Optional[int] = None
    connector: Optional[ConnectorIn] = None
    machine: Optional[MachineDeclIn] = None
    roots: list[str] = Field(default_factory=list, max_length=20)
    inventory: Optional[dict] = None


def _without_empty(d: dict) -> dict:
    return {k: v.model_dump(exclude_none=True) if hasattr(v, "model_dump") else v
            for k, v in d.items()}


@router.put(INSTALLATIONS, tags=["machines"])
async def declare_host(request: Request, body: HostIn,
                         m: MachineAuth = Depends(require_machine)):
    """Le connecteur declare sa machine et ses outils : capacites calculees
    par introspection de ses adaptateurs (`presentes`, `absentes` avec la
    raison), de portee machine (`machine`) et installation (chaque outil),
    racines, inventaire (`detecte`, `confirme`, `exclu`) et, par outil, son
    catalogue de `modeles` (identifiants dans le dialecte de
    l'outil, une entree decrite pouvant porter un libelle court et le
    defaut). Remplace la declaration precedente. Capacite inconnue du
    vocabulaire ou d'une autre portee : 422, rien n'est ecrit. Les etats
    sont ceux que le proprietaire a choisis : un outil qu'il n'a pas confirme
    n'offre aucun geste, une racine qu'il n'a pas confirmee ne sert pas ;
    un outil qui n'est plus declare n'offre plus rien (`absents`)."""
    poste(m)
    if body.connector is not None:
        wiring.note_version(request, m.machine, body.connector.version)
    db = request.app.state.db
    data = body.model_dump(exclude={"installations", "machine"})
    data["installations"] = []
    for o in body.installations:
        it = o.model_dump(exclude={"present"})
        it["present"] = _without_empty(o.present)
        data["installations"].append(it)
    data["machine"] = ({"present": _without_empty(body.machine.present),
                        "missing": dict(body.machine.missing)}
                       if body.machine is not None else None)
    # The services read the stored names.
    data = v3.stored_request("PUT", INSTALLATIONS, data)
    # The state of each element is the owner's choice, not what the connector believes; a gesture
    # they did not allow is not offered, even by a connector lagging one choice behind.
    data = capsvc.bound_host_body(data, await capsvc.machine_choice(db, m.machine_id),
                                     capsvc.vocabulary_value().of_scope("installation"))
    out = {"machine": m.machine,
           "installations": await svc.declare_host(db, m.machine_id, data)}
    absent_ones = await capsvc.mark_missing_installations(
        db, m.machine_id, [o["outil"] for o in data["installations"]])
    if absent_ones:
        out["absents"] = absent_ones
    ignored = []
    if body.machine is not None or body.contract is not None:
        if data.get("machine") is None:
            data["machine"] = {}
        ignored += await capsvc.declare_machine(db, m.machine_id, data)
    if body.system is not None:
        discarded = await capsvc.declare_system(db, m.machine_id, data["systeme"], "poste")
        if discarded:
            ignored.append({"field": "systeme", "why": " ; ".join(discarded)})
    if ignored:
        out["ignored"] = ignored
    return v3.contract("PUT", INSTALLATIONS, out)


@router.get(FOLDERS, tags=["machines"])
async def machine_folders(request: Request, m: MachineAuth = Depends(require_machine)):
    """Les dossiers de travail des sessions qui ont tourne sur
    CE poste (tout agent, tout outil), du plus recent au plus ancien. Le
    service de poste en tire une source de sa decouverte des depots."""
    poste(m)
    return v3.contract("GET", FOLDERS, {
        "machine": m.machine,
        "dossiers": await svc.machine_folders(request.app.state.db, m.machine_id)})


@router.get(ACTIONS, tags=["machines"])
async def wait_actions(
        request: Request, wait: float = Query(25, ge=0, le=WAIT_MAX),
        configuration: Optional[str] = Query(
            None, max_length=40,
            description="La version des choix du propriétaire que le connecteur applique : si "
                        "elle change, l'appel revient tout de suite, sans action."),
        m: MachineAuth = Depends(require_machine)):
    """Long-poll : les actions qui visent ce poste, prises (`en_cours`) ; vide
    au bout de `attendre` secondes. Chaque appel dit le poste vivant. La
    reponse porte `configuration`, la version des choix du proprietaire pour ce
    poste (relire `GET /v2/poste/configuration` quand elle change), et —
    `version_servie`, la version du client publiée, quand elle
    diffère de celle que ce connecteur declare (et qu'elle lui est ouverte) :
    le connecteur verifie sa mise à jour aussitôt, sans attendre son heure."""
    poste(m)
    db = request.app.state.db
    # Computed once per call (the next one comes in a moment).
    capacites = await cdb.machine_capabilities(db, m.machine_id)
    served = dclient.to_say(current_manifest(),
                            dclient.declared_version(capacites), m.machine)
    fin = time.monotonic() + wait
    # Client gone, or owner disabled during the wait.
    parti = auth.deconnexion(request, m)
    while True:
        version = (await capsvc.configuration(db, m.machine_id, m.machine))["version"]
        if configuration is not None and version != configuration:
            return v3.contract("GET", ACTIONS, {"actions": [], "configuration": version,
                                                "version_servie": served})
        reste = fin - time.monotonic()
        actions = await svc.attendre(db, m.machine_id, max(0.0, min(reste, CONFIGURATION_STEP_S)),
                                     is_disconnected=parti)
        # On shutdown, the service returns immediately; do not rerun it step by step until the end of
        # the wait. Client gone (or account disabled): no new step either.
        if actions or reste <= CONFIGURATION_STEP_S or shutdown.asked() or await parti():
            out = {"actions": actions, "configuration": version}
            if served is not None:
                out["version_servie"] = served
            return v3.contract("GET", ACTIONS, out)


@router.get(CONFIG, tags=["machines"])
async def machine_configuration(request: Request, m: MachineAuth = Depends(require_machine)):
    """Ce que le proprietaire a confirme ou exclu de l'inventaire de CE poste, dans la
    vue Postes : `outils`, `racines`, `comptes` (`{cle: confirme|exclu}` ;
    absent : a confirmer), `depots` (`{cle: confirme|exclu}`,
    cle `dl.cle_depot` ; seul `confirme` est coche), `racines_confiance`
    (`{racine: confirme|exclu}` : sous une racine confirmee dont l'option est
    `confirme`, un depot sans case est approuve), `machine` (son nom chez Agora, pour la cle d'un
    compte local), `compte` (l'identifiant de son proprietaire) et `version`. Le connecteur l'applique : gestes seulement
    pour un outil confirme, racines confirmees seulement, rien d'un element
    exclu ; claude-code et cursor-agent ne lancent ni ne donnent la confiance
    que dans un depot coche."""
    poste(m)
    # `compte`, the machine's owner: `agora enroler` reuses it for a new short-code request.
    # `cle_publication` (Ed25519 base64), pinned by TOFU on the machine side (including
    # transparent migration of machines already enrolled).
    out = {**await capsvc.configuration(request.app.state.db, m.machine_id, m.machine),
           "compte": m.user_login}
    from .installation import current_publication_key
    cle = current_publication_key()
    if cle:
        out["cle_publication"] = cle
    return v3.contract("GET", CONFIG, out)


class RevocationIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: str = Field("ancienne installation retirée", min_length=1, max_length=300)


@router.post(REVOKE, tags=["machines"])
async def revoke_ce_token(request: Request, body: RevocationIn,
                            m: MachineAuth = Depends(require_machine)):
    """Le jeton appelant se revoque LUI-MEME — `agora
    installer` retire une ancienne installation et revoque son jeton avant
    de l'effacer. Seul ce jeton est revoque (pas un autre de la machine), et
    les sessions ouvertes de la machine sont terminees, comme une revocation
    de l'administrateur. Jamais un jeton operateur, d'interface ou
    d'application : 403 `revocation_refusee`. Le geste ne peut que retirer
    un acces : qui tient le jeton pouvait deja tout ce qu'il permet."""
    refus = mach_svc.self_revocation_refusal(m.kind, m.is_operator)
    if refus is not None:
        raise refus
    return v3.contract("POST", REVOKE, await mach_svc.revoke_self(
        request.app.state.db, m.machine_id, m.machine, m.token_id, body.reason, clock.now()))


@router.post(ROTATION, tags=["machines"])
async def renew_ce_token(request: Request, m: MachineAuth = Depends(require_machine)):
    """Le connecteur renouvelle le jeton de SA machine (tous les
    `poste.rotation_jeton_j` jours, 7 par defaut). Le serveur decide : jeton
    pas encore echu, `{renouvele: false, prochaine_le}` ; echu, un nouveau
    jeton (`token`, en clair dans cette seule reponse, jamais mise en cache)
    remplace l'ancien, qui vaut encore `recouvrement_s` secondes, le temps
    de l'ecrire. Les sessions ne sont pas touchees. Jamais le jeton
    operateur, d'interface ou d'application : 403 `rotation_refusee`."""
    data = await mach_svc.renew(request.app.state.db, m, context.current().poste,
                                     clock.now())
    return JSONResponse(headers=mach_svc.NO_STORE,
                        content=v3.contract("POST", ROTATION, data))


class ResultIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    status: str = Field(..., pattern="^(done|rejected|failed|unsupported)$")
    detail: Optional[str] = Field(None, max_length=2000)
    data: dict = Field(default_factory=dict)


@router.post(RESULT, tags=["machines"])
async def release_result(action_id: int, request: Request, body: ResultIn,
                          m: MachineAuth = Depends(require_machine)):
    """Le service de poste rend le resultat d'une action prise : `fait` (la
    session est lancee, `donnees.session_key` permet de la reconnaitre a sa
    declaration ; ou elle est terminee), sinon `refuse`, `echoue`,
    `non_pris_en_charge` avec `detail`. Une ligne systeme le dit dans le fil."""
    poste(m)
    return v3.contract("POST", RESULT, await svc.release(
        request.app.state.db, m.machine_id, action_id,
        v3.stored_request("POST", RESULT, body.model_dump())))


class WindowIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    window: str = Field(..., min_length=1, max_length=40)
    utilization: float = Field(..., ge=0, le=1e9)
    resets_at: Optional[str] = Field(None, max_length=40)
    scope: Optional[str] = Field(None, max_length=40)


class AccountIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    provider: str = Field(..., min_length=1, max_length=40)
    # The provider's label (« Anthropic »), given by its adapter.
    provider_label: Optional[str] = Field(None, max_length=60)
    label: str = Field(..., min_length=1, max_length=100)
    type: Literal["subscription", "api"]
    tools: list[str] = Field(default_factory=list, max_length=20)
    # The STABLE identifier of the account at the provider
    # (`anthropic:<organization>:<account>`), never a token; None if the provider gives none
    # (the account stays local to the machine).
    identifier: Optional[str] = Field(None, max_length=200)
    state: Optional[State] = None
    contract: Optional[int] = None
    present: dict[str, CapabilityConnectorIn] = Field(default_factory=dict)
    missing: dict[str, str] = Field(default_factory=dict)
    plan: Optional[str] = Field(None, max_length=40)
    quotas: list[WindowIn] = Field(default_factory=list, max_length=20)
    reliability: Optional[Reliability] = None
    error: Optional[str] = Field(None, max_length=300)
    # The machine did not read this account, Agora having told it to wait (`next_read_at`
    # of the previous response): neither an error nor a window.
    deferred: bool = False
    # In a `deferred` push, the machine asks for the account's read slot (its time has passed);
    # Agora gives it to only one machine at a time. Forgotten here (extra=forbid), the whole push
    # of connectors 0.1.125 was refused with a 422.
    request: bool = False


class AccountsIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    tool_accounts: list[AccountIn] = Field(..., max_length=20)


@router.put(ACCOUNTS, tags=["machines"])
async def declare_accounts(request: Request, body: AccountsIn,
                           m: MachineAuth = Depends(require_machine)):
    """Le connecteur pousse les comptes que le poste lit : leurs capacites de
    portee compte (`presentes`, `absentes`), l'`identifiant` stable du compte
    chez le fournisseur quand il en donne un (jamais un jeton), des CHIFFRES
    (`quotas` : `fenetre` 5h|semaine|solde <devise>, `utilisation` en % ou
    montant, `remise_le`) ou la raison (`erreur`). `outils` : les outils du
    poste qui consomment ce compte (leurs sessions y sont rattachees). La
    fiabilite est celle de l'adaptateur (`fiabilite` ne peut que l'abaisser).
    Nom ou capacite illisible : 422, rien n'est ecrit."""
    poste(m)
    return v3.contract("PUT", ACCOUNTS, await capsvc.declare_accounts(
        request.app.state.db, context.current(), m.machine_id, m.machine,
        items_accounts(body)))


class CreditEpuiseIn(BaseModel):
    """Un connecteur remonte un 429 / forfait épuisé en
    direct pour déclencher aussitôt l'alerte fil et la bascule de secours."""
    model_config = ConfigDict(extra="ignore")
    provider: str = Field(..., min_length=1, max_length=40)
    window: str = Field("5h", min_length=1, max_length=30)
    scope: Optional[str] = Field(None, max_length=40)
    resumes_at: Optional[str] = Field(None, max_length=40)
    detail: Optional[str] = Field(None, max_length=200)
    session_id: Optional[int] = Field(None, ge=1)


@router.post(OUT_OF_CREDIT, tags=["machines"])
async def report_out_of_credit(request: Request, body: CreditEpuiseIn,
                                 m: MachineAuth = Depends(require_machine)):
    """Remontée immédiate d'un forfait épuisé (429) par le
    connecteur, sans attendre le prochain sondage de quotas."""
    poste(m)
    return v3.contract("POST", OUT_OF_CREDIT, await capsvc.report_out_of_credit(
        request.app.state.db, m.machine_id, m.machine,
        **v3.stored_request("POST", OUT_OF_CREDIT, body.model_dump())))


def items_accounts(body: AccountsIn) -> list[dict]:
    """The pushed accounts, as the service reads them (stored names)."""
    items = []
    for c in body.tool_accounts:
        it = c.model_dump(exclude={"present"})
        it["present"] = _without_empty(c.present)
        items.append(it)
    return v3.stored_request("PUT", ACCOUNTS, {"tool_accounts": items})["comptes"]


class ConnectionIn(BaseModel):
    """L'etat de connexion d'un outil du poste. Contrat commun
    a tous les outils ; `extra="ignore"` : un champ que le connecteur
    ajoutera plus tard (la reconnexion, un autre outil) ne fera pas refuser
    toute la poussee. Jamais un jeton ni une adresse."""
    model_config = ConfigDict(extra="ignore")
    tool: str = Field(..., min_length=1, max_length=40)
    state: Literal["connected", "disconnected", "unknown"]
    since: Optional[str] = Field(None, max_length=40)
    reason: Optional[str] = Field(None, max_length=300)
    source: Optional[str] = Field(None, max_length=200)
    expires_on: Optional[str] = Field(None, max_length=40)
    pending: Optional[int] = Field(None, ge=0, le=100000)
    # The connector knows how to reconnect the tool from the card.
    reconnect: Optional[bool] = None

    @field_validator("since", "expires_on")
    @classmethod
    def _date(cls, v):
        """An unreadable date is dropped: the alert is better without its time than refused."""
        if v is None:
            return v
        try:
            return clock.format_dt(clock.parse(v))
        except ValueError:
            return None


class ConnectionsIn(BaseModel):
    model_config = ConfigDict(extra="ignore")
    tool_connections: list[ConnectionIn] = Field(..., max_length=20)


@router.put(CONNECTIONS, tags=["machines"])
async def declare_connections(request: Request, body: ConnectionsIn,
                              m: MachineAuth = Depends(require_machine)):
    """Le connecteur dit, a chaque battement, l'etat de
    connexion de chaque outil du poste (`connecte`, `deconnecte` depuis
    quand et pourquoi, avec les messages retenus sur le poste ; `inconnu`).
    Une coupure ouvre une carte « Pour toi » pour le proprietaire du poste,
    une seule, fermee d'elle-meme au retour ; tant qu'elle dure, les sessions
    de l'outil sur ce poste sont `injoignable` au pouls. Par outil : `pris`,
    ou la raison (`outil_non_declare`)."""
    poste(m)
    items = v3.stored_request("PUT", CONNECTIONS, body.model_dump())["connexions"]
    return v3.contract("PUT", CONNECTIONS, await tool_connection_svc.du_poste(
        request.app.state.db, m.machine_id, items))


@router.get(SESSIONS, tags=["machines"])
async def host_sessions(request: Request, m: MachineAuth = Depends(require_machine)):
    """Les sessions ouvertes de CE poste — `session_id`,
    `agent_type`, `adapter`, `session_key` (la cle de l'outil), `pid`,
    `mesure_le` — pour que le service de poste les reconnaisse dans ses
    fichiers locaux et les mesure."""
    poste(m)
    return v3.contract("GET", SESSIONS, {
        "machine": m.machine,
        "sessions": await msvc.host_sessions(request.app.state.db, m.machine_id)})


class MetricIn(BaseModel):
    """Ce que le poste mesure d'une session ; un champ non mesure s'omet."""
    model_config = ConfigDict(extra="forbid")
    model: Optional[str] = Field(None, max_length=100)
    context_used: Optional[int] = None
    context_max: Optional[int] = None
    in_turn: Optional[bool] = None
    # The date of THE VALUE, when the connector knows it (the timestamp of the measured turn).
    # Forgotten here once: the 422 rejected the whole batch of measurements, since the route
    # validates before the domain.
    measured_for: Optional[str] = Field(None, max_length=40)
    # The reasoning level served (ZCode). Forgotten here once, like measured_for: the 422
    # rejected the whole batch.
    reasoning: Optional[str] = Field(None, max_length=40)
    # The measurement contract: the nature of the value and the stated failure of its reading.
    # Like measured_for: forgotten here, the 422 would reject the whole batch (the domain
    # revalidates the values).
    nature: Optional[str] = Field(None, max_length=20)
    state: Optional[str] = Field(None, max_length=10)
    reason: Optional[str] = Field(None, max_length=300)


class SessionMesureeIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    session_id: int
    tool: Optional[str] = Field(None, max_length=40)
    # The version of the tool that carries the session, and the connector's contract.
    version: Optional[str] = Field(None, max_length=40)
    contract: Optional[int] = None
    present: dict[str, CapabilityConnectorIn] = Field(default_factory=dict)
    missing: dict[str, str] = Field(default_factory=dict)
    metrics: MetricIn = Field(default_factory=MetricIn)


class MachineMetricsIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    sessions: list[SessionMesureeIn] = Field(..., max_length=200)


@router.put(METRICS, tags=["machines"])
async def mesurer_sessions(request: Request, body: MachineMetricsIn,
                           m: MachineAuth = Depends(require_machine)):
    """Le connecteur pousse, pour chaque session de SA machine, ses capacites
    de portee session calculees par introspection (`presentes` : `{id: {via,
    fiabilite, precision}}`, `absentes` : `{id: raison}` — reveil, pause au
    compactage, contexte, modele, etat du tour, compactage), la version de
    l'outil et la mesure (`mesures` : `modele`, `contexte_utilise`,
    `contexte_max`, `en_tour`). Chaque element est pris ou refuse,
    explicitement (`pris: false`, `code`, `raison`) : session d'une autre
    machine (`autre_machine`), inconnue, terminee, capacite d'une autre
    portee (`capacite_hors_poste`), mesure sans sa capacite declaree presente
    dans le meme envoi (`capacite_non_declaree`), mesure illisible
    (`champ_invalide`). La declaration et la mesure remplacent les
    precedentes. Le connecteur redit chaque session au moins toutes les deux
    minutes : au-dela de 10 min, une mesure de session vivante est servie
    `perimee`, avec son age."""
    poste(m)
    db = request.app.state.db
    items = []
    for s in body.sessions:
        it = s.model_dump(exclude={"present"})
        it["present"] = _without_empty(s.present)
        items.append(it)
    items = v3.stored_request("PUT", METRICS, {"sessions": items})["sessions"]
    # The sessions of a tool the user excluded on this machine are no longer declared (a
    # connector lagging one choice behind).
    choice_m = await capsvc.machine_choice(db, m.machine_id)
    excluded_ones = {o for o, e in (choice_m.get("outil") or {}).items() if e == "exclu"}
    refused = [{"session_id": it["session_id"], "pris": False, "code": "outil_exclu",
                "raison": "outil exclu par le propriétaire sur ce poste (vue Postes d'Agora)"}
               for it in items if it.get("outil") in excluded_ones]
    r = await msvc.du_poste(db, m.machine_id,
                            [it for it in items if it.get("outil") not in excluded_ones],
                            proprietaire=m.user_id, machine=m.machine)
    r["sessions"] = refused + r["sessions"]
    return v3.contract("PUT", METRICS, r)


class WelcomeServedIn(BaseModel):
    """L'accueil qu'un connecteur a servi a une session."""
    model_config = ConfigDict(extra="forbid")
    tool: str = Field(..., min_length=1, max_length=asdb.TOOL_MAX)
    source: str = Field(..., min_length=1, max_length=asdb.SOURCE_MAX)
    body: str = Field(..., max_length=asdb.TEXTE_MAX)
    characters: int = Field(..., ge=0)
    bytes_: int = Field(..., alias="bytes", ge=0)
    max_characters: int = Field(0, ge=0)
    max_bytes: int = Field(0, ge=0)
    short: bool = False


@router.put(WELCOME, tags=["machines"])
async def set_welcome_served(session_id: int, request: Request, body: WelcomeServedIn,
                              m: MachineAuth = Depends(require_machine)):
    """Le connecteur de la machine pousse l'accueil qu'il a servi
    a l'une de SES sessions, tel que l'outil l'a recu — `texte` (64 000
    caracteres au plus ; au-dela, le connecteur le coupe), sa mesure
    (`caracteres`, `octets`), le plafond du canal d'accueil de l'outil
    (`plafond_caracteres`, `plafond_octets` ; 0 : inconnu), `courte` (la fiche
    courte, ou une ligne, servie faute de place), `outil` et `source`
    (`startup`, `resume`… : le hook qui l'a demande). Il remplace l'accueil
    precedent de la session ; l'heure est celle de la reception (`servi_le`).
    Refus : 404 `inconnu` (session inconnue, ou d'un autre utilisateur), 403
    `autre_machine` (une session d'une autre machine du meme utilisateur).
    La session le relit par `GET /v2/sessions/{id}/accueil` (`agora fiche
    --servie`)."""
    poste(m)
    return v3.contract("PUT", WELCOME, await welcomes_svc.poser(
        request.app.state.db, m.machine_id, m.user_id, session_id,
        v3.stored_request("PUT", WELCOME, body.model_dump(by_alias=True))))


class LaunchIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    machine: str = Field(..., min_length=1, max_length=63)
    # Optional (absent, "" or "auto" -> automatic arbitration by level/credits).
    tool: Optional[str] = Field(None, max_length=40)
    # Intelligence class requested when `tool` is omitted/auto (helper, agent,
    # coordinator, expert, no-one-else; default: agent).
    level: Optional[str] = Field(None, max_length=30)
    repository: Optional[str] = Field(None, max_length=100)
    # Or a folder, under the roots the machine declares.
    folder: Optional[str] = Field(None, max_length=dl.PATH_MAX)
    role: str = Field(..., min_length=1, max_length=dl.ROLE_MAX)
    # The brief goes as an argument of the launch line: it follows the ceiling of a message
    # (messages.content_max), read at validation time (the service guard checks it again).
    brief: Optional[str] = None

    @field_validator("brief")
    @classmethod
    def _au_plafond(cls, v, info):
        return at_cap(v, info.field_name) if v is not None else v

    # The model of the session to spawn, in the catalog the machine declares for the tool
    # (GET /v2/postes); absent: Agora's default for the tool (`actions.modeles_par_defaut`) if it
    # is in the catalog, otherwise the tool's; "": the tool's default. Outside the catalog: 422
    # `modele_hors_catalogue`.
    model: Optional[str] = Field(None, max_length=100)
    # Launch modes (`plan`, `ask` of cursor-agent) are removed; the field is still read so that
    # an old client setting one receives the refusal that says so (422 `mode_retire`), not a 422
    # about shape. Absent, empty or blank: the full agent.
    mode: Optional[str] = Field(None, max_length=20)
    # The reasoning level (`agora lancer --effort`; claude-code: low to max; zcode: a level of
    # the model, checked by the tool); absent: the tool's default. A tool without a level at
    # launch (cursor-agent): 422 `raisonnement_non_permis`.
    reasoning: Optional[str] = Field(None, max_length=40)
    # The session's isolation (`agora lancer --isolation`): `none` (the default: the session
    # starts on the repository) or `worktree` (Claude Code isolates it in a worktree).
    # claude-code only: any other tool, 422 `isolation_non_permise`; other value, 422
    # `isolation_invalide`.
    isolation: Optional[str] = Field(None, max_length=20)
    # Confirm a long brief (> 2,500 chars) after the pre-flight check that no static
    # specification is copied into it.
    confirm: bool = False


class NewThreadIn(BaseModel):
    """Le fil ferme ouvert par le lancement."""
    model_config = ConfigDict(extra="forbid")
    subject: str = Field(..., min_length=1, max_length=guard.SUBJECT_MAX)
    goal: Optional[str] = Field(None, max_length=GOAL_MAX)


class LaunchThreadNewIn(LaunchIn):
    new_thread: NewThreadIn


@router.post(LAUNCH_NEW, tags=["agents"])
async def launch_new_thread_flag(request: Request, body: LaunchThreadNewIn,
                          s: SessionAuth = Depends(require_session)):
    """Ouvre un fil fermé puis y lance la session.

    Meme corps que `POST /v2/threads/{id}/sessions`, plus `nouveau_fil`
    (`sujet` obligatoire, `but` facultatif). Le fil est de type `ferme` :
    le seul participant a la creation est la session qui lance (pas
    l'agent entier, donc pas de lancement d'office). La session lancee y
    entre a sa declaration — elle est le second participant, et
    `participants_insuffisants` ne s'applique pas. Rend l'action ; `fil`
    est le numero du fil cree."""
    return v3.contract("POST", LAUNCH_NEW, await svc.launch_new_thread(
        request.app.state.db, context.current(), act.from_session(s),
        v3.stored_request("POST", LAUNCH_NEW, body.model_dump()), user_id=s.machine.user_id))


@router.post(LAUNCH, tags=["agents"])
async def start_launch(thread_id: int, request: Request, body: LaunchIn,
                 s: SessionAuth = Depends(require_session)):
    """Lancer une session depuis un fil dont on est participant : poste
    (`machine`), `outil`, `depot` (parmi ceux que le poste permet, GET
    /v2/postes) ou `dossier` (chemin sous ses `racines`), `role`, `brief`,
    et `modele` facultatif — dans le catalogue déclaré par le poste de
    l'outil ; absent : le défaut d'Agora pour l'outil s'il est au catalogue, sinon celui de l'outil ; `""` : le défaut de l'outil.
    Plus de `mode`, toute session lancée travaille en plein agent.
    `outil` peut etre une famille
    (`cursor`, `claude`) : le serveur retient l'outil de la famille qui sait
    lancer sur ce poste, non deprecie d'abord, puis par niveau ; l'action
    rendue dit l'outil retenu. Rend l'action (`demandee`) ; la session
    entre dans le fil a sa declaration. Refus : interrupteur coupe (409
    `actions_coupees`), pas de poste vivant (409 `pas_de_poste`), depot non permis (422), modele
    hors catalogue (422 `modele_hors_catalogue`), `mode` posé (422
    `mode_retire` : les modes de lancement sont retirés)."""
    return v3.contract("POST", LAUNCH, await svc.start_launch(
        request.app.state.db, context.current(), act.from_session(s), thread_id,
        v3.stored_request("POST", LAUNCH, body.model_dump()), user_id=s.machine.user_id))


@router.post(TERMINATE, tags=["agents"])
async def terminer(session_ref: str, request: Request,
                   s: SessionAuth = Depends(require_session)):
    """Terminer une session lancee par Agora (capacite `agora/session.terminate`
    de son poste) : seulement la session elle-meme ou celle qui l'a lancee
    (ou leur heritiere par relance) ; sinon 403 `pas_lanceur`. `session_ref` :
    un numero, un code ou le role d'une session ouverte. Ref introuvable :
    404 `session_inconnue`."""
    return v3.contract("POST", TERMINATE, await svc.terminate_ref(
        request.app.state.db, context.current(), act.from_session(s), session_ref,
        user_id=s.machine.user_id))


class HandoffIn(BaseModel):
    """L'outil (relais manuel seul), le
    modele, l'effort et la confirmation pre-flight (`--confirmer`) de la releve,
    memes champs et memes gardes que `LancerIn` ; absents : ceux de l'ancienne."""
    model_config = ConfigDict(extra="forbid")
    tool: Optional[str] = Field(None, max_length=40)
    model: Optional[str] = Field(None, max_length=100)
    reasoning: Optional[str] = Field(None, max_length=40)
    confirm: bool = False


@router.post(HANDOFF, tags=["agents"])
async def relais(session_ref: str, request: Request,
                 s: SessionAuth = Depends(require_session),
                 body: Optional[HandoffIn] = None):
    """Passer le relais d'une session : elle redige sa
    passation (`agora passation`), Agora lance une releve au meme endroit
    (meme poste, meme outil ou celui choisi par `outil`, dossier, depot, role,
    modele si possible) qui reprend ses fils et ses demandes, puis l'ancienne
    est terminee (lancee par Agora) ou marquee « relayee ». Seulement la
    session elle-meme ou celle qui l'a lancee (403 `pas_lanceur`). Rend
    `{relais, ligne, fin}`."""
    from ..services import handoffs as handoff_svc
    body = body or HandoffIn()
    return v3.contract("POST", HANDOFF, await handoff_svc.ask(
        request.app.state.db, context.current(), act.from_session(s), session_ref,
        user_id=s.machine.user_id,
        **v3.stored_request("POST", HANDOFF, body.model_dump())))


@router.post(TERMINATE_LAUNCH, tags=["agents"])
async def terminate_launch(action_id: int, request: Request,
                             s: SessionAuth = Depends(require_session)):
    """Arreter un lancement dont la session ne s'est jamais declaree, par le numero de son action : le poste retrouve le job
    dans sa table des lancements et l'arrete. Memes droits que terminer (403
    `pas_lanceur`). Refus : 404 `lancement_inconnu` (pas un lancement, ou
    d'un autre utilisateur), 409 `lancement_non_fait`, `lancement_sans_job`, `deja_arretee`,
    `actions_coupees`, `pas_de_poste`. Si la session s'est
    declaree, elle est resolue et terminee comme `agora terminer <session>`
    (reponse : `session_id`, `lancement`) ; ses refus sont alors les siens."""
    return v3.contract("POST", TERMINATE_LAUNCH, await svc.terminate_launch(
        request.app.state.db, context.current(), act.from_session(s), action_id,
        user_id=s.machine.user_id))


# -- the user's interface: confirm, exclude, link accounts -----------------------------------

class ChoiceIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    machine: str = Field(..., min_length=1, max_length=63)
    kind: Literal["tool", "root", "tool_account", "repository", "trusted_root", "repository_zdr"]
    state: ChoiceState
    # tool: its name; root: its path; repository / repository_zdr: its `key`
    # (`machines[].repositories[].key`, or its path); trusted_root: the path of the root. An
    # account is designated by its id.
    key: Optional[str] = Field(None, min_length=1, max_length=capsvc.PATH_MAX)
    tool_account_id: Optional[int] = None


@router.post(OWNER_CHOICE, tags=["interface"])
async def ui_choose(request: Request, body: ChoiceIn,
                     op: MachineAuth = Depends(require_operator)):
    """Le proprietaire confirme ou exclut un element de l'inventaire d'un poste : un
    outil (`cle` : son nom), une racine (`cle` : son chemin), un compte
    (`compte_id`), ou coche (`confirme`) et decoche (`exclu`) un depot
    (`cle` : celle de `GET /v2/postes`, `postes[].depots[].cle`),
    ou pose l'option « confiance aux nouveaux depots » d'une racine
    (`racine_confiance`, `cle` : la racine ; `confirme` : active). Garde par Agora, relu par le connecteur du poste ; vaut
    tout de suite (un geste qui n'est plus permis ne s'offre plus). Element
    inconnu de l'inventaire du poste : 404 ; champ illisible : 422."""
    choice = v3.stored_body("POST", OWNER_CHOICE, body)
    identifie_par_compte = capsvc.INVENTORY_KINDS[choice.genre].identifie_par_compte
    if identifie_par_compte and choice.compte_id is None \
            or not identifie_par_compte and not choice.cle:
        raise champ_invalide(why="A tool, root, project, or root option is identified "
                                 "by `cle`, an account by "
                                 "`compte_id`.", what_to_do="Resend with the right field.")
    return v3.contract("POST", OWNER_CHOICE, await capsvc.choose(
        request.app.state.db, op, choice.machine, choice.genre, choice.etat,
        cle=choice.cle, compte_id=choice.compte_id))


class IgnoreRepositoryIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    machine: str = Field(..., min_length=1, max_length=63)
    key: str = Field(..., min_length=1, max_length=capsvc.PATH_MAX)
    # True ignores the repository, false stops ignoring it.
    ignored: bool = True


@router.post(DISMISS, tags=["interface"])
@router.post(FORMER_DISMISS, tags=["interface"], include_in_schema=False)
async def ui_ignore_repository(request: Request, body: IgnoreRepositoryIn,
                           op: MachineAuth = Depends(require_operator)):
    """Le proprietaire ignore (`ignore` vrai) un depot que son poste
    propose, ou ne l'ignore plus. `cle` : celle de `GET /v2/postes`
    (`postes[].depots[].cle`). Un depot ignore ne compte plus dans
    `depots_a_cocher` ; sa case n'est pas touchee, et rien n'est approuve.
    Machine d'autrui ou depot inconnu de l'inventaire : 404 ; chemin illisible : 422."""
    return v3.contract("POST", DISMISS, await capsvc.dismiss_repository(
        request.app.state.db, op, body.machine, body.key, body.ignored))


class MachineChoiceIn(BaseModel):
    """Les choix faits a l'installation, par cle."""
    model_config = ConfigDict(extra="forbid")
    tools: dict[str, ChoiceState] = Field(default_factory=dict)
    roots: dict[str, ChoiceState] = Field(default_factory=dict)
    tool_accounts: dict[str, ChoiceState] = Field(default_factory=dict)
    # The checkbox of each repository, by path (normalized by Agora).
    repositories: dict[str, ChoiceState] = Field(default_factory=dict)
    # B: the "trust new repositories" option, per root.
    trusted_roots: dict[str, ChoiceState] = Field(default_factory=dict)


@router.put(CHOICES, tags=["machines"])
async def host_choice(request: Request, body: MachineChoiceIn,
                         m: MachineAuth = Depends(require_machine)):
    """Les choix faits a l'installation du poste (`agora installer`, page
    locale ou texte), remontes par le jeton de SA machine : `{outils,
    racines, comptes, depots, racines_confiance : {cle: confirme|exclu}}` (un compte : sa cle telle que
    le connecteur la pousse ; un depot : son chemin). Meme effet qu'un choix de la vue Postes, trace
    « par l'installation » ; un element que le connecteur n'a pas encore
    declare est admis. Rien n'est garde si un element est illisible (422)."""
    m = poste(m)
    given = v3.stored_body("PUT", CHOICES, body)
    choix = capsvc.read_host_choice(given.outils, given.racines, given.comptes, given.depots,
                                    given.racines_confiance)
    return v3.contract("PUT", CHOICES, await capsvc.host_choice(
        request.app.state.db, m.machine_id, m.machine, choix))


class AttachIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    to: int


@router.post(ATTACH, tags=["interface"])
async def ui_attach(account_id: int, request: Request, body: AttachIn,
                       op: MachineAuth = Depends(require_operator)):
    """Attach a machine-local tool account to an existing account."""
    return v3.contract("POST", ATTACH, await capsvc.attach(
        request.app.state.db, op, account_id, body.to))


class DetachIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    machine: str = Field(..., min_length=1, max_length=63)


@router.post(DETACH, tags=["interface"])
async def ui_detach(account_id: int, request: Request, body: DetachIn,
                      op: MachineAuth = Depends(require_operator)):
    """Detach a machine's local tool account from the given account."""
    return v3.contract("POST", DETACH, await capsvc.detach_session(
        request.app.state.db, op, account_id, body.machine))


class ManualOnlyIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    manual_only: bool


@router.post(MANUAL_ONLY, tags=["interface"])
async def ui_manual_only(account_id: int, request: Request, body: ManualOnlyIn,
                         op: MachineAuth = Depends(require_operator)):
    """Marks or unmarks an account as manual-only (excluded from automatic
    arbitration, reachable only via explicit `--tool`). 404 if unknown or
    owned by another user."""
    return v3.contract("POST", MANUAL_ONLY, await capsvc.set_manual_only(
        request.app.state.db, op, account_id, body.manual_only))
