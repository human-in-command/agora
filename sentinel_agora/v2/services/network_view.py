"""The Network view of the interface (moved out of `routes/ui.py`, where it was
nearly 300 lines of logic).

`vue` returns everything `GET /v2/ui/overview` reads (the contract is in the
route docstring); `fenetre` is its `window` object, the single period of the
overview screen. Periods and Paris days are pure rules (`domain/periodes.py`).
Read-only: freshness effects are left to the sweeper and to `GET /v2/threads`.

Network remains "my machines": the user's agents, sessions and human rows
(`domain/propriete`), the threads they see (`db/threads/thread_scope.fils_visibles`,
the scope rule), and the exchanges among their agents only. No organization
selector.

Shared activity is visible there (`domain/partage`). A team thread only appears
if one of the user's liaisons is admitted to it
(`db/threads/thread_scope.fils_du_reseau`); it carries `partage` (team, visibility),
its authors of others (`externes`: name and owner), and liaison sessions carry
their teams (`liaison`). Nothing shows the machine, repository or handle of
someone else's agent.
"""

from __future__ import annotations

import asyncio
import dataclasses
from datetime import datetime, timedelta
from typing import Optional

from .. import clock
from ..db import actions as adb
from ..db import capabilities as capabilities_db
from ..db import identities
from ..db import guests as guests_db
from ..db import availability as ddb
from ..db import messages as mdb
from ..db import schema as schema_db
from ..db import threads as tdb
from ..db.threads import thread_scope as pdb
from ..domain import capabilities as dc_capabilities
from ..domain import chains
from ..domain import metrics as dmetrics
from ..domain import periods, ownership
from ..domain import sharing as dpart
from ..domain import launch as dl
from ..domain import guest_presence as dpresence
from ..domain import pulse as pulse_rules
from ..domain import self_view
from ..errors import AgoraError
from ..presentation.breadcrumbs import ariane_line
from .. import views
from ..domain.participant import Participant
from ..domain.session import Session
from . import capabilities as capabilities_svc
from . import guest_presence as presence_svc
from . import wakeups as wakeups_svc

MAX_WINDOW_THREADS = 200  # beyond that, a period is no longer readable


def check_period(window_h: int) -> None:
    """`window_h` is 3, 24, 168, 720 or 0 (forever); otherwise 422."""
    if window_h not in periods.HOURS:
        raise AgoraError(
            422, "periode_invalide",
            why=f"window_h={window_h}: the period must be 3, 24, 168, 720, "
                "or 0 (all time).",
            what_to_do="Choose one of the periods from the overview bar.")


# The scene color of a repository lives in the database (`repo_colors`), no
# longer in the `interface.agent_colors` table of the YAML. The palette of
# reseau.js (`SLOT_COLORS`) has `PALETTE` tints, boxes 0 to PALETTE-1: the size
# must stay identical on both sides. Automatic attribution stays IN the palette
# (before, boxes 4, 5... went beyond and the front end brought them back
# modulo, hence two repositories of the same color). The bound of the interface
# route (`PUT /v2/ui/reseau/couleur`: 0..PALETTE-1) reads the same constant. 14
# tints (6 before): one per active repository, instead of six shared; the first
# six boxes keep their tint. Beyond the palette, a free color
# (`repo_colors.couleur`, `#rrggbb`), chosen with the legend picker. Once set,
# it overrides the box everywhere the box was used: the views carry `color_hex`
# next to `color_slot`, which stays (the fallback box of a client that ignores
# it). The automatic attribution below only looks at boxes.
PALETTE = 14


async def _color_slots(db, repos, *, user_id: Optional[int]) -> dict[str, int]:
    """The palette boxes of the repositories (replaces the
    `interface.agent_colors` table of the YAML): a grouped read of
    `repo_colors`, then on-the-fly attribution of a box to each repository seen
    without a row. The smallest palette box that no REQUESTED repository (the
    active repositories) occupies, modulo the palette size like the front end;
    full palette, the least shared box. Repositories absent from the request
    hold no tint. Inserted at once: the next read reads it back, attribution is
    stable and persistent. Never a hash or a ranking. Returns the whole table
    (repository -> box), requested or not: a single read. The boxes of
    `user_id` only, read and set at theirs (each their own colors); without a
    user, none.
    """
    if user_id is None:
        return {}
    slots = await schema_db.cases_depots(db, user_id)
    requests = sorted(r for r in repos if r)
    views = [slots[r] % PALETTE for r in requests if r in slots]
    shared_rows = len(views) != len(set(views))
    if not shared_rows and all(r in slots for r in requests):
        return slots    # no box to set, no shared tint: nothing more to read
    auto = await schema_db.cases_auto(db, user_id) if shared_rows else set()
    # A box set automatically (`set_by` NULL, never chosen by the user) that
    # another requested repository shares is given back, as long as a palette
    # box remains free: going from 6 to 14 tints, repositories that shared one
    # tint each take one. Boxes chosen by hand never move, and a lone box does
    # not move.
    kept_ones, to_review_again = {}, []
    for r in sorted(requests, key=lambda r: (r in auto, r)):
        if r not in slots:
            continue
        c = slots[r] % PALETTE
        if r in auto and c in kept_ones.values():
            to_review_again.append(r)
        else:
            kept_ones[r] = c
    manquants = [r for r in requests if r not in slots]
    if not manquants and not to_review_again:
        return slots
    usage = {c: 0 for c in range(PALETTE)}
    for c in kept_ones.values():
        usage[c] += 1
    set_rows, revues = {}, {}
    for repo in manquants + to_review_again:
        case = min(usage, key=lambda c: (usage[c], c))
        if repo in slots and usage[case] > 0:
            continue    # full palette: keep the shared tint rather than steal one
        usage[case] += 1
        (revues if repo in slots else set_rows)[repo] = case
    await schema_db.attribuer_cases(db, set_rows, user_id)
    await schema_db.reattribuer_cases(db, revues, user_id)
    slots.update(set_rows)
    slots.update(revues)
    return slots


