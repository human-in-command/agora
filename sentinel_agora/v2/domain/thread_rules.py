"""The pure rules of actions on a thread: rights (`policy.py`), thread
constraints and error texts, without database or clock.

A function is pure if it takes neither `db` nor `await` and does not read the
clock: the `decider_*`, the `genres_*` (except `genres_de`, which reads the
database), and the small signing and text helpers they share.
`services/fils/` (the service, which writes) imports everything it needs from
here; `services/fils/__init__.py` re-exports this module so that
`fils.decider_X`, `fils.non_participant`, etc. work identically for callers
(there are many: `services/thread_access.py`, `services/requests.py`,
`services/documents.py`, `services/messages.py`, `services/ariane.py`,
`policy.py`)."""

from __future__ import annotations

import re
from typing import Optional

from .. import policy
from . import access as acces, conduct
from . import guard
from .events import conclusion_inscrite, phrase_attente  # noqa: F401
from .thread_row import Thread
from .identity import INTERFACE, Target
from .participant import Participant
from .refus import RefusDomaine, champ_invalide, field
from .session import Session

TYPE_HUMAIN = "humain"  # duplicate of `db.identities.TYPE_HUMAIN` (domain/invitations.py does the same)


LINE_MAX = guard.LINE_MAX  # the conclusion line, the reopening reason
GOAL_MAX = 300  # threads.goal, like a conclusion (steps have been removed)
MANDATE_LINE_MAX = 200  # mandate_transfers.line
DECISION_MAX = 500      # decisions.text


def not_found(tid: int) -> RefusDomaine:
    return RefusDomaine(404, "inconnu", why=f"No thread {tid}.",
                      what_to_do="List your threads: agora threads (the visible ones: agora threads"
                                 " --visibles).", resource="thread", id=tid)


def not_participant(t: Thread) -> RefusDomaine:
    """403 `non_participant`: the refusal of an action reserved to
    participants."""
    return RefusDomaine(
        403, "non_participant",
        why=f"Thread {t.id} is closed: only its participants read it and write in it.",
        what_to_do=f"Ask to enter: agora request-join {t.id} <reason> notifies its creator, who can invite you.",
        thread_id=t.id, created_by=t.created_by)


def not_operable(t: Thread) -> RefusDomaine:
    """403 `fil_non_operable`: the refusal of an operator action on a thread
    they can only see. No invitation to "ask to join": there is no question of
    joining, and the creator is not named."""
    return RefusDomaine(
        403, "fil_non_operable",
        why=f"Thread {t.id} is not yours: closing, renaming, setting the goal or reopening is reserved to its"
            " owner (personal thread) or to the members of its team (team thread).",
        what_to_do="Ask its owner or a member of its team.",
        thread_id=t.id)


def refuse_if_archived(t: Thread) -> None:
    if t.is_archived:
        raise RefusDomaine(
            409, "fil_archive",
            why=f"Thread {t.id} is archived: it is read only.",
            what_to_do=f"Open a new thread that refers to it (`refers_to: {t.id}`).",
            thread_id=t.id)


# -- who signs -------------------------
#
# A system line is written once and read by all the participants of the thread:
# in a team thread, it shows nobody's machine (glossary §4). The human signs with
# their user's display name (`Acteur.signataire`), the operator with that of the
# user on whose behalf they act, never with their machine; an agent signs
# `name@machine` in a personal thread (everything there belongs to its owner:
# nothing changes for them), by its name in a team thread. Lines already written
# keep their text.

_MACHINE = re.compile(r"@[^\s#«»]+")


def without_machine(s: Optional[str]) -> Optional[str]:
    """`name@machine`, `name@machine#code`, `name@machine « role »` without
    `@machine` (the code or role stay: `name#code`, like a recipient belonging
    to someone else, `db/delivery/views.destinataire_vu`)."""
    return _MACHINE.sub("", s, count=1) if s else s


def name_within(handle: Optional[str], t: Optional[Thread]) -> Optional[str]:
    """A handle as a line of thread `t` names it: whole in a personal thread
    (or without a known thread), without machine in a team thread."""
    if t is None or t.scope != "team":
        return handle
    return without_machine(handle)


def who_signs(acteur, t: Optional[Thread] = None) -> Optional[str]:
    """The signature of an action in thread `t`. The operator without a known
    name: None (the text then says « l'opérateur » alone).

    An agent session is named by its session name: its role (« … « Expert
    UX » »), otherwise its short code (« …#x7 »), never a bare handle; the web
    interface (nomLisible) can read all three forms, and the role also gets to
    show the name the badges already carry."""
    if acteur.is_human:
        return acteur.signataire
    if acteur.is_operator:
        return acteur.nom
    nom = name_within(acteur.handle, t)
    role = getattr(acteur, "session_role", None)
    if role:
        return f"{nom} « {role} »"
    code = getattr(acteur, "session_code", None)
    if code:
        return f"{nom}#{code}"
    return nom


