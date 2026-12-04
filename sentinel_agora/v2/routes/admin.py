"""`/v2/admin/*` routes: operator machine only (§2.3, §3.1).

The installation's front desk (authentication refusals, refused writes, enrollments) names
everybody's machines, sessions and threads; it is for the platform admin alone
(`require_admin_plateforme`, 403 `pas_admin_plateforme` for any other interface user).
Machines themselves belong to their owner.

- `GET  /v2/admin/refusals`: aggregated authentication and enrollment refusals;
- `GET  /v2/admin/write-refusals?code=&since=`: refused writes, one line each, without
  content, with `suivi` (the first message the same session then writes in the same thread,
  or null);
- `GET  /v2/admin/enrollments?state=`: codes (by default the pending ones), with requested
  machine, type, IP and age: check the facts before opening an access;
- `POST /v2/admin/enrollments/{code}/approve` `{machine?, replace?}`;
- `POST /v2/admin/enrollments/{code}/deny` `{reason}`;
- `GET  /v2/admin/machines`: machines, active token, identities of the user the caller acts
  for. The operator is the `operateur` object (not a row of `items`); `?retired=true` puts
  retired machines back into `items`;
- `POST /v2/admin/machines/{name}/revoke` `{reason}`: the token is refused from the next
  request on, open sessions go to `jeton_revoque`; another user's machine answers 404;
- `POST /v2/admin/machines/{name}/retirer` `{reason}`: revokes the active token if there is
  one, then hides the machine. The operator: 409 `operateur_non_retirable`. Already retired:
  409 `deja_retire`;
- `POST /v2/admin/threads/{id}/close` `{conclusion}`: close any thread, a right limited to
  this single write;
- `POST /v2/admin/threads/{id}/rename` `{subject}`: rename any non-archived thread;
- `POST /v2/admin/threads/{id}/goal` `{goal}`: set or replace the goal of a non-archived
  thread;
- `POST /v2/admin/threads/{id}/reopen` `{reason}`: reopen a closed thread, whether it was
  closed on purpose or by going cold. Close, rename, set the goal, reopen: the operator's four
  writes ON THREADS, nothing else;
- `GET  /v2/admin/presets` and `POST /v2/admin/presets` `{title, content, lieu?}`,
  `PATCH /v2/admin/presets/{id}` `{title?, content?, lieu?}`,
  `DELETE /v2/admin/presets/{id}`: the user's message presets (displayed title, ready-to-send
  content, shared by all threads). The one operator write that touches no thread; sending a
  preset creates nothing, the front POSTs its content through the existing `/v2/ui/message`
  route (same guards as a hand-written message).

The code is given with or without the hyphen, in any case (`KXQ-TPM`, `kxqtpm`).
"""

from typing import Literal, Optional

from fastapi import APIRouter, Depends, Query, Request, Response
from pydantic import BaseModel, ConfigDict, Field, field_validator

from ..compat import routes as v3
from ..compat.adapter import Code
from .. import clock, context, policy
from ..auth import MachineAuth, require_operator
from ..db.people import is_platform_admin
from ..db.threads import thread_scope as pdb
from .. import actor
from ..errors import AgoraError, champ_invalide, field
from ..cap import at_cap
from ..services import thread_access, thread_actions, machines, presets, refusal as refusal_svc, thread_views
from ..pagination import PageParams, decode_offset, offset_page, page_params
from ..services.thread_views import thread_view

PRESET_TITLE_MAX = presets.TITLE_MAX

router = APIRouter()


class ApproveBody(BaseModel):
    machine: Optional[str] = None
    replace: bool = False


class ReasonBody(BaseModel):
    reason: str = Field(min_length=1, max_length=300)


class MergeMachineBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    into: str = Field(..., min_length=1, max_length=63)
    reason: str = Field("", max_length=300)


class CloseThreadBody(BaseModel):
    """La conclusion tient en une ligne comme celle d'une
    session (300 caracteres au plus). L'operateur n'est jamais le createur du
    fil qu'il ferme, l'avertissement du createur ne le concerne pas ;
    `confirm` ne sert qu'a fermer malgre des demandes qui
    attendent encore une reponse (409 `demandes_en_attente` sans lui)."""
    model_config = ConfigDict(extra="forbid")
    conclusion: Optional[str] = None
    confirm: bool = False