async def free_colors(db, *, user_id: Optional[int]) -> dict[str, str]:
    """The free colors of the repositories of `user_id` (repository -> `#rrggbb`);
    an absent repository keeps its box. Without a user, none.
    """
    return await schema_db.couleurs_depots(db, user_id)


async def set_color(db, repo: str, slot: Optional[int], by: str,
                        proprietaire: Optional[int] = None, *,
                        couleur: Optional[str] = None) -> None:
    """Sets the palette box of a repository (the interface route): replaces that
    of the repository, signed by the signed-in user (`par`, their login;
    before, 'interface') and timestamped. A box erases the free color (back to
    the palette). Or else `couleur` (`#rrggbb`, already normalized), which
    overrides the box without changing it; a repository without a row
    additionally receives the least shared palette box, its fallback box.
    """
    when = clock.format_dt(clock.now_dt())
    if couleur is None:
        await schema_db.poser_case(db, repo, slot, by, when, proprietaire)
        return
    usage = {c: 0 for c in range(PALETTE)}
    for c in (await schema_db.cases_depots(db, proprietaire)).values():
        usage[c % PALETTE] += 1
    fallback = min(usage, key=lambda c: (usage[c], c))
    await schema_db.poser_couleur_libre(db, repo, couleur, fallback, by, when, proprietaire)


def _present_at(s: Session) -> datetime:
    """The last sign of life of a session: pulse, call or declaration (the same
    rule as the SQL filter of `sessions_window`).
    """
    marks = [clock.parse(getattr(s, k)) for k in ("last_pulse_at", "last_seen_at", "started_at")
             if getattr(s, k)]
    return max(marks) if marks else clock.parse(s.started_at)


@dataclasses.dataclass(frozen=True)
class RecentActivity:
    """The messages since the activity threshold: by author session, by thread, by
    (thread, session) and (thread, human agent) pair.
    """
    par_session: dict
    par_fil: dict
    par_couple: dict
    par_couple_humain: dict


def recent_activity(rows: list[dict], depuis: datetime, human_ids) -> RecentActivity:
    """The recent pace of an already read period ("a session that has been talking
    for 2 min draws like a session silent for nearly 3 h"): the rows of
    `window_rows` written at `depuis` or after. A human message counts for the
    (thread, agent) pair of `humains`; an author without a session or human,
    for the thread only. Pure.
    """
    ps, pf, pc, ph = {}, {}, {}, {}
    for r in rows:
        if clock.parse(r["created_at"]) < depuis:
            continue
        t, sid = r["thread_id"], r["author_session"]
        pf[t] = pf.get(t, 0) + 1
        if sid is not None:
            ps[sid] = ps.get(sid, 0) + 1
            pc[(t, sid)] = pc.get((t, sid), 0) + 1
        elif r["author_agent"] in human_ids:
            ph[(t, r["author_agent"])] = ph.get((t, r["author_agent"]), 0) + 1
    return RecentActivity(ps, pf, pc, ph)


def total_series(series, buckets: int) -> list[int]:
    """The sum, slice by slice, of the series of threads (the timeline of the
    Network view, over all the threads of the period). Pure.
    """
    out = [0] * buckets
    for s in series:
        for i, n in enumerate(s[:buckets]):
            out[i] += n
    return out


def count_messages(rows: list[dict], per, rec_per, humans, invs, human_member,
                   recent_since: datetime) -> tuple:
    """One pass over the messages of the period: volume and series per thread,
    per (thread, session) and (thread, human) pair, the series of the last two
    hours, and the recent pace. Pure.
    """
    buckets = per.buckets
    msgs_by_thread: dict[int, int] = {}
    msgs_by_session: dict[int, int] = {}
    pair: dict[tuple[int, int], int] = {}
    pair_h: dict[tuple[int, int], int] = {}  # (thread, human agent) -> messages
    series: dict[int, list[int]] = {}
    series_pair: dict[tuple[int, int], list[int]] = {}
    series_h: dict[tuple[int, int], list[int]] = {}
    series_rec: dict[int, list[int]] = {}
    for r in rows:
        t, sid = r["thread_id"], r["author_session"]
        instant = clock.parse(r["created_at"])
        k = per.slice_row(instant)
        if rec_per.contains(instant):
            series_rec.setdefault(t, [0] * rec_per.buckets)[rec_per.slice_row(instant)] += 1
        msgs_by_thread[t] = msgs_by_thread.get(t, 0) + 1
        if sid is not None:  # attachment: the session comes from author_session
            msgs_by_session[sid] = msgs_by_session.get(sid, 0) + 1
            pair[(t, sid)] = pair.get((t, sid), 0) + 1
            series_pair.setdefault((t, sid), [0] * buckets)[k] += 1
        elif r["author_agent"] in humans:
            # The human is only linked to the threads where they are still a
            # member: their writes in a thread they have left stay with the
            # thread (volume, heat), without a line to them or a drawing on the
            # thread. Gateway guests (without account or membership) stay
            # linked to their thread.
            if human_member is None or linked_human(r["author_agent"], t, invs, human_member):
                pair_h[(t, r["author_agent"])] = pair_h.get((t, r["author_agent"]), 0) + 1
                series_h.setdefault((t, r["author_agent"]), [0] * buckets)[k] += 1
        series.setdefault(t, [0] * buckets)[k] += 1
    return (msgs_by_thread, msgs_by_session, pair, pair_h, series, series_pair, series_h,
            series_rec, recent_activity(rows, recent_since, humans))