def signalled(acteur, t: Optional[Thread] = None) -> dict:
    """The values common to every event: who performs the action."""
    return {"par": "operateur" if acteur.is_operator else "agent",
            "qui": who_signs(acteur, t)}


def motifs(config) -> list:
    """No more reasons: the anti-secret guard was removed."""
    return []


def _conclusion(raw: Optional[str]) -> str:
    return guard.one_line(
        raw, "conclusion", "conclusion_requise",
        why="Closing a thread is saying where it stands: the conclusion is mandatory.",
        what="Send again with `conclusion`: one line, what is decided, what remains to do, and where (ticket,"
             " repository).",
        limit=LINE_MAX)


def _optional_conclusion(raw: Optional[str]) -> Optional[str]:
    """The conclusion of the human of the web interface: offered, not required.
    Absent or blank -> None (nothing made up: the thread line just says « X a
    fermé le fil », the thread column stays empty); present, the same rules as
    a conclusion (`_conclusion`)."""
    if not (raw or "").strip():
        return None
    return _conclusion(raw)


def _say_waiting(waiting: list[dict]) -> str:
    n = len(waiting)
    return (f"{n} demande{'s' if n > 1 else ''} du fil attend{'ent' if n > 1 else ''} "
            f"encore une réponse : {phrase_attente(waiting)}.")


def decide_closing(acteur, kinds_list: set[str], t: Thread, creator: str,
                      conclusion_raw: Optional[str], confirm: bool,
                      waiting: Optional[list[dict]] = None,
                      optional_conclusion: bool = False) -> dict:
    """The decision, without database: returns the `event_data` of the
    `fermeture` event, or raises the error the routes used to return, in order
    (rights, then archived, then already closed, then conclusion). `createur`:
    the creator's handle, for the texts. `attente`: the requests of the thread
    for which a named recipient has not finished
    (`demandes_regles.sans_reponse`). Without `confirm`, 409
    `demandes_en_attente` listing them (`pending`); the `pas_createur` refusal
    states them too, one confirmation covering both. With it, closing goes
    through and `sans_reponse` carries them in `event_data`.
    `conclusion_facultative` (set only by the web interface route): the human
    closes without a conclusion and `event_data` does not carry it; the agent
    routes and a machine's operator token keep it mandatory."""
    tid = t.id
    waiting = list(waiting or [])
    without_formality = policy.can("fermer", kinds_list)
    if not without_formality:
        if not policy.can_with_confirmation("fermer", kinds_list):
            raise not_participant(t)
        if not confirm:
            extra = {"pending": waiting} if waiting else {}
            raise RefusDomaine(
                409, "pas_createur",
                why=f"You are not the creator of thread {tid}: it is {creator}. Only they close it without a"
                    " warning."
                    + (f" Besides, {_say_waiting(waiting)}" if waiting else ""),
                what_to_do="If it really must be closed, send the same request again with {\"confirm\": true}:"
                           " the closing will be marked \"by someone other than the creator\""
                           + (" and the conclusion will state the missing answers" if waiting
                              else "")
                           + f". Otherwise, propose it to the creator ({creator}).",
                thread_id=tid, created_by=creator, **extra)
    refuse_if_archived(t)
    if t.is_ferme:
        raise RefusDomaine(
            409, "deja_ferme",
            why=f"Thread {tid} is already closed ({t.closed_reason}, {t.closed_at}).",
            what_to_do=f"Nothing to do. To come back to it: agora reopen {tid} <reason>.",
                       thread_id=tid,
            closed_reason=t.closed_reason)
    conclusion = (_optional_conclusion(conclusion_raw) if optional_conclusion
                  else _conclusion(conclusion_raw))
    if waiting and not confirm:
        raise RefusDomaine(
            409, "demandes_en_attente",
            why=f"Thread {tid} is not closed: {_say_waiting(waiting)}",
            what_to_do="Wait for their \"done\", or for the author to withdraw the request. If it must be closed"
                       f" anyway: send again with {{\"confirm\": true}} (`agora close {tid} ... --confirm`); the"
                       " conclusion will state the missing answers.",
            thread_id=tid, pending=waiting)
    missing_one = {"sans_reponse": waiting} if waiting else {}
    if acteur.is_operator:
        return {"par": "operateur", "qui": who_signs(acteur, t), "conclusion": conclusion,
                **missing_one}
    return {"par": "agent", "qui": who_signs(acteur, t), "par_createur": "createur" in kinds_list,
            "createur": name_within(creator, t), "conclusion": conclusion, **missing_one}