class RenameThreadBody(BaseModel):
    """Le nouveau sujet, memes bornes que le PATCH du createur
    (3 a 200 caracteres, `garde.sujet`)."""
    model_config = ConfigDict(extra="forbid")
    subject: str


class GoalThreadBody(BaseModel):
    """Le but du fil, memes bornes que le PUT d'une session
    participante (une ligne, 1 a 300 caracteres, `une_ligne`)."""
    model_config = ConfigDict(extra="forbid")
    goal: str = Field(..., min_length=1, max_length=thread_actions.GOAL_MAX)


class ReopenThreadBody(BaseModel):
    """Le motif de reouverture, memes bornes que la porte des
    sessions (une ligne, 300 caracteres au plus, `une_ligne` : obligatoire,
    rouvrir un fil reveille ses participants)."""
    model_config = ConfigDict(extra="forbid")
    reason: Optional[str] = None


class PresetBody(BaseModel):
    """Titre affiche et contenu pret a partir. Bornes brutes
    portees par pydantic (le CHECK de la table `presets` garde le titre et le
    contenu non vides) ; le deblanchage, la ligne du titre et la garde
    anti-secrets se jouent dans la route, comme un message de l'interface.
    Le plafond du contenu suit celui d'un message
    (messages.content_max), lu au moment de valider."""
    model_config = ConfigDict(extra="forbid")
    title: str = Field(..., min_length=1, max_length=PRESET_TITLE_MAX)
    content: str = Field(..., min_length=1)
    place: Literal["thread", "for_you", "both"] = "thread"

    @field_validator("content")
    @classmethod
    def _au_plafond(cls, v, info):
        return at_cap(v, info.field_name)


class PresetPatchBody(BaseModel):
    """Mise a jour partielle — chaque champ donne remplace le
    sien, les autres ne bougent pas ; un corps vide ne change rien. Le plafond
    du contenu suit `messages.content_max`."""
    model_config = ConfigDict(extra="forbid")
    title: Optional[str] = Field(None, min_length=1, max_length=PRESET_TITLE_MAX)
    content: Optional[str] = Field(None, min_length=1)
    place: Optional[Literal["thread", "for_you", "both"]] = None

    @field_validator("content")
    @classmethod
    def _au_plafond(cls, v, info):
        return at_cap(v, info.field_name) if v is not None else v


def _served(method: str, path: str, result):
    return v3.contract(method, "/api/v3/admin" + path, result)


async def require_platform_admin(request: Request,
                                   op: MachineAuth = Depends(require_operator)) -> MachineAuth:
    """The operator acting for the platform admin (the user's interface, or the operator token of
    their machine), otherwise 403.
    """
    if not await is_platform_admin(request.app.state.db, op.user_id):
        raise AgoraError(403, "pas_admin_plateforme",
                         why="This counter (enrollments, refusals) is restricted to the "
                             "platform admin.",
                         what_to_do="Ask the platform admin.")
    return op


@router.get("/api/v3/admin/refusals", tags=["operateur"])
async def list_refusals(request: Request, response: Response,
                        p: PageParams = Depends(page_params),
                        op: MachineAuth = Depends(require_platform_admin)):
    db = request.app.state.db
    offset = decode_offset(p.after)
    items, total = await machines.page_refusals(db, p.limit, offset)
    return _served("GET", "/refusals", offset_page(response, items, total, offset))


@router.get("/api/v3/admin/write-refusals", tags=["operateur"])
async def list_write_refusals(request: Request, response: Response,
                              code: Optional[str] = Query(None, max_length=60),
                              since: Optional[str] = Query(None, max_length=40),
                              p: PageParams = Depends(page_params),
                              op: MachineAuth = Depends(require_platform_admin)):
    """Le journal des ecritures refusees, du plus recent au plus
    ancien. `code` : un code de refus (`non_recus`…) ; `since` : un horodatage
    ISO (UTC), les refus a partir de cet instant."""
    if since is not None:
        try:
            since = clock.format_dt(clock.parse(since))
        except (ValueError, TypeError):
            raise champ_invalide(
                why=f"since: unreadable timestamp ({since!r}).",
                what_to_do="Provide an ISO 8601 timestamp, e.g. 2026-10-01T00:00:00Z.",
                fields=field("since", "ISO timestamp expected"))
    db = request.app.state.db
    offset = decode_offset(p.after)
    code = None if code is None else Code("refusal_codes").to_old(code)
    items, total = await refusal_svc.page(db, p.limit, offset, code, since)
    return _served("GET", "/write-refusals", offset_page(response, items, total, offset))


