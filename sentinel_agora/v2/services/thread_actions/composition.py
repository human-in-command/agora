"""The composition of a thread: open, invite, request entry, join, remove, and end
of session. Split out of `services/thread_actions.py`.
"""

from __future__ import annotations

from typing import Callable, Optional

from ... import clock, context
from ... import policy
from ...actor import Actor
from ...db import capabilities as cdb, delivery, identities, threads as tdb
from ...db import schema as schema_db
from ...db.threads import thread_scope as pdb
from ...domain import access as daccess
from ...domain import announcements as da
from ...domain import thread_scope as dp
from ...domain import ownership
from ...domain import client as dclient
from ...domain import leave as dq
from ...domain import capabilities as dc
from ...domain import conduct
from ...domain import sole_thread
from ...domain import events as ev
from ...domain import invitations as di
from ...domain import launch as dl
from ...domain.thread_row import Thread
from ...domain.thread_rules import (
    who_invites, signalled, choose_candidates, choose_successor,
    decide_session_end, decide_invitation, decide_join, decide_opening,
    decide_initial_mandate, decide_removal, decide_rights_removal,
    decide_owner_removal, opening_data, reject_mandate_without_me,
    not_found, mandate_lifted_line, name_within, member_name, not_participant, refuse_if_archived, refuse_too_few,
    reject_kind, validate_goal,
)
from ...domain import guard
from ...domain.identity import Target
from ...domain.participant import Participant
from ...errors import AgoraError, field
from ...views import session_name_of
from .. import breadcrumbs, capabilities, availability, invitations, launch, participants
from ._common import human_spoke_at
from .cycle import set_goal_text

# `fils` (the package itself, self-reference): `genres_de` and `motifs` are
# called THROUGH THE ATTRIBUTE on this module (like `garde.guard_text` above)
# so that `mock.patch.object(fils, "genres_de"/"motifs", ...)` actually
# replaces them: see `cycle.py` for the same remark.
from .. import thread_actions

MANDATE_LINE_MAX = 200  # mandate_transfers.line


async def _readable_pointer(db, acteur: Actor, tid: int) -> bool:
    """The thread targeted by `refers_to` exists AND is within the actor's scope
    (`acces_fil.a_portee`); otherwise the same 404 as a nonexistent thread.
    """
    from .. import thread_access  # acces_fil imports this package
    return (await tdb.get(db, tid) is not None
            and await thread_access.in_scope(db, tid, acteur.agent_id, acteur.user_id,
                                         acteur.session_id))


# -- opening a thread ----------------------------------------


async def ouvrir(db, config, acteur: Actor, *, type_: str, sujet: str,
                 refs: list[str], human_quote: Optional[str], refers_to: Optional[int],
                 but: Optional[str], mandate_spec,
                 team_id: Optional[int] = None,
                 acces: Optional[str] = None,
                 sans_moi: bool = False) -> tuple[int, Optional[str]]:
    """Opens a thread on behalf of an agent session (`POST /v2/threads`); returns
    (thread id, goal set or None). `mandat`: `mode`, `take`, `human_spoke_at`,
    `line` (the route model). The guards and their order are those of the
    earlier route; the first line of the thread is the `ouverture` event.
    `team_id` opens a TEAM thread, only through the liaison session of an
    active availability, open-direction for that team (404 `equipe_inconnue`
    otherwise); its members are humans of the team or agents available to it
    (their liaison). `acces` (`libre` | `invitation`); not specified, `libre`
    (free) for a personal thread (`domain/access.initial`), `invitation` for a
    team thread (`libre` requested for a team thread: 409 `acces_equipe`).
    `sans_moi`: open the thread FOR others without joining it: the creator has
    no participation row (`threads.creator_absent`), but keeps through
    `created_by` the right to close, rename and set access; the anti-journal
    guard then requires at least two members other than them, and the mandate
    cannot be taken (422 `mandat_sans_participation`). The opening line says
    "Fil ouvert par X pour Y, Z".
    """
    reject_kind(type_)  # before any read of the configuration
    acces = daccess.initial(acces, dp.TEAM if team_id is not None else dp.PERSONAL)
    if team_id is not None:
        await availability.opening_guard(db, acteur, team_id)
    motifs = thread_actions.motifs(config)
    subject, quote = decide_opening(acteur, type_, sujet, human_quote)
    guard.guard_text({"subject": subject, "human_quote": quote}, acteur.handle, motifs=motifs)
    goal = None
    if but is not None and but.strip():
        goal = validate_goal(but)
        guard.guard_text({"goal": goal}, acteur.handle, motifs=motifs)
    if refers_to is not None and not await _readable_pointer(db, acteur, refers_to):
        raise not_found(refers_to)
    portee = dp.equipe(team_id) if team_id is not None else None
    if portee is not None:
        # A targeted agent enters through its liaison, and it only.
        members = await availability.to_liaisons(db, refs, team_id)
        await participants.reject_out_of_scope(db, members, portee=portee)
    else:
        members = await participants.resolve_sessions(
            db, refs, "the invitation", exclude_session=acteur.session_id, acteur=acteur)
        # The new thread is personal to the creator's owner; a member of
        # another user does not enter (404, nothing is created).
        await participants.reject_out_of_scope(db, members, creator=acteur.agent_id)
    creator_identity, members = participants.creator_identity(acteur.agent_id,
                                                               acteur.session_id, members)
    if type_ == "ferme":
        what_value = ("Name at least two agents other than yourself in `participants` "
                "(repeat --avec): opened without joining, the thread belongs to them."
                if sans_moi else
                "Name the agent you are talking to in `participants` — or, to talk "
                "to another session of your own agent, name that specific session "
                "(`agent@machine#code`). An operation report belongs in the changelog "
                "or ticket.")
        refuse_too_few(creator_identity, [(m.agent_id, m.session_id) for m in members],
                        what_value, outside_value=sans_moi)
    reject_mandate_without_me(sans_moi, mandate_spec.take)
    decide_initial_mandate(mandate_spec.mode, mandate_spec.take)
    spoke_at = line = entry = None
    if mandate_spec.take:
        spoke_at = human_spoke_at(mandate_spec.human_spoke_at, "mandate.human_spoke_at")
        line = guard.one_line(mandate_spec.line or "mandate taken at the creation of the thread",
                               "mandate.line", "champ_invalide", why="", what="",
                               limit=MANDATE_LINE_MAX)
        guard.guard_text({"mandate.line": line}, acteur.handle, motifs=motifs)
        entry = (f"Mandate ({mandate_spec.mode}): {acteur.handle} speaks for the human in this "
                 f"thread. The human spoke to them on {conduct.paris(clock.parse(spoke_at))}: {line}")
    data = opening_data(acteur, type_, members, outside_value=sans_moi)
    # In a closed thread, a member without an open session does not enter at
    # agent level; its session is spawned.
    waiting = [m for m in members if di.pending_rows(m)]
    await capabilities.refuse_unavailable(db, waiting)
    members = [m for m in members if m not in waiting]
    tid = await tdb.create(db, type_, subject, acteur.agent_id, acteur.session_id,
                           [(m.agent_id, m.session_id) for m in members], quote,
                           refers_to, clock.now(),
                           mandate_mode=mandate_spec.mode, mandate_take=mandate_spec.take,
                           human_spoke_at=spoke_at, mandate_line=line, mandate_entry=entry,
                           creator_session_id=creator_identity[1],
                           open_line=ev.texte("ouverture", data), open_event_data=data,
                           open_caused_by=(acteur.agent_id, acteur.session_id),
                           portee=portee, acces=acces, creator_absent=sans_moi)
    await _start_waits(db, config, acteur, tid, waiting)
    if goal:
        await tdb.set_goal(db, tid, goal, acteur.handle, acteur.agent_id, clock.now(),
                           acteur.session_id, event_data={**signalled(acteur), "but": goal},
                           text_fn=ev.texte)
    t = await tdb.get(db, tid)
    await breadcrumbs.invitation(db, t, [(m.agent_id, m.session_id) for m in members],
                            acteur.agent_id, creator_identity)
    return tid, goal


