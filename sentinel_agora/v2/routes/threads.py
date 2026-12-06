"""Threads: creation, list, reading, renaming, entry of a participant, decision register,
mandate (§2.5 and §3.1 of the design).

- **Closed** (default): the creator sets the participants; any participant brings a new
  participant in, with or without the history (`reads_from`). A non-participant neither
  reads nor writes: 403 `non_participant`. The operator reads (read only), with their token
  alone, without a session, what their user reads.
- **Scope**: a thread out of the caller's scope (`services/thread_access.charger`,
  `domain/thread_scope.py`) answers 404, like a thread that does not exist; another user's agent
  does not enter (404).
- **Broadcast**: removed. Creating a thread `type: "broadcast"` answers 422
  `broadcast_supprime`. The three threads of that type left in the database became `ferme`
  (archived) with migration v35.
- No "open" thread: the only type that can be created is `ferme`.
- **Open to the team** (`open-to-team`): a hidden team thread (the 1-1 between liaisons,
  opened when an announcement is taken) becomes visible to the whole team, with no way back;
  `confirm: true` required.
- **Rename**: creator or mandate holder; traced by a system message and a `renommage`
  entry in the register.
- **Remove a participant** (any participant, the creator included): open thread only; all
  the agent's rows go (agent level and sessions), or the single row of a session targeted by
  `#code`, along with its unreceived Ariane entries and its open requests in the thread; a
  system line traces the gesture. Never the creator themselves (they close the thread or
  leave on their own), a human, or the mandate holder.
- **Leave** (`leave`): removing ONESELF, same path as removal (rows, Ariane, open
  requests), the target being the caller (their SESSION, not their whole agent; the agent's
  row if they took part through it, and the sisters that took part through it leave too),
  any participant (the human included, through the interface door); a creator who leaves
  hands over the creation, the mandate they held is lifted, the last participant does not
  leave; a line « X a quitté le fil » says so, and the leaver is re-invited normally.
- **Mute**: removed, leaving replaces it (existing mutes became departures, migration
  v54). `POST .../mute` from an older connector answers like `leave`, with an
  `avertissement`; `DELETE .../mute`: 410 `sourdine_retiree`.
- **Full identity**: a thread's creator is attached to their session; an invitation
  targets a session (`x@m#code`: that one, open; `x@m`: its only open session, 409
  `session_a_preciser` if there are several, agent level if there is none). Rights (creator,
  mandate holder) compare the full identity and require still being a participant, except
  the creator of a thread "without me" (`creator_absent`), who never entered it: they keep
  close, rename, set access.
- **Freshness** (§3.2): every access to the thread (`load_thread`) first applies the due
  effects (`acces_fil.rafraichir`); the sweeper (`sweeper.py`) does the same for threads
  nobody looks at. The level is returned in the view and the list, and can be filtered on
  (`palier`).
- **Close** (`close`): only the creator closes without a warning; any other participant
  must confirm (without `confirm: true`: 409 `pas_createur`; with it: closed, and the system
  message marks it « par X, qui n'en est pas le créateur », visible everywhere; the view
  says `closed_by_creator`). A request of the thread still waiting for a named recipient
  blocks too (409 `demandes_en_attente`, `pending`), unless `confirm: true`; the conclusion
  then states the missing answers. Conclusion mandatory; **reopen** (`reopen`): any
  participant, reason mandatory. Both notify with a system message and are recorded in the
  register.
- **Decision register**: at the head of each thread (the last 20 entries in the view, the
  whole register through `GET .../decisions`). Any participant records a decision; the mark
  « dit par l'utilisateur » (`said_by_human`) is reserved to the mandate holder (403
  `pas_mandataire`). `said_by` (`nom@agora`) names the human who said it, a human
  participant of the thread (422 `humain_non_participant`, `champ_invalide` for an agent);
  without it, the only human of the thread, failing that the owner's, 422 `humain_a_nommer`
  if there are several. The decision returns `said_by` (`handle`, `name`), null without a
  named human.
- **Anti-diary** (§3.4): a closed thread requires at least two participants, creator
  included (422 `participants_insuffisants`); without me, two participants other than the
  creator. A run of messages from a single session is reported in `reminders`
  (`write_reminders`, thresholds `conduct.*`).
- **Mandate**: chosen at creation (`mandate: {mode, take}`), floating by default. When
  floating, any participant the user has just spoken to takes it (`POST .../mandate`): the
  transfer is announced to everyone by a system message, recorded in the register and in
  `mandate_transfers`. When fixed, the mandate no longer moves: 409 `mandat_fixe`, with the
  sentence to give back to the user.

Choices settled here, the design being silent [choice]:
- `history` is mandatory when a participant enters: the creator chooses, Agora does not
  choose for them;
- unknown body fields are refused (422 `champ_invalide`): a `mandate` or a `request` sent
  before its batch is not silently ignored;
- a decision fits in 500 characters; it is recorded in an open thread only (closed thread:
  409 `fil_ferme`, reopen it); `message_id` must be a message of the thread readable by the
  caller. The mandate can be taken even in a closed (not archived) thread, as one renames
  it. `human_spoke_at` requires an explicit time zone (an « 18:02 » without a zone would be
  read as UTC, two hours off) and cannot be in the future. The mandate taken at creation
  writes no system message: the creation already announces it (thread view, Ariane
  invitation); it is recorded in the register;
- conclusion and reopening reason fit on one line (300 characters at most, no line break)
  and go through the secret guard without escape hatch; `reopen` without a reason -> 422
  `motif_requis`; archiving emits no message (the cold closing, just before, already
  notified); the list applies the due effects to the caller's threads before filtering.

- **Ariane thread**: `services/ariane.py`; rule in `db/delivery.py`.
- **View and access**: the thread view lives in `services/thread_views.py`, access and its
  freshness effects in `services/thread_access.py`; the transition aliases are removed, except
  `palier_of` (imported by the welcome sheet).
- **Gestures**: every write gesture on a thread lives in a service (`services/thread_actions.py`);
  the route reads the request, builds the actor and returns the view.

- **Goal**: a thread carries ONE goal (`PUT .../goal`, one long sentence). Any
  participating session sets and replaces it (the human's gesture lives on the operator
  side); each change leaves a system line in the thread, never an invisible change. The goal
  reads in the thread view and in the list (additive). The steps are removed: no more route
  to set or read them, the `thread_steps` table stays untouched in the database.

Choices settled here for the goal [choice]:
- the goal fits in 300 characters, and on a single line like a closing conclusion;
- the goal is set or replaced (PUT), it is not erased: a thread without a goal is a thread
  where nobody set one;
- the goal can be set even in a closed thread (as one renames it, one arranges there the
  rest of the work), never in an archived one.

Hooks for the rest:
- welcome sheet: `conduite.palier_of(t)`; only list `frais` there; each thread's mandate is
  in the view (`mandate`);
- conduct: `conduite.write_reminders` already picks one reminder at a time by rank
  (`domain/conduct.PRIORITY`); add the other detectors there;
- requests: number of open requests in the list and the view;
- the roadmap is removed; the goal can be set from creation (`goal`), a thread created
  without a goal receives a soft reminder (`reminders`, rule `sans_but`), never a refusal.
"""