# -- reopen -------------------------------------------------------------


def decide_reopening(acteur, kinds_list: set[str], t: Thread,
                        reason_code_raw: Optional[str]) -> dict:
    """The decision, without database: the `event_data` of `reouverture`, or the
    error of the routes, in order (rights, archived, already open, reason).
    Both routes said `deja_ouvert` with a different piece of advice: kept."""
    tid = t.id
    if not policy.can("rouvrir", kinds_list):
        raise not_participant(t)
    refuse_if_archived(t)
    if t.is_ouvert:
        raise RefusDomaine(
            409, "deja_ouvert", why=f"Thread {tid} is open.",
            what_to_do=("Nothing to do: its participants write in it directly."
                        if acteur.is_operator else "Write in it directly."),
            thread_id=tid)
    motif = guard.one_line(
        reason_code_raw, "reason", "motif_requis",
        why="Reopening a thread wakes its participants: say why.",
        what="Send again with `reason`: one line, what brings this subject back.")
    return {**signalled(acteur, t), "motif": motif}


# -- rename -------------------------------------------------------------


def decide_rename(acteur, kinds_list: set[str], t: Thread, subject_raw: str) -> dict:
    """The decision, without database: the `event_data` of `renommage` (old and
    new subject; equal: nothing to rename, the service records nothing), or the
    error of the routes, in order (rights, archived, subject)."""
    tid = t.id
    if not policy.can("renommer", kinds_list):
        raise RefusDomaine(
            403, "ni_createur_ni_mandataire",
            why=f"Only the creator of thread {tid} and its mandate holder rename it.",
            what_to_do=f"Ask the creator for the renaming (`created_by`, read by agora thread {tid}) or the"
                       f" mandate holder (agora mandate {tid} takes it).",
            thread_id=tid)
    refuse_if_archived(t)
    return {**signalled(acteur, t), "ancien": t.subject, "nouveau": guard.sujet(subject_raw)}


# -- set the goal -------------------------------------------------------


def decide_goal(acteur, kinds_list: set[str], t: Thread, goal_raw: str) -> dict:
    """The decision, without database: the `event_data` of `but` (goal),
    without the old one, re-read by `db.threads.set_goal` in its transaction,
    or the route's error (rights, archived, one line)."""
    if not policy.can("poser_but", kinds_list):
        raise not_participant(t)
    refuse_if_archived(t)
    return {**signalled(acteur, t), "but": validate_goal(goal_raw)}


def validate_goal(goal_raw: Optional[str]) -> str:
    """A thread's goal: one line, 1 to 300 characters (setting and
    creation)."""
    return guard.one_line(
        goal_raw, "goal", "champ_invalide",
        why="goal: the goal of the thread, one line, 1 to 300 characters.",
        what="Send again with `goal`: one sentence, what this thread must achieve.",
        limit=GOAL_MAX)


# Thresholds beyond which a goal that was not reviewed is flagged as old (and the
# `but_ancien` reminder on writing, to build the reflex of refreshing it).
GOAL_STALE_DAYS = 3.0
GOAL_STALE_MESSAGES = 40


def goal_is_old(goal: Optional[str], goal_at: Optional[str],
                   messages_since: int, now) -> bool:
    """True if the thread has a non-empty `goal`, has received at least
    `BUT_ANCIEN_MESSAGES` non-system messages since the last `agora but`, and
    that last one is at least `BUT_ANCIEN_JOURS` days old. Pure."""
    if not (goal or "").strip() or int(messages_since or 0) < GOAL_STALE_MESSAGES or not goal_at:
        return False
    from .. import clock
    dt = goal_at if hasattr(goal_at, "timestamp") else clock.parse(str(goal_at))
    return (now - dt).total_seconds() >= GOAL_STALE_DAYS * 86400.0


def goal_short_date(goal_at: Optional[str]) -> Optional[str]:
    """Short date `DD/MM` (Paris time) when the goal was set. Pure."""
    if not goal_at:
        return None
    from .. import clock
    dt = goal_at if hasattr(goal_at, "timestamp") else clock.parse(str(goal_at))
    return dt.astimezone(clock.PARIS).strftime("%d/%m")


# -- open a thread ----------------------------------------


