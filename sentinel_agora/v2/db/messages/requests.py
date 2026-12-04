"""Requests and statuses (§1.4 of the design).

One `request_statuses` row per recipient, created with the request; "in
progress" and "done" set columns, never a message. The `received_*` columns are
written by the inbox acknowledgement (`db/delivery.py`) and by reading a thread
by polling (`receive_served`, `db/messages/messages.py`), which acknowledges
what it served. (Questions to humans) The body of a structured question
(`options`, `recommandee`) is stored on the request message (created by
`messages.create`), its answer by the human (`answer_request`: finished row +
structured answer + message signed by the human, without session) and its
withdrawal (`withdraw_request`); the "open" lists and the sweeper
(`human_request_open`) take them into account.

Split out of `db/messages.py`: the module now only carries messages, requests
and statistics, each apart.
"""

import json
from typing import Optional

from ...domain.message import Message
from .. import announcements, identities
from ..threads import thread_scope as tscope
from . import messages as m

COLS, FROM = m.COLS, m.FROM
from_line = m.from_line

_STATUS_COLS = ("rs.*, a.name, a.agent_type, a.repo, mc.name AS machine, "
                "ss.code AS session_code, ss.role AS session_role")
_STATUS_FROM = ("request_statuses rs JOIN agents a ON a.id = rs.agent_id "
                "JOIN machines mc ON mc.id = a.machine_id "
                "LEFT JOIN sessions ss ON ss.id = rs.session_id")

# The request row of an identity (agent, session): the session's, or the whole
# agent's (a row from before v15, human). The most precise wins if both exist.
_MY_STATUS = "rs.agent_id = ? AND (rs.session_id IS NULL OR rs.session_id = ?)"


def _statuses_sql(message_ids: list[int]) -> tuple[str, list]:
    """(the query, its parameters) of the status rows of `statuses` and of its
    read-after-write.
    """
    marks = ",".join("?" * len(message_ids))
    return (f"SELECT {_STATUS_COLS} FROM {_STATUS_FROM} WHERE rs.message_id IN ({marks}) "
            "ORDER BY rs.message_id, rs.agent_id, rs.session_id"), list(message_ids)


async def statuses(db, message_ids: list[int]) -> dict[int, list[dict]]:
    """The status rows of the given requests, with the recipient's identity,
    grouped by message (order: agent id, stable).
    """
    out: dict[int, list[dict]] = {mid: [] for mid in message_ids}
    if not message_ids:
        return out
    rows = await db.fetchall(*_statuses_sql(message_ids))
    for r in rows:
        out[r["message_id"]].append(r)
    return out


async def statuses_via_ecriture(db, message_ids: list[int]) -> dict[int, list[dict]]:
    """The same rows as `statuses`, read on the WRITE connection, inside a
    transaction: reading back a request this request has just posted (the
    pattern of `messages.get_via_ecriture`): the read connection may hold a
    frozen snapshot and report committed rows as absent.
    """
    out: dict[int, list[dict]] = {mid: [] for mid in message_ids}
    if not message_ids:
        return out
    async with db.transaction() as con:
        cur = await con.execute(*_statuses_sql(message_ids))
        try:
            rows = [dict(r) for r in await cur.fetchall()]
        finally:
            await cur.close()
    for r in rows:
        out[r["message_id"]].append(r)
    return out


async def status_of(db, message_id: int, agent_id: int,
                    session_id: Optional[int] = None) -> Optional[dict]:
    """The request row of this identity: the session's, otherwise the whole
    agent's. A sister session does not have another session's row: only its
    own.
    """
    return await db.fetchone(
        f"SELECT rs.* FROM request_statuses rs WHERE rs.message_id = ? AND {_MY_STATUS} "
        "ORDER BY rs.session_id IS NULL LIMIT 1", (message_id, agent_id, session_id))


async def set_started(db, status_id: int, eta: Optional[int], now: str) -> bool:
    """"In progress": keeps the first time; a given estimate replaces the previous
    one. Refused (False) if the row is already finished: no going back. No
    message is written. `status_id`: the row (`status_of`).
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE request_statuses SET started_at = COALESCE(started_at, ?), "
            "eta_minutes = COALESCE(?, eta_minutes) WHERE id = ? AND done_at IS NULL",
            (now, eta, status_id))
        return cur.rowcount == 1


async def set_done(db, status_id: int, result: str, now: str) -> bool:
    """"Done", with its result line. The first "done" wins (False otherwise). No
    message is written. `status_id`: the row (`status_of`).
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE request_statuses SET done_at = ?, result = ? WHERE id = ? "
            "AND done_at IS NULL", (now, result, status_id))
        return cur.rowcount == 1