from typing import Literal, Optional

from fastapi import APIRouter, Depends, Query, Request, Response
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field

from .. import clock, context, responses as direct_responses
from ..domain.thread_row import Thread
from ..domain.thread_rules import TYPE_MAX
from ..domain.identity import Target
from ..domain.invitations import REASON_MAX
from .. import actor
from ..errors import AgoraError, champ_invalide, field
from types import SimpleNamespace
from ..compat import routes as v3
from ..services import thread_access, session_conduct, thread_actions, thread_views
from ..services.thread_views import decision_view, thread_view
from ..pagination import PageParams, decode_id_cursor, decode_offset, offset_page, page, page_params
from ..auth import SessionAuth, require_session, require_session_or_operator

router = APIRouter()


# -- access -------------------------------------------------------------------------
#
# The thread view (`services/thread_views.py`) and access with its freshness effects
# (`services/thread_access.py`) live under services/. What remains here are the two `SessionAuth`
# adapters that the other thread routes (messages, documents, requests, Ariane) share.

async def load_thread(db, tid: int, s: SessionAuth) -> tuple[Thread, Optional[dict]]:
    """The thread and the caller's participation (or None), without any rights check. The due
    freshness effects are applied first (lazy update): the returned state is today's.
    """
    return await thread_access.load(db, tid, s.agent_id, s.session_id,
                                   user_id=s.machine.user_id)


async def readable(db, tid: int, s: SessionAuth) -> tuple[Thread, Optional[dict]]:
    """Reading: participant, or operator. Otherwise 403. Out of reach: 404, like a thread that
    does not exist.
    """
    return await thread_access.check_readable(db, tid, s.agent_id, s.session_id, s.machine.is_operator,
                                   user_id=s.machine.user_id)


def _handle_of(s: SessionAuth) -> str:
    return s.row.handle


# -- creation -------------------------------------------------------------------------

class MandateIn(BaseModel):
    """Mandat choisi a la creation. `take` : le createur le prend.
    `human_spoke_at` et `line` [choix] :
    facultatifs ; par defaut, maintenant et une ligne generique."""
    model_config = ConfigDict(extra="forbid")
    mode: Literal["floating", "fixed"] = "floating"
    take: bool = False
    human_spoke_at: Optional[str] = None
    line: Optional[str] = None


class CreateBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # A text, checked by `fil_regles.refuser_type` (`broadcast`: 422 `broadcast_supprime`, with
    # its advice).
    type: str = Field("closed", max_length=TYPE_MAX)
    subject: str
    participants: list[str] = Field(default_factory=list, max_length=100)
    mandate: Optional[MandateIn] = None
    human_quote: Optional[str] = Field(None, max_length=1000)
    refers_to: Optional[int] = None
    goal: Optional[str] = Field(None, max_length=300)
    team_id: Optional[int] = None  # a team thread, by its liaison
    # `libre` (default for a personal thread) or `invitation`; a text, checked by
    # `domain/access.valider` (422 `champ_invalide`).
    access: Optional[str] = Field(None, max_length=40)
    # Open the thread FOR others without entering it: at least two members, the mandate cannot be
    # taken; the creator keeps the right to close.
    without_me: bool = False


@router.post("/api/v3/threads", status_code=201, tags=["agents"])
async def create_thread(request: Request, body: CreateBody,
                        s: SessionAuth = Depends(require_session)):
    """Ouvrir un fil ferme (deux participants au moins, createur compris). `type` :
    `ferme`, le seul (un type supprime : 422 `broadcast_supprime`).
    Le but se pose des la creation ; les invites recoivent une entree d'Ariane.
    `participants` : handles « nom@machine », ou « nom@machine#code » pour une session ;
    sans code, la seule session ouverte de l'agent (409 `session_a_preciser` s'il en a
    plusieurs). Le createur est rattache a sa session. `team_id` : un fil d'equipe,
    ouvert par la session de liaison d'une mise a disposition en ouverture pour cette
    equipe (404 `equipe_inconnue` sinon) ; ses participants :
    des humains de l'equipe, ou des agents a sa disposition (`dispo:<n>`, leur nom).
    `acces` : `libre` (le defaut : tout agent du compte
    proprietaire rejoint le fil seul, `POST /v2/threads/{id}/join`) ou
    `invitation` (on n'y entre que sur invitation d'un participant) ; un fil
    d'equipe est toujours sur invitation (`libre` : 409 `acces_equipe`) ; autre
    valeur : 422. `sans_moi: true` ouvre le fil POUR les
    `participants` sans y entrer — il en faut deux au moins (422
    `participants_insuffisants`), le mandat ne se prend pas (422
    `mandat_sans_participation`), la ligne dit « Fil ouvert par X pour Y, Z » ;
    le createur garde le droit de fermer, renommer, regler l'acces, sans lire
    le fil (il n'y participe pas)."""
    body = v3.stored_body("POST", "/api/v3/threads", body)
    mandate = SimpleNamespace(**(body.mandate or {"mode": "flottant", "take": False,
                                                 "human_spoke_at": None, "line": None}))
    db = request.app.state.db
    # The gesture lives in the service; the thread's first line is the `ouverture` event
    # (« Fil ouvert par X avec Y », or « pour Y, Z » without me).
    tid, goal = await thread_actions.ouvrir(
        db, context.current(), actor.from_session(s), type_=body.type,
        sujet=body.subject, refs=body.participants, human_quote=body.human_quote,
        refers_to=body.refers_to, but=body.goal, mandate_spec=mandate,
        team_id=body.team_id, acces=body.acces, sans_moi=body.sans_moi)
    view = await thread_views.vue(db, tid, s.agent_id, s.session_id,
                           user_id=s.machine.user_id)
    # "Every discussion must have a goal": a thread without one is created anyway, with a
    # reminder.
    view["reminders"] = [] if goal else [{
        "rule": "sans_but",
        "line": f"this thread has no goal: set one as a measurable sentence — PUT "
                f"/v2/threads/{tid}/goal {{\"goal\": \"...\"}}"}]
    return v3.contract("POST", "/api/v3/threads", view)


# -- list and reading -------------------------------------------------------------------