async def fenetre(db, config, now: datetime, h: int, *, user_id: Optional[int],
                  visible: list[int], shared: Optional[dict] = None,
                  liaisons: Optional[dict] = None,
                  external_liaison_owners: Optional[dict[int, str]] = None) -> dict:
    """The `window` object of the overview: everything the period drives, in
    grouped queries: one read of the window's messages, one of the sessions,
    one per family of details, never one per thread. The listed sessions: >= 1
    message counted in the period (ended ones included: they talked), OR open
    with a sign of life younger than `silent_dead_min`. The threads: those that
    had messages, sorted descending. The humans: ALL of them, even silent: a
    human has neither session nor machine sign of life, they are always shown;
    their messages have no session, their volume is counted per agent
    (`humains`, `threads.humains`). The messages of the `visibles` threads
    only, the sessions and human rows of the user `user_id`. `partages` (thread
    -> `domain/partage.vue_partage`) marks team threads, `liaisons` (session ->
    its teams) the liaison sessions.

    A handoff chain (`relaunch_of`) is ONE session of the list, the most recent
    of the listed sessions of the chain (`domain/chains`): messages, threads
    and members of the others accumulate in it; it carries `relayee` (handoffs
    of its lineage), `chaine` (code of the first session of the lineage: the
    stable key of the node) and `relais_codes` (codes of the folded sessions,
    to attach their messages and deliveries). The state counters of the banner
    remain those of the real sessions. `recents` (messages since
    `thresholds.recents_min` minutes, the threshold of an active thread) per
    session, per thread and per pair. Each session carries `started_at` (the
    start of its chain) and `ended_at` (null: open), for replay. Each
    `threads[].sessions[]` and `threads[].humains[]` carries its `series`, its
    messages in this thread over the slices of the thread's (the replayable
    timeline): counted in the same pass, accumulated on the head of a handoff
    chain.
    """
    shared, liaisons = shared or {}, liaisons or {}
    external_liaison_owners = external_liaison_owners or {}
    # The 30 d also starts at the first message if more recent (otherwise empty
    # days at the head of the timeline).
    first = await mdb.first_message_at(db, among=visible) if h in (0, 720) else None
    per = periods.period(now, h, clock.parse(first) if first else None)
    since, bucket_min, buckets = per.since, per.bucket_min, per.buckets
    inside_of = set(visible)
    rows = [r for r in await mdb.window_rows(db, clock.format_dt(since))
            if r["thread_id"] in inside_of]

    # The humans of the instance: volume is counted per agent, their messages
    # have no session. Theirs.
    humans = {to["id"]: to for to in ownership.their_own(
        user_id, await identities.human_agents(db), lambda to: to["user_id"])}
    # The guests of the code gateway (without account or session, an `invite`
    # agent row tied to ONE thread), at the level of humans: those who wrote in
    # the period or whose gateway is active, on the reader's Network threads.
    # Counted like a human (per agent), marked `invite` on output.
    without_session = {r["author_agent"] for r in rows
                    if r["author_session"] is None and r["author_agent"] not in humans}
    invs = {to["id"]: to for to in await guests_db.seen(db, inside_of, without_session,
                                                     clock.format_dt(now))}
    humans = {**humans, **invs}

    # The current memberships of the instance's humans (gateway guests have
    # none: their thread comes from their code). Without a database (pure
    # window tests): unknown, the earlier drawing.
    human_member = None if db is None else set()
    if db is not None:
        for aid in humans:
            if aid not in invs:
                human_member.update((aid, t) for t in await pdb.admitted_threads(db, aid))

    # The last 2 hours of each thread, in 5 min slices (the grid of the 3 h):
    # the heat of the live view, the same on all periods.
    rec_per = periods.recent_one(now)
    ov = config.overview
    # Off the event loop: over a long period this walks every message of the
    # instance, hundreds of milliseconds during which no other request would
    # advance.
    (msgs_by_thread, msgs_by_session, pair, pair_h, series, series_pair, series_h,
     series_rec, rec) = await asyncio.to_thread(
        count_messages, rows, per, rec_per, humans, invs, human_member,
        now - timedelta(minutes=ov.thread_active_min))

    tids = sorted(msgs_by_thread, key=lambda t: (-msgs_by_thread[t], t))[:MAX_WINDOW_THREADS]
    tinfo = {t.id: t for t in await tdb.by_ids(db, tids)}
    totals = await mdb.threads_totals(db, tids)
    # The next active wake-up of each thread (the pictogram).
    prochains = await wakeups_svc.prochains(db, tids)
    last3 = await mdb.threads_last3(db, tids)

    window_s = config.pulse.window_s
    presence_cut = now - timedelta(minutes=ov.silent_dead_min)
    session_lookup_ids = list(dict.fromkeys([*msgs_by_session, *external_liaison_owners]))
    raw_window_sessions = await identities.sessions_window(
        db, session_lookup_ids, clock.format_dt(presence_cut))
    own_items = ownership.their_own(user_id, raw_window_sessions)
    own_ids = {s.id for s in own_items}
    ext_items = [s for s in raw_window_sessions
                 if s.id in external_liaison_owners and s.id not in own_ids]
    all_items = own_items + ext_items

    # A handoff chain, one node: the most recent of the listed sessions; the
    # others' messages accumulate in it.
    lineage = await identities.previous_relaunches(db, [s.id for s in all_items]) if all_items else []
    code_lineage = {r["id"]: r["code"] for r in lineage}
    fallback = chains.fold({r["id"]: r["precedent"] for r in lineage
                             if r["precedent"] is not None}, [s.id for s in all_items])
    tete = lambda sid: fallback.tete.get(sid, sid)  # noqa: E731
    msgs_by_session = chains.accumulate(msgs_by_session, tete)
    pair = chains.accumulate(pair, lambda k: (k[0], tete(k[1])))
    series_pair = chains.accumulate_series(series_pair, lambda k: (k[0], tete(k[1])))
    rec_session = chains.accumulate(rec.par_session, tete)
    rec_pair = chains.accumulate(rec.par_couple, lambda k: (k[0], tete(k[1])))
    srows = [s for s in all_items if tete(s.id) == s.id]
    code_by_id = {s.id: s.code for s in all_items}
    # A chain lives from the start of the oldest of its seen sessions (replay
    # shows it as long as it lived).
    started: dict[int, str] = {}
    for s in all_items:
        k = tete(s.id)
        if s.started_at and (k not in started or clock.parse(s.started_at) < clock.parse(started[k])):
            started[k] = s.started_at

    # The Network view speaks in terms of named sessions: name (role otherwise
    # code), declared availability, context gauge and what prevents its wake-up
    # (capabilities, pause). Grouped reads, as for the participants of a
    # thread: never one per session. Audit: sessions read and decoded once,
    # levels (installations, accounts, machines) too: `des_participants` takes
    # them over.
    rows_v = await capabilities_db.sessions(db, [s.id for s in srows])
    niv = await capabilities_svc.levels(db) if srows else ({}, {}, {})
    caps_v = dict(zip((s.id for s in srows), await capabilities_svc.des_participants(
        db, [Participant(agent_id=0, role="", session_id=s.id, agent_type=s.agent_type)
             for s in srows], rows=rows_v, niv=niv)))
    # The declared installations, for the window declared by each session's
    # machine.
    insts = niv[0]
    # The spawn of each session, for its requested effort.
    launches = await adb.session_launches(db, [s.id for s in srows], dl.TYPE_LAUNCH)
    # The palette boxes of the seen repositories: a grouped read of
    # `repo_colors`, on-the-fly attribution of the missing ones.
    colors = await _color_slots(db, {s.repo for s in srows if s.id in own_ids}, user_id=user_id)
    free_ones = await free_colors(db, user_id=user_id) if own_items else {}

    members_of = await tdb.participants_of(db, tids)
    # The authors of others in shared threads (name and owner, never the
    # machine), one grouped read.
    shared_ids = {t for t in tids if shared.get(t)}
    authors = await pdb.authors_seen(db, {r["author_agent"] for r in rows
                                         if r["thread_id"] in shared_ids})

    # Everything is read: what remains is pure assembly, long over a long
    # period, hence off the event loop.
    def assemble() -> dict:
        listening = silent = busy = paused = 0
        for s in own_items:
            state = pulse_rules.session_state(now, vars(s), window_s,
                                              config.sessions.inactive_after_min(s.agent_type))
            if s.ended_at is None and _present_at(s) >= presence_cut:
                # Present: listening or silent: the instantaneous counters of the
                # banner only count the sessions really there (a former one still
                # alive during its handoff included).
                if s.push_paused_at is not None:
                    # Paused (push suspended), whatever its pulse: the state the
                    # interface draws.
                    paused += 1
                elif state == pulse_rules.AT_LISTENING:
                    listening += 1
                elif state == pulse_rules.BUSY:
                    # In the middle of a turn, not unreachable.
                    busy += 1
                else:
                    silent += 1

        # Audit: pairs indexed once, by session and by thread: no more scan of all
        # pairs per session, per thread.
        session_threads: dict[int, list[tuple[int, int]]] = {}
        thread_sessions: dict[int, list[tuple[int, int]]] = {}
        for (t, sid), n in pair.items():
            session_threads.setdefault(sid, []).append((t, n))
            thread_sessions.setdefault(t, []).append((sid, n))
        thread_humans: dict[int, list[tuple[int, int]]] = {}
        for (t, aid), n in pair_h.items():
            thread_humans.setdefault(t, []).append((aid, n))

        sessions = []
        for s in srows:
            sid = s.id
            is_mine = sid in own_ids
            handle = identities.handle(s.name, s.machine) if is_mine else s.name
            inactive = config.sessions.inactive_after_min(s.agent_type)
            # `pulse_rules.session_state` stays generic (Mapping): bridge through
            # `vars()`, not a reimplementation of the Mapping protocol on
            # `Session`.
            state = pulse_rules.session_state(now, vars(s), window_s, inactive)
            ths = sorted(session_threads.get(sid, ()), key=lambda x: (-x[1], x[0]))
            cap, row_v = (caps_v.get(sid), rows_v.get(sid)) if is_mine else (None, None)
            sessions.append((_present_at(s), {
                "session_id": sid, "code": s.code, "role": s.role,
                "name": views.session_name_of(s.code, s.role),
                "presence": row_v.presence if row_v else None,
                "presence_note": row_v.presence_note if row_v else None,
                # Without `age_s` (one second of pass, the 304 was dead); the
                # client recomputes it from `mesure_du`/`mesure_le`.
                "mesures": (dmetrics.ageless(
                    capabilities_svc.metrics_view(
                        vars(row_v), now, declares=capabilities_svc.declared_catalog(vars(row_v),
                                                                                  insts))
                    if row_v else None) if is_mine else None),
                # The served model, flat for the sheet: the `mesures` dict already
                # says it when the session measures.
                "modele": row_v.modele if row_v else None,
                # The effort, measured otherwise requested at spawn (None: the
                # tool's default), for the sheet.
                "effort": (self_view.effort(row_v.raisonnement if row_v else None,
                                     launches[sid].parametres if sid in launches else None)
                           if is_mine else None),
                "avertissement": (None if (not is_mine or s.ended_at is not None) else
                                  dc_capabilities.wakeup_warning(
                                      dc_capabilities.target_name(s.name, s.code, s.role),
                                      s.agent_type, cap,
                                      on_pause=s.push_paused_at is not None)),
                "agent_handle": handle, "agent_name": s.name,
                "owner_display_name": None if is_mine else external_liaison_owners.get(sid),
                "is_mine": is_mine,
                "repo": s.repo if is_mine else "", "agent_type": s.agent_type,
                "color_slot": colors.get(s.repo) if is_mine else None,
                # The repository's free color, which overrides the box.
                "color_hex": free_ones.get(s.repo) if is_mine else None,
                # The teams this liaison session holds.
                "liaison": liaisons.get(sid, []),
                "state": state,
                # `{raison, depuis}` when its delivery is blocked.
                "livraison_bloquee": pulse_rules.blockage_view(vars(s)) if is_mine else None,
                # What can be expected from the tool, in plain words (the hover of
                # the ball says it; None: nothing to say).
                "attente": (pulse_rules.waiting(pulse_rules.wakeup(now, vars(s), window_s),
                                               s.agent_type) if is_mine else None),
                # Its life, for replay (an ended one is no longer drawn live, only
                # at the instants it was alive).
                "started_at": started.get(sid, s.started_at), "ended_at": s.ended_at,
                "wake_mode": s.wake_mode, "last_pulse_at": s.last_pulse_at,
                "waiting_until": s.waiting_until, "last_seen_at": s.last_seen_at,
                "push_paused_at": s.push_paused_at,
                "messages": msgs_by_session.get(sid, 0),
                "recents": rec_session.get(sid, 0),
                "threads": [{"thread_id": t, "messages": n} for t, n in ths],
                # The handoff chain folded onto this session.
                "relayee": fallback.relayee.get(sid, 0) if is_mine else 0,
                "chaine": code_lineage.get(fallback.racine.get(sid, sid), s.code) if is_mine else s.code,
                "relais_codes": [code_by_id[x] for x in fallback.replies.get(sid, [])] if is_mine else [],
            }))
        # The order follows the messages of the period; sessions without messages
        # come at the bottom, from most recently seen to oldest. `code` is not
        # guaranteed unique (randomly generated): final tie-break on `session_id`,
        # the only always distinct field, for a stable order between two runs with
        # equal keys.
        sessions.sort(key=lambda x: (-x[1]["messages"], -x[0].timestamp(), x[1]["code"],
                                     x[1]["session_id"]))
        session_items = [item for _, item in sessions]

        code_of = {s["session_id"]: s["code"] for s in session_items}
        # A folded session's code is read under that of its head.
        head_code = {s.code: code_of[tete(s.id)] for s in all_items if tete(s.id) in code_of}
        # Silent members: a participant who did not write in the period still
        # belongs to the thread: the graph links it with a dotted line. A session
        # of the view: the one the participant names, otherwise the open sessions
        # of its agent; a human: their agent.
        open_rows: dict[int, list[int]] = {}
        for s in srows:
            if s.ended_at is None and s.id in code_of:
                open_rows.setdefault(s.agent_id, []).append(s.id)
        terminated_rows = {s.id for s in srows if s.ended_at is not None}
        external = dpart.external(rows, shared_ids, user_id, authors)
        my_codes = {s["code"] for s in session_items if s.get("is_mine", True)}
        wthreads = []
        strokes: set[tuple[int, int]] = set()    # (thread, session) still linked
        for t in tids:
            info = tinfo.get(t)
            if info is None:
                continue
            session_row = sorted(thread_sessions.get(t, ()), key=lambda x: (-x[1], x[0]))
            # The humans who spoke in the thread over the period: the thread sheet
            # lists them after the sessions, the graph links them to it.
            hums = sorted(thread_humans.get(t, ()), key=lambda x: (-x[1], x[0]))
            spoke = {sid for sid, _ in session_row}
            hspoke = {aid for aid, _ in hums}
            m_session, m_hum = [], []
            # The solid line only remains for sessions still participating (the
            # written messages stay counted in the thread).
            presentes: set[int] = set()
            for pt in members_of.get(t, []):
                aid = pt.agent_id
                if aid in humans:
                    if aid not in hspoke:
                        m_hum.append({"agent_id": aid, "handle": identities.handle(
                            humans[aid]["name"], humans[aid]["machine"]),
                            **({"invite": True} if aid in invs else {})})
                    continue
                # A session participation only holds for itself: its session absent
                # from the view, no line; only an agent-level row covers its open
                # sessions. That of a folded session targets its head.
                if pt.session_id is not None:
                    head = tete(pt.session_id)
                    targets = [head] if head in code_of and head not in terminated_rows else []
                else:
                    targets = open_rows.get(aid, [])
                presentes.update(targets)
                m_session += [code_of[sid] for sid in targets
                           if sid not in spoke and code_of[sid] not in m_session]
            strokes.update((t, sid) for sid in presentes)
            wthreads.append({
                "id": t, "subject": info.subject, "state": info.state,
                "membres": m_session, "humains_membres": m_hum,
                "type": info.type, "last_activity_at": info.last_activity_at,
                "partage": shared.get(t), "externes": external.get(t, []),
                "messages": msgs_by_thread[t], "messages_total": totals.get(t, msgs_by_thread[t]),
                "recents": rec.par_fil.get(t, 0),
                "prochain_reveil": prochains.get(t),
                "sessions": [{"code": code_of[sid], "messages": n,
                              "recents": rec_pair.get((t, sid), 0),
                              "series": series_pair.get((t, sid), [0] * buckets)}
                             for sid, n in session_row if sid in code_of and sid in presentes],
                "humains": [{"agent_id": humans[aid]["id"],
                             "handle": identities.handle(humans[aid]["name"],
                                                         humans[aid]["machine"]),
                             "name": humans[aid]["name"], "messages": n,
                             "recents": rec.par_couple_humain.get((t, aid), 0),
                             "series": series_h.get((t, aid), [0] * buckets),
                             **({"invite": True} if aid in invs else {})}
                            for aid, n in hums],
                # A guest of the code gateway talks there or has entered.
                "invites": sum(1 for to in invs.values() if to["thread_id"] == t),
                "series": series.get(t, [0] * buckets),
                # Its messages of the last 2 hours (`window.recente`).
                "series_recente": series_rec.get(t, [0] * rec_per.buckets),
                "last3": dpart.last_seen_rows([{
                    "id": m["id"], "author_code": head_code.get(m["author_code"], m["author_code"]),
                    "author_name": m["author_name"], "created_at": m["created_at"],
                    **({"summary": m["summary"]} if m["summary"]
                       else {"extrait": (m["content"] or "").strip()[:140]}),
                } for m in last3.get(t, [])], my_codes),
            })

        # Humans, full-fledged nodes: ALL those of the instance, even without a
        # message in the period: the human declares nothing, they have neither
        # pulse nor availability to filter. The graph label is built on the front
        # end (`name · human`); the repository stays 'aucun', never a node.
        def human_item(to: dict) -> dict:
            return {
                "agent_id": to["id"],
                "handle": identities.handle(to["name"], to["machine"]),
                "name": to["name"], "machine": to["machine"], "repo": to["repo"],
                "agent_type": to["agent_type"], "last_seen_at": to["last_seen_at"],
                "messages": sum(n for (t, aid), n in pair_h.items() if aid == to["id"]),
                "recents": sum(n for (t, aid), n in rec.par_couple_humain.items() if aid == to["id"]),
                "threads": [{"thread_id": t, "messages": n}
                            for (t, aid), n in sorted(pair_h.items(),
                                                      key=lambda kv: (-kv[1], kv[0]))
                            if aid == to["id"]],
            }
        human_items = [human_item(to) for to in humans.values() if to["id"] not in invs]
        human_items.sort(key=lambda x: (-x["messages"], x["handle"]))
        # Guests, apart (the front end places them at the level of humans, in
        # another color): `invite`, the thread their gateway opens and whether it
        # is active.
        guest_items = [{**human_item(to), "invite": True, "nom": to["nom"],
                         "thread_id": to["thread_id"], "active": bool(to["active"]),
                         # Their presence (listening, last call, pace, read).
                         "presence": dpresence.presence(
                             to.get("vu_le") if to.get("active_le") else None, to.get("appel_prec"),
                             presence_svc.is_listening(to["pid"]) if to.get("pid") else False,
                             to.get("lu_jusqu"), clock.format_dt(now))}
                        for to in invs.values()]
        guest_items.sort(key=lambda x: (-x["messages"], x["handle"]))
        # A session's thread list follows its lines (its messages themselves stay
        # counted).
        for it in session_items:
            it["threads"] = [x for x in it["threads"]
                             if (x["thread_id"], it["session_id"]) in strokes]

        return {
            "h": h, "bucket_min": bucket_min, "buckets": buckets,
            # `since` of sliced periods (3 h, 24 h, 7 d: anchored to now, it moved
            # on every read) no longer goes out; the client recomputes it from `h`
            # on its corrected clock (`reseau-pur.js`, `depuisFenetre`). The
            # periods in Paris days (30 d, forever: anchored at midnight) keep it:
            # it only moves on a day change, a real display change.
            "since": clock.format_dt(since) if per.paris else None,
            # The messages of the period per slice, ALL threads (not only the
            # MAX_WINDOW_THREADS served): the timeline says the same total as
            # `counts.messages`.
            "series": total_series(series.values(), buckets),
            # The grid of `threads[].series_recente`. Without `since` (now - 2 h,
            # it moved on every read): the client recomputes it (`reseau-pur.js`,
            # `depuisRecente`).
            "recente": {"bucket_min": rec_per.bucket_min, "buckets": rec_per.buckets},
            "counts": {"messages": len(rows), "threads": len(msgs_by_thread),
                       "listening": listening, "silent": silent, "busy": busy,
                       "paused": paused,
                       "humains": len(human_items), "invites": len(guest_items)},
            "thresholds": {"thread_active_min": ov.thread_active_min,
                           "thread_idle_min": ov.thread_idle_min,
                           "pulse_window_s": window_s,
                           "silent_dead_min": ov.silent_dead_min,
                           # The window of the `recents` counters.
                           "recents_min": ov.thread_active_min},
            "sessions": session_items, "threads": wthreads,
            "humains": human_items,
            "invites": guest_items,
        }

    return await asyncio.to_thread(assemble)


