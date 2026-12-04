"""Interface gestures: answer a question, write or open a thread on behalf of the human,
participants (removal, invitation, joining, leaving oneself), close a question or a
compaction request, spawn and terminate a session. See `routes/ui/__init__.py` for the
module's overview.
"""

from typing import Any, Literal, Optional

from fastapi import APIRouter, Depends, Query, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field, field_validator, model_validator

from ... import actor, clock, context
from ...compat import routes as v3
from ...auth import MachineAuth, require_machine, require_operator
from ...domain import proposals as dp
from ...errors import AgoraError
from ...cap import at_cap
from ...services import (thread_access, requests, pins as pins_svc, thread_actions,
                         invitations as invitations_svc, launch as launch_svc,
                         metrics as smesures)
from ...services import messages as smsg, sessions as sessions_svc, thread_views, network_view
from ...services.sessions._common import own_session, interface_view
from ...services.thread_views import thread_view
from ._common import load_thread, not_found_thread

router = APIRouter()


def _served(method: str, path: str, result):
    return v3.contract(method, "/api/v3/ui" + path, result)



async def _mine_rows(db, op) -> list[int]:
    """The signed-in user's human rows: only they sign a message, an answer, a closing."""
    return [h["id"] for h in await actor.humans_of(db, op)]


class AnswerBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    request_id: int
    options: Optional[list[int]] = None
    # The ceiling of free text follows that of a message (messages.content_max), read at
    # validation time.
    body: Optional[str] = None

    @field_validator("body")
    @classmethod
    def _au_plafond(cls, v):
        # The refusal names the field as the interface has always spelled it.
        return at_cap(v, "texte") if v is not None else v


@router.post("/api/v3/ui/answer", tags=["interface"])
async def ui_answer(request: Request, body: AnswerBody,
                     allow_secret_like: bool = Query(False),
                     op: MachineAuth = Depends(require_operator)):
    """La reponse de l'humain a une question. `options` : les
    index cliques parmi celles de la question ; `texte` : le complement libre ;
    au moins l'un des deux — et si les deux, les DEUX sont enregistres
    (decision produit). La demande se ferme pour l'humain (le premier
    resultat fait foi) et la phrase entre dans le fil comme un message signe
    de l'humain : les participants sont reveilles par la livraison existante.
    Le garde anti-secrets lit le texte, echappatoire d'affichage comme partout."""
    db = request.app.state.db
    # The gesture lives in the service.
    m, mid = await requests.answer_question(db, context.current(), body.request_id,
                                              body.options, body.body, allow_secret_like,
                                              await _mine_rows(db, op), user_id=op.user_id)
    view, block = await requests.view_after_answer(db, body.request_id, mid,
                                                   lecteur=op.user_id)
    return _served("POST", "/answer", {"request_id": body.request_id, "thread_id": m.thread_id,
                                       "message": view, "request": block})


class UiMessageBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    thread_id: int
    # The ceiling follows the config (messages.content_max), read at validation time; the bound
    # is not frozen at import.
    content: str = Field(..., min_length=1)

    @field_validator("content")
    @classmethod
    def _au_plafond(cls, v, info):
        return at_cap(v, info.field_name)

    # The document the remark looks at (id); optional, the behavior without it is the previous
    # one.
    viewing_doc: Optional[int] = None
    # The thread's agent the message designates (handle); optional, disambiguation metadata, not
    # a delivery filter.
    for_: Optional[str] = Field(None, alias="for", min_length=1, max_length=200)
    # The message of the thread this one replies to ("reply on this image": the carrier message
    # of the attachment); optional.
    reply_to: Optional[int] = Field(None, ge=1)


@router.post("/api/v3/ui/message", status_code=201, tags=["interface"])
async def ui_message(request: Request, body: UiMessageBody,
                     allow_secret_like: bool = Query(False),
                     op: MachineAuth = Depends(require_operator)):
    """Ecrire au nom de l'agent humain — decision produit : il
    n'ecrit que dans ses fils (403 si aucun humain n'y participe). Gardes comme
    pour une session : fil archive ou ferme refuse, contenu de 1 au plafond
    de la config (messages.content_max), garde anti-secrets
    avec echappatoire d'affichage, refus et echappatoire journalises comme les
    autres gestes de l'interface. Le message reveille les participants par
    la livraison existante.

    `regarde_doc` : le lien technique de la remarque posee sur
    la page d'un document — l'id du document vise, stocke tel
    quel sur le message. Le contenu n'est PAS modifie (plus de prefixe pose
    serveur : c'est le front qui arrete de l'envoyer) ; le document doit
    appartenir au fil du message (sinon 404 `inconnu`, le meme corps qu'un
    document inexistant).

    `reply_to` : le message du fil auquel celui-ci repond ; un
    message d'un autre fil (ou inconnu) est refuse, 404 `reply_to_inconnu`.

    `pour` : l'agent du fil que le message designe — « c'est a
    lui que je parle », choisi au doigt dans le composer (l'humain utilise le
    speech-to-text, les @ ne lui conviennent pas). Handle resolu comme toute
    identite (404 `agent_inconnu`, 409 `agent_ambigu`), qui doit participer au
    fil (409 `pas_participant`) et etre un agent (409 `humain_destinataire` :
    l'auteur est deja l'humain, il ne se designe pas lui-meme). Le contenu
    n'est pas modifie ; la metadata ne filtre RIEN : tous les participants
    voient le message, le rendu pose l'identite quand le champ est donne.
    `handle#code` ou `handle#role` designe une session — couverte
    par une ligne du fil (la sienne ou celle de l'agent entier, sinon 409
    `pas_participant`) et ouverte (409 `session_close`) ; le rendu porte alors
    `pour.session_name` (role sinon code), et la boite de chaque session
    `pour.for_me`."""
    db = request.app.state.db
    t, _ = await load_thread(db, body.thread_id, user_id=op.user_id)
    # The gesture lives in the service.
    mid = await smsg.post_as_human(db, context.current(), t, body.content,
                                   body.viewing_doc, body.for_, allow_secret_like,
                                   await _mine_rows(db, op), reply_to=body.reply_to)
    return _served("POST", "/message", {"message": await smsg.view_for(db, mid)})