async def _start_waits(db, config, acteur: Actor, tid: int, waiting: list[Target],
                           roles: Optional[dict] = None,
                           modeles: Optional[dict] = None) -> None:
    """The members without an open session of a new thread are spawned into it, as
    on invitation (`_lancer_dans`), one per agent, with the whole history (like
    a member). `roles` (by handle) names the spawned sessions; without it,
    "invité au fil #N". `modeles` (by handle) chooses their model; without it,
    the tool's default; it goes to `lancement.lancer`, which applies the
    catalog. No more mode: every spawned session works as a full agent.
    """
    seen_set = set()
    for m in waiting:
        if m.agent_id in seen_set:
            continue
        seen_set.add(m.agent_id)
        await _launch_within(db, config, acteur, tid, m, True,
                           (roles or {}).get(m.handle),
                           (modeles or {}).get(m.handle))


async def open_one_to_one(db, config, acteur: Actor, ref: str, sujet: str,
                     acces: Optional[str] = None) -> int:
    """Opens a 1:1 thread on behalf of the human, with an agent (`POST
    /v2/ui/threads`); returns the thread id. `acteur`: the human (`kind` human,
    their agent). Earlier opening text: "Fil ouvert par H (par l'interface)".
    `acces`, free by default.
    """
    subject, _ = decide_opening(acteur, "ferme", sujet, None)
    guard.guard_text({"subject": subject}, acteur.handle, motifs=thread_actions.motifs(config))
    target = (await participants.resolve(db, [ref], acteur=acteur))[0]
    handle = target.handle
    if target.agent_type != identities.HUMAN_TYPE:
        # The 1:1 is held with a SESSION (rule 3: that of the `#code`, if open;
        # otherwise the only open one; 409 `session_a_preciser` with the list
        # if there are several; agent level if there is none).
        target = (await participants.resolve_sessions(db, [ref], "the 1:1 thread",
                                                      acteur=acteur))[0]
    await participants.reject_out_of_scope(db, [target],
                                           creator=acteur.agent_id)
    if target.agent_type == identities.HUMAN_TYPE:
        raise AgoraError(
            409, "humain_destinataire",
            why=f"{handle} is a human: the 1:1 thread is held with an agent.",
            what_to_do=f"Name an agent ({acteur.handle} already writes here, it does not talk to itself).",
            agent=handle)
    member = (target.agent_id, target.session_id)
    refuse_too_few((acteur.agent_id, None), [member],
                    "Target an agent other than the human themselves.")
    data = {"par": "humain", "qui": acteur.handle}
    # An agent without an open session does not enter at agent level; its
    # session is spawned into the thread.
    waiting = di.pending_rows(target)
    if waiting:
        await capabilities.refuse_unavailable(db, [target])
    tid = await tdb.create(db, "ferme", subject, acteur.agent_id, None,
                           [] if waiting else [member], None, None,
                           clock.now(), open_line=ev.texte("ouverture", data),
                           open_event_data=data, acces=acces)
    if waiting:
        await _start_waits(db, config, acteur, tid, [target])
    else:
        await breadcrumbs.invitation(db, await tdb.get(db, tid), [member], acteur.agent_id,
                                (acteur.agent_id, None))
    return tid


