"""Freshness and life cycle of a thread (§3.2): `due`, `refresh`, `close`,
`reopen`.

The decision (which effect is due, at which tier) is PURE, in
`domain/freshness`: `palier`, `effects`, `cutoffs`, `cold_data`: called here,
never reimplemented. What remains in `db`: read the exact state inside the
transaction, write, return the notified events. The text of the cold-closing
system line is not known in advance (its `age_h` is read inside the
transaction): `refresh` takes `texte_fn` (`domain/events.texte`), provided by
the caller: `db` does not know `domain/events`.

Split out of `db/threads.py`.
"""

from datetime import datetime
from typing import Callable, Optional

from ... import clock
from ...domain import freshness
from .. import announcements, messages, wakeups
from . import threads as fdb
from .threads import VISIBLE


async def due(db, now: datetime, cfg, agent_id: Optional[int] = None,
              session_id: Optional[int] = None) -> list[int]:
    """The threads for which a freshness effect is due (cold closing or
    archiving). `agent_id`: only those this identity (agent, session) sees
    (before listing its threads). A thread carrying an OPEN request addressed
    to a human is never due for cold closing; archiving remains due as before.
    Nor an announcement up for grabs. Nor a thread carrying an active wake-up:
    neither cold-closed nor archived.
    """
    c = freshness.cutoffs(now, cfg)
    exempt, exempt_params = messages.human_request_open("t.id")
    exempt += " AND " + announcements.announcement_open("t.id")
    where = (f"((t.state = 'ouvert' AND t.last_activity_at <= ? AND {exempt}) "
             "OR (t.state <> 'archive' AND t.last_activity_at <= ?)) "
             f"AND {wakeups.wakeup_active('t.id')}")
    params: list = [clock.format_dt(c[freshness.COLD]), *exempt_params,
                    clock.format_dt(c[freshness.ARCHIVE])]
    if agent_id is not None:
        where += " AND " + VISIBLE
        params += [agent_id, session_id]
    rows = await db.fetchall(f"SELECT t.id FROM threads t WHERE {where} ORDER BY t.id", params)
    return [r["id"] for r in rows]


async def refresh(db, thread_id: int, now: str, cfg,
                  text_fn: Optional[Callable[[str, dict], str]] = None) -> list[dict]:
    """Applies the due freshness effects, once only (§1.3). Everything is decided
    inside the transaction, on the re-read state: two concurrent calls (sweeper
    and thread access) emit only one notification. Returns the recorded events:
    `{event, message_id}`. `texte_fn`: the composition of the cold-closing text
    (`domain/events.texte`), provided by the caller: its `age_h` is only known
    once the state is re-read inside the transaction.
    """
    t = await fdb.get(db, thread_id)
    if t is None:
        return []
    now_dt = clock.parse(now)
    if not freshness.effects(t.state, freshness.palier(
            now_dt, clock.parse(t.last_activity_at), cfg)):
        return []  # the common case: no write transaction
    events = []
    async with db.transaction() as con:
        cur = await con.execute("SELECT state, last_activity_at FROM threads WHERE id = ?",
                                (thread_id,))
        row = await cur.fetchone()
        last = clock.parse(row["last_activity_at"])
        todo = freshness.effects(row["state"], freshness.palier(now_dt, last, cfg))
        if freshness.CLOSE_COLD in todo:
            # Cold closing spares a thread carrying an OPEN request addressed
            # to a human (guard in the UPDATE: the race with a closing or an
            # answer is settled inside the transaction).
            exempt, exempt_params = messages.human_request_open("?")
            # Nor a thread carrying an announcement up for grabs: an unanswered
            # announcement stays open, without delay.
            exempt += " AND " + announcements.announcement_open("?")
            # Nor a thread carrying an active wake-up.
            exempt += " AND " + wakeups.wakeup_active("?")
            cur = await con.execute(
                "UPDATE threads SET state = 'ferme', closed_at = ?, closed_by = NULL, "
                f"closed_reason = 'froid', conclusion = NULL WHERE id = ? AND state = 'ouvert' "
                f"AND {exempt}",
                (now, thread_id, *exempt_params, thread_id, thread_id, thread_id))
            if cur.rowcount == 1:
                data = freshness.cold_data(thread_id, (now_dt - last).total_seconds() / 3600)
                line = text_fn("fermeture_froid", data)
                # No caused_by_agent: cold closing is nobody's action, so the
                # system message goes to all participants. Typed event
                # `fermeture_froid`.
                mid = await messages.insert_system(con, thread_id, line, now,
                                                   event="fermeture_froid", event_data=data)
                await con.execute(
                    "INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, "
                    "session_id, message_id, created_at) "
                    "VALUES (?, 'fermeture', ?, 0, NULL, NULL, ?, ?)",
                    (thread_id, line[:500], mid, now))
                events.append({"event": freshness.CLOSE_COLD, "message_id": mid})
        if freshness.ARCHIVE_IT in todo:
            cur = await con.execute(
                "UPDATE threads SET state = 'archive', archived_at = ?, "
                "closed_at = coalesce(closed_at, ?) WHERE id = ? AND state <> 'archive' "
                f"AND {wakeups.wakeup_active('?')}",
                (now, now, thread_id, thread_id))
            if cur.rowcount == 1:
                # No message: archiving wakes nobody [a choice]. The thread has
                # already been closed, and notified, at the cold tier.
                events.append({"event": freshness.ARCHIVE_IT, "message_id": None})
    return events


