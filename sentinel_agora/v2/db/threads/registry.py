"""Register (decisions, mandate) and goal of a thread.

Renaming, closing, reopening and mandate transfer write their entry in
`decisions`: the register is read on its own, without browsing the thread
[design §1.3, §2.5].

A thread carries ONE goal (`threads.goal`). Its steps (`thread_steps`) used to
live there too: removed: the table and its indexes stay in the database (no
migration), no longer read or written.

The text of system lines is no longer composed here: `db` does not know
`domain`. The functions that write one (`set_goal`) take `texte_fn`: the
composition function (`domain/events.texte`) that the caller
(`services/thread_actions.py`) provides. `db` stores the text it returns, it no longer
guesses it.

Split out of `db/threads.py`.
"""

from typing import Callable, Optional

from .. import messages


# -- decision register: reading -----------------------------------------

# The human who said it (`said_by_agent`), their name and displayed name.
_DECISION_SELECT = ("SELECT d.*, a.name, a.agent_type, mc.name AS machine, "
                    "h.name AS said_by_name, h.agent_type AS said_by_type, "
                    "hm.name AS said_by_machine, hu.display_name AS said_by_display "
                    "FROM decisions d "
                    "LEFT JOIN agents a ON a.id = d.author_agent "
                    "LEFT JOIN machines mc ON mc.id = a.machine_id "
                    "LEFT JOIN agents h ON h.id = d.said_by_agent "
                    "LEFT JOIN machines hm ON hm.id = h.machine_id "
                    "LEFT JOIN users hu ON hu.id = h.user_id ")


async def count_decisions(db, thread_id: int) -> int:
    return (await db.fetchone("SELECT count(*) AS n FROM decisions WHERE thread_id = ?",
                              (thread_id,)))["n"]


async def recent_decisions(db, thread_id: int, limit: int = 20) -> tuple[list[dict], int]:
    """The last `limit` register entries, in chronological order, and the total."""
    rows = await db.fetchall(
        _DECISION_SELECT + "WHERE d.thread_id = ? ORDER BY d.id DESC LIMIT ?",
        (thread_id, limit))
    return list(reversed(rows)), await count_decisions(db, thread_id)


async def decisions_page(db, thread_id: int, after: Optional[int],
                         limit: int) -> tuple[list[dict], bool]:
    """The complete register, chronological, paginated by id (`after`: the
    following). Returns (rows, there are more).
    """
    rows = await db.fetchall(
        _DECISION_SELECT + "WHERE d.thread_id = ? AND d.id > ? ORDER BY d.id LIMIT ?",
        (thread_id, after or 0, limit + 1))
    return rows[:limit], len(rows) > limit


async def decision(db, decision_id: int) -> Optional[dict]:
    return await db.fetchone(_DECISION_SELECT + "WHERE d.id = ?", (decision_id,))


async def recent_agent_messages(db, thread_id: int, limit: int) -> list[dict]:
    """The last `limit` speaking turns of agents or humans in the thread, from
    most recent to oldest (messages, requests and the human's review deck
    feedback; other system lines (document deposit, review deck opening, goal
    change…) and deleted messages are excluded so as not to distort the
    acknowledgement -> deliverable exemption).
    """
    return await db.fetchall(
        "SELECT m.author_agent, m.author_session, m.created_at, m.kind, m.event AS evenement, m.content, m.options, "
        "EXISTS(SELECT 1 FROM request_statuses r JOIN agents a ON a.id = r.agent_id "
        "WHERE r.message_id = m.id AND a.agent_type = 'humain') AS pour_humain "
        "FROM messages m WHERE m.thread_id = ? "
        "AND ((m.author_agent IS NOT NULL AND m.kind IN ('message', 'demande')) "
        "     OR m.event = 'retours_travail') "
        "AND m.deleted_at IS NULL ORDER BY m.id DESC LIMIT ?",
        (thread_id, limit))


# -- goal: read/write ------------------------------------
#
# A thread carries ONE goal, any participating session sets it, each change
# leaves a system line in the thread.


# -- register: writing ------------------------------------------------------

async def insert_decision(con, thread_id: int, kind: str, text: str, said_by_human: bool,
                           agent_id: Optional[int], session_id: Optional[int],
                           message_id: Optional[int], now: str,
                           said_by_agent: Optional[int] = None) -> int:
    cur = await con.execute(
        "INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, "
        "session_id, message_id, created_at, said_by_agent) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
        (thread_id, kind, text[:500], 1 if said_by_human else 0, agent_id, session_id,
         message_id, now, said_by_agent if said_by_human else None))
    return cur.lastrowid


async def add_decision(db, thread_id: int, text: str, said_by_human: bool, agent_id: int,
                       session_id: int, message_id: Optional[int], now: str,
                       said_by_agent: Optional[int] = None) -> int:
    """Records a decision in the register. Returns its id. `said_by_agent`: the
    human row that said it, only with `said_by_human`.
    """
    async with db.transaction() as con:
        return await insert_decision(con, thread_id, "decision", text, said_by_human,
                                      agent_id, session_id, message_id, now,
                                      said_by_agent=said_by_agent)