def _thread_requests_filter(thread_id: int, reads_from: int, open_only: bool) -> tuple[str, list]:
    where = "m.thread_id = ? AND m.kind = 'demande' AND m.id >= ?"
    if open_only:
        # an announcement up for grabs is open (it has no named recipient).
        where += (" AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL "
                  "AND (EXISTS (SELECT 1 FROM request_statuses rs "
                  f"WHERE rs.message_id = m.id AND rs.done_at IS NULL) OR {announcements.TO_TAKE})")
    return where, [thread_id, reads_from]


async def thread_requests(db, thread_id: int, reads_from: int, open_only: bool,
                          offset: int, limit: int) -> tuple[list[Message], int]:
    """The requests of a thread readable by the caller (id >= `reads_from`),
    chronological. "Open": at least one recipient has not finished (or an
    announcement up for grabs), and the request is not deleted. Returns (page,
    total).
    """
    where, params = _thread_requests_filter(thread_id, reads_from, open_only)
    total = (await db.fetchone(f"SELECT count(*) AS n FROM messages m WHERE {where}",
                               params))["n"]
    rows = await db.fetchall(f"SELECT {COLS} FROM {FROM} WHERE {where} "
                             "ORDER BY m.id LIMIT ? OFFSET ?", [*params, limit, offset])
    return [from_line(r) for r in rows], total


def _my_requests_filter(agent_id: int, session_id: Optional[int],
                        open_only: bool) -> tuple[str, list]:
    # THIS session's rows, plus the whole agent's.
    where = ("m.kind = 'demande' AND EXISTS (SELECT 1 FROM request_statuses rs "
             f"WHERE rs.message_id = m.id AND {_MY_STATUS}"
             + (" AND rs.done_at IS NULL)" if open_only else ")"))
    if open_only:
        # "Pending": the thread itself still open: a request of a closed or
        # archived thread no longer waits for anyone, without writing on the
        # old rows. A withdrawn request waits for nobody either.
        where += (" AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL "
                  "AND EXISTS (SELECT 1 FROM threads t "
                  "WHERE t.id = m.thread_id AND t.state = 'ouvert')")
    return where, [agent_id, session_id]


async def my_requests(db, agent_id: int, open_only: bool, offset: int,
                      limit: int,
                      session_id: Optional[int] = None) -> tuple[list[tuple[Message, dict]], int]:
    """The requests addressed to the identity (agent, session), chronological (the
    oldest has waited longest). "Open": its row is not finished. A request
    addressed to a sister session does not wait for this one. Returns (page of
    `(Message, {thread_subject, thread_type})`: the query joins the thread, not
    only the message; total). Never those of a thread where the agent is not
    admitted (scope), even with a row in the database.
    """
    where, params = _my_requests_filter(agent_id, session_id, open_only)
    thread_set = await db.fetchall(f"SELECT DISTINCT m.thread_id FROM messages m WHERE {where}",
                             params)
    refused_set = sorted(await tscope.refused_threads(db, agent_id, [r["thread_id"] for r in thread_set],
                                                session_id))
    if refused_set:
        where += f" AND m.thread_id NOT IN ({','.join('?' * len(refused_set))})"
        params = [*params, *refused_set]
    total = (await db.fetchone(f"SELECT count(*) AS n FROM messages m WHERE {where}",
                               params))["n"]
    rows = await db.fetchall(
        f"SELECT {COLS}, t.subject AS thread_subject, t.type AS thread_type "
        f"FROM {FROM} JOIN threads t ON t.id = m.thread_id WHERE {where} "
        "ORDER BY m.id LIMIT ? OFFSET ?", [*params, limit, offset])
    return [(from_line(r), {"thread_subject": r["thread_subject"],
                                "thread_type": r["thread_type"]}) for r in rows], total


# -- questions to humans, answer, withdrawal -------------------------------

