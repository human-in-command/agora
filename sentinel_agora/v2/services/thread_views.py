"""A thread's view (moved out of `routes/threads.py`).

`thread_view` was imported by the `ui`, `admin` and `threads` routes from a
route; it lives here, with the shapes it composes (decision, availability,
short participant). Read-only: no write, no freshness effect
(`services/thread_access.py` applies them beforehand). The view no longer carries
the thread steps: the `thread_steps` table is no longer read.

Neither the list nor the sheet carries the handle, machine or repository of
someone else's agent (creator, delegate, participants, adder, author of a
decision, pending invitee): the same rule as Network (`domain/partage`):
someone else's agent is read by its name. Who reads is `user_id`; without it,
nothing is one's own and everything is masked.

The card of someone else's participant also loses its measurements,
capabilities, model and spawn (`carte_vue`): "they see neither your machine nor
your plan" (glossary §4); the wake-up warning stays, without the reason given
by their machine (`resume_vu`).

"One's own" is decided per agent, not per handle: two machines named "laptop"
at two owners give the same `claude@laptop`. `mes`: the reader's agents
(`domain/partage.mes_agents`).
"""

from __future__ import annotations

from typing import Optional

from .. import clock, context
from ..db import actions as adb
from ..db import capabilities as capabilities_db
from ..db import pins as edb, identities
from ..db import messages as mdb
from ..db import gateways as passdb
from ..db import handoffs as rdb
from ..db import schema as schema_db
from ..db import threads as tdb
from ..db.threads import thread_scope as pdb
from ..domain import access as acces
from ..domain import directory as ddirectory
from ..domain import capabilities as dc_capabilities
from ..domain import thread_rules
from ..domain import launch as dl
from ..domain import metrics as dmetrics
from ..domain import sharing as dpart
from ..domain import gateway as dgateway
from ..domain import guest_presence as dpresence
from ..domain import thread_scope as dp
from ..domain import leave as dleaving
from ..domain import self_view
from ..domain import hues as dtints
from ..domain.thread_row import Thread
from ..domain.participant import Participant
from ..views import identity
from . import capabilities as capabilities_svc
from . import last_message
from . import invitations as invitations_svc
from . import launch as launch_svc
from . import guest_presence as presence_svc
from . import wakeups as wakeups_svc
from .session_conduct import tier_of


async def mes_agents(db, user_id: Optional[int]) -> set[int]:
    """The user's agents, by id: what is shown in full."""
    return dpart.mes_agents(user_id, await identities.all_agents(db))


# What the card of someone else's participant does not carry. The effort is
# added to it: its measurement and spawn also say how the session is served.
PRIVATE = ("capacites", "mesures", "modele", "lancement", "releve_de", "effort")


def card_view(c: dict, to_self: bool) -> dict:
    """The card of a participant in the sheet: someone else's (their agent is not
    the reader's) is read by its name, without machine, repository,
    measurements, capabilities, model or spawn. Pure.
    """
    if to_self:
        return c
    return {**dpart.hidden_one(c), **dict.fromkeys(PRIVATE)}


def summary_seen(cap: Optional[dict], to_self: bool) -> Optional[dict]:
    """The capabilities that underlie the wake-up warning: someone else's without
    the reasons of their machine (they may reveal their plan). Pure.
    """
    if cap is None or to_self:
        return cap
    return {"oui": cap.get("oui"), "non": dict.fromkeys(cap.get("non") or {})}


def presence_of(p: Participant) -> dict:
    """The declared availability of a participant's session (the `presence*`
    columns of `tdb.participants`), None everywhere for an agent-level
    participant or a session that has not said it.
    """
    return {"presence": p.presence, "presence_note": p.presence_note,
            "presence_at": p.presence_at}


def short_participant(p: Participant) -> dict:
    """A participant in a list of threads (list, Network view): full identity,
    declared availability and role.
    """
    return {**p.cible.vue(), **presence_of(p), "role": p.role}