@router.get("/api/v3/admin/enrollments", tags=["operateur"])
async def list_enrollments(request: Request, response: Response,
                           state: Literal["pending", "approved", "rejected", "delivered",
                                          "expired", "all"] = Query("pending"),
                           p: PageParams = Depends(page_params),
                           op: MachineAuth = Depends(require_platform_admin)):
    db = request.app.state.db
    now = clock.now()
    offset = decode_offset(p.after)
    stored = v3.stored_value("enrollments.state_filter", state)
    st = None if stored == "tous" else stored
    items, total = await machines.page_enrollments(db, st, p.limit, offset, now, op.user_id)
    return _served("GET", "/enrollments", offset_page(response, items, total, offset))


@router.post("/api/v3/admin/enrollments/{user_code}/approve", tags=["operateur"])
async def approve(user_code: str, body: ApproveBody, request: Request,
                  op: MachineAuth = Depends(require_platform_admin)):
    db = request.app.state.db
    now = clock.now()
    e = await machines.decidable(db, user_code, now)
    return _served("POST", "/enrollments/{user_code}/approve", await machines.approve_machine(
        db, e, body.machine, body.replace, op.machine, now, op.user_id))


@router.post("/api/v3/admin/enrollments/{user_code}/deny", tags=["operateur"])
async def deny(user_code: str, body: ReasonBody, request: Request,
               op: MachineAuth = Depends(require_platform_admin)):
    db = request.app.state.db
    now = clock.now()
    e = await machines.decidable(db, user_code, now)
    return _served("POST", "/enrollments/{user_code}/deny", await machines.refuse_one(
        db, e, body.reason.strip(), op.machine, now))


@router.get("/api/v3/admin/machines", tags=["operateur"])
async def list_machines(request: Request, response: Response,
                        p: PageParams = Depends(page_params),
                        retired: bool = Query(
                            False,
                            description="Inclure les machines retirées. Défaut : "
                                        "masquées. L'opérateur n'est jamais dans items."),
                        op: MachineAuth = Depends(require_operator)):
    db = request.app.state.db
    offset = decode_offset(p.after)
    now_dt = clock.now_dt()
    window = context.current().pulse.window_s
    items, total, operator = await machines.page_machines(
        db, p.limit, offset, window, now_dt, user_id=op.user_id, retired=retired)
    body = offset_page(response, items, total, offset)
    body["operateur"] = operator
    return _served("GET", "/machines", body)


@router.post("/api/v3/admin/machines/{name}/revoke", tags=["operateur"])
async def revoke(name: str, body: ReasonBody, request: Request,
                 op: MachineAuth = Depends(require_operator)):
    db = request.app.state.db
    now = clock.now()
    return _served("POST", "/machines/{name}/revoke", await machines.revoke_one(
        db, name, body.reason.strip(), op.machine, now, user_id=op.user_id))


@router.post("/api/v3/admin/machines/{name}/withdraw", tags=["operateur"])
async def withdraw(name: str, body: ReasonBody, request: Request,
                  op: MachineAuth = Depends(require_operator)):
    """Revoque si besoin, puis masque. Meme porte que `revoke`
    (le proprietaire, via `user_id`). L'operateur repond 409
    `operateur_non_retirable`, sans ecriture."""
    db = request.app.state.db
    now = clock.now()
    return _served("POST", "/machines/{name}/withdraw", await machines.withdraw(
        db, name, body.reason.strip(), op.machine, now, user_id=op.user_id))