def kinds_outside_thread(acteur) -> set[str]:
    """The kinds of an action that does not target a thread yet (opening)."""
    return {"operateur"} if acteur.is_operator else {acteur.kind}


def _refuse_opening(acteur) -> None:
    if not policy.can("ouvrir", kinds_outside_thread(acteur)):
        raise RefusDomaine(
            403, "pas_operateur",
            why="Opening a thread is the gesture of an agent session or of the human.",
            what_to_do="Open the thread from an agent session (agora open <subject>); the human opens it from"
                       " the interface.")


def reject_broadcast(type_: Optional[str]) -> None:
    """Broadcast has been removed: the subject is closed. A thread is shared
    with a team, it is no longer broadcast to every identity. A clear refusal,
    before any write: the three threads of this type still in the database are
    archived and read as such."""
    if type_ == "broadcast":
        raise RefusDomaine(
            422, "broadcast_supprime",
            why="Broadcast no longer exists: a thread is held between the participants concerned by it.",
            what_to_do="Open a closed thread with the participants concerned (`participants`, two at least,"
                       " creator included).")


TYPES = ("ferme",)
TYPE_MAX = 40  # `CreateBody.type`; the refusal copies no more than that


def reject_kind(type_: Optional[str]) -> None:
    """The type of a thread to open. The models no longer name broadcast (free
    text): `refuser_broadcast` keeps its clear refusal, with advice; any type
    other than `ferme` is an invalid field. None: the default type."""
    reject_broadcast(type_)
    if type_ is not None and type_ not in TYPES:
        raise champ_invalide(
            why=f"type: {type_[:TYPE_MAX]!r} does not exist; a thread is `ferme`.",
            what_to_do="Omit `type`, or send `ferme`.",
            fields=field("type", "ferme"))


def decide_opening(acteur, type_: str, subject_raw: str,
                      quote_brute: Optional[str]) -> tuple[str, Optional[str]]:
    """The entry decision, without database: (subject, quote of the human), or
    the route's error (removed or unknown type, subject)."""
    reject_kind(type_)
    _refuse_opening(acteur)
    subject = guard.sujet(subject_raw)
    quote = (quote_brute or "").strip() or None
    return subject, quote


def decide_initial_mandate(mode: str, take: bool) -> None:
    """A fixed mandate is taken at creation, or does not exist."""
    if mode_fixe(mode) and not take:
        raise RefusDomaine(
            422, "mandat_fixe_sans_titulaire",
            why="A fixed mandate no longer moves: it needs a holder from the creation.",
            what_to_do="Send again with `mandate: {mode: fixe, take: true}` (you carry the human's word), or in"
                       " `flottant`.")


def refuse_too_few(creator: tuple[int, Optional[int]],
                    membres: list[tuple[int, Optional[int]]], what_value: str,
                    outside_value: bool = False) -> None:
    """Anti-journal guard (§3.4): at least two identities, creator included.
    `quoi`: the advice of the route (session or interface). `hors`: the
    "without me" thread, its creator does not join: at least two MEMBERS other
    than them."""
    if outside_value:
        if len(set(membres)) < conduct.MIN_PARTICIPANTS:
            raise RefusDomaine(
                422, "participants_insuffisants",
                why="A closed thread is held by two at least: Agora is a channel, not a diary. Opened without"
                    " entering it, it needs two participants other than you.",
                what_to_do=what_value, minimum=conduct.MIN_PARTICIPANTS)
        return
    if not conduct.enough_participants(creator, membres):
        raise RefusDomaine(
            422, "participants_insuffisants",
            why="A closed thread is held by two at least, creator included: Agora is a channel, not a diary.",
            what_to_do=what_value, minimum=conduct.MIN_PARTICIPANTS)


def reject_mandate_without_me(sans_moi: bool, mandate_taken: bool) -> None:
    """A thread's mandate is held by participating: a thread opened "without
    me" does not take the mandate at creation (422
    `mandat_sans_participation`)."""
    if sans_moi and mandate_taken:
        raise RefusDomaine(
            422, "mandat_sans_participation",
            why="A mandate is held in the thread: opened without entering it, you do not carry the human's"
                " word.",
            what_to_do="Open without mandate.take (enter the thread to take it, or leave it floating: a"
                       " participant will take it there).")


def member_name(m: Target, acteur) -> str:
    """The name of a participant in a new system line: its handle, with `#role`
    when the session has a role, or `#code` when it is a sibling session of
    the actor (otherwise the line would say « X avec X »)."""
    handle = m.handle
    if m.session_id is not None:
        role = (m.session_role or "").strip()
        if role:
            return f"{handle}#{role}"
        if m.agent_id == acteur.agent_id:
            return f"{handle}#{m.session_code}"
    return handle