def mandate_view(t: Thread, holder: Optional[dict], code: Optional[str],
                 mine_list: set) -> dict:
    # The session that holds the mandate (`session_id` None: the whole agent,
    # mandates from before v15).
    return {"mode": t.mandate_mode,
            "holder": dpart.identity_line_of(identity(holder, t.mandate_session, code),
                                    t.mandate_holder in mine_list),
            "since": t.mandate_since}


def _human_who_said(d: dict) -> Optional[dict]:
    if d.get("said_by_agent") is None or d.get("said_by_name") is None:
        return None
    return {"handle": identities.handle(d["said_by_name"], d["said_by_machine"],
                                        d["said_by_type"]),
            "name": d.get("said_by_display") or d["said_by_name"]}


def decision_view(d: dict, mine_list: set) -> dict:
    return {
        "id": d["id"], "kind": d["kind"], "text": d["text"],
        "said_by_human": bool(d["said_by_human"]),
        # The human who said it, by their address and displayed name; null
        # without a named human (the interface then says "the human").
        "said_by": _human_who_said(d),
        "author": (dpart.signature_of(identities.handle(d["name"], d["machine"],
                                                        d.get("agent_type")),
                                      d["author_agent"] in mine_list)
                   if d["author_agent"] is not None else None),
        # The author session, so that the interface credits the right
        # participant when two sessions of the same agent share the handle.
        "session_id": d["session_id"],
        "message_id": d["message_id"], "created_at": d["created_at"],
    }


async def thread_guests(db, thread_id: int) -> list[dict]:
    """The live guests of the thread, most recent first."""
    from .. import clock
    now = clock.now()
    out = []
    for r in await passdb.for_thread(db, thread_id):
        e = dgateway.etat(r, now)
        if e in (dgateway.ACTIVE, dgateway.TO_ACTIVATE):
            out.append({"nom": r["nom"], "etat": e, "expire_le": r["expire_le"],
                        "active_le": r["active_le"], "vu_le": r["vu_le"],
                        "historique": "tout" if r.get("historique", 1) else "depuis_entree",
                        # Their presence (listening, last call, pace, read up
                        # to), in place of a session's information.
                        "presence": dpresence.presence(
                            r["vu_le"] if r["active_le"] else None, r.get("appel_prec"),
                            presence_svc.is_listening(r["id"]), r.get("lu_jusqu"), now)})
    return out


