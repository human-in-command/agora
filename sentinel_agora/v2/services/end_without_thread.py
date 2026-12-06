"""The end of a spawned session left without any open thread.

The rule, its criteria and its safeguards: `domain/end_without_thread.py` (pure).
This service reads the database, keeps each session's grace clock and, once the
grace has elapsed, requests the end through the `agora terminer` path
(`services/lancement/cycle_session.demander_fin`, the core of `agora terminer`:
the action `agora/session.terminate` goes to the machine that spawned it, the
"End requested" line is written in the origin thread of the spawn if it is
open, and the reason ("no open thread left") is the comment of the end).

The clock is in memory (`vus`: session -> instant when it was seen without an
open thread and not working): no column, no migration. A service restart resets
it: the grace only starts over, never shortens.

At the start of each period without a thread (the session seen for the first
time without an open thread AND calm, `depuis` has just been born), Agora
WARNS, once: `avertir`: the `fin_prevenue` line in the origin thread of the
spawn if it is still open (same mechanism as "End requested", silent line) and
a delivery signal to the session itself (it knows even if that thread is
closed). The clock being in memory, a restart resets it: the warning is given
again and the grace starts over.

One pass every minute (`boucle`, a task alongside the sweeper, like the
wake-ups): the sweeper passes every 10 minutes, too slow for a grace of 30.
`sessions.fin_sans_fil_min` sets the grace (30 by default); 0 turns the rule
off.

The warning wakes the session it warns: the turn of that wake-up no longer
resets the clock (`domain/end_without_thread.decider`, the wake); and an end
requested by the rule and returned as a failure does not restart the cycle at
the warning: the period is born again without a warning and the end is
requested again at the deadline (the failure shows in the journal and in the
pulse).
"""

from __future__ import annotations

import asyncio
import logging
from datetime import datetime, timedelta
from typing import Optional

from .. import clock
from ..actor import Actor
from ..db import actions as adb
from ..db import delivery
from ..db import capabilities as cdb
from ..db import availability as ddb
from ..db import handoffs as rdb
from ..domain import activity as da
from ..domain import events as ev
from ..domain import end_without_thread as dfs
from ..domain import launch as dl
from ..domain import metrics as dm
from ..domain import pulse as pulse_rules
from ..domain.declaration import HUMAN_TYPE
from ..errors import AgoraError
from .launch import session_cycle
from .launch._common import line, nom_session
from .launch.listing import derniere_activite

logger = logging.getLogger("agora.v2.fin_sans_fil")

INTERVAL_S = 60

# How long the failure of an end requested by the rule follows its session
# (silent re-request, without a new warning); beyond that, the cycle resumes
# normally, warning included.
FAILURE_FOLLOWS_H = 24.0


def _still_follows(a, now: datetime) -> bool:
    """Does the end failure `a` still follow its session? Pure."""
    le = a.fini_le or a.demande_le
    try:
        return now - clock.parse(le) <= timedelta(hours=FAILURE_FOLLOWS_H)
    except (TypeError, ValueError):
        return True

# Who requests the end: Agora itself, on behalf of nobody. The right to
# terminate (policy "terminer") is not at stake: the rule (domain) decided,
# like the handoff which checked on its request then calls `demander_fin`, the
# common core of `agora terminer`.
AGORA = Actor("operateur", None, None, "Agora", "Agora")


def _date(v: Optional[str]) -> Optional[datetime]:
    try:
        return clock.parse(v) if v else None
    except (TypeError, ValueError):
        return None


def _facts(s, ctx: dict, threads: list[dict], message_at: Optional[str], activite: Optional[dict],
           humain: bool, liaison: bool, end_requested: bool, in_handoff: bool,
           now: datetime) -> dfs.Facts:
    opened_ones = [f for f in threads if f["state"] == "ouvert" and f["participe"]]
    known_value = (activite or {}).get("etat")
    if (activite or {}).get("perimee") or known_value not in ("travaille", "attend", "inactif"):
        known_value = None
    return dfs.Facts(
        open_one=s.ended_at is None, humain=humain, liaison=liaison,
        launched_row=ctx["lancement"] is not None,
        had_a_thread=bool(threads), without_open_thread=not opened_ones,
        end_mode=ctx["fin"].mode, end_requested=end_requested, in_handoff=in_handoff,
        activite=known_value,
        en_tour=(dm.fresh_in_turn(s.en_tour, s.mesure_le, now, pulse_rules.BUSY_WINDOW_S)
                 or ctx["etat"] == pulse_rules.BUSY),
        derniere_activite=_date(derniere_activite(message_at, s.mesure_du, s.started_at)["le"]))


async def warn(db, s, lancement, grace_min: float, now: datetime) -> None:
    """The warning at the start of the grace: the line of the origin thread of the
    spawn (nothing if it is closed: `insert_system` stays silent) and the
    session's delivery signal. A failure does not stop the pass: the end is
    still due at the grace.
    """
    thread_row = lancement.fil_origine if lancement is not None else None
    data = {"session": nom_session(s), "minutes": grace_min}
    try:
        await line(db, thread_row, "fin_prevenue", data, None)
    except Exception:  # noqa: BLE001
        logger.exception("end without thread: warning line for session %s failed", s.id)
    try:
        await delivery.emit(db, [(s.agent_id, s.id)], thread_row, "signal",
                            ev.texte("fin_prevenue", data), None, clock.now())
    except Exception:  # noqa: BLE001
        logger.exception("end without thread: breadcrumb signal for session %s failed", s.id)