def opening_data(acteur, type_: str, membres: list[Target],
                      outside_value: bool = False) -> dict:
    """The `event_data` of an opening by an agent (new line). `hors`: the
    "without me" thread; the line says « pour » (for), the creator does not
    join."""
    data = {"par": "agent", "qui": acteur.handle, "type": type_,
            "avec": list(dict.fromkeys(member_name(m, acteur) for m in membres))}
    if outside_value:
        data["hors"] = True
    return data


# -- invite ---------------------------------------------


def decide_invitation(acteur, kinds_list: set[str], t: Thread) -> None:
    """The rights and constraints of the thread, without database, in order:
    rights, then archived. Any participant invites (previously only the
    creator), the human's web interface too; a non-participant agent gets
    `non_participant`."""
    tid = t.id
    if not policy.can("inviter", kinds_list):
        raise RefusDomaine(
            403, "non_participant",
            why=f"Only the participants of thread {tid} bring someone into it.",
            what_to_do=f"Ask a participant of the thread (read by agora thread {tid}) to bring you into it.",
            thread_id=tid)
    refuse_if_archived(t)


def who_invites(acteur, t: Optional[Thread] = None) -> dict:
    """The signature of the `invitation` line (`qui_signe`): the human by name,
    the operator by their user's name (« l'opérateur » without a known name),
    the agent by its handle, without machine in a team thread."""
    if acteur.is_operator:
        return {"par": "operateur", "qui": acteur.nom or "l'opérateur"}
    return {"par": acteur.kind, "qui": who_signs(acteur, t)}


def choose_candidates(sessions: list[Session], agents: list[dict],
                      parts: list[Participant]) -> tuple[list[Session], list[dict]]:
    """PURE: whom the web interface offers to invite into a thread.
    - OPEN sessions (a closed one would receive nothing), except those already
      participating, through their own row or their whole agent's;
    - as a fallback, agents with no open session at all (the whole agent:
      inviting it spawns its session), except those already covered at agent
      level.
    Never a human (the user joins the thread, they are not invited)."""
    whole_agent = {p.agent_id for p in parts if p.session_id is None}
    thread_sessions = {p.session_id for p in parts if p.session_id is not None}
    open_ones = [s for s in sessions
                if s.ended_at is None and s.agent_type != TYPE_HUMAIN]
    with_session = {s.agent_id for s in open_ones}
    sess = [s for s in open_ones
            if s.agent_id not in whole_agent and s.id not in thread_sessions]
    ags = [a for a in agents
           if a["agent_type"] != TYPE_HUMAIN and a["id"] not in with_session
           and a["id"] not in whole_agent]
    return sess, ags


# -- join ----------------------------------------


def decide_join(acteur, kinds_list: set[str], t: Thread) -> bool:
    """The decision, without database, in the order of each previous route. The
    human only enters a thread that is neither archived nor closed (already a
    participant: nothing to do, returns False). An agent enters on its own an
    OPEN thread (`domain/access.est_libre`: personal thread, access `libre`),
    under the same conditions; into an invitation-only thread it only enters if
    a participant brings it in (409 `fil_ferme_sur_invitation`). That the
    scope admits the agent is checked by the service (`admis`). Returns True if
    it must enter."""
    tid = t.id
    if not policy.can("joindre", kinds_list):
        raise not_participant(t)
    if acteur.is_human or acces.is_free(t):
        refuse_if_archived(t)
        if t.is_ferme:
            raise RefusDomaine(
                409, "fil_ferme",
                why=f"Thread {tid} is closed ({t.closed_reason}).",
                what_to_do=f"Reopen it (agora reopen {tid} <reason>: a free thread reopens without taking part"
                           " in it), then join it.",
                thread_id=tid)
        return "participant" not in kinds_list
    raise RefusDomaine(
        409, "fil_ferme_sur_invitation",
        why=(f"Thread {tid} is closed: one only enters it if one of its participants "
             "brings you in."),
        what_to_do=(f"Ask to enter: agora request-join {tid} <reason> notifies its creator, "
                    "who can invite you."), thread_id=tid)


# -- the thread's access ---------------------------------------------------------------