async def thread_view(db, t: Thread, me: Optional[Participant],
                      viewer_session: Optional[int] = None, *,
                      user_id: Optional[int]) -> dict:
    """The view of a thread. `viewer_session`: the caller's session, no longer
    read (it served its mute, removed), kept so as not to touch the doors that
    pass it. `user_id`, the person reading (the interface): `me_participant`
    says whether THEIR human row is in the thread (reading a team thread does
    not make one participate).
    """
    mine_list = await mes_agents(db, user_id)
    parts = await tdb.participants(db, t.id)
    # The sessions, levels and spawns of the participants are read once
    # (before: the sessions three times) and passed to each, like the Network
    # view.
    sids = [p.session_id for p in parts if p.session_id is not None]
    rows_e = await capabilities_db.sessions(db, sids)
    niv = await capabilities_svc.levels(db) if rows_e else ({}, {}, {})
    # Effective capabilities of each participant, short form.
    caps = await capabilities_svc.des_participants(db, parts, rows_e, niv)
    # The context gauge of the participants that measure it.
    mesures = await capabilities_svc.participant_metrics(db, parts, rows_e, niv[0])
    # The served effort (connector measurement, `sessions.raisonnement`
    # column), otherwise requested at spawn.
    failed_launches = await adb.session_launches(db, sids, dl.TYPE_LAUNCH)
    # Spawned by Agora? terminable?
    launches = await launch_svc.des_participants(db, parts, failed_launches)
    # The successor of a handoff, and whether it said it came back (the "Hand
    # off" action also lives in this panel).
    from . import handoffs as handoff_svc   # deferred import (relais imports this package)
    _, successors = await handoff_svc.of_sessions(
        db, [p.session_id for p in parts if p.session_id is not None], context.current())
    # A session's tint = that of its repository in the Network view (boxes
    # read, no attribution); a successor, that of the session it took over. A
    # repository's free color overrides.
    teintes = dtints.pour(
        user_id, await schema_db.cases_depots(db, user_id),
        await rdb.links_successor(db, [p.session_id for p in parts if p.session_id is not None],
                               user_id),
        await schema_db.couleurs_depots(db, user_id))
    decisions, total = await tdb.recent_decisions(db, t.id)
    creator = await identities.session_mark(db, t.created_session)
    # The thread access, and whether the interface human may change it.
    participe = dp.participe(user_id, (await pdb.members_by_thread(db, [t.id])).get(t.id, ()))
    access_reason = acces.immutable_reason(t, participe)
    mandate_mark = await identities.session_mark(db, t.mandate_session)
    eb = ((await tdb.goals_state(db, [t.id])).get(t.id) or {}) if t.goal else {}
    now_dt = clock.now_dt()
    return {
        "id": t.id, "type": t.type, "subject": t.subject, "state": t.state,
        # The scope (personal, or team and its organization).
        **dp.vue(t.scope, t.team_id, await pdb.team_names(db, [t.team_id]),
                 t.team_visibility),
        # A hidden thread, who sees it ("Visible to: …"); None: the whole team
        # (or the owner of a personal thread).
        "visible_to": await pdb.visible_of(db, t.id),
        "me_participant": participe,
        "created_by_me": bool(
            user_id is not None and (
                (t.owner_user_id is not None and t.owner_user_id == user_id)
                or (t.created_by in mine_list)
            )
        ),
        # `libre` | `invitation` (effective); changeable in the interface;
        # otherwise `acces_motif`, the sentence saying why.
        "acces": acces.effective_value(t),
        "acces_modifiable": access_reason is None,
        "acces_motif": access_reason,
        "palier": tier_of(t),
        "created_by": dpart.identity_line_of(
            identity(await tdb.agent(db, t.created_by), t.created_session,
                     creator.code if creator else None,
                     creator.role if creator else None), t.created_by in mine_list),
        "created_at": t.created_at, "last_message_id": t.last_message_id,
        "last_activity_at": t.last_activity_at, "closed_at": t.closed_at,
        "closed_reason": t.closed_reason, "conclusion": t.conclusion,
        "closed_by": dpart.identity_line_of(identity(await tdb.agent(db, t.closed_by)),
                                       t.closed_by in mine_list),
        # Null if the thread is not closed by an agent (open, cold closing,
        # closing by the operator: `closed_reason` is then `operateur`); true
        # closed by its creator, false by another.
        "closed_by_creator": (t.is_created_by(t.closed_by)
                              if t.closed_by is not None else None),
        "reopened_at": t.reopened_at, "archived_at": t.archived_at,
        "refers_to": t.refers_to, "human_quote": t.human_quote,
        # The human of a personal thread by their displayed name ("said by …",
        # the quote); None elsewhere, the interface says "the human".
        "human_name": (await pdb.displayed_name(db, t.owner_user_id)
                       if t.scope == dp.PERSONAL else None),
        # The goal of the thread (steps are removed).
        "goal": t.goal,
        "goal_stale": thread_rules.goal_is_old(
            t.goal, eb.get("but_le"), eb.get("messages_depuis", 0), now_dt),
        "goal_date": thread_rules.goal_short_date(eb.get("but_le")) if t.goal else None,
        "teintes": teintes,
        # The guests by code of the thread: entered (`active`) or whose code is
        # waiting (`a_activer`); the header says their number, a critical piece
        # of information. Neither code nor token here.
        "invites": await thread_guests(db, t.id),
        "mandate": mandate_view(t, await tdb.agent(db, t.mandate_holder),
                                mandate_mark.code if mandate_mark else None, mine_list),
        "participants": [card_view({
            **p.cible.vue(),
            **presence_of(p),
            "role": p.role, "joined_at": p.joined_at,
            "is_mine": p.agent_id in mine_list,
            "reads_from": p.reads_from,
            # A closed session will receive nothing more: the interface's
            # "For:" does not propose it.
            "session_ended_at": p.session_ended_at,
            "added_by": (dpart.signature_of(
                identities.handle(p.added_by_name, p.added_by_machine, p.added_by_type),
                p.added_by in mine_list)
                         if p.added_by is not None else None),
            "capacites": cap,
            # Without `age_s` (`dmesures.sans_age`), which moved every second:
            # the client recomputes it from `mesure_du`.
            "mesures": dmetrics.ageless(metric),
            # The served model, flat for the badge: the `mesures` dict already
            # says it with its age, when the session measures; here without
            # going through the gauge.
            "modele": (metric or {}).get("modele"),
            "lancement": launch_row,
            # The served effort (connector measurement), otherwise requested at
            # spawn; None: the tool's default. Masked for someone else's
            # (PRIVE), like the model and spawn that underlie it.
            "effort": self_view.effort(
                rows_e[p.session_id].raisonnement if p.session_id in rows_e else None,
                failed_launches[p.session_id].parametres if p.session_id in failed_launches else None),
            "releve_de": successors.get(p.session_id) if p.session_id is not None else None,
            # What the user's composer says before sending: suspended push, and
            # a line if the session will not be woken (capabilities, pause);
            # nothing for a closed session.
            "push_paused_at": p.session_push_paused_at,
            "avertissement": (None if p.session_ended_at else dc_capabilities.wakeup_warning(
                dc_capabilities.target_name(p.name, p.session_code, p.session_role),
                p.agent_type, summary_seen(cap, p.agent_id in mine_list),
                on_pause=p.session_push_paused_at is not None)),
        }, p.agent_id in mine_list) for p, cap, metric, launch_row in zip(parts, caps, mesures, launches)],
        "decisions": [decision_view(d, mine_list) for d in decisions],
        "decisions_total": total,
        # The visible state of the invitations waiting for the first session of
        # their agent (who, by whom, since, deadline).
        "invitations_en_attente": await invitations_svc.for_thread(db, t.id, mine_list),
        # The active wake-ups of the thread (next deadline, end, who set it):
        # the sheet lists them, the human may remove them.
        "reveils": await wakeups_svc.list_all(db, t, mine_list),
        # Those that finished, were removed or stopped in the last 24 h (the
        # card lists them, collapsed).
        "reveils_termines": await wakeups_svc.finished_ones(db, t, mine_list),
        "me": {"participant": me is not None, "role": me.role if me else None,
               "reads_from": me.reads_from if me else None},
    }