async def skip(db, config, seen_set: dict[int, datetime], *,
                 now: Optional[datetime] = None,
                 due_ones: Optional[dict[int, int]] = None) -> list[int]:
    """One pass: updates the `vus` clock, requests the end of the sessions whose
    grace has elapsed. Returns their ids. A refusal of one end does not stop
    the others (it is logged; the session is reviewed on the next pass).

    An end requested by the rule and returned as a FAILURE does not restart the
    cycle at the warning: the session has already been warned, the end is still
    due: the period is born again WITHOUT a warning (`echus` memory of the
    journal, action by action) and the end is requested again at its deadline,
    as long as the session stays without a thread and calm.
    """
    grace = float(config.sessions.fin_sans_fil_min)
    if grace <= 0:
        seen_set.clear()
        return []
    now = now or clock.now_dt()
    sessions = await cdb.sessions_ouvertes(db)
    ids = [s.id for s in sessions]
    if not ids:
        seen_set.clear()
        return []
    threads: dict[int, list] = {}
    for f in await cdb.session_threads(db, ids):
        threads.setdefault(f["session_id"], []).append(f)
    # Set aside right away what the rule never concerns, without the end reads:
    # a session that has an open thread, or none.
    candidates = [s for s in sessions
                  if threads.get(s.id) and not any(f["state"] == "ouvert" and f["participe"]
                                                for f in threads[s.id])]
    ctx = await session_cycle.contexts_end(db, config, candidates) if candidates else {}
    messages = await cdb.latest_messages(db, [s.id for s in candidates])
    active = {r["id"]: r for r in await _activities(db)}
    ends = {a.cible_session for a in await adb.open_with_machine(db, (dl.TYPE_TERMINATE,))
            if a.cible_session is not None}
    failures = {sid: a for sid, a in
              (await adb.failed_ends_agora(db, [s.id for s in candidates], dl.TYPE_TERMINATE)
               if candidates else {}).items()
              if _still_follows(a, now)}
    relais = {r["session_id"] for r in await rdb.active(db)}
    out = []
    for s in candidates:
        facts = _facts(s, ctx[s.id], threads[s.id], messages.get(s.id),
                       da.activity_view(active[s.id], now) if s.id in active else None,
                       humain=s.agent_type == HUMAN_TYPE,
                       liaison=await ddb.is_liaison(db, s.id),
                       end_requested=s.id in ends, in_handoff=s.id in relais, now=now)
        before_value = seen_set.get(s.id)
        if (s.id not in ends and failures.get(s.id) is not None
                and not dfs.at_work(facts, now)):
            # The due end failed: no new warning. The period is born again (the
            # failure is said in the journal, once per action) and the end will
            # be requested again at the deadline.
            failure = failures[s.id]
            if due_ones is not None and due_ones.get(s.id) != failure.id:
                due_ones[s.id] = failure.id
                logger.warning("end without thread: termination of session %s (%s) failed on %s (%s): "
                               "it will be retried without a new warning",
                               s.id, s.code, failure.fini_le,
                               (failure.resultat or {}).get("detail") or "failed")
            depuis = before_value or now
            seen_set[s.id] = depuis
            if now - depuis >= timedelta(minutes=grace):
                aid = await _ask(db, s, ctx[s.id], seen_set, out)
                if aid is not None:
                    logger.info("end without thread: session %s (%s): termination retried after failure "
                                "on %s (action %s)", s.id, s.code, failure.fini_le, aid)
            continue
        verdict, depuis = dfs.decide(facts, before_value, now, grace)
        if depuis is None:
            seen_set.pop(s.id, None)
        else:
            seen_set[s.id] = depuis
            if before_value is None and verdict == dfs.WAIT:
                # Start of the period: the warning, only once.
                await warn(db, s, ctx[s.id]["lancement"], grace, now)
        if verdict != dfs.TERMINER:
            continue
        aid = await _ask(db, s, ctx[s.id], seen_set, out)
        if aid is not None:
            logger.info("end without thread: session %s (%s) with no open thread since %s, termination requested "
                        "(action %s)", s.id, s.code, clock.format_dt(depuis), aid)
    # The sessions that found a thread again, or are terminated, leave the
    # clock.
    for sid in set(seen_set) - {s.id for s in candidates}:
        del seen_set[sid]
    return out


async def _ask(db, s, ctx: dict, seen_set: dict[int, datetime], out: list) -> Optional[int]:
    """Requests the end of `s` through the `agora terminer` path. Returns the id
    of the action, None if it is refused (logged; the session is reviewed on
    the next pass).
    """
    try:
        a = await session_cycle.ask_end(
            db, AGORA, s, ctx["lancement"], ctx["fin"], None, commentaire=dfs.REASON)
    except AgoraError as e:
        logger.warning("end without thread: session %s not terminated (%s: %s)", s.id,
                       e.body.get("error"), e.body.get("why"))
        return None
    seen_set.pop(s.id, None)
    out.append(s.id)
    return a["id"]


async def _activities(db) -> list[dict]:
    from ..db import activity as activity_db
    return await activity_db.sessions_ouvertes(db)


async def boucle(db, config, intervalle_s: float = INTERVAL_S, *,
                 delai_initial_s: float = 0.0) -> None:
    """Every `intervalle_s` seconds, one pass; an error is logged, not fatal. The
    clock lives here, for the duration of the loop, as does the failure journal
    (one action per session).
    """
    from ._loop import periodic_loop

    seen_set: dict[int, datetime] = {}
    due_ones: dict[int, int] = {}
    await periodic_loop(lambda: skip(db, config, seen_set, due_ones=due_ones),
                            intervalle_s, log=logger, nom="end without thread",
                            delai_initial_s=delai_initial_s)