class UiThreadBody(BaseModel):
    """L'agent vise par le fil 1:1 (handle, comme `pour` d'un
    message) et le sujet (3 a 200 caracteres, `garde.sujet` — le front
    proposera « <humain> ↔ <agent> »)."""
    model_config = ConfigDict(extra="forbid")
    # Prompted by "where is the button to create a new thread?": `agent` becomes optional;
    # `participants` (the candidates' `ref`, `handle#code` or `handle`) and `goal` are added.
    # Without agent or participant, the user opens a thread alone (to "spawn…" a session in it
    # afterwards).
    agent: Optional[str] = Field(None, min_length=1, max_length=200)
    subject: str
    goal: Optional[str] = Field(None, max_length=600)
    participants: list[str] = Field(default_factory=list, max_length=20)
    # The team of a team thread; absent: personal thread.
    team_id: Optional[int] = Field(None, ge=1)
    # The thread type, « ferme » by default. A text, checked by `fil_regles.refuser_type` (the
    # old removed type gives its clear refusal, with advice, rather than a validation 422 without
    # advice).
    type: Optional[str] = Field(None, max_length=40)
    # The role of the sessions spawned at creation, by `ref` of an agent participant without an
    # open session; without it, « invité au fil #N ». One line, 60 characters at most, validated
    # by `domain.lancement.roles_propres`.
    roles: dict[str, str] = Field(default_factory=dict, max_length=20)
    # The model of each session spawned at creation, by `ref` (the same contract as `roles`), in
    # the catalog the machine declares for the tool; absent: Agora's default for the tool,
    # otherwise the tool's; "": the tool's default. Validated by
    # `domain.lancement.modeles_propres`, then by the spawn guards.
    models: dict[str, str] = Field(default_factory=dict, max_length=20)
    # Launch modes are removed; the field is still read so that an old interface setting a mode
    # receives the refusal that says so (422 `mode_retire`), not a 422 about shape. Empty or
    # blank: nothing, the full agent.
    modes: dict[str, str] = Field(default_factory=dict, max_length=20)
    # The thread's access, `libre` (default of a personal thread) or `invitation`; a text,
    # checked by `domain/access.valider` (422).
    access: Optional[str] = Field(None, max_length=40)


@router.post("/api/v3/ui/threads", status_code=201, tags=["interface"])
async def ui_thread(request: Request, body: UiThreadBody,
                    op: MachineAuth = Depends(require_operator)):
    """Ouvrir un fil 1:1 avec un agent, au nom de l'humain :
    le double-clic de la vue Reseau avait beau exister cote scene, aucune
    porte ne creait de fil pour l'interface — `POST /v2/threads` exige une
    session d'agent, et l'operateur n'en a jamais. Le createur du fil est
    l'humain lui-meme (`created_by` : son agent, `created_session` NULL —
    il n'a pas de session) : pas un createur NULL a la facon des gestes
    operateur, le fil est le sien, le droit d'ajout du createur lui reste
    (coherent avec la jointure : l'humain se joint a un fil). Participants :
    l'humain createur et l'agent vise membre, type ferme, mandat flottant
    sans titulaire. Sujet comme la creation par session (bornes) ; le fil part avec sa ligne systeme d'ouverture (« Fil ouvert par
    <humain> (par l'interface) ») et l'agent vise recoit une invitation
    d'Ariane signee de l'humain. Refus : agent inconnu ou ambigu (ceux de
    `resolve`), un humain pour cible (le 1:1 se tient avec un agent — et
    sans lui, la garde anti-journal « deux participants, createur compris »
    ne passe pas), sujet invalide ou secret.

    Le bouton « Nouveau fil » de la vue Fils passe
    `participants` (refs de `GET /v2/ui/candidats`, zero ou plus) et `goal` ;
    sans `agent` ni participant, l'humain ouvre le fil SEUL (voulu : il y lance
    une session ensuite). Voir `fils.ouvrir_par_humain`. Avec `agent` seul, le
    chemin 1:1 d'avant, inchange.

    `type` : `ferme`, le seul (un type supprime : 422 `broadcast_supprime`).

    `acces`, `libre` (le defaut) ou `invitation` ; un fil
    d'equipe est toujours sur invitation (`libre` : 409 `acces_equipe`).

    `modeles`, `{ref: valeur}`, pour chaque participant
    qu'Agora lance à la création (agent sans session ouverte). Facultatif.
    Mêmes contrôles que `POST …/lancer` : catalogue de l'offre
    (`modele_hors_catalogue`) ; absent, le défaut de l'outil.
    `modes` qui pose un mode est refusé (422 `mode_retire`) ; toute session
    lancée travaille en plein agent."""
    db = request.app.state.db
    # A single rule (`acteur`): the human row of the signed-in user.
    qui = await actor.interface_human(
        db, op, without="un fil 1:1 part de lui", operation="ouvre le fil",
        what_to_do_text="Rien a ouvrir ici ; les agents ouvrent leurs fils par POST /v2/threads.")
    tid = await thread_actions.open_by_human(db, context.current(), qui,
                                       type_=v3.stored_value("threads.type", body.type),
                                       agent=body.agent, refs=body.participants,
                                       sujet=body.subject, but=body.goal,
                                       roles=body.roles, modeles=body.models,
                                       modes=body.modes,
                                       acces=v3.stored_value("threads.acces", body.access),
                                       team_id=body.team_id, user_id=op.user_id)
    # The single path of the three guards (same function as routes/threads.py create_thread)
    # replaces the re-read that was copied here.
    view = await thread_views.vue(db, tid, qui.agent_id, None, user_id=op.user_id)
    if view["goal"]:
        view["reminders"] = []
        return _served("POST", "/threads", view)
    # The sans_but reminder, like any creation, worded for the interface: setting the goal by a
    # session (PUT .../goal) does not concern it, its door is the operator's.
    view["reminders"] = [{
        "rule": "sans_but",
        "line": f"ce fil n'a pas de but : le poser, une phrase mesurable — POST "
                f"/v2/admin/threads/{tid}/goal {{\"goal\": \"...\"}}"}]
    return _served("POST", "/threads", view)


class UiRemovalBody(BaseModel):
    """Le participant a retirer — handle (l'agent entier) ou
    `handle#code` (une session), comme le liste la fiche du fil."""
    model_config = ConfigDict(extra="forbid")
    participant: str = Field(..., min_length=1, max_length=200)