# -- after an action, and the list --------------------
#
# The three doors of an action (session: routes/threads.py, operator:
# routes/admin.py, interface: routes/ui.py) each re-read the thread with
# `tdb.get` to return its up-to-date view, in their own way. A single path: the
# route keeps `me` (known before the action, unchanged by it, None for the
# operator) or the identity of whoever has just acted, and calls one of the two
# functions below: none of the three doors touches `db` itself.

async def reload(db, tid: int, me: Optional[Participant],
                    viewer_session: Optional[int] = None, *,
                    user_id: Optional[int]) -> dict:
    """The view of thread `tid`, re-read, with an ALREADY known participation
    (`me`, unchanged by the action that has just written: renaming, closing,
    reopening, setting the goal or taking the mandate do not change
    participation).
    """
    return await thread_view(db, await tdb.get(db, tid), me, viewer_session,
                             user_id=user_id)


async def vue(db, tid: int, agent_id: Optional[int],
              session_id: Optional[int] = None, *, user_id: Optional[int]) -> dict:
    """The view of thread `tid`, re-read, with the participation of this identity
    re-read too (after a creation or an entry that has just set it). `agent_id`
    None (the operator): `tdb.participant` then returns no row, as before.
    """
    me = await tdb.participant(db, tid, agent_id, session_id)
    return await thread_view(db, await tdb.get(db, tid), me, session_id, user_id=user_id)