@router.post("/api/v3/admin/machines/{name}/merge", tags=["operateur"])
async def merge_machine(name: str, body: MergeMachineBody, request: Request,
                        op: MachineAuth = Depends(require_operator)):
    """Merge a duplicate machine enrollment into another active machine of the same owner."""
    db = request.app.state.db
    now = clock.now()
    return await machines.merge_machines(
        db, name, body.into.strip(), body.reason.strip(), op.machine, now, user_id=op.user_id
    )


async def _operable_thread(db, thread_id: int, op: MachineAuth):
    """The thread, for an operator write (close, rename, set the goal, reopen). Scope is not
    enough: seeing a thread is not acting in it. `policy.peut_operer_fil`: the owner of a
    personal thread; for a team thread, a team member who takes part in it or whose agent
    created it. A thread seen only through rule 12 (one of their agents takes part) answers
    403 `fil_non_operable`.
    """
    t, _ = await thread_access.load(db, thread_id, None, None, user_id=op.user_id)
    p = await pdb.portee(db, thread_id)
    if p is None or not policy.can_operate_thread(
            op.user_id, p, await pdb.equipes(db, op.user_id),
            await pdb.thread_members(db, thread_id),
            await pdb.creator_owner(db, t.created_by)):
        raise thread_actions.not_operable(t)
    return t


@router.post("/api/v3/admin/threads/{thread_id}/close", tags=["operateur"])
async def close_thread(thread_id: int, request: Request, body: CloseThreadBody,
                       op: MachineAuth = Depends(require_operator)):
    """Fermer n'importe quel fil, par l'operateur — l'interface
    de l'utilisateur (cookie + en-tete `X-Agora-Interface`, c'est « l'operateur de
    l'interface ») ou le jeton operateur d'une machine : la meme porte
    `require_operator`. Le cas fondateur : des fils dont le createur
    n'existe plus, que personne ne pouvait fermer ; plus jamais de chirurgie
    en base. Droit circonscrit a CE geste : l'operateur ne gagne aucun autre
    droit d'ecriture, la limite de l'operateur reste la regle partout
    ailleurs. L'operateur n'est jamais createur ni participant : pas
    d'avertissement de createur ; la conclusion reste la formalite du jeton
    operateur d'une machine, et, par l'interface, celle de l'humain —
    proposee, non exigee (une ligne, garde anti-secrets sans
    echappatoire, meme regle qu'une session ; vide, la ligne du fil dit
    simplement « <nom> a fermé le fil » et la colonne du fil reste vide), sauf
    demande en attente (409
    `demandes_en_attente`, `pending` les liste ; `confirm: true` ferme quand
    meme et la conclusion dit les reponses manquantes). Reutilise la fermeture transactionnelle existante (`tdb.close`
    : message systeme a tous, entree `fermeture` au registre) avec
    `closed_by` NULL et `closed_reason` `operateur` ; le message systeme dit
    « Ferme par l'operateur <machine>, qui n'en est pas le createur », et la
    notification Ariane est signee de l'operateur (pas « Agora »). Un fil
    deja ferme ou archive repond son erreur propre, sans contournement."""
    db = request.app.state.db
    # The single path of the three guards (acces_fil.charger) replaces the re-read that was
    # copied here.
    t = await _operable_thread(db, thread_id, op)
    # The same service as the agents' guard; the operator is neither participant nor creator
    # (`me` None). The conclusion is required only from the operator token of a machine
    # (`user_id` null); the human signed in to the interface may give one without having to.
    mid = await thread_actions.close_record(db, context.current(), actor.from_operator(op), t, None,
                            body.conclusion, body.confirm,
                            optional_conclusion=op.user_id is not None)
    view = await thread_views.reload(db, thread_id, None, user_id=op.user_id)
    view["system_message_id"] = mid
    return _served("POST", "/threads/{thread_id}/close", view)