def decide_access(acteur, kinds_list: set[str], t: Thread, access_raw: str) -> Optional[dict]:
    """Change the thread's access, without database: the `event_data` of the
    line (`acces`, `ancien`, and who signs), or None if the thread already has
    it (nothing recorded). The creator (an agent session) or a participating
    human (web interface); never the operator. A team thread does not become
    open. Order: rights, archived, value, team."""
    tid = t.id
    if not (policy.can("regler_acces", kinds_list) or {"humain", "participant"} <= kinds_list):
        if acteur.is_human or acteur.is_operator or "participant" not in kinds_list:
            raise not_participant(t)
        raise RefusDomaine(
            403, "pas_createur",
            why=f"Only the creator of thread {tid} changes its access.",
            what_to_do=f"Ask the creator (`created_by`, read by agora thread {tid}) to switch the thread to free"
                       f" or to invitation (agora access {tid} free|invitation).",
            thread_id=tid)
    refuse_if_archived(t)
    valeur = acces.validate(access_raw)
    if valeur is None:
        raise champ_invalide(
            why="acces: `libre` or `invitation`.",
            what_to_do="Send again with `acces`: `libre` or `invitation`.",
            fields=field("acces", "mandatory, free | invitation"))
    if valeur == acces.FREE and t.scope != acces.PERSONAL:
        raise acces.team_refusal()
    if valeur == t.acces:
        return None
    return {**who_invites(acteur, t), "acces": valeur, "ancien": t.acces}


# -- remove --------------------------------------------------------


def decide_rights_removal(acteur, kinds_list: set[str], t: Thread) -> None:
    """The rights and constraints of the thread, without database, in the order
    of each previous route: the creator, then any participant (archived,
    closed, participant); the web interface (archived: a closed thread can be
    touched there)."""
    tid = t.id
    refuse_if_archived(t)
    if acteur.is_agent and t.is_ferme:
        raise RefusDomaine(
            409, "fil_ferme",
            why=f"Thread {tid} is closed ({t.closed_reason}): its participants are no longer touched.",
            what_to_do=f"Reopen it first if the removal is really necessary: agora reopen {tid} <reason>.",
            thread_id=tid)
    if not policy.can("retirer", kinds_list):
        raise RefusDomaine(
            403, "non_participant",
            why=f"Only the participants of thread {tid} remove a participant from it.",
            what_to_do=f"Ask a participant of the thread (read by agora thread {tid}) to remove this agent"
                       f" (agora remove {tid} <address>).",
            thread_id=tid)


def decide_owner_removal(actor_owner: Optional[int], target_owner: Optional[int],
                         retire: str, tid: int,
                         thread_creator_owner: Optional[int] = None) -> None:
    """Only the owner of an agent or the thread creator removes it from a thread:
    neither another team member nor someone else's agent. `actor_owner`: the user
    on whose behalf the action is done; `target_owner`: that of the targeted agent
    (of its machine); `thread_creator_owner`: the user who created the thread. An
    unknown actor owner, or an unknown target owner when the actor is not the
    thread creator, is refused."""
    is_agent_owner = (actor_owner is not None and target_owner is not None
                      and actor_owner == target_owner)
    is_thread_creator = (actor_owner is not None and thread_creator_owner is not None
                         and actor_owner == thread_creator_owner)
    if not (is_agent_owner or is_thread_creator):
        raise RefusDomaine(
            403, "agent_d_autrui",
            why=f"{without_machine(retire)} is the agent of another user: only its owner or the thread"
                " creator removes it from a thread.",
            what_to_do="Ask its owner or the thread creator to remove it (or to withdraw its"
                       " availability), or close the thread.",
            thread_id=tid)


def choose_successor(remaining: list[Participant]) -> Optional[Participant]:
    """To whom creation passes when the creator leaves, without database.
    `restants`: the participation rows left after their departure (`agent_id`,
    `session_id`, `agent_type`, `joined_at`). The human if present (the first
    who joined), otherwise the oldest participant; on equal join time, the
    smallest agent then the agent-level row (like the order of
    `tdb.participants`). None: nobody is left."""
    if not remaining:
        return None
    humans = [p for p in remaining if p.agent_type == TYPE_HUMAIN]
    return min(humans or remaining,
               key=lambda p: (p.joined_at, p.agent_id, p.session_id or 0))