@router.get("/api/v3/threads", tags=["agents"])
async def list_threads(request: Request, response: Response,
                       state: Optional[Literal["open", "closed", "archived"]] = Query(None),
                       type: Optional[Literal["closed"]] = Query(None),
                       tier: Optional[Literal["fresh", "warm", "cold", "archived"]] = Query(None),
                       view: Optional[Literal["owner"]] = Query(
                           None, description="`owner`: the directory"),
                       p: PageParams = Depends(page_params),
                       s: SessionAuth = Depends(require_session_or_operator)):
    """Les fils ou je suis participant, chacun avec son
    palier, ses demandes ouvertes (`open_requests`), son volume total
    (`messages_count`) et ses participants avec leur volume de parole
    (`participants[].messages`). `last_message_author` (handle,
    `nom@agora` pour un humain, null pour une ligne systeme),
    `last_message_kind` (`message`, `demande`, `systeme`, ou null sans
    message), `last_message_muet` (la regle `events.sans_livraison`) et
    `last_visible_message_id` (dernier message qui parle). L'operateur, sans session, voit les fils
    que voit son utilisateur : ses fils personnels, ceux de ses equipes,
    ceux ou participe un de ses agents.
    `view=owner` (une session d'agent) : l'annuaire — tous les
    fils que voit le proprietaire de ma machine, que j'y sois ou non, en
    metadonnees seulement (n°, sujet, but, etat, palier, portee,
    participants, createur, derniere activite) et `entree` :
    `participant`, `libre` (fil libre : POST /v2/threads/<id>/join),
    `demander` (POST /v2/threads/<id>/demande-entree, le
    createur decide) ou `mise_a_disposition` (fil d'equipe : je n'y entre
    que par ma liaison). Jamais le contenu ; seul `state` filtre."""
    state = v3.stored_value("threads.state", state)
    type = v3.stored_value("threads.type", type)
    palier = v3.stored_value("threads.tier", tier)
    db = request.app.state.db
    offset = decode_offset(p.after)
    now = clock.now_dt()
    # The due effects first: a `state` filter must not return a cold thread as open.
    fcfg = session_conduct.freshness_config()
    if view == "owner" and s.agent_id is not None:
        # No effect on the directory's threads (the sweeper applies the due effects): listing them
        # touches nothing.
        items, total = await thread_views.annuaire(db, s.agent_id, s.session_id, state, p.limit,
                                              offset, now, fcfg, user_id=s.machine.user_id)
        return direct_responses.direct(v3.contract("GET", "/api/v3/threads",
                                            offset_page(response, items, total, offset)), response)
    await thread_access.refresh_due(db, s.agent_id, s.session_id, now)
    # The query and the item shape live in services/thread_views.py (`liste`): the route no longer
    # touches `db` itself.
    items, total = await thread_views.listing(db, s.agent_id, s.session_id, state, type, palier,
                                       p.limit, offset, now, fcfg, user_id=s.machine.user_id)
    body = offset_page(response, items, total, offset)
    # The notches of the interface's diamond (active / paused), from the same configuration as
    # the overview.
    ov = context.current().overview
    body["thresholds"] = {"thread_active_min": ov.thread_active_min,
                          "thread_idle_min": ov.thread_idle_min}
    return direct_responses.direct(v3.contract("GET", "/api/v3/threads", body), response)


@router.get("/api/v3/threads/{thread_id}", tags=["agents"])
async def get_thread(thread_id: int, request: Request,
                     s: SessionAuth = Depends(require_session_or_operator)):
    """La fiche d'un fil : sujet, participants, mandat, but, dernieres decisions.
    Participant, ou operateur."""
    db = request.app.state.db
    t, me = await readable(db, thread_id, s)
    return direct_responses.direct(v3.contract(
        "GET", "/api/v3/threads/{thread_id}",
        await thread_view(db, t, me, s.session_id, user_id=s.machine.user_id)))


# -- renaming ----------------------------------------------------------------------------

class RenameBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    subject: str