@router.post("/api/v3/admin/threads/{thread_id}/rename", tags=["operateur"])
async def rename_thread(thread_id: int, request: Request, body: RenameThreadBody,
                        op: MachineAuth = Depends(require_operator)):
    """Renommer n'importe quel fil non archive, par l'operateur
    — meme porte que la fermeture du l'interface de l'utilisateur
    (cookie + en-tete `X-Agora-Interface`) ou le jeton operateur d'une machine.
    Le cas fondateur : l'humain n'est jamais le createur des fils d'agents, et
    le PATCH du createur ne pouvait donc rien pour lui quand le sujet d'un fil
    avait pris de l'age. Droit circonscrit a CE geste : fermer,
    renommer, poser le but — les seuls gestes d'ecriture de
    l'operateur. Reutilise le renommage
    transactionnel existant (`tdb.rename` : message systeme a tous, entree
    `renommage` au registre) avec `agent_id` et `session_id` NULL — precedent
    de la fermeture operateur. Bornes (3-200) et garde anti-secrets sans
    echappatoire : exactement le PATCH du createur, `subject` identique ne
    trace rien (`renamed: false`). Un fil archive repond son erreur propre,
    sans contournement ; un fil ferme se renomme, comme il se renomme par le
    PATCH (lui aussi y a droit)."""
    db = request.app.state.db
    # The single path of the three guards (acces_fil.charger) replaces the re-read that was
    # copied here.
    t = await _operable_thread(db, thread_id, op)
    # The same service as the agents' guard (`renommage` event, operator text kept:
    # « Fil renommé par l'opérateur »).
    mid = await thread_actions.rename_record(db, context.current(), actor.from_operator(op), t,
                              None, body.subject)
    if mid is None:
        view = await thread_view(db, t, None, user_id=op.user_id)
        view["renamed"] = False
        return _served("POST", "/threads/{thread_id}/rename", view)
    view = await thread_views.reload(db, thread_id, None, user_id=op.user_id)
    view["renamed"] = True
    view["system_message_id"] = mid
    return _served("POST", "/threads/{thread_id}/rename", view)


@router.post("/api/v3/admin/threads/{thread_id}/goal", tags=["operateur"])
async def set_thread_goal(thread_id: int, request: Request, body: GoalThreadBody,
                          op: MachineAuth = Depends(require_operator)):
    """Poser ou remplacer le but de n'importe quel fil non archive, par
    l'operateur — meme porte que la fermeture et le
    renommage : l'interface de l'utilisateur (cookie + en-tete
    `X-Agora-Interface`) ou le jeton operateur d'une machine. Le cas
    fondateur : le but ne se posait que par une session participante, et
    l'interface n'a pas de session — le geste lui etait ferme. Reutilise la
    pose existante (`tdb.set_goal`) avec `agent_id` NULL, precedent des portes
    de fermeture et de renommage. La notification exigee est
    portee par la ligne systeme elle-meme : sans `caused_by_agent`, la boite
    (et donc la veille) de CHAQUE participant la sert — l'exclusion
    de l'auteur ne retire le message qu'a l'agent qui a cause le geste, et
    l'operateur n'en est aucun. Bornes (une ligne, 1-300) et garde anti-secrets
    sans echappatoire : exactement le PUT d'une session ; un fil ferme se voit
    poser son but (comme il se renomme), un archive repond son erreur propre."""
    db = request.app.state.db
    # The single path of the three guards (acces_fil.charger) replaces the re-read that was
    # copied here.
    t = await _operable_thread(db, thread_id, op)
    # The same service as the agents' guard (`but` event).
    mid = await thread_actions.set_goal_text(db, context.current(), actor.from_operator(op), t,
                               None, body.goal)
    view = await thread_views.reload(db, thread_id, None, user_id=op.user_id)
    view["system_message_id"] = mid
    return _served("POST", "/threads/{thread_id}/goal", view)


