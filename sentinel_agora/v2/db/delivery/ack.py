"""The "received" acknowledgement: advances a session's inbox cursor, the thread
and request receipts. See `db/delivery/__init__.py` for the overview of the
package.

No receipt in a thread where the identity is not admitted (`boite.hors_portee`,
the delivery guard): neither thread, request nor delivery. The inbox cursor
itself advances: what the inbox did not serve is not to be returned. Without a
refused thread (the normal case), nothing is added to the SQL.
"""

from .inbox import out_of_scope, except_threads


async def max_ids(db) -> tuple[int, int]:
    row = await db.fetchone(
        "SELECT (SELECT coalesce(max(id), 0) FROM messages) AS msg, "
        "(SELECT coalesce(max(id), 0) FROM breadcrumbs) AS bc")
    return row["msg"], row["bc"]


async def set_blockage(db, session_id: int, raison, now: str) -> None:
    """Sets (reason) or lifts (NULL) the delivery blockage of a session: what its
    connector said in the stream (`bloque`, empty string to lift). Rewrites
    nothing when it does not change.
    """
    valeur = (raison or "").strip()[:200] or None
    if valeur is None:
        await db.write("UPDATE sessions SET delivery_blocked = NULL, delivery_blocked_at = NULL "
                       "WHERE id = ? AND delivery_blocked IS NOT NULL", (session_id,))
    else:
        await db.write("UPDATE sessions SET delivery_blocked = ?, "
                       "delivery_blocked_at = COALESCE(delivery_blocked_at, ?) "
                       "WHERE id = ? AND (delivery_blocked IS NULL OR delivery_blocked != ?)",
                       (valeur, now, session_id, valeur))


async def acknowledge(db, session_id: int, agent_id: int, upto_msg: int, upto_bc: int,
                      mode: str, now: str) -> tuple[int, int]:
    """Advances the session's inbox cursor up to (upto_msg, upto_bc), never moving
    it back (a late acknowledgement returns nothing again), and sets in the
    same transaction:
    - `thread_receipts.received_upto` of each touched thread (maximum, with the
      mode);
    - `request_statuses.received_*` of the requests addressed to the session
      (or to the whole agent), if not already done: the first receipt wins;
    - `breadcrumbs.received_*` of the covered delivery entries.
    Returns the cursor stored after the acknowledgement.
    """
    # The refused threads, read before the transaction from the delivery cursor
    # of that time (it only advances: a superset of those after).
    before_value = await db.fetchone("SELECT inbox_bc_cursor FROM sessions WHERE id = ?",
                              (session_id,))
    excluded_ones = await out_of_scope(db, agent_id, before_value["inbox_bc_cursor"] if before_value else 0,
                                session_id)
    m_except, mids = except_threads("m.thread_id", excluded_ones)
    b_except, bids = except_threads("thread_id", excluded_ones, without_thread=True)
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT inbox_msg_cursor, inbox_bc_cursor FROM sessions WHERE id = ?", (session_id,))
        old_msg, old_bc = await cur.fetchone()
        new_msg, new_bc = max(old_msg, upto_msg), max(old_bc, upto_bc)
        if new_msg > old_msg:
            # The touched threads: those where the identity (agent, session) is
            # a participant (agent level or precise session), messages visible
            # (from reads_from) in the acknowledged range.
            await con.execute(
                "INSERT INTO thread_receipts (session_id, thread_id, received_upto, "
                "received_at, mode) "
                "SELECT ?, m.thread_id, max(m.id), ?, ? FROM messages m "
                "JOIN thread_participants p ON p.thread_id = m.thread_id AND p.agent_id = ? "
                "AND (p.session_id IS NULL OR p.session_id = ?) "
                f"WHERE m.id > ? AND m.id <= ? AND m.id >= p.reads_from {m_except}"
                "GROUP BY m.thread_id "
                "ON CONFLICT (session_id, thread_id) DO UPDATE SET "
                "  received_at = CASE WHEN excluded.received_upto > received_upto "
                "                     THEN excluded.received_at ELSE received_at END, "
                "  mode = CASE WHEN excluded.received_upto > received_upto "
                "              THEN excluded.mode ELSE mode END, "
                "  received_upto = max(received_upto, excluded.received_upto)",
                (session_id, now, mode, agent_id, session_id, old_msg, new_msg, *mids))
            await _requests_received(
                con, session_id, agent_id, mode, now,
                "message_id > ? AND message_id <= ? AND message_id IN (SELECT m.id "
                "FROM messages m JOIN thread_participants p ON p.thread_id = m.thread_id "
                "AND p.agent_id = ? AND (p.session_id IS NULL OR p.session_id = ?) "
                f"WHERE m.id > ? AND m.id <= ? AND m.id >= p.reads_from {m_except})",
                (old_msg, new_msg, agent_id, session_id, old_msg, new_msg, *mids))
        if new_bc > old_bc:
            await con.execute(
                "UPDATE breadcrumbs SET received_at = ?, received_mode = ? "
                "WHERE to_agent = ? AND (to_session IS NULL OR to_session = ?) "
                f"AND id > ? AND id <= ? AND received_at IS NULL {b_except}",
                (now, mode, agent_id, session_id, old_bc, new_bc, *bids))
        await con.execute(
            "UPDATE sessions SET inbox_msg_cursor = ?, inbox_bc_cursor = ?, last_read_at = ? "
            "WHERE id = ?", (new_msg, new_bc, now, session_id))
    return new_msg, new_bc


async def _requests_received(con, session_id: int, agent_id: int, mode: str, now: str,
                             where: str, params: tuple) -> None:
    """Setting "received" on the requests addressed to the identity
    (`request_statuses` of the session, or of the whole agent), unique for the
    inbox acknowledgement and the welcome sheet: the first receipt wins
    (`received_at IS NULL`), with the mode and the session that received them.
    """
    await con.execute(
        "UPDATE request_statuses SET received_at = ?, received_mode = ?, received_session = ? "
        "WHERE agent_id = ? AND (session_id IS NULL OR session_id = ?) "
        f"AND received_at IS NULL AND {where}",
        (now, mode, session_id, agent_id, session_id, *params))


async def mark_requests_received(db, session_id: int, agent_id: int, message_ids: list[int],
                                 mode: str, now: str) -> None:
    """The "received" of requests shown outside the inbox (welcome sheet): same
    setting as the acknowledgement, by message identifiers, outside the refused
    threads.
    """
    if not message_ids:
        return
    marks = ",".join("?" * len(message_ids))
    excluded_ones = await out_of_scope(db, agent_id, 0, session_id)
    m_except, mids = except_threads("m.thread_id", excluded_ones)
    where = f"message_id IN ({marks})"
    if m_except:
        where += (f" AND message_id IN (SELECT m.id FROM messages m "
                  f"WHERE m.id IN ({marks}) {m_except})")
    async with db.transaction() as con:
        await _requests_received(con, session_id, agent_id, mode, now, where,
                                 (*message_ids, *(message_ids + mids if m_except else ())))