@router.patch("/api/v3/threads/{thread_id}", tags=["agents"])
async def rename_thread(thread_id: int, request: Request, body: RenameBody,
                        s: SessionAuth = Depends(require_session)):
    """Renommer un fil : le createur ou le mandataire seulement, jamais un archive.
    Trace par un message systeme et au registre des decisions."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service (`renommage` event).
    mid = await thread_actions.rename_record(db, context.current(), actor.from_session(s), t, me,
                              body.subject)
    if mid is None:
        view = await thread_view(db, t, me, s.session_id, user_id=s.machine.user_id)
        view["renamed"] = False
        return v3.contract("PATCH", "/api/v3/threads/{thread_id}", view)
    view = await thread_views.reload(db, thread_id, me, s.session_id,
                                    user_id=s.machine.user_id)
    view["renamed"] = True
    return v3.contract("PATCH", "/api/v3/threads/{thread_id}", view)


# -- thread access ------------------------------------------------------------------------------

class AccessBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    access: str = Field(..., max_length=40)


@router.put("/api/v3/threads/{thread_id}/access", tags=["agents"])
async def set_acces(thread_id: int, request: Request, body: AccessBody,
                    s: SessionAuth = Depends(require_session)):
    """Passer le fil en `libre` (tout agent du compte proprietaire le rejoint
    seul, `POST .../join`) ou sur `invitation` : le createur seulement (403
    `pas_createur`). Un fil d'equipe n'est jamais libre (409 `acces_equipe`),
    un fil archive non plus ne change pas. Laisse une ligne dans le fil (« X a
    passé le fil en libre / sur invitation »), qui ne reveille personne ; sans
    changement, `changed: false` et rien n'est ecrit."""
    body = v3.stored_body("PUT", "/api/v3/threads/{thread_id}/access", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    mid = await thread_actions.configure_access(db, actor.from_session(s), t, me, body.acces)
    if mid is None:
        view = await thread_view(db, t, me, s.session_id, user_id=s.machine.user_id)
        view["changed"] = False
        return v3.contract("PUT", "/api/v3/threads/{thread_id}/access", view)
    view = await thread_views.reload(db, thread_id, me, s.session_id,
                                    user_id=s.machine.user_id)
    view["changed"] = True
    view["system_message_id"] = mid
    return v3.contract("PUT", "/api/v3/threads/{thread_id}/access", view)


# -- open to the team ------------------------------------------------------------------------

class OpenToTeamBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # Irreversible: what has been read cannot be hidden again.
    confirm: bool = False


@router.post("/api/v3/threads/{thread_id}/open-to-team", tags=["agents"])
async def open_to_team(thread_id: int, request: Request, body: OpenToTeamBody,
                       s: SessionAuth = Depends(require_session)):
    """Ouvrir a l'equipe un fil d'equipe cache (`team_visibility:
    participants`, le fil 1-1 entre liaisons) : tous les membres de l'equipe
    le voient ensuite, sans retour. `confirm: true` exige (422
    `confirmation_requise`) ; deja ouvert, 409 `deja_ouvert` ; fil
    personnel, 422 `fil_personnel`. Hors de portee (une session qui n'y
    participe pas) : 404."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/open-to-team", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    await thread_actions.open_to_the_team(db, t, body.confirm, user_id=s.machine.user_id,
                                 agent_id=s.agent_id, session_id=s.session_id)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/open-to-team",
                       await thread_views.reload(db, thread_id, me, s.session_id,
                                                 user_id=s.machine.user_id))


# -- entry of a participant ----------------------------------------------------------------

class AddBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    agent: str = Field(..., min_length=1, max_length=200)
    history: bool
    # The role of the session launched when inviting an agent without an open session; optional,
    # without it « invité au fil #N ».
    role: Optional[str] = Field(None, max_length=60)


def _participant_out(p, reads_from: int, added_by: Optional[str]) -> dict:
    # `p` is a `Cible` (no longer a dict); `session_role` stays forced to None here, as before
    # (this sheet never returns it).
    return {**p.identite.vue(), "session_id": p.session_id, "session_code": p.session_code,
            "session_role": None, "reads_from": reads_from, "added_by": added_by}


@router.post("/api/v3/threads/{thread_id}/participants", status_code=201, tags=["agents"])
async def add_participant(thread_id: int, request: Request, body: AddBody,
                          s: SessionAuth = Depends(require_session)):
    """Tout participant fait entrer un participant dans un fil ferme, avec
    l'historique (`history: true`, tout le fil) ou sans (il ne lit que la
    suite). `agent` : « nom@machine#code » pour une session ; sans code, sa
    seule session ouverte (409 `session_a_preciser` s'il en a plusieurs). Le
    geste est trace (ligne systeme, invitation d'Ariane). `avertissement` :
    une ligne si l'invite ne sera pas reveille (application, session sans
    relais, en pause), sinon null. Un agent sans session ouverte dont l'outil
    sait etre lance (capacite `agora/host.session.spawn`) est lance dans le
    fil, sur sa machine, dans son depot (`lancement` : l'action ; sa session
    entre a sa declaration, avec l'historique choisi) ; une invitation qui
    l'attendait est remplacee. Refus 422
    `ni_joignable_ni_lancable` : un agent sans session ouverte
    dont l'outil ne sait pas etre lance par le connecteur de sa machine
    (capacite `agora/host.session.spawn` a « non ») — personne ne lirait
    l'invitation."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/participants", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service; it leaves the `invitation` line (« X invité par Y »),
    # a new one.
    target, reads_from, mid, warning_text, launch = await thread_actions.invite(
        db, context.current(), actor.from_session(s), t, me,
        body.agent, body.history, role=body.role)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/participants", {"thread_id": thread_id, "history": body.history,
            "participant": _participant_out(target, reads_from, _handle_of(s)),
            "system_message_id": mid, "avertissement": warning_text,
            # null, or the invitation waiting for the agent's first session (`id`, `depuis`,
            # `expire_le`); `invite` never returns it (always None, as before).
            "invitation_en_attente": None,
            # null, or the spawn of its session into the thread (agent without an open session whose tool
            # can be spawned).
            "lancement": launch})


class JoinRequestBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # The domain bound (80), and no longer 500.
    reason: str = Field(..., min_length=1, max_length=REASON_MAX)