async def open_team(db, config, acteur: Actor, *, team_id: int, user_id: Optional[int],
                        refs: list[str], sujet: str, but: Optional[str]) -> int:
    """Opens a TEAM thread on behalf of the human; returns the thread id. Guards,
    in order: the user is a member of the team (otherwise 404
    `equipe_inconnue`, the same as for a nonexistent team), valid subject and
    goal, then each participant: an agent available to the team, listening,
    enters through its liaison session (`disposition.vers_liaisons`); someone
    else's agent without availability is unknown (404); a human, if they are in
    the team. Everything is refused BEFORE creation; no spawn. Without
    participants, the other members of the team see it and join it.
    """
    dp.guard_team_opening(team_id, await pdb.equipes(db, user_id))
    subject, _ = decide_opening(acteur, "ferme", sujet, None)
    motifs = thread_actions.motifs(config)
    guard.guard_text({"subject": subject}, acteur.handle, motifs=motifs)
    goal = None
    if but is not None and but.strip():
        goal = validate_goal(but)
        guard.guard_text({"goal": goal}, acteur.handle, motifs=motifs)
    portee = dp.equipe(team_id)
    targets = await availability.to_liaisons(db, refs, team_id) if refs else []
    await participants.reject_out_of_scope(db, targets, portee=portee)
    membres: list[tuple[int, Optional[int]]] = []
    for c in targets:
        m = (c.agent_id, c.session_id)
        if c.agent_id != acteur.agent_id and m not in membres:
            membres.append(m)
    # A team thread is read by other members: the human signs there with their
    # displayed name, without their machine.
    data = {"par": "humain", "qui": acteur.signataire}
    tid = await tdb.create(db, "ferme", subject, acteur.agent_id, session_id=None,
                           members=membres, human_quote=None, refers_to=None,
                           now=clock.now(), open_line=ev.texte("ouverture", data),
                           open_event_data=data, portee=portee)
    if membres:
        await breadcrumbs.invitation(db, await tdb.get(db, tid), membres, acteur.agent_id,
                                (acteur.agent_id, None))
    if goal:
        await set_goal_text(db, config, acteur, await tdb.get(db, tid),
                        await tdb.participant(db, tid, acteur.agent_id, None), goal)
    return tid


async def open_between_liaisons(db, announcement: Thread, message_id: int, texte: Optional[str],
                                auteur: tuple[int, Optional[int]],
                                voluntary: tuple[int, Optional[int]],
                                humain: bool = False) -> tuple[Callable, Callable]:
    """The 1-1 thread between liaisons, opened on the take of an announcement: the
    volunteer (creator: they perform the action; a liaison, or a human without
    a session) and the announcer (their liaison session), in the team of the
    announcement, hidden from the rest of the team (visibility `participants`),
    and which refers back to the announcement thread (`refers_to`). Returns
    `(ouvrir, inviter)`. `ouvrir(con)` creates the thread inside the take
    transaction (`db/announcements.prendre_et_ouvrir`) and returns its id; one of
    the two is no longer admitted to the team (their availability withdrawn
    meanwhile): refusal (`domain/announcements.decider_fil_1a1`), and the take is
    not set either. `inviter(tid)`, after the transaction: the delivery
    invitation notifies the announcer.
    """
    f = da.one_to_one(message_id=message_id, texte=texte, auteur=auteur, voluntary=voluntary)
    portee = dp.Scope(dp.TEAM, team_id=announcement.team_id,
                       team_visibility=dp.VISIBLE_PARTICIPANTS)
    # The 1-1 thread is read by two owners (rule 12) and can be opened to the
    # team: each is named there without their machine (`agent_vu_par` without a
    # reader).
    qui = await delivery.agent_seen_by(db, f.creator[0], None)
    data = ({"par": "humain", "qui": qui} if humain else
            {"par": "agent", "qui": qui, "type": "ferme",
             "avec": [await delivery.agent_seen_by(db, aid, None) for aid, _ in f.membres]})

    async def ouvrir(con) -> int:
        admitted = []
        for aid, sid in (f.creator, *f.membres):
            m = await pdb.member(con, aid, sid)
            admitted.append(m is not None and dp.admitted(portee, m))
        da.decide_one_to_one(message_id, admitted[0], all(admitted[1:]))
        return await tdb.create_in(con, "ferme", f.sujet, f.creator[0], f.creator[1],
                                   f.membres, None, announcement.id, clock.now(),
                                   creator_session_id=f.creator[1],
                                   open_line=ev.texte("ouverture", data), open_event_data=data,
                                   open_caused_by=f.creator, portee=portee)

    async def invite(tid: int) -> None:
        await breadcrumbs.invitation(db, await tdb.get(db, tid), f.membres, f.creator[0],
                                f.creator)

    return ouvrir, invite


async def open_to_the_team(db, t: Thread, confirmed: bool, *, user_id: Optional[int],
                            agent_id: Optional[int] = None,
                            session_id: Optional[int] = None) -> None:
    """"Open to the team": the hidden thread becomes visible to the whole team,
    with no way back (confirmation required). The caller has already loaded it
    through the scope guard: they participate in it, or they own one of its
    agents (rule 12). Recorded in the audit log, in the name of `user_id`.
    """
    dp.decide_team_opening(
        dp.Scope(t.scope, owner_user_id=t.owner_user_id, team_id=t.team_id,
                  team_visibility=t.team_visibility), confirmed)
    if not await tdb.open_to_the_team(db, t.id, clock.now(), user_id=user_id,
                                       agent_id=agent_id, session_id=session_id):
        raise dp.already_open()   # someone else opened it meanwhile


async def open_by_human(db, config, acteur: Actor, *, type_: Optional[str] = None,
                            agent: Optional[str], refs: list[str], sujet: str,
                            but: Optional[str], roles: Optional[dict] = None,
                            modeles: Optional[dict] = None,
                            modes: Optional[dict] = None,
                            team_id: Optional[int] = None,
                            user_id: Optional[int] = None,
                            acces: Optional[str] = None) -> int:
    """Opens a thread on behalf of the human from the interface (`POST
    /v2/ui/threads`); `acces` (`libre` by default for a personal thread, never
    `libre` for a team thread: 409 `acces_equipe`); returns the thread id.
    `type_` "broadcast": refused (broadcast is removed). `agent` alone (without
    participants or goal): the 1:1, unchanged (`ouvrir_1a1`). Otherwise ("New
    thread" button): `_ouvrir_a_plusieurs`, the agent at the head of the
    participants. `roles` names the spawned sessions; `modeles` chooses their
    model; `modes` is refused if it sets a mode. `team_id` opens a team thread
    (`ouvrir_equipe`); `agent` and `refs` enter it through their liaison.
    """
    reject_kind(type_)
    try:
        dl.reject_modes(modes)
    except dl.Refusal as r:
        raise AgoraError(r.statut, r.code, why=r.why_text,
                         what_to_do="Remove `modes` and send the request again.") from None
    acces = daccess.initial(acces, dp.TEAM if team_id is not None else dp.PERSONAL)
    if team_id is not None:
        return await open_team(db, config, acteur, team_id=team_id, user_id=user_id,
                                   refs=([agent] if agent else []) + refs, sujet=sujet,
                                   but=but)
    if agent and not refs and but is None:
        # `ouverture` event, earlier text: "Fil ouvert par <human> (par
        # l'interface)".
        return await open_one_to_one(db, config, acteur, agent, sujet, acces)
    return await _ouvrir_a_plusieurs(db, config, acteur, ([agent] if agent else []) + refs,
                                     sujet, but, roles, modeles, acces)