async def decisions_page(db, tid: int, after: Optional[int], limit: int):
    return await tdb.decisions_page(db, tid, after, limit)


async def decisions_total(db, tid: int) -> int:
    return await tdb.count_decisions(db, tid)


async def decision_returned(db, decision_id: int, user_id: Optional[int]) -> dict:
    return decision_view(await tdb.decision(db, decision_id), await mes_agents(db, user_id))


async def listing(db, agent_id: Optional[int], session_id: Optional[int], state, type_, palier,
                limit: int, offset: int, now, fcfg, *,
                user_id: Optional[int]) -> tuple[list[dict], int]:
    """The threads seen by this identity, paginated (moved out of
    `routes/threads.py` `list_threads`, same logic byte for byte). Returns
    `(items, total)`; pagination (headers, cursor) stays in the route, which is
    not a `db` access. Bounded to the scope: a session, the threads its agent
    is admitted to; the operator (`agent_id` None), those the user `user_id`
    sees.
    """
    among = (await pdb.admitted_threads(db, agent_id, session_id) if agent_id is not None
             else await pdb.visible_threads(db, user_id))
    total = await tdb.count_for(db, agent_id, state, type_, palier, now, fcfg, session_id,
                                among)
    rows = await tdb.list_for(db, agent_id, state, type_, limit, offset, palier, now, fcfg,
                              session_id, among)
    tids = [t.id for t in rows]
    counts = await mdb.threads_message_counts(db, tids)
    flights = await mdb.threads_author_volumes(db, tids)
    parts = await tdb.participants_of(db, tids)
    # The creators and delegates of the page in one query (before: one per
    # distinct agent).
    agents = await tdb.agents(db, [a for t in rows for a in (t.created_by, t.mandate_holder)])
    # The scope of each thread, and what the user is in it.
    names = await pdb.team_names(db, [t.team_id for t in rows])
    membres = await pdb.members_by_thread(db, tids)

    mine_list = await mes_agents(db, user_id)
    # The user's marks, for the interface (and the operator token of their
    # machine) only: an agent does not mark.
    marks_list = await edb.de(db, user_id) if agent_id is None else None
    # The last departure of each thread, for the interface only, in one query
    # for the page.
    departures = await mdb.last_departures(db, tids) if agent_id is None else None
    # Author, kind, silence of the last message, and the id of the last one
    # that speaks. The read of the visible one only goes out if the last line
    # is silent.
    derniers = await last_message.of_threads(db, rows)
    # The next active wake-up of each thread of the page, as a read: the list
    # only shows its clock and the next reminder.
    prochains = await wakeups_svc.prochains(db, tids)
    eb_map = await tdb.goals_state(db, [t.id for t in rows if t.goal])

    def who(aid):
        return dpart.identity_line_of(identity(agents.get(aid)), aid in mine_list) if aid is not None else None

    items = [{
        "id": t.id, "type": t.type, "subject": t.subject, "state": t.state,
        **dp.vue(t.scope, t.team_id, names, t.team_visibility),
        # The 1-1 thread is filed under the thread of its announcement.
        "refers_to": t.refers_to,
        # `me_participant`: MY human row is in the thread (reading a team
        # thread does not make one participate); `attenue`: a team thread where
        # none of my agents is active.
        "me_participant": dp.participe(user_id, membres.get(t.id, ())),
        "attenue": dp.softened(t.scope, user_id, membres.get(t.id, ())),
        "palier": t.palier(now, fcfg),
        "acces": acces.effective_value(t),
        "created_by": who(t.created_by), "created_at": t.created_at,
        "last_message_id": t.last_message_id,
        **derniers[t.id],
        "last_activity_at": t.last_activity_at,
        "participants_count": t.participants_count,
        # Volume and speaking participants, one grouped query per page.
        "messages_count": counts.get(t.id, 0),
        "participants": [{**dpart.identity_line_of(short_participant(p), p.agent_id in mine_list),
                          "messages": flights.get((t.id, p.agent_id), 0)}
                         for p in parts.get(t.id, [])],
        "participant": bool(t.is_participant),
        "mandate": {"mode": t.mandate_mode, "holder": who(t.mandate_holder)},
        "open_requests": t.open_requests,
        # The goal of the thread (light form, additive; steps are removed).
        "goal": t.goal,
        "goal_stale": thread_rules.goal_is_old(
            t.goal, (eb_map.get(t.id) or {}).get("but_le"),
            (eb_map.get(t.id) or {}).get("messages_depuis", 0), now),
        "goal_date": (thread_rules.goal_short_date((eb_map.get(t.id) or {}).get("but_le"))
                      if t.goal else None),
        # The active wake-up with the next deadline ({a, texte}) or None: the
        # clock of the list card.
        "prochain_reveil": prochains.get(t.id),
        **({"marque": marks_list.get(t.id),
            "epingle": (marks_list.get(t.id) or {}).get("kind") == "epingle"}
           if marks_list is not None else {}),
        **({"dernier_depart": dleaving.last_departure(
                (departures.get(t.id) or {}).get("event_data"),
                (departures.get(t.id) or {}).get("created_at"))}
           if departures is not None else {}),
    } for t in rows]
    return items, total