def decide_removal(acteur, t: Thread, retire: str, covers_creator: bool,
                    covers_mandate: bool, oneself: bool = False,
                    successeur: Optional[str] = None,
                    by_creator: bool = True) -> dict:
    """The decision on the target, without database: the `event_data` of
    `retrait`, or the refusal of the creator route (never the mandate holder;
    the creator only if they leave on their own and another participant
    remains: `successeur` is the handle of who takes over creation, None if
    nobody is left); the web interface removes anyone and lifts the mandate.
    `par_createur`: does the actor hold creation? A third party who removes
    (any participant) signs `tiers: true`: the system line says « retire du fil
    par X », without « le créateur » (older lines, all by the creator, are
    read as they are)."""
    tid = t.id
    named_one = name_within(retire, t)
    if acteur.is_agent:
        if covers_creator and not oneself:
            raise RefusDomaine(
                409, "createur_non_retirable",
                why=f"{retire} carries the identity of the creator of thread {tid}: it is not removed from it.",
                what_to_do=f"The creator leaves on their own (agora leave {tid} <reason>, the creation passes to"
                           f" someone else), or closes the thread: agora close {tid} <conclusion>.",
                thread_id=tid)
        if covers_mandate:
            raise RefusDomaine(
                409, "mandat_encore_tenu",
                why=f"{retire} holds the mandate of thread {tid}: it carries the human's word there.",
                what_to_do=f"Transfer the mandate first: agora mandate {tid} <what the human said> --human"
                           " <time> (floating mode); in fixed mode, the holder stays.",
                thread_id=tid)
        if covers_creator:
            if successeur is None:
                raise RefusDomaine(
                    409, "dernier_participant",
                    why=f"{retire} is the creator and the last participant of thread {tid}: nobody would take"
                        " over the creation.",
                    what_to_do=f"Close the thread: agora close {tid} <conclusion>.",
                    thread_id=tid)
            return {"par": "agent", "qui": who_signs(acteur, t), "retire": named_one,
                    "sortie": True, "createur": name_within(successeur, t)}
        data = {"par": "agent", "qui": who_signs(acteur, t), "retire": named_one}
        if not by_creator:
            data["tiers"] = True
        return data
    # The web interface: the human signs if there is a single declared one, otherwise
    # the operator, by their user's name.
    qui = who_signs(acteur, t) or "l'opérateur"
    return {"par": acteur.kind, "qui": qui, "retire": named_one, "mandat_leve": covers_mandate}


# -- end of session -----------------------------------------------------------


def mandate_lifted_line(retire: str, motif: str) -> str:
    """The system line of lifting a mandate: `retire` is named as in the event
    that accompanies it (`nom_dans`), `motif` says why (« a quitté le
    fil »…)."""
    return f"Mandat levé : {retire}, qui le tenait, {motif}. Le mandat est libre (flottant)."


# RAISON_FIN_MAX: the reason of a session end stated in the thread (that of
# `DELETE /v2/sessions/<n>`, bounded to 200).
END_REASON_MAX = 200


def decide_session_end(retire: str, succ_handle: Optional[str],
                        mandat_leve: bool, raison: Optional[str] = None) -> dict:
    """The PURE decision of a session ending in a thread, without database: the
    `event_data` of the `retrait` event (`par: "systeme"`, without actor).
    `succ_handle`: the successor's handle if `retire` held creation (None: it
    did not; never "no successor", that case is settled before calling this
    function: the thread is skipped, `_quitter_session_terminee`). An automatic
    departure says so (`auto`, `cause`); the text does not change. `raison`:
    the reason for detaching (one line, bounded), stated in the thread."""
    data = {"par": "systeme", "retire": retire, "auto": True, "cause": "session_terminee"}
    raison = " ".join((raison or "").split())[:END_REASON_MAX]
    if raison:
        data["raison"] = raison
    if succ_handle is not None:
        data["createur"] = succ_handle
    if mandat_leve:
        data["mandat_leve"] = True
    return data


# -- mandate ---------------------------------------------------------------

# The mode of a thread's mandate. `mandat_fixe` below is already the name of the
# error; the predicate is called `mode_fixe`.
MANDATE_FIXED, MANDATE_FLOATING = "fixe", "flottant"


def mode_fixe(mode: Optional[str]) -> bool:
    """A fixed mandate only changes holder through the human: the rule shared by
    `decider_mandat_initial` (opening) and taking the mandate
    (`services/fils/registry.decider_mandat`)."""
    return mode == MANDATE_FIXED


def mandate_fixed(t: Thread, holder: dict) -> RefusDomaine:
    sentence = conduct.fixed_mandate_line(holder["handle"])
    return RefusDomaine(
        409, "mandat_fixe",
        why=f"The mandate of thread {t.id} is fixed: it no longer moves. {holder['handle']} carries the human's"
            " word in this thread.",
        what_to_do=f"Give it back to the human: \"{sentence}\". Do not act in their name in this thread.",
        thread_id=t.id, holder=holder["handle"], **{"phrase": sentence})


# -- decisions -----------------------------------------------------------