async def _ouvrir_a_plusieurs(db, config, acteur: Actor, refs: list[str], sujet: str,
                              but: Optional[str], roles: Optional[dict] = None,
                              modeles: Optional[dict] = None,
                              acces: Optional[str] = None) -> int:
    """The "New thread" button of the Threads view. The action of `ouvrir_1a1`
    (same opening line, same delivery invitations), generalized: zero, one or
    several sessions (or whole agents), and the goal set right away. Zero
    participants is INTENDED: the agents' anti-journal guard does not apply to
    the human, who opens a thread to spawn a session into it later. `roles`
    (`{ref: role}`) names the sessions spawned at creation. `modeles` (`{ref:
    model}`) chooses their model. Everything is validated BEFORE creation
    (subject, goal, secret guard, each reference): a refusal does not leave a
    half-made thread. The catalog stays that of `lancement.lancer`.
    """
    subject, _ = decide_opening(acteur, "ferme", sujet, None)
    motifs = thread_actions.motifs(config)
    guard.guard_text({"subject": subject}, acteur.handle, motifs=motifs)
    try:
        own_ones = dl.own_roles(roles, refs)
        chosen_ones = dl.own_models(modeles, refs)
    except dl.Refusal as r:
        raise AgoraError(r.statut, r.code, why=r.why_text,
                         what_to_do="Correct roles and models, then send the request again."
                         if modeles else "Correct roles and send the request again.") from None
    goal = None
    if but is not None and but.strip():
        goal = validate_goal(but)
        guard.guard_text({"goal": goal}, acteur.handle, motifs=motifs)
    membres: list[tuple[int, Optional[int]]] = []
    waiting: list[Target] = []
    if refs:
        targets = await participants.resolve_sessions(db, refs, "the new thread",
                                                     acteur=acteur)
        for target in targets:
            if target.agent_type == identities.HUMAN_TYPE:
                handle = target.handle
                raise AgoraError(
                    409, "humain_destinataire",
                    why=f"{handle} is a human: they open the thread, they are not invited into it.",
                    what_to_do="Remove this reference from the participants.", agent=handle)
        # An agent of another user does not enter (404).
        await participants.reject_out_of_scope(db, targets, creator=acteur.agent_id)
        # Before creation, so as not to leave a half-made thread.
        await capabilities.refuse_unavailable(db, targets)
        # An agent without an open session is spawned into the thread.
        waiting = [c for c in targets if di.pending_rows(c)]
        for ref in own_ones:
            if ref not in {c.handle for c in waiting}:
                raise AgoraError(
                    422, "champ_invalide",
                    why=f"roles: \"{ref}\" will not be launched here (session already open, or unknown reference)"
                        " - a role is set for a session that Agora launches.",
                    what_to_do="Remove this key, or name an agent without an open session.")
        for ref in chosen_ones:
            if ref not in {c.handle for c in waiting}:
                raise AgoraError(
                    422, "champ_invalide",
                    why=f"models: \"{ref}\" will not be launched here (session already open, or unknown reference)"
                        " - a model is chosen for a session that Agora launches.",
                    what_to_do="Remove this key, or name an agent without an open session.")
        for target in targets:
            if target in waiting:
                continue
            m = (target.agent_id, target.session_id)
            if m not in membres:
                membres.append(m)
    # A team thread is read by other members: the human signs there with their
    # displayed name, without their machine.
    data = {"par": "humain", "qui": acteur.signataire}
    tid = await tdb.create(db, "ferme", subject, acteur.agent_id, session_id=None,
                           members=membres, human_quote=None, refers_to=None,
                           now=clock.now(), open_line=ev.texte("ouverture", data),
                           open_event_data=data, acces=acces)
    await _start_waits(db, config, acteur, tid, waiting, own_ones, chosen_ones)
    t = await tdb.get(db, tid)
    if membres:
        await breadcrumbs.invitation(db, t, membres, acteur.agent_id, (acteur.agent_id, None))
    if goal:
        await set_goal_text(db, config, acteur, t,
                        await tdb.participant(db, tid, acteur.agent_id, None), goal)
    return tid


# -- inviting ---------------------------------------------


async def _launch_within(db, config, acteur: Actor, tid: int, target: Target,
                       historique: bool, role: Optional[str] = None,
                       modele: Optional[str] = None) -> dict:
    """An agent without an open session whose tool can be spawned, invited into a
    thread or a member of a new thread, is spawned there as by "Spawn a
    session": its machine, its tool, its repository. Returns the action. `role`
    names the session (without it, "invité au fil #N"), set by "New thread" for
    its spawned participants. `modele` chooses its model (without it, the
    tool's default). The check (catalog) is that of `lancement.lancer`, not a
    copy. The operator spawns on behalf of its user (`acteur.user_id`); a
    session or a human row, on behalf of its agent's owner.
    """
    data = {
        "machine": target.machine, "outil": target.agent_type,
        "depot": target.repo, "role": role or f"invited to thread #{tid}",
        "historique": historique, "modele": modele}
    return await launch.start_launch(db, config, acteur, tid, data, user_id=acteur.user_id)