async def take_mandate(db, thread_id: int, from_agent: Optional[int], to_agent: int,
                       session_id: int, human_spoke_at: str, line: str, announce: str,
                       now: str, from_session: Optional[int] = None,
                       event_data: Optional[dict] = None) -> Optional[int]:
    """Mandate transfer in floating mode, in one transaction: holder, row of
    `mandate_transfers`, system message to all (`announce`), `mandat` register
    entry pointing to that message. The update only happens if the thread is
    still floating and the holder is still `(from_agent, from_session)`: a lost
    race (another take, switch to fixed) returns None, and the caller re-reads
    the thread. The mandate passes to SESSION `session_id` (`mandate_session`);
    a sister session of the holder may therefore take it in turn. `announce` is
    ALREADY the text derived from the `mandat` event (computed by the caller).
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE threads SET mandate_holder = ?, mandate_session = ?, mandate_since = ? "
            "WHERE id = ? AND mandate_mode = 'flottant' AND mandate_holder IS ? "
            "AND mandate_session IS ?",
            (to_agent, session_id, now, thread_id, from_agent, from_session))
        if cur.rowcount != 1:
            return None
        await con.execute(
            "INSERT INTO mandate_transfers (thread_id, from_agent, to_agent, human_spoke_at, "
            "line, session_id, at) VALUES (?, ?, ?, ?, ?, ?, ?)",
            (thread_id, from_agent, to_agent, human_spoke_at, line, session_id, now))
        # `event_data`: typed event `mandat`.
        mid = await messages.insert_system(con, thread_id, announce, now,
                                           caused_by_agent=to_agent,
                                           caused_by_session=session_id,
                                           event="mandat",
                                           event_data=event_data)
        await insert_decision(con, thread_id, "mandat", announce, False, to_agent,
                               session_id, mid, now)
    return mid


# -- goal: writing ----------------------------------------------
#
# A thread carries ONE goal; any participating session sets and replaces it,
# each change leaves a system line in the thread. The line is composed by
# `texte_fn` (provided by the caller) on the state re-read inside the
# transaction.


async def set_goal(db, thread_id: int, goal: str, who: str,
                   agent_id: Optional[int], now: str,
                   session_id: Optional[int] = None,
                   event_data: Optional[dict] = None,
                   text_fn: Optional[Callable[[str, dict], str]] = None) -> int:
    """Sets or replaces the thread's goal (one long sentence), with its trace line
    in the thread. Returns the system message id. `agent_id` NULL for setting
    by the operator, never agent nor participant (precedent of
    `close`/`rename`); the message then excludes nobody from their inbox (no
    agent caused the action). `event_data` (`par`, `qui`, `but`): the line is
    the typed event `but`, completed here with the former goal re-read inside
    the transaction; `who` is then no longer used. `texte_fn`:
    `domain/events.texte`, provided by the caller: `db` no longer composes the
    text itself.
    """
    async with db.transaction() as con:
        cur = await con.execute("SELECT goal FROM threads WHERE id = ?", (thread_id,))
        old = (await cur.fetchone())["goal"]
        await con.execute("UPDATE threads SET goal = ? WHERE id = ?", (goal, thread_id))
        # without `event_data`, insert_system refuses (no more free text).
        if event_data is not None and not event_data.get("reconfirme"):
            event_data = {**event_data, "ancien": old or None}
        line = text_fn("but", event_data) if event_data is not None else ""
        mid = await messages.insert_system(con, thread_id, line, now,
                                           caused_by_agent=agent_id,
                                           caused_by_session=session_id,
                                           event="but",
                                           event_data=event_data)
    return mid


async def goals_state(db, thread_ids: list[int]) -> dict[int, dict]:
    """Per thread of `thread_ids`, the date of its last `but` event (or the
    thread's `created_at` as fallback) and the number of non-system,
    non-deleted messages written since: `{thread_id: {"but_le": str,
    "messages_depuis": int}}`.
    """
    ids = sorted({int(i) for i in thread_ids if i is not None})
    if not ids:
        return {}
    marks_list = ",".join("?" * len(ids))
    rows = await db.fetchall(
        f"WITH derniers AS ("
        f"  SELECT thread_id, MAX(id) AS but_id, MAX(created_at) AS but_le "
        f"  FROM messages WHERE thread_id IN ({marks_list}) AND event = 'but' "
        f"  GROUP BY thread_id"
        f") "
        f"SELECT t.id AS thread_id, coalesce(d.but_le, t.created_at) AS but_le, "
        f"  (SELECT count(*) FROM messages m "
        f"   WHERE m.thread_id = t.id AND m.kind <> 'systeme' "
        f"     AND m.deleted_at IS NULL AND m.archived_at IS NULL "
        f"     AND m.id > coalesce(d.but_id, 0)) AS messages_depuis "
        f"FROM threads t LEFT JOIN derniers d ON d.thread_id = t.id "
        f"WHERE t.id IN ({marks_list})",
        (*ids, *ids))
    return {r["thread_id"]: {"but_le": r["but_le"],
                             "messages_depuis": int(r["messages_depuis"] or 0)}
            for r in rows}