@router.post("/api/v3/ui/threads/{thread_id}/participants/removal", tags=["interface"])
async def ui_thread_removal(thread_id: int, request: Request, body: UiRemovalBody,
                            op: MachineAuth = Depends(require_operator)):
    """Retirer un participant d'un fil, par l'humain depuis l'interface : l'agent entier (`nom@machine`) ou une seule session
    (`nom@machine#code`, close comprise). Createur compris (contrairement au
    retrait par le createur). Apres le retrait, plus rien ne le
    reveille par ce fil : ses participations, ses entrees
    d'Ariane non recues de ce fil et ses demandes ouvertes de ce fil sont
    supprimees ; s'il tenait le mandat, le mandat est leve (un mandat tenu par
    un non-participant n'a pas de sens), inscrit au registre. Une ligne
    systeme « X retire du fil par <humain> » trace le geste, sans auteur a
    exclure (l'humain n'a pas de boite). Refus : fil archive (`fil_archive`),
    l'humain
    (`humain_non_retirable`), un absent (`pas_participant`)."""
    db = request.app.state.db
    t, _ = await load_thread(db, thread_id, user_id=op.user_id)
    # The gesture lives in the service (`retrait` event); the human signs if they are the only
    # declared one, otherwise « l'opérateur ».
    qui = await actor.from_interface(db, op)
    handle, lifted, mid = await thread_actions.remove_record(db, qui, t, None, body.participant)
    return _served("POST", "/threads/{thread_id}/participants/removal", {"thread_id": thread_id, "retire": handle, "mandat_leve": lifted,
                                                                         "system_message_id": mid})


@router.get("/api/v3/ui/threads/{thread_id}/candidates", tags=["interface"])
async def ui_thread_candidates(thread_id: int, request: Request,
                              op: MachineAuth = Depends(require_operator)):
    """Le selecteur « Ajouter un participant » : `sessions`
    (ouvertes, non participantes — chacune avec son `modele` servi, mesure
    par son connecteur), puis `agents` (sans session ouverte,
    en repli), chacun avec `ref` (a renvoyer tel quel), `adresse`
    (`depot-outil@poste « nom »`) et `avertissement` (ou null) ; un agent
    porte aussi `indisponible` (null, ou pourquoi il n'est ni
    joignable ni lancable — l'interface le grise, l'invitation est refusee)."""
    db = request.app.state.db
    t, _ = await load_thread(db, thread_id, user_id=op.user_id)
    return _served("GET", "/threads/{thread_id}/candidates", await thread_actions.candidats(db, t, user_id=op.user_id))


@router.get("/api/v3/ui/candidates", tags=["interface"])
async def ui_candidates(request: Request, op: MachineAuth = Depends(require_operator)):
    """Le selecteur de participants du bouton « Nouveau
    fil » — la meme liste que `GET /v2/ui/threads/{id}/candidats`, pour un fil
    qui n'existe pas encore (aucun participant : toutes les sessions ouvertes,
    puis les agents sans session). Les agents de l'utilisateur
    connecte (le fil a ouvrir sera le sien)."""
    return _served("GET", "/candidates", await thread_actions.candidats(request.app.state.db, None, user_id=op.user_id))


class UiInvitationBody(BaseModel):
    """La cible (`ref` d'un candidat : `handle#code` ou
    `handle`) et l'historique (tout le fil par defaut). Nommage :
    `role` facultatif nomme la session qu'on lance en invitant un agent sans
    session ouverte."""
    model_config = ConfigDict(extra="forbid")
    participant: str = Field(..., min_length=1, max_length=200)
    history: bool = True
    role: Optional[str] = Field(None, max_length=60)


@router.post("/api/v3/ui/threads/{thread_id}/participants", status_code=201, tags=["interface"])
async def ui_thread_invitation(thread_id: int, request: Request, body: UiInvitationBody,
                               op: MachineAuth = Depends(require_operator)):
    """L'humain fait entrer un participant depuis la page d'un fil : avant, il n'avait aucun geste d'invitation et demandait aux agents
    de le faire a sa place. Le geste est celui des agents
    (`services.thread_actions.inviter`) : ligne systeme « X invité par H (par
    l'interface) », invitation d'Ariane a la session visee. Rend
    `avertissement` : une ligne si l'invite ne sera pas reveille (application,
    session sans livreur, en pause), sinon null. Un agent sans session
    ouverte dont l'outil sait etre lance est lance dans le fil (`lancement`), comme « Lancer une session ».
    Refus : fil archive (`fil_archive`), deja
    participant (`deja_participant`), session close (`session_close`), agent
    ni joignable ni lancable (422 `ni_joignable_ni_lancable`)."""
    db = request.app.state.db
    t, _ = await load_thread(db, thread_id, user_id=op.user_id)
    qui = await actor.from_interface(db, op)
    target, reads_from, mid, warning_text, launch_info = await thread_actions.invite(
        db, context.current(), qui, t, None, body.participant, body.history,
        role=body.role)
    handle = target.handle
    return _served("POST", "/threads/{thread_id}/participants", JSONResponse(status_code=201, content=_served("POST", "/threads/{thread_id}/participants", {
                                                             "thread_id": thread_id, "history": body.history,
                                                             "participant": {"handle": handle, "session_id": target.session_id,
                                                                             "session_code": target.session_code,
                                                                             "reads_from": reads_from},
                                                             "system_message_id": mid, "avertissement": warning_text,
                                                             "lancement": launch_info})))