@router.post("/api/v3/admin/threads/{thread_id}/reopen", tags=["operateur"])
async def reopen_thread(thread_id: int, request: Request, body: ReopenThreadBody,
                        op: MachineAuth = Depends(require_operator)):
    """Rouvrir un fil ferme (volontairement ou au froid), par l'operateur — meme porte que fermer, renommer et poser le
    but : l'interface de l'utilisateur (cookie + en-tete `X-Agora-Interface`)
    ou le jeton operateur d'une machine. Le cas fondateur : la reouverture
    existait pour toute SESSION participante, et l'interface n'en a pas — le
    geste lui etait ferme, un fil clos n'en sortait plus par elle (« une discussion qui est clos, aujourd'hui je ne peux pas
    la réouvrir »). Droit circonscrit a CE geste. Reutilise la reouverture
    transactionnelle existante (`tdb.reopen` : message systeme a tous, entree
    `reouverture` au registre, fil redevenu frais) avec `agent_id` et
    `session_id` NULL — precedent de la fermeture operateur. Motif
    obligatoire (une ligne, garde anti-secrets sans echappatoire),
    exactement la porte des sessions ; l'invitation d'Ariane est signee de
    l'operateur. Un fil ouvert repond `deja_ouvert`, un archive son erreur
    propre, sans contournement."""
    db = request.app.state.db
    # The single path of the three guards (acces_fil.charger) replaces the re-read that was
    # copied here.
    t = await _operable_thread(db, thread_id, op)
    # The same service as the agents' guard (`reouverture` event, Ariane signal signed by the
    # operator).
    mid = await thread_actions.reopen_record(db, context.current(), actor.from_operator(op), t,
                             None, body.reason)
    view = await thread_views.reload(db, thread_id, None, user_id=op.user_id)
    view["system_message_id"] = mid
    return _served("POST", "/threads/{thread_id}/reopen", view)


# -- message presets -----------------------------------------------------------------------------
#
# The SQL lives in db/presets.py (it used to live here, like that of the health.py probes,
# now in db/health.py). The DDL lives in db/schema.py (`PRESETS_SQL`), the only source of the
# bounds.


@router.get("/api/v3/admin/presets", tags=["operateur"])
async def list_presets(request: Request, response: Response,
                       p: PageParams = Depends(page_params),
                       op: MachineAuth = Depends(require_operator)):
    """Les presets de l'operateur, par titre : la liste complete
    — titre, contenu et dates ; l'interface n'y affiche que les titres et garde
    le contenu pour l'envoi. Ordre `title` (les ex aequo par id)."""
    db = request.app.state.db
    offset = decode_offset(p.after)
    items, total = await presets.page(db, p.limit, offset, op.user_id)
    return _served("GET", "/presets", offset_page(response, items, total, offset))


@router.post("/api/v3/admin/presets", status_code=201, tags=["operateur"])
async def create_preset(request: Request, body: PresetBody,
                        op: MachineAuth = Depends(require_operator)):
    """Creer un preset : le titre affiche (une ligne, 1-100) et
    le contenu pret a partir (1 au plafond d'un message, messages.content_max),
    garde anti-secrets sans echappatoire sur les deux champs
    — les memes gardes que fermer ou renommer un fil. Le preset appartient a
    l'utilisateur au nom de qui l'operateur agit. Pas
    d'unicite de titre : un titre se reprend apres suppression."""
    db = request.app.state.db
    place = v3.stored_value("presets.lieu", body.place)
    return _served("POST", "/presets", await presets.create_new(
        db, context.current(), op.machine, body.title, body.content, clock.now(), op.user_id,
        place))


@router.patch("/api/v3/admin/presets/{preset_id}", tags=["operateur"])
async def patch_preset(preset_id: int, request: Request, body: PresetPatchBody,
                       op: MachineAuth = Depends(require_operator)):
    """Mise a jour partielle d'un preset : chaque champ donne
    remplace le sien (memes bornes et meme garde qu'a la creation), les autres
    ne bougent pas ; un corps vide ne change rien et rend le preset tel quel.
    `updated_at` avance des qu'un champ est ecrit. Inconnu ou a un autre utilisateur : 404 `inconnu`."""
    db = request.app.state.db
    place = v3.stored_value("presets.lieu", body.place)
    return _served("PATCH", "/presets/{preset_id}", await presets.edit(
        db, context.current(), op.machine, preset_id, body.title, body.content, clock.now(),
        op.user_id, place))


@router.delete("/api/v3/admin/presets/{preset_id}", tags=["operateur"])
async def delete_preset(preset_id: int, request: Request,
                        op: MachineAuth = Depends(require_operator)):
    """Supprimer un preset : le titre repart libre (pas
    d'unicite). Inconnu : 404 `inconnu` ; rend `{"retire": <id>}`."""
    db = request.app.state.db
    retire = await presets.delete_item(db, preset_id, op.user_id)
    return _served("DELETE", "/presets/{preset_id}", {"retire": retire})