# "One's own" is decided by OWNER, never by handle: two machines named "laptop"
# at two owners give the same `claude@laptop`.

def visible_recent(r: dict, visible, reader: Optional[int]) -> dict:
    """`GET /v2/ui/recents` bounded to the Network threads: the balls of a thread
    outside Network do not go; those of someone else's agent (`author_owner`,
    removed afterwards) go without its handle or session code, marked
    `externe`. `last_id` stays the resume point of the follow-up. The
    `livraisons` (if any) from a Network thread to a session of the user only
    (`owner`, removed); `livre_le` stays the resume point. Pure.
    """
    inside_of, items = set(visible), []
    for i in r["items"]:
        if i["thread_id"] not in inside_of:
            continue
        x = {k: v for k, v in i.items() if k != "author_owner"}
        if not ownership.owns(reader, i.get("author_owner")):
            x.update(handle=None, session_code=None, externe=True)
        items.append(x)
    out = {**r, "items": items}
    if "livraisons" in r:
        out["livraisons"] = [{k: v for k, v in x.items() if k != "owner"}
                             for x in r["livraisons"]
                             if x["thread_id"] in inside_of and ownership.owns(reader, x["owner"])]
    return out


def linked_human(agent_id: int, thread: int, guests, human_member) -> bool:
    """The human is only linked to a thread if they are still a member; a gateway
    guest (without account or membership) stays linked to their thread. Pure:
    the decision of the count by (thread, human) pair.
    """
    return agent_id in guests or (agent_id, thread) in human_member