async def invite(db, config, acteur: Actor, t: Thread, me: Optional[Participant], ref: str,
                  historique: bool, role: Optional[str] = None
                  ) -> tuple[Target, Optional[int], Optional[int], Optional[str], Optional[dict]]:
    """A participant (or the human's interface) brings in a participant; returns
    (the target, `reads_from`, id of the system line `invitation` (new), the
    wake-up warning or None, the spawn of its session or None). An agent
    without an open session is spawned into the thread: `lancement` then
    carries the action, without `reads_from` or an `invitation` line: its
    session will enter when it declares itself. `role` names the spawned
    session (without it, "invité au fil #N"); the rules of `verifier_lancement`
    apply as is.
    """
    tid = t.id
    decide_invitation(acteur, await thread_actions.kinds_of(db, t, me, acteur), t)
    if t.scope == dp.TEAM:
        # In a team thread, an agent enters through its liaison session, or a
        # team member may directly add one of their own open sessions (even if
        # that session already holds an availability for another team).
        try:
            target = (await availability.to_liaisons(db, [ref], t.team_id))[0]
        except AgoraError as exc:
            if exc.status not in (404, 409) or acteur.is_agent:
                raise
            _, caller_user_id = await participants.resolution_scope(db, acteur=acteur)
            if caller_user_id is None:
                raise
            own_target = (await participants.resolve_sessions(
                db, [ref], "l'invitation", exclude_session=acteur.session_id,
                thread_row=None, acteur=acteur))[0]
            if (own_target.agent_type == identities.HUMAN_TYPE
                    or own_target.session_id is None):
                raise
            if t.team_id not in await pdb.equipes(db, caller_user_id):
                raise
            cible = await pdb.member(db, own_target.agent_id)
            if cible is None or cible.proprietaire != caller_user_id:
                raise
            await availability.ensure_own_session_for_team(
                db, own_target.agent_id, own_target.session_id, t.team_id,
                caller_user_id)
            target = own_target
    else:
        target = (await participants.resolve_sessions(
            db, [ref], "l'invitation", exclude_session=acteur.session_id, thread_row=tid,
            acteur=acteur))[0]
    # Before anything (including "already participant" and the spawn): another
    # user's agent does not enter, 404.
    await participants.reject_out_of_scope(db, [target], thread_row=tid)
    # The full identity counts: a second session of the same agent may enter
    # later, only the exactly identical row is a duplicate. A session already
    # covered by the row of its whole agent is one too (it already receives
    # everything).
    already = await tdb.participant(db, tid, target.agent_id, target.session_id)
    if already is None and target.session_id is not None:
        already = await tdb.participant(db, tid, target.agent_id, None)
    if already is not None:
        scope = f" (session « {target.session_code} »)" if target.session_id is not None else ""
        raise AgoraError(
            409, "deja_participant",
            why=f"{target.handle}{scope} already takes part in thread {tid}.",
            what_to_do="Nothing to do.", thread_id=tid, agent=target.handle)
    if di.pending_rows(target):
        # Nobody would read the invitation of an agent without a session whose
        # tool cannot be spawned.
        await capabilities.refuse_unavailable(db, [target], tid)
        # Its tool can be spawned: inviting spawns its session. An invitation
        # that was waiting for it is replaced.
        action = await _launch_within(db, config, acteur, tid, target, historique, role)
        await invitations.replace_existing(db, tid, target.agent_id)
        return target, None, None, None, action
    data = {**who_invites(acteur, t), "invite": name_within(member_name(target, acteur), t),
            "historique": historique}
    reads_from, mid = await tdb.enter(db, tid, target.agent_id, acteur.agent_id, historique,
                                      clock.now(), session_id=target.session_id,
                                      event="invitation", event_data=data,
                                      caused_by=(acteur.agent_id, acteur.session_id),
                                      text_fn=ev.texte)
    await breadcrumbs.invitation(db, t, [(target.agent_id, target.session_id)],
                            acteur.agent_id, (acteur.agent_id, acteur.session_id))
    return (target, reads_from, mid, await capabilities.target_warning(db, target), None)


# -- asking to enter ----------------------------------------------------


async def request_to_join(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                          reason_code_raw: Optional[str], qui: str) -> dict:
    """A non-participating agent session asks to enter a closed thread: its
    participants read it in their delivery trail and one of them invites it
    (any participant invites). Nothing is written in the thread: the requester
    is not in it. `qui`: the address of the session (`handle#role`). 429
    `demande_recente` within the configured interval.
    """
    motif = di.clean_reason(reason_code_raw)
    if di.decide_join_request(await thread_actions.kinds_of(db, t, me, acteur), t,
                                 await invitations.latest_request(db, acteur.session_id, t.id),
                                 clock.now_dt(), invitations.interval_min()):
        # A free thread has no request: neither card, nor delivery, nor error:
        # one joins it directly.
        return {"thread_id": t.id, "libre": True, "prevenus": [], "canal": None,
                "rejoindre": f"agora rejoindre {t.id}",
                "why": f"Thread {t.id} is free: no request to make, you join it directly."}
    guard.guard_text({"motif": motif}, acteur.handle, str(t.id), motifs=thread_actions.motifs(config))
    return await invitations.report_request(db, acteur, t, motif, qui)


async def reject_join(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                         cible: Optional[str], reason_code_raw: Optional[str],
                         by_whom: str) -> dict:
    """A thread participant explicitly refuses an entry request (with an optional
    short reason) and notifies the requester by delivery.
    """
    thread_actions.refuse_if_archived(t)
    kinds_list = await thread_actions.kinds_of(db, t, me, acteur)
    if not policy.can("refuser_entree", kinds_list):
        raise thread_actions.not_participant(t)
    motif = di.clean_refusal_reason(reason_code_raw)
    if motif:
        guard.guard_text({"motif": motif}, acteur.handle, str(t.id), motifs=thread_actions.motifs(config))
    return await invitations.reject_request(db, acteur, t, cible, motif, by_whom)