@router.post("/api/v3/ui/threads/{thread_id}/join", tags=["interface"])
async def ui_thread_join(thread_id: int, request: Request,
                         m: MachineAuth = Depends(require_machine)):
    """Se joindre a un fil : le geste de l'humain. Il lit tout
    fil (l'operateur, `readable` le laisse passer) mais sans participation il
    n'y ecrit pas et n'y figure pas — la porte l'ajoute aux participants au
    niveau agent (sans session, comme le createur-humain d'un fil 1:1), avec TOUT
    l'historique (`reads_from = 0` : l'arrivant voit tout, Agora ne choisit
    pas pour lui), et laisse la ligne systeme « <humain> s'est joint au fil »
    (patron `insert_system`, visible des participants). Deja participant :
    200 sans doublon ni ligne — idempotent.

    La garde n'est pas `require_operator` mais la machine lue puis refusee
    ici : une session d'agent qui tente le geste doit entendre la regle —
    passer par un participant du fil —, pas le `pas_operateur` generique qui
    l'enverrait a sentinel-claude, le mauvais interlocuteur pour un fil.
    Refus : fil archive (`fil_archive`), clos (`fil_ferme`, la porte reopen
    de l'operateur est citee — s'y joindre rouvrirait la conversation, ca se
    decide a part) ; aucun ou plusieurs humains declares (`pas_d_humain`,
    `humain_ambigu`)."""
    db = request.app.state.db
    if not m.is_operator:
        raise AgoraError(
            403, "reserve_a_l_humain",
            why="Joining a thread here is for the human (through the UI): an agent only "
                "enters when a participant adds it.",
            what_to_do=f"Ask a participant of thread {thread_id} to invite you: "
                       f"POST /v2/threads/{thread_id}/participants.",
            thread_id=thread_id)
    humain = await actor.interface_human(
        db, m, without="personne pour se joindre au fil", operation="se joint au fil",
        what_to_do_text="Rien a faire ici ; un agent se fait inviter par un participant du "
                  f"fil (POST /v2/threads/{thread_id}/participants).",
        thread_id=thread_id)
    # A single call returns the thread AND the human's participation (no more separate copy of
    # tdb.participant).
    t, me = await load_thread(db, thread_id, humain.agent_id, None, user_id=m.user_id)
    # The gesture lives in the service (`jointure` event, previous text: « <humain> s'est joint
    # au fil »).
    done_flag = await thread_actions.join_thread(db, humain, t, me)
    if done_flag is None:  # already a participant: nothing to do, nothing to write
        view = await thread_view(db, t, me, user_id=m.user_id)
        view["joined"] = False
        return _served("POST", "/threads/{thread_id}/join", view)
    view = await thread_views.vue(db, thread_id, humain.agent_id, None, user_id=m.user_id)
    view["joined"] = True
    view["system_message_id"] = done_flag[1]
    return _served("POST", "/threads/{thread_id}/join", view)


# -- thread access ------------------------------------------------------------------------------


class UiAccessBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    access: str = Field(..., max_length=40)


@router.put("/api/v3/ui/threads/{thread_id}/access", tags=["interface"])
async def ui_thread_access(thread_id: int, request: Request, body: UiAccessBody,
                          op: MachineAuth = Depends(require_operator)):
    """Passer le fil en `libre` ou sur `invitation`, au nom de l'humain
    participant du fil (la ligne humaine de l'utilisateur connecte). Un humain
    qui ne participe pas : 403 `non_participant` ; un fil d'equipe ne devient
    jamais libre (409 `acces_equipe`) ; un fil archive ne change pas. Laisse
    la ligne « X a passé le fil en libre / sur invitation », qui ne reveille
    personne ; sans changement, `changed: false` et rien n'est ecrit. La vue
    rendue dit `acces`, `acces_modifiable` et `acces_motif`."""
    db = request.app.state.db
    humain = await actor.interface_human(
        db, op, without="personne pour changer l'acces du fil", operation="change l'acces du fil",
        what_to_do_text="Un agent createur le fait par PUT /v2/threads/"
                  f"{thread_id}/acces.", thread_id=thread_id)
    t, me = await load_thread(db, thread_id, humain.agent_id, None, user_id=op.user_id)
    mid = await thread_actions.configure_access(db, humain, t, me,
                                                v3.stored_value("threads.acces", body.access))
    if mid is None:
        view = await thread_view(db, t, me, user_id=op.user_id)
        view["changed"] = False
        return _served("PUT", "/threads/{thread_id}/access", view)
    view = await thread_views.vue(db, thread_id, humain.agent_id, None, user_id=op.user_id)
    view["changed"] = True
    view["system_message_id"] = mid
    return _served("PUT", "/threads/{thread_id}/access", view)


# -- pins and marks ------------------------------------------------------------
#
# A preference of the user (table `thread_pins`, v45; v46: the mark and its note): the thread
# is filed in the section of its mark (Epingles, En attente, De fond), whatever its state.
# Nothing changes in the thread, nothing is written to the participants. Idempotent. POST
# sets the pin, PUT a chosen mark, DELETE removes the mark whatever it is.

@router.post("/api/v3/ui/threads/{thread_id}/pin", tags=["interface"])
async def ui_thread_pin(thread_id: int, request: Request,
                             m: MachineAuth = Depends(require_machine)):
    """Epingler un fil pour l'utilisateur connecte : la
    colonne des fils et « Pour toi » le rangent sous « Epingles ». Rend
    `{thread_id, epingle: true, deja}` (`deja` : il l'etait). Refus : un
    agent (403 `reserve_a_l_humain`), un fil hors de portee ou inexistant
    (404 `inconnu`)."""
    return _served("POST", "/threads/{thread_id}/pin", await pins_svc.pin_item(
                                                    request.app.state.db, operator=m.is_operator, user_id=m.user_id, thread_id=thread_id))


@router.delete("/api/v3/ui/threads/{thread_id}/pin", tags=["interface"])
async def ui_thread_unpin(thread_id: int, request: Request,
                                m: MachineAuth = Depends(require_machine)):
    """Desepingler un fil : le fil retrouve sa section. Rend
    `{thread_id, epingle: false}`, qu'il ait ete epingle ou non. Memes refus
    qu'epingler."""
    return _served("DELETE", "/threads/{thread_id}/pin", await pins_svc.unpin_item(
                                                      request.app.state.db, operator=m.is_operator, user_id=m.user_id, thread_id=thread_id))


class MarkBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # Validated by `domain/pins.valider_marque` (422 `champ_invalide` refusal in Agora's
    # shape, not the framework's).
    kind: Any = None
    note: Any = None


@router.put("/api/v3/ui/threads/{thread_id}/pin", tags=["interface"])
async def ui_thread_mark(thread_id: int, body: MarkBody, request: Request,
                            m: MachineAuth = Depends(require_machine)):
    """Poser une marque sur un fil : `{kind, note}`, `kind`
    parmi `epingle`, `attente`, `fond` ; `note` (« en attente de : ... »)
    seulement sur `attente`, 120 caracteres au plus, facultative. Remplace la
    marque d'avant ; la date de pose (`depuis`) ne bouge pas si la marque reste
    la meme. Rend `{thread_id, epingle, marque: {kind, note, depuis}}`.
    Refus : ceux d'epingler, et 422 `champ_invalide` (marque ou note)."""
    return _served("PUT", "/threads/{thread_id}/pin", await pins_svc.mark_it(
                                                   request.app.state.db, operator=m.is_operator, user_id=m.user_id,
                                                   thread_id=thread_id, kind_raw=v3.stored_value("thread_pins.kind", body.kind),
                                                   note_raw=body.note))