async def _load_overview_availabilities(db, user_id: Optional[int], now_iso: str) -> dict:
    """Load active availabilities visible to user_id (owned by the user or belonging to
    a non-guest team the user is a member of). Private machine/repository fields are
    never selected or exposed.
    """
    out = {
        "liaisons_by_session": {},
        "top_level_liaisons": [],
        "agents_by_team": {},
        "external_session_owners": {},
    }
    if db is None or user_id is None:
        return out

    rows = await db.fetchall(
        "SELECT av.id, av.agent_id, a.name AS agent_name, a.agent_type, "
        "       mc.owner_user_id, COALESCE(NULLIF(u.display_name, ''), u.login) AS owner_display_name, "
        "       av.team_id, tm.name AS team_name, org.id AS org_id, org.name AS org_name, "
        "       av.direction, av.expires_at, "
        "       av.liaison_session_id, s.code AS liaison_code, COALESCE(s.role, '') AS liaison_role, "
        "       s.ended_at AS liaison_ended_at "
        "FROM availabilities av "
        "JOIN agents a ON a.id = av.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id "
        "JOIN users u ON u.id = mc.owner_user_id "
        "JOIN teams tm ON tm.id = av.team_id "
        "JOIN organizations org ON org.id = tm.organization_id "
        "LEFT JOIN sessions s ON s.id = av.liaison_session_id "
        "WHERE av.revoked_at IS NULL "
        "  AND (av.expires_at IS NULL OR av.expires_at > ?) "
        "  AND ( "
        "    mc.owner_user_id = ? "
        "    OR EXISTS ( "
        "      SELECT 1 "
        "      FROM team_members tmem "
        "      LEFT JOIN memberships mb ON mb.organization_id = tm.organization_id AND mb.user_id = tmem.user_id "
        "      WHERE tmem.team_id = av.team_id "
        "        AND tmem.user_id = ? "
        "        AND COALESCE(mb.role, 'member') <> 'guest' "
        "    ) "
        "  ) "
        "ORDER BY av.team_id ASC, a.name ASC, av.id ASC",
        (now_iso, user_id, user_id),
    )

    seen_sess_team: set[tuple[int, int]] = set()
    for r in rows:
        is_mine = r["owner_user_id"] == user_id
        lsid = r["liaison_session_id"]
        open_liaison = lsid is not None and r["liaison_ended_at"] is None
        listening = open_liaison and r["direction"] in ("listen", "both")
        opening = open_liaison and r["direction"] in ("open", "both")

        if lsid is not None:
            key = (lsid, r["team_id"])
            if key not in seen_sess_team:
                seen_sess_team.add(key)
                out["liaisons_by_session"].setdefault(lsid, []).append({
                    "id": r["team_id"],
                    "name": r["team_name"],
                    "organization": r["org_name"],
                })
            if not is_mine and open_liaison:
                out["external_session_owners"][lsid] = r["owner_display_name"]

        session_role = (r["liaison_role"] or None) if lsid is not None else None
        out["top_level_liaisons"].append({
            "availability_id": r["id"],
            "agent_id": r["agent_id"],
            "agent_name": r["agent_name"],
            "agent_type": r["agent_type"],
            "owner_display_name": r["owner_display_name"],
            "is_mine": is_mine,
            "team": {
                "id": r["team_id"],
                "name": r["team_name"],
                "organization_id": r["org_id"],
                "organization": r["org_name"],
            },
            "direction": r["direction"],
            "expires_at": r["expires_at"],
            "listening": listening,
            "opening": opening,
            "open": open_liaison,
            "session_id": lsid,
            "session_code": r["liaison_code"],
            "session_role": session_role,
        })
        out["agents_by_team"].setdefault(r["team_id"], []).append({
            "availability_id": r["id"],
            "agent_id": r["agent_id"],
            "name": r["agent_name"],
            "agent_type": r["agent_type"],
            "owner_display_name": r["owner_display_name"],
            "is_mine": is_mine,
            "direction": r["direction"],
            "listening": listening,
            "opening": opening,
            "open": open_liaison,
            "session_code": r["liaison_code"],
            "expires_at": r["expires_at"],
        })
    return out