async def close(db, thread_id: int, agent_id: Optional[int], session_id: Optional[int],
                conclusion: str, line: str, now: str,
                reason: str = "volontaire",
                event_data: Optional[dict] = None) -> Optional[int]:
    """Voluntary closing: state, system message to all, `fermeture` entry in the
    register, in one transaction. Returns the message id, or None if the thread
    was no longer open (race lost: the caller returns 409). `agent_id` and
    `session_id` NULL for closing by the operator (never agent nor participant;
    `reason` then `operateur`, `closed_by` NULL: writing precedent: cold
    closing already signs with NULL, NULL). `line` is ALREADY the text derived
    from the event.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE threads SET state = 'ferme', closed_at = ?, closed_by = ?, "
            "closed_reason = ?, conclusion = ? WHERE id = ? AND state = 'ouvert'",
            (now, agent_id, reason, conclusion, thread_id))
        if cur.rowcount != 1:
            return None
        # Voluntary closing is a typed event (`event_data`: its values; `line`
        # is the derived text).
        mid = await messages.insert_system(con, thread_id, line, now,
                                           caused_by_agent=agent_id,
                                           caused_by_session=session_id,
                                           event="fermeture",
                                           event_data=event_data)
        await con.execute(
            "INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, "
            "session_id, message_id, created_at) VALUES (?, 'fermeture', ?, 0, ?, ?, ?, ?)",
            (thread_id, line[:500], agent_id, session_id, mid, now))
    return mid


async def reopen(db, thread_id: int, agent_id: Optional[int],
                 session_id: Optional[int], line: str,
                 now: str, event_data: Optional[dict] = None) -> Optional[int]:
    """Reopening: the thread becomes fresh again (`last_activity_at = now`),
    system message to all, `reouverture` entry. None if the thread was no
    longer closed. `agent_id` and `session_id` NULL for reopening by the
    operator, never agent nor participant (precedent of `close`: the columns
    and register already admit NULL, NULL). `event_data`: typed event
    `reouverture`. `line` is ALREADY the derived text.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE threads SET state = 'ouvert', closed_at = NULL, closed_by = NULL, "
            "closed_reason = NULL, conclusion = NULL, reopened_at = ?, last_activity_at = ? "
            "WHERE id = ? AND state = 'ferme'", (now, now, thread_id))
        if cur.rowcount != 1:
            return None
        mid = await messages.insert_system(con, thread_id, line, now,
                                           caused_by_agent=agent_id,
                                           caused_by_session=session_id,
                                           event="reouverture",
                                           event_data=event_data)
        await con.execute(
            "INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, "
            "session_id, message_id, created_at) VALUES (?, 'reouverture', ?, 0, ?, ?, ?, ?)",
            (thread_id, line[:500], agent_id, session_id, mid, now))
    return mid