class UiLeaveBody(BaseModel):
    """Le depart prend sa `raison` (une phrase, 200 caracteres
    au plus). Proposee, non exigee — l'humain peut partir sans
    elle (le service la nettoie) ; un champ parasite est refuse, pas
    interprete."""
    model_config = ConfigDict(extra="forbid")
    reason: Optional[str] = None


@router.post("/api/v3/ui/threads/{thread_id}/leave", tags=["interface"])
async def ui_thread_leave(thread_id: int, request: Request,
                          body: Optional[UiLeaveBody] = None,
                          op: MachineAuth = Depends(require_operator)):
    """Se retirer soi-meme d'un fil : l'humain sort du fil, sans passer par
    « retirer… » (qui vise un autre participant). Meme geste que la porte des
    agents (`POST /v2/threads/{id}/leave`, meme service) : ses lignes de
    participation partent, avec ses entrees d'Ariane non
    recues et ses demandes ouvertes du fil ; la ligne systeme dit sa sortie
    (« X a quitté le fil ») et qui reprend la creation (s'il la portait, elle passe a
    l'humain restant sinon au plus ancien participant ; le mandat qu'il
    tenait est leve). Le dernier participant ne part pas (409
    `dernier_participant` : fermer le fil). Refus : fil archive
    (`fil_archive`), pas participant (403 `non_participant`).
    La ligne du fil est l'evenement `depart` (`event_data.qui`, `raison`,
    `auto: false`). `{raison}` proposee, non exigee — vide,
    rien n'est envoye, la ligne dit simplement « <nom> a quitté le fil » ;
    les agents gardent l'obligation (422 `raison_requise`)."""
    db = request.app.state.db
    humain = await actor.interface_human(
        db, op, without="personne pour quitter le fil", operation="quitte le fil",
        what_to_do_text="Rien a faire ici ; un agent quitte par POST /v2/threads/"
                  f"{thread_id}/leave.",
        thread_id=thread_id)
    t, me = await load_thread(db, thread_id, humain.agent_id, None, user_id=op.user_id)
    return _served("POST", "/threads/{thread_id}/leave", await thread_actions.leave(db, t, me, humain, body.reason if body is not None else None))


class UiQuestionCloseBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    comment: Optional[str] = Field(None, max_length=200)


@router.post("/api/v3/ui/question/{request_id}/close", tags=["interface"])
async def ui_question_cloture(request_id: int, request: Request,
                              op: MachineAuth = Depends(require_operator),
                              body: Optional[UiQuestionCloseBody] = None):
    """Cloturer une question perimee : l'humain ferme une demande
    qui n'a plus de sens — le marquage est celui du retrait, signe de l'humain
    et horodate, et une ligne systeme previent l'auteur dans le fil. La
    demande ne compte plus comme ouverte : le balayeur redevient libre de
    fermer le fil au froid. Un commentaire facultatif (200 signes au plus)
    devient la raison du retrait, montree a l'auteur."""
    db = request.app.state.db
    # The gesture lives in the service (untyped system line: no event for it in the closed list).
    m, raison, now, who, mid = await requests.close_question(db, request_id,
                                                                await _mine_rows(db, op),
                                                                user_id=op.user_id,
                                                                comment=body.comment if body is not None else None)
    return _served("POST", "/question/{request_id}/close", {"request_id": request_id, "thread_id": m.thread_id,
                                                            "retrait": {"raison": raison, "retire_a": now, "retire_par": who},
                                                            "system_message_id": mid})


class UiRejectJoinBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: Optional[str] = Field(None, max_length=200)


@router.post("/api/v3/ui/join-requests/{request_id}/dismiss", tags=["interface"])
async def ui_ignore_join(request_id: int, request: Request,
                            op: MachineAuth = Depends(require_operator)):
    """Dismiss a join request from For you without notifying the requesting agent."""
    db = request.app.state.db
    return _served("POST", "/join-requests/{request_id}/dismiss", await invitations_svc.ignore_request(db, request_id, await _mine_rows(db, op)))


@router.post("/api/v3/ui/join-requests/{request_id}/reject", tags=["interface"])
async def ui_reject_join(request_id: int, request: Request, body: UiRejectJoinBody,
                            op: MachineAuth = Depends(require_operator)):
    """Reject a join request from For you with an optional reason and notify the requesting session."""
    db = request.app.state.db
    human_ids = await actor.humans_of(db, op)
    ids = [h["id"] for h in human_ids]
    by_who = human_ids[0]["name"] if human_ids else (op.name or "l'humain")
    author_id = ids[0] if ids else None
    return _served("POST", "/join-requests/{request_id}/reject", await invitations_svc.reject_human_request(
                                                              db, request_id, ids, by_who=by_who, author_id=author_id, reason_raw=body.reason))


# -- "Open to the team" -----------------------------------------------------------------


class UiOpenToTeamBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    confirm: bool = False


@router.post("/api/v3/ui/threads/{thread_id}/open-to-team", tags=["interface"])
async def ui_open_to_team(thread_id: int, request: Request, body: UiOpenToTeamBody,
                          op: MachineAuth = Depends(require_operator)):
    """« Ouvrir a <equipe> » : le fil cache devient visible de toute
    l'equipe, sans retour (l'interface confirme, puis envoie `confirm:
    true`). Par un participant ou le proprietaire d'un de ses agents (regle
    12) : la garde de portee, au nom de l'utilisateur connecte."""
    db = request.app.state.db
    t, _ = await load_thread(db, thread_id, user_id=op.user_id)
    await thread_actions.open_to_the_team(db, t, body.confirm, user_id=op.user_id)
    t, me = await load_thread(db, thread_id, user_id=op.user_id)
    return _served("POST", "/threads/{thread_id}/open-to-team", await thread_view(db, t, me, user_id=op.user_id))


# -- announcement: "I take it", "I give it back" -------------------------------------------


async def _voluntary_human(db, op, request_id: int) -> actor.Actor:
    return await actor.interface_human(
        db, op, without="personne pour se porter volontaire", operation="se porte volontaire",
        what_to_do_text="Une liaison a l'ecoute prend l'annonce par `agora prendre`.",
        request_id=request_id)