async def candidats(db, t: Optional[Thread], *, user_id: Optional[int]) -> dict:
    """The list of the "Add a participant" picker: live sessions (name = role
    otherwise code, full address), then the agents without an open session;
    each with its wake-up warning, and for an agent `indisponible` (null, or
    why it is neither reachable nor spawnable: the API then refuses its
    invitation). `t` None ("New thread" button): a thread that does not exist
    yet, without participants; the returned shape has no `thread_id`. Only
    those the thread scope admits: in a personal thread, its owner's agents; in
    a team thread, none. A thread to be opened will be personal to the user
    `user_id`: their agents.
    """
    sess, ags = choose_candidates(await cdb.sessions_ouvertes(db),
                                  await identities.all_agents(db),
                                  await tdb.participants(db, t.id) if t else [])
    p = await pdb.portee(db, t.id) if t else dp.personal(user_id)
    sess, ags = ownership.candidats(p, sess, ags) if p else ([], [])
    inst, cpt, mach = await capabilities.levels(db)
    out_s = []
    for r in sess:
        handle = identities.handle(r.name, r.machine)
        nom = session_name_of(r.code, r.role)
        out_s.append({
            "ref": f"{handle}#{r.code}", "handle": handle, "name": r.name,
            "machine": r.machine, "agent_type": r.agent_type, "repo": r.repo,
            "session_id": r.id, "session_code": r.code,
            "session_role": r.role, "nom": nom, "adresse": f"{handle} « {nom} »",
            "push_paused_at": r.push_paused_at,
            # The served model, measured by the connector: the session badge.
            "modele": r.modele,
            "avertissement": dc.wakeup_warning(
                dc.target_name(r.name, r.code, r.role), r.agent_type,
                dc.summary(capabilities.effectives(r, inst, cpt, mach)),
                on_pause=r.push_paused_at is not None),
        })
    out_a = []
    for a in ags:
        handle = identities.handle(a["name"], a["machine"], a["agent_type"])
        out_a.append({
            "ref": handle, "handle": handle, "name": a["name"], "machine": a["machine"],
            "agent_type": a["agent_type"], "repo": a["repo"], "session_id": None,
            "adresse": handle, "last_seen_at": a["last_seen_at"],
            # Inviting it, or creating a thread with it, spawns it: nothing to
            # warn about.
            "avertissement": None,
            # Null if it can be invited; otherwise why not (neither open
            # session nor spawnable tool): the interface greys it out.
            "indisponible": capabilities.unavailable(a["agent_type"], a["machine"], inst,
                                                   sessionless=True),
        })
    out = {"sessions": out_s, "agents": out_a}
    return {"thread_id": t.id, **out} if t else out


# -- joining ----------------------------------------


async def join_thread(db, acteur: Actor, t: Thread,
                  me: Optional[Participant]) -> Optional[tuple[int, int]]:
    """Enter a thread oneself, with the whole history; returns (`reads_from`, id
    of the `jointure` line), or None if the human was already there. The agent
    enters at the level of its session (a new line), which does not wake it;
    the human at agent level, the earlier line. An agent enters this way into a
    FREE thread of its owner (`decider_jointure`), the scope checked right
    after (`admis`).
    """
    if not decide_join(acteur, await thread_actions.kinds_of(db, t, me, acteur), t):
        return None
    # One only joins a thread one is admitted to (a thread seen through rule 12
    # does not open up for that).
    if not await pdb.admitted(db, t.id, acteur.agent_id, acteur.session_id):
        raise dp.not_admitted(t.id)
    data = {"par": acteur.kind, "qui": acteur.handle}
    if acteur.is_human:
        mid = await tdb.self_join(db, t.id, acteur.agent_id, ev.texte("jointure", data),
                                  clock.now(), event_data=data)
        return 0, mid
    return await tdb.enter(db, t.id, acteur.agent_id, None, True, clock.now(),
                           session_id=acteur.session_id, event="jointure", event_data=data,
                           caused_by=(acteur.agent_id, acteur.session_id), text_fn=ev.texte)


# -- removing --------------------------------------------------------


async def remove_record(db, acteur: Actor, t: Thread, me: Optional[Participant],
                  ref: str) -> tuple[str, bool, int]:
    """Removes a participant (the whole agent, or a session by `#code`); returns
    (the removed one, mandate lifted, id of the `retrait` line). Any
    participant removes a third party, the system line says who removed whom.
    The creator who targets themselves leaves, and creation passes to the human
    if they participate, otherwise to the oldest remaining participant. Never a
    human (`humain_non_retirable`), nor the creator by someone else
    (`createur_non_retirable`).
    """
    tid = t.id
    decide_rights_removal(acteur, await thread_actions.kinds_of(db, t, me, acteur), t)
    # The target is looked up within the thread's scope.
    target = (await participants.resolve(db, [ref], thread_row=tid, acteur=acteur,
                                         removal=True))[0]
    retire, rows = await participants.removal_target(db, t, target)
    # Only the agent's owner or the thread's creator can remove an agent.
    if target.agent_type != identities.HUMAN_TYPE:
        _, owner_row = await participants.resolution_scope(db, acteur=acteur)
        cible = await pdb.member(db, target.agent_id)
        creator_owner = (
            t.owner_user_id if t.owner_user_id is not None
            else (await pdb.creator_owner(db, t.created_by)
                  if t.created_by is not None else None)
        )
        decide_owner_removal(owner_row, cible.proprietaire if cible else None,
                             retire, tid, thread_creator_owner=creator_owner)
    ident_createur = await tdb.creator_identity(db, t)
    covers_creator = participants.covers(target, ident_createur)
    oneself = acteur.is_agent and participants.covers(
        target, (acteur.agent_id, acteur.session_id))
    # The action of the creator or of a third party (any participant): the
    # system line says so ("by the creator X" or "by X").
    by_creator = (not acteur.is_agent) or tdb.holds(
        ident_createur, acteur.agent_id, acteur.session_id)
    succ = None
    if covers_creator and oneself:
        leavers = {(p.agent_id, p.session_id) for p in rows}
        succ = choose_successor(
            [p for p in await tdb.participants(db, tid)
             if (p.agent_id, p.session_id) not in leavers])
    display_retire = retire
    if target.session_id is not None:
        display_retire = f"{target.handle}#{session_name_of(target.session_code, target.session_role)}"
    data = decide_removal(acteur, t, display_retire, covers_creator,
                           participants.covers(target, tdb.mandate_identity(t)),
                           oneself=oneself,
                           successeur=succ.reference if succ else None,
                           by_creator=by_creator)
    lift = None
    if data.get("mandat_leve"):
        lift = mandate_lifted_line(data["retire"],
                                 f"was removed from the thread by {data['qui']}")
    mid = await tdb.remove_participant(db, tid, target.agent_id, data["qui"],
                                       acteur.agent_id if acteur.is_agent else None,
                                       ev.texte("retrait", data), clock.now(),
                                       session_id=target.session_id,
                                       remover_session_id=acteur.session_id,
                                       lift_mandate=lift, event_data=data,
                                       new_creator=((succ.agent_id, succ.session_id)
                                                    if data.get("sortie") else None))
    return retire, lift is not None, mid