# An open request addressed to a human: negative fragment (see
# `human_request_open` below) used by the sweeper and the lists. As long as
# such a request waits, the thread is not cold-closed: the user answers when
# they come, not at the sweeper's 72 h pace. The outer column (the evaluated
# thread) and the type are given by the caller.
_HUMAN_REQUEST_OPEN = (
    "SELECT 1 FROM messages q JOIN request_statuses rq ON rq.message_id = q.id "
    "JOIN agents g ON g.id = rq.agent_id "
    "WHERE q.kind = 'demande' AND q.deleted_at IS NULL AND q.withdrawn_at IS NULL "
    "AND rq.done_at IS NULL AND g.agent_type = ?")


def human_request_open(thread_ref: str, human_type: str = identities.HUMAN_TYPE) -> tuple[str, list]:
    """`NOT EXISTS (...)`: the thread designated by `thread_ref` (an SQL
    expression, e.g. `t.id` or `?`) carries NO open request addressed to a
    human. Returns (SQL fragment with the NOT EXISTS, parameters in order).
    """
    return (f"NOT EXISTS ({_HUMAN_REQUEST_OPEN} AND q.thread_id = {thread_ref})",
            [human_type])


async def human_ids_among(db, agent_ids: list[int]) -> list[int]:
    """Among `agent_ids`, those whose `agent_type` is human."""
    if not agent_ids:
        return []
    marks = ",".join("?" * len(agent_ids))
    rows = await db.fetchall(
        f"SELECT id FROM agents WHERE id IN ({marks}) AND agent_type = ?",
        [*agent_ids, identities.HUMAN_TYPE],
    )
    return [r["id"] for r in rows]


async def open_human_questions(db, thread_id: int, human_agent_ids: list[int]) -> list[Message]:
    """The still open requests in `thread_id` waiting for at least one of the
    humans `human_agent_ids` (not deleted, not withdrawn, row
    `request_statuses.done_at IS NULL`). Chronological.
    """
    if not human_agent_ids:
        return []
    marks = ",".join("?" * len(human_agent_ids))
    rows = await db.fetchall(
        f"SELECT {COLS} FROM {FROM} "
        "WHERE m.thread_id = ? AND m.kind = 'demande' "
        "AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL "
        "AND EXISTS (SELECT 1 FROM request_statuses rs "
        f"WHERE rs.message_id = m.id AND rs.done_at IS NULL AND rs.agent_id IN ({marks})) "
        "ORDER BY m.id",
        [thread_id, *human_agent_ids],
    )
    return [from_line(r) for r in rows]


async def human_recipient(db, message_id: int,
                          among: Optional[list[int]] = None) -> Optional[dict]:
    """The status row of the request addressed to a human: the one who answers and
    signs. If there are several, the first still open row (the first result
    wins); None if no human is a recipient. `parmi`, the human rows of the
    signed-in user: one does not answer in another's place.
    """
    filter_value, params = "", [message_id, identities.HUMAN_TYPE]
    if among is not None:
        filter_value = f"AND a.id IN ({','.join('?' * len(among))}) " if among else "AND 0 "
        params += list(among)
    return await db.fetchone(
        "SELECT rs.*, a.name, a.agent_type, a.repo, mc.name AS machine, "
        "(SELECT u.display_name FROM users u WHERE u.id = a.user_id) AS display_name "
        "FROM request_statuses rs JOIN agents a ON a.id = rs.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id "
        f"WHERE rs.message_id = ? AND a.agent_type = ? {filter_value}"
        "ORDER BY rs.done_at IS NOT NULL, rs.agent_id LIMIT 1", params)