async def annuaire(db, agent_id: int, session_id: Optional[int], state, limit: int,
                   offset: int, now, fcfg, *, user_id: Optional[int]) -> tuple[list[dict], int]:
    """The directory of an agent session: the threads its owner `user_id` sees
    (`domain/annuaire.dans_l_annuaire`, which is `domain/thread_scope.voit`:
    `pdb.fils_visibles` applies it), whether it participates or not. Metadata
    only (`domain/annuaire.ligne`): no read of messages, requests or documents;
    no effect on the thread (neither delivery, wake-up nor acknowledgement).
    Returns `(items, total)`.
    """
    among = await pdb.visible_threads(db, user_id)
    total = await tdb.count_for(db, None, state, None, None, now, fcfg, None, among)
    rows = await tdb.list_for(db, None, state, None, limit, offset, None, now, fcfg,
                              None, among)
    tids = [t.id for t in rows]
    parts = await tdb.participants_of(db, tids)
    creators = await tdb.agents(db, [t.created_by for t in rows])
    names = await pdb.team_names(db, [t.team_id for t in rows])
    scopes = await pdb.scopes(db, tids)
    my_row = await pdb.member(db, agent_id, session_id)
    mine_list = await mes_agents(db, user_id)

    def input_of(t: Thread) -> str:
        lignes = [(p.agent_id, p.session_id) for p in parts.get(t.id, [])]
        p = scopes.get(t.id)
        if my_row is None or p is None:
            return ddirectory.AVAILABILITY_SETUP
        return ddirectory.entree(p, my_row, ddirectory.participe(lignes, agent_id, session_id),
                                free=t.acces == "libre")

    items = [ddirectory.line(
        id=t.id, subject=t.subject, goal=t.goal, state=t.state,
        palier=t.palier(now, fcfg), portee=dp.vue(t.scope, t.team_id, names, t.team_visibility),
        participants=[ddirectory.participant_seen(
            dpart.identity_line_of(p.cible.vue(), p.agent_id in mine_list), p.role)
            for p in parts.get(t.id, [])],
        created_by=(dpart.identity_line_of(identity(creators.get(t.created_by)),
                                      t.created_by in mine_list)
                    if t.created_by is not None else None),
        last_activity_at=t.last_activity_at, entree=input_of(t)) for t in rows]
    return items, total