async def _load_overview_sharing_summary(
    db, user_id: Optional[int], avail: dict, window_threads: list[dict],
) -> tuple[dict, list[dict], list[dict]]:
    """Build organization and team sharing metadata for the Network view.
    Organizations and teams are populated only when the user has at least one
    non-default team or active sharing (an active availability or an open shared
    team thread).
    """
    shared_threads_by_team: dict[int, list[dict]] = {}
    for th in window_threads or ():
        partage = th.get("partage")
        if not partage or th.get("state") not in ("ouvert", "open"):
            continue
        team_info = partage.get("team") or {}
        tid = team_info.get("id")
        if tid is None:
            continue
        participant_count = (
            len(th.get("sessions") or ())
            + len(th.get("humains") or ())
            + len(th.get("externes") or ())
        )
        shared_threads_by_team.setdefault(tid, []).append({
            "id": th["id"],
            "subject": th.get("subject") or "",
            "visibility": partage.get("visibility") or "team",
            "state": th["state"],
            "participant_count": participant_count,
        })

    orgs_out: list[dict] = []
    teams_out: list[dict] = []
    has_active_sharing = bool(avail["top_level_liaisons"]) or bool(shared_threads_by_team)
    sharing_out = {
        "active": has_active_sharing,
        "organizations": orgs_out,
        "teams": teams_out,
    }
    if db is None or user_id is None:
        return sharing_out, orgs_out, teams_out

    all_teams = await db.fetchall(
        "SELECT tm.id, tm.name, tm.is_default, org.id AS org_id, org.name AS org_name "
        "FROM teams tm "
        "JOIN organizations org ON org.id = tm.organization_id "
        "JOIN team_members tmem ON tmem.team_id = tm.id AND tmem.user_id = ? "
        "LEFT JOIN memberships mb ON mb.organization_id = org.id AND mb.user_id = ? "
        "WHERE COALESCE(mb.role, 'member') <> 'guest' "
        "ORDER BY org.id ASC, tm.is_default DESC, tm.name ASC, tm.id ASC",
        (user_id, user_id),
    )
    has_non_default_team = any(not r["is_default"] for r in all_teams)
    if not has_non_default_team and not has_active_sharing:
        return sharing_out, orgs_out, teams_out

    relevant_teams: list[dict] = []
    team_seen: set[int] = set()
    org_id_set: set[int] = set()
    for r in all_teams:
        tid = r["id"]
        team_seen.add(tid)
        has_team_sharing = bool(avail["agents_by_team"].get(tid)) or bool(shared_threads_by_team.get(tid))
        if not r["is_default"] or has_team_sharing:
            relevant_teams.append({
                "id": tid, "name": r["name"], "is_default": bool(r["is_default"]),
                "org_id": r["org_id"], "org_name": r["org_name"],
            })
            org_id_set.add(r["org_id"])

    for raw in avail["top_level_liaisons"]:
        t_obj = raw.get("team") or {}
        tid = t_obj.get("id")
        if tid is None or tid in team_seen:
            continue
        team_seen.add(tid)
        oid = t_obj.get("organization_id")
        relevant_teams.append({
            "id": tid, "name": t_obj.get("name") or "", "is_default": False,
            "org_id": oid, "org_name": t_obj.get("organization") or "",
        })
        if oid:
            org_id_set.add(oid)

    team_ids = [t["id"] for t in relevant_teams]
    if not team_ids:
        return sharing_out, orgs_out, teams_out

    placeholders = ",".join("?" * len(team_ids))
    member_rows = await db.fetchall(
        "SELECT tmem.team_id, u.id AS user_id, "
        "       COALESCE(NULLIF(u.display_name, ''), u.login) AS display_name, "
        "       EXISTS ( "
        "         SELECT 1 "
        "         FROM machines m "
        "         WHERE m.owner_user_id = u.id "
        "           AND m.kind = 'machine' "
        "           AND m.is_operator = 0 "
        "           AND m.interface = 0 "
        "           AND m.retired_at IS NULL "
        "       ) AS has_machine "
        "FROM team_members tmem "
        "JOIN users u ON u.id = tmem.user_id "
        f"WHERE tmem.team_id IN ({placeholders}) "
        "ORDER BY tmem.team_id ASC, COALESCE(NULLIF(u.display_name, ''), u.login) ASC, u.id ASC",
        tuple(team_ids),
    )
    members_by_team: dict[int, list[dict]] = {}
    for r in member_rows:
        members_by_team.setdefault(r["team_id"], []).append({
            "user_id": r["user_id"],
            "display_name": r["display_name"],
            "has_machine": bool(r["has_machine"]),
            "is_me": r["user_id"] == user_id,
        })

    org_ids = sorted(org_id_set)
    if org_ids:
        org_ph = ",".join("?" * len(org_ids))
        org_rows = await db.fetchall(
            "SELECT org.id, org.name, "
            "       (SELECT COUNT(*) FROM memberships mb WHERE mb.organization_id = org.id AND mb.role <> 'guest') AS member_count, "
            "       (SELECT COUNT(*) FROM teams t WHERE t.organization_id = org.id) AS team_count "
            "FROM organizations org "
            f"WHERE org.id IN ({org_ph}) "
            "ORDER BY org.id ASC",
            tuple(org_ids),
        )
        for r in org_rows:
            orgs_out.append({
                "id": r["id"],
                "name": r["name"],
                "member_count": r["member_count"],
                "team_count": r["team_count"],
            })

    for ti in relevant_teams:
        tid = ti["id"]
        teams_out.append({
            "id": tid,
            "name": ti["name"],
            "organization_id": ti["org_id"],
            "organization": ti["org_name"],
            "organization_name": ti["org_name"],
            "is_default": ti["is_default"],
            "members": members_by_team.get(tid, []),
            "agents": avail["agents_by_team"].get(tid, []),
            "shared_threads": shared_threads_by_team.get(tid, []),
        })

    sharing_out = {
        "active": has_active_sharing,
        "organizations": orgs_out,
        "teams": teams_out,
    }
    return sharing_out, orgs_out, teams_out