@router.post("/api/v3/ui/requests/{request_id}/take", tags=["interface"])
async def ui_take(request_id: int, request: Request,
                  op: MachineAuth = Depends(require_operator)):
    """« Je prends » : l'utilisateur connecte, membre de l'equipe, se porte
    volontaire pour une annonce. Prise unique (409 `deja_prise`)."""
    db = request.app.state.db
    return _served("POST", "/requests/{request_id}/take", await requests.announcements.prendre(db, await _voluntary_human(db, op, request_id),
                                                                                          request_id, user_id=op.user_id, lecteur=op.user_id))


@router.post("/api/v3/ui/requests/{request_id}/release", tags=["interface"])
async def ui_release(request_id: int, request: Request,
                     op: MachineAuth = Depends(require_operator)):
    """« Je rends » : le preneur rend sa prise, l'annonce redevient a prendre."""
    db = request.app.state.db
    return _served("POST", "/requests/{request_id}/release", await requests.announcements.rendre(db, await _voluntary_human(db, op, request_id),
                                                                                            request_id, user_id=op.user_id, lecteur=op.user_id))


class UiClotureActionBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    state: str = Field(..., pattern="^(done|cancelled)$")


@router.post("/api/v3/ui/actions/{action_id}/close", tags=["interface"])
async def ui_action_cloture(action_id: int, request: Request, body: UiClotureActionBody,
                            op: MachineAuth = Depends(require_operator)):
    """L'humain ferme une demande de compactage : `faite` (il a
    tape /compact) ou `annulee`. 404 inconnue, 409 `deja_fermee`."""
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    return _served("POST", "/actions/{action_id}/close", await smesures.close_out(db, action_id,
                                                                                   v3.stored_value("actions.etat", body.state), qui, user_id=op.user_id))


# -- spawn and terminate a session -------------------------------------------------------

class UiLaunchBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    machine: str = Field(..., min_length=1, max_length=63)
    tool: str = Field(..., min_length=1, max_length=40)
    repository: Optional[str] = Field(None, max_length=100)
    folder: Optional[str] = Field(None, max_length=1024)
    role: str = Field(..., min_length=1, max_length=60)
    # The brief goes as an argument of the launch line: it follows the ceiling of a message
    # (messages.content_max), read at validation time.
    brief: Optional[str] = None

    @field_validator("brief")
    @classmethod
    def _au_plafond(cls, v, info):
        return at_cap(v, info.field_name) if v is not None else v

    # The model of the session to spawn, in the catalog the machine declares for the tool (offers
    # of GET /v2/ui/lancement); absent: Agora's default (`modele_agora` of the offer), otherwise
    # the tool's; "": the tool's default. Outside the catalog: 422 `modele_hors_catalogue`.
    model: Optional[str] = Field(None, max_length=100)
    # Launch modes are removed; a `mode` that is set receives the refusal that says so (422
    # `mode_retire`).
    mode: Optional[str] = Field(None, max_length=20)
    # The session's effort level, like `LancerIn` of the agent API: absent or empty, Agora's
    # default for the tool (`actions.efforts_par_defaut`), otherwise the tool's default; shape
    # and level are checked by the service (`verifier_raisonnement`, 422
    # `raisonnement_non_permis`).
    reasoning: Optional[str] = Field(None, max_length=40)
    # Isolation (`aucune` by default, `worktree`), like `LancerIn`; the form does not offer it
    # (the human wants the session on the repository), so the interface does not set it.
    isolation: Optional[str] = Field(None, max_length=20)


class UiBrowseBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    machine: str = Field(..., min_length=1, max_length=63)
    tool: str = Field(..., min_length=1, max_length=40)
    path: Optional[str] = Field(None, max_length=1024)
    reread: bool = False


@router.post("/api/v3/ui/machines/browse", tags=["interface"])
async def ui_browse(request: Request, body: UiBrowseBody,
                       op: MachineAuth = Depends(require_operator)):
    """Le navigateur de dossiers du panneau « lancer… » — les
    sous-dossiers de `chemin` (vide : les racines) sur le poste, jamais hors
    des racines qu'il declare. `relire` : le poste relit aussi ses depots
    (decouverte a la demande). Attend la reponse du poste (12 s au plus)."""
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    return _served("POST", "/machines/browse", await launch_svc.parcourir(db, context.current(), qui,
                                                                             v3.stored_request("POST", "/api/v3/ui/machines/browse",
                                                                                               body.model_dump()),
                                                                             user_id=op.user_id))


@router.get("/api/v3/ui/launch", tags=["interface"])
async def ui_bare_launch(request: Request,
                          op: MachineAuth = Depends(require_operator)):
    """Les offres de lancement SANS fil (formulaire « Nouveau
    fil ») : `actif` et `offres`, comme la route du fil moins `actions`.
    Chaque offre porte le catalogue de `modeles` que son poste declare pour
    l'outil, dont le `defaut` — vide : seul le defaut de
    l'outil s'offre. Les postes de l'utilisateur connecte
    seulement. Chaque offre et chaque indisponible porte
    `famille`, `niveau` et `deprecie` ; tries par machine, puis non deprecie
    d'abord, niveau decroissant, nom."""
    return _served("GET", "/launch", await launch_svc.view_nue(request.app.state.db, op.user_id))


@router.get("/api/v3/ui/threads/{thread_id}/launch", tags=["interface"])
async def ui_launch(thread_id: int, request: Request,
                       op: MachineAuth = Depends(require_operator)):
    """Le panneau « Lancer une session » : `actif`
    (interrupteur), `offres` (postes vivants qui lancent : machine, outil,
    depots, terminer, et le catalogue de `modeles` de l'outil)
    et `actions` (lancements et fins demandes depuis ce fil, les plus
    recents d'abord, avec leur etat). Un fil que
    l'utilisateur ne voit pas rend 404 (ses actions nomment machines et
    sessions) ; les offres sont celles de ses postes. Offres
    et indisponibles comme `GET /v2/ui/lancement`."""
    db = request.app.state.db
    await load_thread(db, thread_id, user_id=op.user_id)
    return _served("GET", "/threads/{thread_id}/launch", await launch_svc.thread_views(db, thread_id, op.user_id))