async def answer_request(db, message_id: int, agent_id: int, chosen: list[int],
                         texte: str, sentence: str, now: str,
                         secret_like: Optional[list[str]] = None) -> Optional[int]:
    """A human's answer to a request, in one transaction: their status row becomes
    "done" with the readable sentence (the first result wins: None if it
    already was), the structured answer (choice, text, time, author) is stored
    on the request if it is the first, and the sentence enters the thread as a
    message signed by the human (`kind = 'message'`, `author_session` NULL: the
    schema only requires a session for system messages, which have no author at
    all). `secret_like`: the patterns declared through the escape hatch of the
    secret guard, marked on the message as for a session. Participants are
    woken by the existing delivery: the message advances
    `last_message_id`/`last_activity_at` like any agent message. Returns the id
    of the written message.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE request_statuses SET done_at = ?, result = ? "
            "WHERE message_id = ? AND agent_id = ? AND done_at IS NULL",
            (now, sentence[:300], message_id, agent_id))
        if cur.rowcount != 1:
            return None
        # The first structured answer stays the request's answer; a second
        # (another human, another row) closes its row without overwriting it.
        await con.execute(
            "UPDATE messages SET answer_options = coalesce(answer_options, ?), "
            "answer_text = coalesce(answer_text, ?), answered_at = coalesce(answered_at, ?), "
            "answered_by = coalesce(answered_by, ?) WHERE id = ?",
            (json.dumps(chosen) if chosen else None, texte or None, now, agent_id,
             message_id))
        cur = await con.execute(
            "INSERT INTO messages (thread_id, kind, author_agent, author_session, content, "
            "reply_to, secret_like, created_at) "
            "SELECT thread_id, 'message', ?, NULL, ?, id, ?, ? FROM messages WHERE id = ?",
            (agent_id, sentence, json.dumps(secret_like) if secret_like else None,
             now, message_id))
        mid = cur.lastrowid
        await con.execute(
            "UPDATE threads SET last_message_id = ?, last_activity_at = ? WHERE id = "
            "(SELECT thread_id FROM messages WHERE id = ?)", (mid, now, message_id))
    return mid


async def withdraw_request(db, message_id: int, by_agent: int, raison: str,
                           event: str, event_data: dict, content: str, now: str,
                           by_session: Optional[int] = None) -> Optional[int]:
    """Withdraws a request: marking (reason, time, author of the action: its
    author session, or the human closing an outdated question), and a system
    line notifies the thread. The withdrawal is not erased: None if the request
    was already withdrawn. Returns the system message id. The line is typed
    (`demande_retiree`, `question_close`). `content`, the text derived from the
    event, is computed by the caller (`domain/events.texte`): `db` does not
    know `domain`.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE messages SET withdrawn_reason = ?, withdrawn_at = ?, withdrawn_by = ? "
            "WHERE id = ? AND withdrawn_at IS NULL", (raison, now, by_agent, message_id))
        if cur.rowcount != 1:
            return None
        cur = await con.execute("SELECT thread_id FROM messages WHERE id = ?", (message_id,))
        tid = (await cur.fetchone())[0]
        mid = await m.insert_system(con, tid, content, now,
                                    caused_by_agent=by_agent, caused_by_session=by_session,
                                    event=event, event_data=event_data)
        # closed thread, withdrawal made without a line (`None`: already
        # withdrawn).
        return m.NO_LINE if mid is None else mid


async def open_for_humans(db, humans: Optional[list[int]] = None) -> list[dict]:
    """The open requests addressed to a human agent, for "For You" and the
    sessions route: the human's row is not finished, the request neither
    deleted nor withdrawn, the thread still open (the same rule as the open
    lists). Chronological, one row per human recipient still waiting (the
    caller deduplicates by request). `humains`, the human rows of the signed-in
    user: only their questions; None, all.
    """
    filter_value, extra = "", []
    if humans is not None:
        filter_value = (f"AND h.id IN ({','.join('?' * len(humans))}) " if humans else "AND 0 ")
        extra = list(humans)
    return await db.fetchall(
        f"SELECT {COLS}, t.subject AS thread_subject, h.id AS human_id, "
        "h.name AS human_name, hm.name AS human_machine, "
        "rh.received_at AS h_received_at, rh.started_at AS h_started_at, "
        "rh.eta_minutes AS h_eta_minutes, rh.done_at AS h_done_at "
        f"FROM {FROM} JOIN threads t ON t.id = m.thread_id "
        "JOIN request_statuses rh ON rh.message_id = m.id AND rh.done_at IS NULL "
        "JOIN agents h ON h.id = rh.agent_id AND h.agent_type = ? "
        "JOIN machines hm ON hm.id = h.machine_id "
        "WHERE m.kind = 'demande' AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL "
        f"AND t.state = 'ouvert' {filter_value}ORDER BY m.id, h.id", (identities.HUMAN_TYPE, *extra))