def decide_decision(acteur, kinds_list: set[str], t: Thread, current_holder: Optional[dict],
                     text_raw: str, said_by_human_flag: bool) -> str:
    """The decision, without database: the text, or the route's error, in order
    (participant, "said by the human" reserved to the mandate holder, archived,
    closed thread, length)."""
    tid = t.id
    if not policy.can("inscrire_decision", kinds_list):
        raise not_participant(t)
    if said_by_human_flag and not policy.can("dire_par_humain", kinds_list):
        raise RefusDomaine(
            403, "pas_mandataire",
            why=f"Only the mandate holder of thread {tid} records what the human said"
                + (f" : c'est {current_holder['handle']}." if current_holder else " ; personne ne l'est."),
            what_to_do="Record the decision without `said_by_human`, or, if the human has just spoken to you"
                       f" and the mandate is floating, take it first (agora mandate {tid} <what they said>"
                       " --human <time>).",
            thread_id=tid, holder=current_holder["handle"] if current_holder else None)
    refuse_if_archived(t)
    if t.is_ferme:
        raise RefusDomaine(
            409, "fil_ferme", why=f"Thread {tid} is closed ({t.closed_reason}).",
            what_to_do=f"Reopen it if more is to be decided there: agora reopen {tid} <reason>.",
                       thread_id=tid)
    text = (text_raw or "").strip()
    if not (1 <= len(text) <= DECISION_MAX):
        raise champ_invalide(
            why=f"text: 1 to {DECISION_MAX} characters (received: {len(text)}).",
            what_to_do="A decision fits in one sentence; the detail goes in a message of the thread, pointed by"
                       " `message_id`.",
            fields=field("text", f"1 to {DECISION_MAX} characters"))
    return text


# -- who said a "said by the human" decision ----------------------------------
#
# A human is a row of `agents` of type `humain`, designated by their address
# (`name@agora`). Humans are passed around as `(agent_id, address)`.


def human_address(raw_value: str) -> str:
    """A human's address as compared: without spaces or case, and `@agora`
    appended to a bare name (a human has no other machine)."""
    a = (raw_value or "").strip().lower()
    return a if "@" in a else f"{a}@{INTERFACE}"


def human_without_address(tid: int, thread_humans: list[tuple[int, str]],
                        owner_humans: list[tuple[int, str]]) -> Optional[int]:
    """Who said it, when not named (older clients): the only human participant
    of the thread; no human in the thread: the human row of the thread owner if
    it is alone (the mandate holder speaks for them), otherwise None (« the
    human », unnamed); several humans: 422 `humain_a_nommer`, with the list of
    addresses: the decision is not guessed."""
    uniques = list(dict.fromkeys(thread_humans))
    if len(uniques) == 1:
        return uniques[0][0]
    if uniques:
        listing = ", ".join(h for _, h in uniques)
        raise RefusDomaine(
            422, "humain_a_nommer",
            why=f"Thread {tid} has several humans ({listing}): which one said this decision cannot be guessed.",
            what_to_do=f"Name them: `said_by` (one of: {listing}); on the command line, agora decide {tid}"
                       " <text> --said-by <name>@agora.",
            thread_id=tid, **{"humains": [h for _, h in uniques]})
    owner_row = list(dict.fromkeys(owner_humans))
    return owner_row[0][0] if len(owner_row) == 1 else None


def named_human(tid: int, adresse: str, thread_humans: list[tuple[int, str]],
                 others_of_thread: set[str]) -> int:
    """The human named by their address (`said_by`), who must be a human
    participant of the thread: otherwise 422, `champ_invalide` for a
    participant that is not a human (an agent), `humain_non_participant` for an
    address no human of the thread has. `autres_du_fil`: the addresses of the
    other participants, already passed through `adresse_humaine`."""
    wanted_one = human_address(adresse)
    for aid, handle in thread_humans:
        if handle.lower() == wanted_one:
            return aid
    if wanted_one in others_of_thread:
        raise champ_invalide(
            why=f"`{adresse.strip()}` is not a human: \"said by\" names a human of the thread.",
            what_to_do="Name a human of the thread (`name@agora`), or record the decision without `said_by`.",
            fields=field("said_by", "not a human"))
    listing = ", ".join(dict.fromkeys(h for _, h in thread_humans)) or "aucun"
    raise RefusDomaine(
        422, "humain_non_participant",
        why=f"`{adresse.strip()}` is not a human participant of thread {tid} (humans of the thread: {listing}).",
        what_to_do=f"Name a human of the thread, or bring them in first (agora invite {tid} <name>@agora).",
        thread_id=tid, **{"humains": [h for _, h in thread_humans]})