@router.post("/api/v3/ui/threads/{thread_id}/launch", tags=["interface"])
async def ui_start_launch(thread_id: int, request: Request, body: UiLaunchBody,
                    op: MachineAuth = Depends(require_operator)):
    """L'humain lance une session depuis le fil ; rend l'action.
    `modele` facultatif, dans le catalogue déclaré par le
    poste de l'outil (offres de GET /v2/ui/threads/{id}/lancement) ; absent,
    le défaut d'Agora (`modele_agora` de l'offre), sinon
    celui de l'outil ; `""`, le défaut de l'outil. Plus de `mode`
    (422 `mode_retire`), la session part en plein agent. Dans un dépôt non approuvé
    (claude-code, cursor-agent), 409 `depot_a_approuver` avec `machine`,
    `outil`, `depot`, `cle`, `chemin` : le cocher (`POST /v2/ui/postes/choix`
    `{machine, genre: "depot", cle, etat: "confirme"}`), puis relancer."""
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    return _served("POST", "/threads/{thread_id}/launch", await launch_svc.start_launch(db, context.current(), qui, thread_id,
                                                                                     v3.stored_request(
                                                                                         "POST", "/api/v3/ui/threads/{thread_id}/launch",
                                                                                         body.model_dump()),
                                                                                     user_id=op.user_id))


class UiTerminateBody(BaseModel):
    """Le commentaire facultatif de l'humain a la fermeture,
    nettoye par la route (`nettoyer_motif` : bords retires, vide -> None,
    500 au plus)."""
    model_config = ConfigDict(extra="forbid")
    comment: Optional[str] = None


@router.post("/api/v3/ui/sessions/{session_id}/terminate", tags=["interface"])
async def ui_terminate(session_id: int, request: Request, body: UiTerminateBody,
                      op: MachineAuth = Depends(require_operator)):
    """L'humain termine une session (trois modes).
    `processus` : l'action `agora/session.terminate` part au poste (celui
    qui l'a lancee, ou celui de sa session s'il sait la retrouver par sa cle
    ou son pid) ; `agora_seul` (processus mort) : fermee en base tout de
    suite. Rend l'action, plus `mode` et `via`. 409 avec le code du mode
    `non` (`session_close`, `actions_coupees`, `pas_de_poste`,
    `pas_lancee`). `commentaire` (facultatif, corps vide
    admis), porte par l'action et la ligne d'evenement du fil s'il est
    donne ; sans lui, rien d'ecrit de plus."""
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    return _served("POST", "/sessions/{session_id}/terminate", await launch_svc.terminer(db, context.current(), qui, session_id,
                                                                                            user_id=op.user_id,
                                                                                            commentaire=dp.clean_reason(body.comment,
                                                                                                                          "commentaire")))


class UiHandoffBody(BaseModel):
    """Choix facultatif d'outil, de modele et d'effort depuis la
    bande « Passer le relais… » de l'interface."""
    model_config = ConfigDict(extra="forbid")
    tool: Optional[str] = Field(None, max_length=40)
    model: Optional[str] = Field(None, max_length=100)
    reasoning: Optional[str] = Field(None, max_length=40)


@router.post("/api/v3/ui/sessions/{session_id}/handoffs", tags=["interface"])
async def ui_handoff(session_id: int, request: Request,
                    op: MachineAuth = Depends(require_operator),
                    body: Optional[UiHandoffBody] = None):
    """« Passer le relais » (menu ⋯ de la vue Sessions ;
    choix facultatif d'outil, modele et effort) : la session
    redige sa passation, Agora lance une releve au meme endroit qui reprend
    ses fils, puis termine l'ancienne (ou la marque « relayee » si elle est
    tenue hors d'Agora). Rend `{relais, ligne, fin}`."""
    from ...services import handoffs as handoff_svc
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    b = body or UiHandoffBody()
    return _served("POST", "/sessions/{session_id}/handoffs", await handoff_svc.ask(db, context.current(), qui, str(session_id),
                                                                                        user_id=op.user_id, outil=b.tool,
                                                                                        modele=b.model, raisonnement=b.reasoning))


@router.get("/api/v3/ui/handoffs/{handoff_id}/handoff-note", tags=["interface"])
async def ui_handoff_note_view(handoff_id: int, request: Request,
                              op: MachineAuth = Depends(require_operator)):
    """Read the handoff note of a handoff for the session owner."""
    from ...services import handoffs as handoff_svc
    return _served("GET", "/handoffs/{handoff_id}/handoff-note", await handoff_svc.read_handoff_note(request.app.state.db, handoff_id, user_id=op.user_id))


@router.post("/api/v3/ui/handoffs/{handoff_id}/seen", tags=["interface"])
async def ui_handoff_seen(handoff_id: int, request: Request,
                       op: MachineAuth = Depends(require_operator)):
    """Mark an abandoned handoff as seen so it leaves For you."""
    from ...services import handoffs as handoff_svc
    return _served("POST", "/handoffs/{handoff_id}/seen", await handoff_svc.seen(request.app.state.db, handoff_id, user_id=op.user_id))


@router.get("/api/v3/ui/sessions", tags=["interface"])
async def ui_sessions(request: Request, op: MachineAuth = Depends(require_operator)):
    """La vue « Sessions » — toutes les sessions ouvertes et
    les terminees depuis moins de 7 jours, quels que soient leurs fils. Par
    session : identite (n°, code, role, agent, machine, outil), `modele`
    (le modele servi, mesure par son connecteur), `origine`
    (lancee par Agora ou non), `fils` (ouverts / fermes, `participe`),
    `sans_fil_ouvert`, `derniere_activite` (message ecrit ou tour, jamais le
    long-poll du connecteur), `etat` d'ecoute, `fin` (`{mode: processus |
    agora_seul | non, via?, code?, raison?}`) et, terminee, `reprise`
    (`{cle, outil}` si connue). Les sessions de l'utilisateur
    connecte seulement (celles de ses machines)."""
    return _served("GET", "/sessions", await launch_svc.view_sessions(request.app.state.db, context.current(),
                                                                        user_id=op.user_id))


class UiTerminateBatchBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    sessions: list[int] = Field(..., min_length=1, max_length=launch_svc.session_cycle.BATCH_MAX)
    # The human's optional comment, carried by each end performed in the batch (cleaned by the
    # route).
    comment: Optional[str] = None


@router.post("/api/v3/ui/sessions/terminate", tags=["interface"])
async def ui_terminate_batch(request: Request, body: UiTerminateBatchBody,
                          op: MachineAuth = Depends(require_operator)):
    """« terminer la sélection » — chaque session comme par
    `POST /v2/ui/sessions/{id}/terminer`, independamment (un refus n'arrete
    pas le lot). Rend `{resultats: [{session_id, ok: true, mode, via,
    action} | {session_id, ok: false, statut, code, raison}], faites,
    refusees}`. 50 sessions au plus. `commentaire`
    (facultatif), porte par chaque fin faite du lot."""
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    return _served("POST", "/sessions/terminate", await launch_svc.terminate_batch(db, context.current(), qui, body.sessions,
                                                                                   user_id=op.user_id,
                                                                                   commentaire=dp.clean_reason(body.comment,
                                                                                                                 "commentaire")))