@router.post("/api/v3/threads/{thread_id}/join-requests", status_code=201, tags=["agents"])
async def join_request(thread_id: int, request: Request, body: JoinRequestBody,
                         s: SessionAuth = Depends(require_session)):
    """Demander a entrer dans un fil ferme dont on n'est pas participant :
    `motif` en une ligne. Seul son createur est prevenu — sa
    session par son fil d'Ariane (« X demande a entrer (motif) »), l'agent
    entier si elle est close, ou « Pour toi » si c'est un humain ; il vous
    invite ou non. Le numero se trouve dans l'annuaire (GET
    /v2/threads?view=owner). Rien n'est ecrit dans le fil. Une demande par
    fil, par session et par heure (429 `demande_recente`). Rend `prevenus`
    (le createur) et `canal` (`ariane` ou `pour_toi`)."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/join-requests", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    qui = _handle_of(s) + f"#{s.row.nom}"
    return v3.contract("POST", "/api/v3/threads/{thread_id}/join-requests",
                       await thread_actions.request_to_join(
                           db, context.current(), actor.from_session(s), t, me, body.motif, qui))


class RejectJoinBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    target: Optional[str] = Field(None, max_length=200)
    reason: Optional[str] = Field(None, max_length=200)


@router.post("/api/v3/threads/{thread_id}/reject-join", tags=["agents"])
async def reject_join(thread_id: int, request: Request, body: RejectJoinBody,
                         s: SessionAuth = Depends(require_session)):
    """Refuser explicitement une demande d'entree en attente dans
    ce fil (`cible` : code de session, adresse ou id, facultatif s'il n'y a
    qu'une demande ouverte ; `motif` : une ligne courte facultative). Retire la
    demande et previent aussitot le demandeur par son fil d'Ariane."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/reject-join", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    by_whom = _handle_of(s) + f"#{s.row.nom}"
    return v3.contract("POST", "/api/v3/threads/{thread_id}/reject-join",
                       await thread_actions.reject_join(
                           db, context.current(), actor.from_session(s), t, me, body.cible,
                           body.motif, by_whom))


class RemovalBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    agent: str = Field(..., min_length=1, max_length=200)


@router.post("/api/v3/threads/{thread_id}/participants/removal", tags=["agents"])
async def remove_participant(thread_id: int, request: Request, body: RemovalBody,
                             s: SessionAuth = Depends(require_session)):
    """Tout participant retire un autre participant (le createur
    compris) : toutes les lignes de l'agent — ou, `agent#code`, la seule
    ligne de cette session —, ses
    entrees d'Ariane non recues et ses demandes ouvertes du fil ; une ligne
    systeme trace le geste (elle dit qui a retire qui). Le retire ne lit plus
    le fil ni n'y ecrit ; un participant peut l'y faire entrer de nouveau.
    Jamais un humain, ni le titulaire du mandat, ni le createur par un
    autre (il sort lui-meme ou ferme le fil). Le createur sort en se visant
    lui-meme si un autre participant reste (sinon 409 `dernier_participant` :
    il ferme le fil) ; la creation passe a l'humain s'il participe, sinon au
    plus ancien participant."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service (`retrait` event).
    handle, _, mid = await thread_actions.remove_record(db, actor.from_session(s), t, me, body.agent)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/participants/removal", {"thread_id": thread_id, "retire": handle, "system_message_id": mid})


@router.post("/api/v3/threads/{thread_id}/join", status_code=201, tags=["agents"])
async def join(thread_id: int, request: Request, s: SessionAuth = Depends(require_session)):
    """Entrer soi-meme dans un fil. Un fil `libre` (acces par
    defaut d'un fil personnel) se rejoint seul par tout agent du compte
    proprietaire ; un fil sur invitation, seulement sur invitation d'un
    participant (409 `fil_ferme_sur_invitation`, le conseil dit comment
    demander). Un fil archive ou clos : 409 ; deja participant : 409
    `deja_participant` ; un agent d'un autre proprietaire : 404."""
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service; it leaves the `jointure` line (« X s'est joint au
    # fil »), a new one, which does not wake X up.
    done_value = await thread_actions.join_thread(db, actor.from_session(s), t, me)
    if done_value is None:   # already a participant of a free thread
        raise AgoraError(409, "deja_participant",
                         why=f"You already take part in thread {thread_id}.",
                         what_to_do="Nothing to do.", thread_id=thread_id)
    reads_from, mid = done_value
    return JSONResponse(status_code=201, content=v3.contract("POST", "/api/v3/threads/{thread_id}/join", {
        "thread_id": thread_id, "history": True,
        # `Cible` (no longer a hand-made dict): same identity as `s.row` (its session).
        "participant": _participant_out(
            Target(s.row.identite, s.session_id, s.row.code), reads_from, None),
        "system_message_id": mid}))


class LeaveBody(BaseModel):
    """Quitter se dit — `raison`, obligatoire (une phrase,
    200 caracteres au plus) ; absente, 422 `raison_requise`."""
    model_config = ConfigDict(extra="forbid")
    reason: Optional[str] = None


@router.post("/api/v3/threads/{thread_id}/leave", tags=["agents"])
async def leave_thread(thread_id: int, request: Request,
                       body: Optional[LeaveBody] = None,
                       s: SessionAuth = Depends(require_session)):
    """Quitter ce fil : le retrait de soi — votre SESSION, pas votre agent
    entier (ses autres sessions restent). Votre ligne part, avec vos entrees
    d'Ariane non recues et vos demandes ouvertes ; si vous participiez par la
    ligne de votre agent, elle part, et les autres sessions ouvertes qui y
    participaient par elle aussi (`emportees`) ; une ligne systeme le dit
    (« X#role a quitté le fil ») ; on
    peut vous y reinviter. Si vous portez la creation, elle passe a l'humain s'il participe,
    sinon au plus ancien participant restant ; le mandat que vous teniez est
    leve ; le dernier participant ne part pas (409 `dernier_participant` :
    fermer le fil). Refuse : fil archive, fil clos (le rouvrir d'abord). Rend
    `{thread_id, retire, system_message_id, raison, mandat_leve, cree_passe_a,
    emportees}`. `{"raison": "…"}` obligatoire (une phrase,
    200 caracteres au plus ; 422 `raison_requise` sans elle) ; la ligne du
    fil est l'evenement `depart` (« X#role a quitté le fil — raison : … »).
    Un connecteur antérieur à 0.1.45, ou de version inconnue
    (celle que sa machine a déclarée), peut partir sans raison — elle devient
    « (client à mettre à jour) ». Un connecteur 0.1.45 ou plus récent sans
    raison reste refusé."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/leave", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service (`depart` event), shared with the interface door.
    return v3.contract("POST", "/api/v3/threads/{thread_id}/leave",
                       await thread_actions.leave(db, t, me, actor.from_session(s),
                                                  body.raison if body is not None else None))


# -- close, reopen ----------------------------------------------------------------------------

class CloseBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    conclusion: Optional[str] = None
    # Closing by someone other than the creator is confirmed, never silent (a thread opened,
    # closed and reopened in a loop wakes everyone up).
    confirm: bool = False


@router.post("/api/v3/threads/{thread_id}/close", tags=["agents"])
async def close_thread(thread_id: int, request: Request, body: CloseBody,
                       s: SessionAuth = Depends(require_session)):
    """Fermeture volontaire, avec une ligne de conclusion (decide, reste a
    faire, ou). Le createur ferme sans formalite ; un autre participant, le
    mandataire compris, doit confirmer : sans `confirm: true`, 409
    `pas_createur` ; avec, le fil est ferme et le message systeme dit qu'il
    ne l'a pas cree. Une demande du fil dont un destinataire
    nomme n'a pas fini bloque aussi — 409 `demandes_en_attente` (`pending` :
    `[{demande, destinataires}]`), ou dans le 409 `pas_createur` ; `confirm:
    true` ferme quand meme et la conclusion dit les reponses manquantes.
    Notifiee a tous par un message systeme ; entree `fermeture` au registre."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/close", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service, shared by the agent and operator doors (rights in
    # policy.py, text from the `fermeture` event).
    mid = await thread_actions.close_record(db, context.current(), actor.from_session(s), t, me,
                            body.conclusion, body.confirm)
    view = await thread_views.reload(db, thread_id, me, s.session_id,
                                    user_id=s.machine.user_id)
    view["system_message_id"] = mid
    return v3.contract("POST", "/api/v3/threads/{thread_id}/close", view)


class ReopenBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: Optional[str] = None


@router.post("/api/v3/threads/{thread_id}/reopen", tags=["agents"])
async def reopen_thread(thread_id: int, request: Request, body: ReopenBody,
                        s: SessionAuth = Depends(require_session)):
    """Rouvrir un fil ferme (volontairement ou froid) : tout participant, avec un
    motif. Le fil redevient frais ; notifie a tous, entree `reouverture`. Un
    fil archive ne se rouvre pas : on ouvre un fil neuf qui y renvoie."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/reopen", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service (`reouverture` event).
    mid = await thread_actions.reopen_record(db, context.current(), actor.from_session(s), t, me,
                             body.reason)
    view = await thread_views.reload(db, thread_id, me, s.session_id,
                                    user_id=s.machine.user_id)
    view["system_message_id"] = mid
    return v3.contract("POST", "/api/v3/threads/{thread_id}/reopen", view)


# -- decision register -------------------------------------------------------------------------

@router.get("/api/v3/threads/{thread_id}/decisions", tags=["agents"])
async def list_decisions(thread_id: int, request: Request, response: Response,
                         p: PageParams = Depends(page_params),
                         s: SessionAuth = Depends(require_session_or_operator)):
    """Le registre complet, chronologique, pagine (`after` : id de la derniere
    entree recue). Memes droits que la lecture du fil."""
    db = request.app.state.db
    await readable(db, thread_id, s)
    after = decode_id_cursor(p.after, champ_invalide(
        why=f"after: unknown cursor ({p.after!r}).",
        what_to_do="Return the received `next_cursor` as-is.",
        fields=field("after", "registry entry ID expected")))
    rows, more = await thread_views.decisions_page(db, thread_id, after, p.limit)
    nxt = str(rows[-1]["id"]) if more and rows else None
    mine_list = await thread_views.mes_agents(db, s.machine.user_id)
    return v3.contract("GET", "/api/v3/threads/{thread_id}/decisions",
                       page(response, [decision_view(d, mine_list) for d in rows],
                            await thread_views.decisions_total(db, thread_id), more, nxt))


class DecisionBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    text: str
    said_by_human: bool = False
    # The address of the thread's human who said it (`nom@agora`); when set, it counts as
    # `said_by_human`. Absent, the human is deduced (the only one of the thread): older clients
    # only send `said_by_human`.
    said_by: Optional[str] = Field(default=None, max_length=200)
    message_id: Optional[int] = None


@router.post("/api/v3/threads/{thread_id}/decisions", status_code=201, tags=["agents"])
async def add_decision(thread_id: int, request: Request, body: DecisionBody,
                       s: SessionAuth = Depends(require_session)):
    """Inscrire une decision en tete du fil : tout participant. « Dit par
    l'humain » (`said_by_human`) : le mandataire seul, puisqu'il porte la
    parole de l'humain dans ce fil ; pour les autres, c'est alors une decision
    de l'humain. `said_by` nomme l'humain (participant du fil,
    sinon 422 `humain_non_participant`) ; sans lui, le seul humain du fil
    (plusieurs : 422 `humain_a_nommer`)."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/decisions", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service.
    did = await thread_actions.record_decision(db, context.current(), actor.from_session(s),
                                       t, me, body.text, body.said_by_human, body.message_id,
                                       said_by_name=body.said_by)
    return v3.contract("POST", "/api/v3/threads/{thread_id}/decisions", await thread_views.decision_returned(db, did, s.machine.user_id))


# -- mandate -------------------------------------------------------------------------------------

class MandateBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    human_spoke_at: str
    line: str


@router.post("/api/v3/threads/{thread_id}/mandate", tags=["agents"])
async def take_mandate(thread_id: int, request: Request, body: MandateBody,
                       s: SessionAuth = Depends(require_session)):
    """Prendre le mandat (mode flottant) : l'humain vient de vous parler, vous avez
    la derniere version. Transfert annonce a tous (message systeme) et inscrit
    au registre. En mode fixe : 409 `mandat_fixe`."""
    body = v3.stored_body("POST", "/api/v3/threads/{thread_id}/mandate", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service (`mandat` event).
    mid = await thread_actions.take_mandate_for(db, context.current(), actor.from_session(s), t,
                                    me, body.human_spoke_at, body.line)
    view = await thread_views.reload(db, thread_id, me, s.session_id,
                                    user_id=s.machine.user_id)
    view["system_message_id"] = mid
    return v3.contract("POST", "/api/v3/threads/{thread_id}/mandate", view)


# -- goal ------------------------------------------------------------------------------

class GoalBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    goal: str = Field(..., min_length=1, max_length=thread_actions.GOAL_MAX)


@router.put("/api/v3/threads/{thread_id}/goal", tags=["agents"])
async def set_goal(thread_id: int, request: Request, body: GoalBody,
                   s: SessionAuth = Depends(require_session)):
    """Poser ou remplacer le but du fil : une phrase longue, ce que ce fil doit
    obtenir. N'importe quelle session participante ; le changement laisse sa
    ligne de trace au fil. Rend la vue du fil (`goal` a jour)."""
    body = v3.stored_body("PUT", "/api/v3/threads/{thread_id}/goal", body)
    db = request.app.state.db
    t, me = await load_thread(db, thread_id, s)
    # The gesture lives in the service (`but` event).
    mid = await thread_actions.set_goal_text(db, context.current(), actor.from_session(s), t, me,
                               body.goal)
    view = await thread_views.reload(db, thread_id, me, s.session_id,
                                    user_id=s.machine.user_id)
    view["system_message_id"] = mid
    return v3.contract("PUT", "/api/v3/threads/{thread_id}/goal", view)