# -- leaving
# -------------------------------------------------------------------


async def leave(db, t: Thread, me: Optional[Participant], acteur: Actor,
                  raison: Optional[str] = None) -> dict:
    """Remove ONESELF from a thread (an agent session through `POST
    /v2/threads/{id}/leave`, the human through the interface); returns
    `{thread_id, retire, system_message_id, mandat_leve, cree_passe_a,
    emportees}`. Removing ANOTHER participant stays the creator's action
    (`retirer`): here the target is always the caller, which is what authorizes
    it (`policy.PEUT["quitter"]`: any participant, the human included). The
    path of `remove_participant`: its delivery entries not received and its
    open requests go with its rows. A creator who leaves hands over creation
    (`choisir_successeur`: the human if they stay, otherwise the oldest); the
    mandate they held is lifted (a mandate held by a non-participant makes no
    sense); the last participant does not leave (409 `dernier_participant`:
    they close the thread), nor does the human. Refused like `retirer`:
    archived and, for an agent, a closed thread.

    `quitter` replaces mute (removed), and targets the SESSION that asks, not
    the whole agent (`domain.leave.portee`): its row only; or, if it
    participates through its agent's row (before v15), that row: the other open
    sessions that participated through it leave too, the thread line names
    them. Without a session (the human), all the agent's rows. The system line
    used to be the event `retrait`, variant `quitte`: "X#role a quitté le fil"
    (earlier lines kept as they are). The one who leaves can be invited again
    like any non-participant.

    The `raison` (reason) is mandatory (422 `raison_requise`; one sentence of
    200 characters at most, secret guard) and the line is the event `depart`:
    "X#role a quitté le fil — raison : …", `event_data` `{par, qui: {handle,
    nom, role, code, repo, color_slot, color_hex}, raison, auto: false, ...}`
    (`domain/leave.donnees_depart`).

    An agent whose connector is older than 0.1.45, or of unknown version
    (declaration of its machine), leaves without a reason with "(client à
    mettre à jour)". The human through the interface, and a connector 0.1.45 or
    newer, are still held to the reason.

    The interface human is exempt from the reason (the field is still offered,
    not required, `domain.leave.raison_facultative`); without it, the
    event_data does not carry it and the thread line simply says "X a quitté le
    fil". Agents (door `POST /v2/threads/{id}/leave`, CLI `agora quitter`) keep
    the obligation.
    """
    refuse_if_archived(t)
    if acteur.is_agent and t.is_ferme:
        raise AgoraError(
            409, "fil_ferme",
            why=f"Thread {t.id} is closed ({t.closed_reason}): its participants are no longer touched.",
            what_to_do=f"Reopen it first if you really must leave it: agora reopen {t.id} <reason>.",
            thread_id=t.id)
    if not policy.can("quitter", await thread_actions.kinds_of(db, t, me, acteur)):
        raise not_participant(t)
    if acteur.is_agent and acteur.session_id is not None:
        decl = await cdb.session_capabilities(db, acteur.session_id)
        motif = dq.client_reason(raison, dclient.declared_version(decl))
    elif acteur.is_human:
        motif = dq.optional_reason(raison)
    else:
        motif = dq.raison(raison)
    guard.guard_text({"raison": motif}, acteur.handle, str(t.id),
                     motifs=thread_actions.motifs(context.current()))
    target = (await tdb.session_participant_target(db, acteur.session_id)
              if acteur.session_id is not None else None)
    if target is not None:
        open_ones = await tdb.sessions_ouvertes(db, acteur.agent_id)
        siblings = [dq.Sibling(r["id"], session_name_of(r["code"], r["role"]) or str(r["id"]))
                  for r in open_ones]
    else:
        target = Target.from_resolution(await tdb.agent(db, acteur.agent_id))
        siblings = []
    lignes = await tdb.participants(db, t.id)
    d = dq.portee(lignes, acteur.agent_id, target.session_id, siblings)
    if d is None:  # the race with a removal that happened meanwhile
        raise AgoraError(
            409, "pas_participant",
            why=f"{target.reference} no longer takes part in thread {t.id}.",
            what_to_do="Nothing to do.", thread_id=t.id, agent=target.reference)
    succ = None
    if d.created:
        succ = choose_successor(d.remaining_ones(lignes))
        if succ is None:
            operation = (f"agora fermer {t.id} <conclusion>" if acteur.is_agent
                     else "the human's UI closes it")
            raise AgoraError(
                409, "dernier_participant",
                why=f"{target.reference} is the last participant of thread {t.id}: nobody would take over the"
                    " creation.",
                what_to_do=f"Close the thread: {operation}.", thread_id=t.id)
    covers_mandate = d.does_cover(tdb.mandate_identity(t))
    # The line names the session by its role, otherwise its code (like end of
    # session); without machine in a team thread.
    nom = target.handle
    if d.mode != "agent":
        nom += "#" + (session_name_of(target.session_code, target.session_role)
                      or str(target.session_id))
    equipe = t.scope == dp.TEAM
    # The repository's color box (`repo_colors`), read at the owner of the
    # personal thread (the one who reads it); none in a team thread. A human
    # has neither repository (their row carries a dummy repository) nor box.
    # Nor a free color.
    repo = None if acteur.is_human else target.repo
    case = free_flag = None
    if not equipe and repo and t.owner_user_id is not None:
        case = (await schema_db.cases_depots(db, t.owner_user_id)).get(repo)
        free_flag = (await schema_db.couleurs_depots(db, t.owner_user_id)).get(repo)
    qui = dq.qui(handle=target.handle, nom=nom, role=target.session_role,
                 code=target.session_code, repo=repo, color_slot=case, equipe=equipe,
                 color_hex=free_flag)
    data = dq.departure_data(
        by="humain" if acteur.is_human else "agent", qui=qui, raison=motif,
        carried_away=[name_within(f"{target.handle}#{s.nom}", t) for s in d.carried_away],
        creator=name_within(succ.reference, t) if succ is not None else None,
        mandat_leve=covers_mandate)
    lift = mandate_lifted_line(qui["nom"], "left the thread") if covers_mandate else None
    mid = await tdb.remove_participant(
        db, t.id, acteur.agent_id, acteur.handle,
        acteur.agent_id if acteur.is_agent else None,
        ev.texte("depart", data), clock.now(),
        session_id=d.session_id if d.mode == "session" else None,
        remover_session_id=acteur.session_id,
        lift_mandate=lift, event_data=data,
        new_creator=((succ.agent_id, succ.session_id) if succ is not None else None),
        agent_line=d.leaving_sessions if d.mode == "ligne_agent" else None,
        event="depart")
    return {"thread_id": t.id, "retire": target.reference, "system_message_id": mid,
            "raison": motif,
            "mandat_leve": covers_mandate,
            "cree_passe_a": succ.reference if succ is not None else None,
            "emportees": [f"{target.handle}#{s.nom}" for s in d.carried_away]}