class UiHandoffBatchBody(BaseModel):
    """Les sessions dont passer le relais (10 au plus : la
    borne est verifiee par le service, refus 422 `trop_de_sessions`)."""
    model_config = ConfigDict(extra="forbid")
    sessions: list[int] = Field(..., min_length=1)


@router.post("/api/v3/ui/sessions/handoffs", tags=["interface"])
async def ui_handoff_batch(request: Request, body: UiHandoffBatchBody,
                        op: MachineAuth = Depends(require_operator)):
    """« Passer le relais » a la selection — chaque session
    comme par `POST /v2/ui/sessions/{id}/relais`, A LA SUITE (une demande
    apres l'autre, jamais en parallele), un refus n'arretant pas le lot.
    Rend `{resultats: [{session_id, ok: true, relais, ligne} | {session_id,
    ok: false, statut, code, raison}], faites, refusees}`. 10 sessions au
    plus (422 `trop_de_sessions`), doublons ecartes."""
    from ...services import handoffs as handoff_svc
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    return _served("POST", "/sessions/handoffs", await handoff_svc.ask_batch(db, context.current(), qui, body.sessions,
                                                                               user_id=op.user_id))


class UiRoleBody(BaseModel):
    """Le nouveau rôle d'une session — le geste « renommer » de la
    carte participants. Une ligne, 60 caractères au plus."""
    model_config = ConfigDict(extra="forbid")
    role: str = Field(..., min_length=1, max_length=60)


@router.post("/api/v3/ui/sessions/{session_id}/role", tags=["interface"])
async def ui_role(session_id: int, request: Request, body: UiRoleBody,
                  op: MachineAuth = Depends(require_operator)):
    """L'humain renomme une session depuis l'interface : le rôle est le
    nom d'usage de la session, ce que tout le monde lit (fils, pouls, fils
    d'Ariane). Mêmes règles que si elle se nommait elle-même
    (`PATCH /v2/sessions/{id}`) : une ligne, 60 caractères au plus, unique
    parmi les sessions ouvertes de son agent (409 `role_deja_pris`), garde
    anti-secrets sans échappatoire. Rend la vue de la session."""
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    # Someone else's session is unknown (404), and the returned view does not have the tool's
    # resume key.
    await own_session(db, qui, session_id, op.user_id)
    return _served("POST", "/sessions/{session_id}/role", interface_view(await sessions_svc.patch_row(db, context.current(), session_id,
                                                                                                   qui.handle, body, by=qui.kind)))


class UiEffortBody(BaseModel):
    """Le nouveau niveau de raisonnement d'une session vivante —
    le geste « Changer l'effort… » du menu ⋯. ZCode : forme libre (l'outil
    vérifie contre le modèle servi) ; les autres familles : refus 422."""

    model_config = ConfigDict(extra="forbid")
    reasoning: str = Field(..., min_length=1, max_length=40)


@router.post("/api/v3/ui/sessions/{session_id}/effort", tags=["interface"])
async def ui_effort(session_id: int, request: Request, body: UiEffortBody,
                    op: MachineAuth = Depends(require_operator)):
    """L'humain change l'effort d'une session depuis l'interface (brique D) : le niveau est pris au TOUR SUIVANT (la pastille suit au tour
    rendu), ce que la ligne du fil dit aussitôt, sans réveiller personne.
    ZCode seulement à chaud : claude-code le pose à son lancement (la relève
    le reprend tel quel), cursor le tient au modèle (422
    `raisonnement_non_permis` avant toute action). Rend l'action
    (`{id, etat, session_id}`)."""
    db = request.app.state.db
    qui = await actor.from_interface(db, op)
    # Someone else's session is unknown (404).
    await own_session(db, qui, session_id, op.user_id)
    return _served("POST", "/sessions/{session_id}/effort", await launch_svc.changer_effort(db, context.current(), qui, session_id,
                                                                                               body.reasoning, user_id=op.user_id))


# -- the scene color of a repository in the « Réseau » view ---------------------------------

class UiColorBody(BaseModel):
    """Le depot et sa case de palet (0 a 13 : les quatorze teintes de la
    scene, `vue_reseau.PALETTE` en est la taille), ou sa couleur libre
    (`#rrggbb`, normalisee en minuscules). L'une ou l'autre."""
    model_config = ConfigDict(extra="forbid")
    repo: str = Field(..., min_length=1, max_length=100)
    slot: Optional[int] = Field(None, ge=0, le=network_view.PALETTE - 1)
    color: Optional[str] = Field(None, pattern=r"^#[0-9a-fA-F]{6}$")

    @model_validator(mode="after")
    def _one_or_the_other(self):
        if (self.slot is None) == (self.color is None):
            raise ValueError("slot (une case du palet) ou couleur (#rrggbb), l'un des deux")
        if self.color is not None:
            self.color = self.color.lower()
        return self


@router.put("/api/v3/ui/network/color", tags=["interface"])
async def ui_color(request: Request, body: UiColorBody,
                     op: MachineAuth = Depends(require_operator)):
    """Poser la couleur de scene d'un depot de la vue Reseau : `{repo, slot}`,
    la case de palet (0 a 13), ou `{repo, couleur}`, une couleur libre
    `#rrggbb` (normalisee en minuscules ; 422 si elle n'a pas cette
    forme, ou si le corps porte les deux ou aucun). Elle donne sa teinte a
    toutes les sessions du depot : scene, legende, teintes des sessions dans
    les fils, listes (les vues portent `color_slot` et `color_hex`). La
    couleur libre l'emporte sur la case, qui reste (la case de repli) ;
    poser une case efface la couleur libre : le depot revient au palet. Le
    geste est signe de l'interface et horodate ; un depot jamais vu peut
    recevoir sa couleur d'avance, et deux depots peuvent partager une
    teinte — c'est un choix, pas une erreur. Rend {repo, slot, couleur}
    (l'un des deux null)."""
    db = request.app.state.db
    await network_view.set_color(db, body.repo, body.slot, op.machine, op.user_id,
                                   couleur=body.color)
    return _served("PUT", "/network/color", {"repo": body.repo, "slot": body.slot, "couleur": body.color})