async def vue(db, config, window_h: int, *, user_id: Optional[int]) -> dict:
    """Everything the Network view reads, in grouped queries (the view refreshes
    every 20 s): see `GET /v2/ui/overview`. What the user `user_id` sees (see
    the module header). Only what the interface reads: `window`, `liaisons`,
    `sharing`, `organizations`, `teams`, `window_s`.
    """
    check_period(window_h)
    now = clock.now_dt()
    now_iso = clock.format_dt(now)
    # The Network threads ("my machines"), and their marking.
    network = await pdb.network_threads(db, user_id)
    visible = sorted(network)
    availability_rows = await ddb.of_owner(db, user_id) if user_id is not None else []
    names = {r["team_id"]: {"name": r["team_name"], "organization": r["organization"]}
            for r in availability_rows}
    lacking = {p.team_id for p in network.values() if p.team_id not in names}
    names.update(await pdb.team_names(db, lacking))
    shared = {t: v for t, p in network.items() if (v := dpart.sharing_view(p, names))}

    def team_view(tid: int) -> dict:
        n = names.get(tid) or {}
        return {"id": tid, "name": n.get("name"), "organization": n.get("organization")}

    liaisons = {sid: [team_view(tid) for tid in tids] for sid, tids in
                dpart.session_liaisons([ddb.availability_row_of(r) for r in availability_rows],
                                            now_iso).items()}
    avail = await _load_overview_availabilities(db, user_id, now_iso)
    for sid, team_list in avail["liaisons_by_session"].items():
        if sid not in liaisons:
            liaisons[sid] = team_list
    window_data = await fenetre(
        db, config, now, window_h, user_id=user_id,
        visible=visible, shared=shared, liaisons=liaisons,
        external_liaison_owners=avail["external_session_owners"],
    )
    sharing_summary, orgs_out, teams_out = await _load_overview_sharing_summary(
        db, user_id, avail, window_data.get("threads") or [],
    )
    return {
        "window": window_data,
        "liaisons": avail["top_level_liaisons"],
        "sharing": sharing_summary,
        "organizations": orgs_out,
        "teams": teams_out,
        # No more `now` (it changed on every read, the 304 was dead): the
        # interface reads the server time in the `Date` header of each
        # response (`noyau-pur.js`, `noterHorlogeServeur`).
        "window_s": config.pulse.window_s,
    }