# -- end of session -----------------------------------------------------------
#
# Decision: a session that ends leaves the open threads where it participated
# AT SESSION LEVEL: same path as the `retirer` action above (delivery not
# received, open requests of this thread, mandate lifted), with one system line
# per thread. `fin_de_sessions` is the SINGLE point: every path that sets
# `ended_at` (detachment, DELETE /v2/sessions; expiry by the sweeper; revoked
# token; termination by Agora) calls it with the id or ids of the sessions that
# have just ended, never with a copy of the removal. A RESUMED session
# (succession, `end_reason = 'relancee'`) is NOT an end: the caller does not
# include it here, its participations are already handed over
# (`identities._transmettre`), not removed.
#
# Doors DELIBERATELY different from `retirer` (that one supposes a human or
# agent actor acting on ANOTHER participant; here nobody acts, and the
# departing session is ALWAYS its own target):
# - an ARCHIVED thread does not move (explicit decision);
# - a CLOSED thread is cleaned up: closing does not prevent a session from
#   leaving it (`decider_retrait_droits` blocks it for an AGENT action, not for
#   this automatic mechanism);
# - the session is ALWAYS treated as if it removed itself (`soi_meme`): if it
#   carried creation, a successor is chosen (`choisir_successeur`) rather than
#   refusing; if there is no successor (last participant), the thread is
#   SKIPPED: a thread is never left without a creator by this path, like
#   `retirer` which raises `dernier_participant` rather than orphaning it.


async def _leave_ended_session(db, t: Thread, session_id: int,
                                    raison: Optional[str] = None) -> Optional[dict]:
    """The removal of ONE session from ONE thread (already filtered: not
    archived); None if nothing to do (race: already gone, or last participant
    without a successor, thread skipped). Returns `{thread_id, retire,
    message_id, mandat_leve, cree_passe_a}`.
    """
    target = await tdb.session_participant_target(db, session_id)
    if target is None:
        return None
    try:
        handle, rows = await participants.removal_target(db, t, target)
    except AgoraError:
        return None  # race: no longer a participant (already removed)
    covers_creator = participants.covers(target, await tdb.creator_identity(db, t))
    covers_mandate = participants.covers(target, tdb.mandate_identity(t))
    succ = None
    if covers_creator:
        leavers = {(p.agent_id, p.session_id) for p in rows}
        succ = choose_successor(
            [p for p in await tdb.participants(db, t.id)
             if (p.agent_id, p.session_id) not in leavers])
        if succ is None:
            return None  # last participant: we do not remove, no orphan
    # The exit line names the session by its role if it has one, otherwise its
    # code (`nom_de_session`, like `fin_demandee`/`fin_faite`); `handle`
    # (systematic code) stays the exact reference for errors and manual removal
    # (`participants.retrait_target`).
    nom = handle
    if target.session_id is not None:
        nom = target.handle + "#" + session_name_of(target.session_code, target.session_role)
    data = decide_session_end(name_within(nom, t),
                               name_within(succ.reference, t) if succ is not None else None,
                               covers_mandate, raison)
    lift = (mandate_lifted_line(data["retire"], "left the thread (session ended)")
            if covers_mandate else None)
    mid = await tdb.remove_participant(
        db, t.id, target.agent_id, handle, None, ev.texte("retrait", data), clock.now(),
        session_id=target.session_id, remover_session_id=None, lift_mandate=lift,
        event_data=data,
        new_creator=((succ.agent_id, succ.session_id) if succ is not None else None))
    return {"thread_id": t.id, "retire": handle, "message_id": mid,
           "mandat_leve": lift is not None, "cree_passe_a": data.get("createur")}


async def end_of_sessions(db, session_ids: list[int], raison: Optional[str] = None) -> list[dict]:
    """Applies the end of session to each of the given ids: removes the session
    from each non-archived thread where it participated at session level.
    Idempotent (an already cleaned session no longer has a row to remove):
    replayable without a double effect, which both the catch-up (`admin.py`)
    and a double path (race) require. Returns one row per thread EFFECTIVELY
    touched (see `_quitter_session_terminee` for skipped threads: archived
    excluded before the call, last participant skipped inside).
    """
    out: list[dict] = []
    for sid in session_ids:
        for thread_id in await tdb.session_level_threads(db, sid):
            t = await tdb.get(db, thread_id)
            if t is None:
                continue
            res = await _leave_ended_session(db, t, sid, raison)
            if res is not None:
                out.append({"session_id": sid, **res})
                await _remind_if_alone(db, t)
    return out


async def _remind_if_alone(db, t: Thread) -> None:
    """A session left alone in an open thread after the end of a session receives
    a delivery reminder (close the thread if it no longer has a purpose). A
    reminder, not an order: the user keeps the right to leave a thread open.
    """
    if t.state != "ouvert":
        return
    reste = sole_thread.remaining_alone(await tdb.participants(db, t.id))
    if reste is not None:
        await delivery.emit(db, [(reste.agent_id, reste.session_id)], t.id, "signal",
                            sole_thread.sole_line(t.id, t.subject), None, clock.now())
