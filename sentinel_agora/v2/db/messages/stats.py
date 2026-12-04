"""Message statistics: Network view and overview. Split out of `db/messages.py`.

The single period of the home screen: one read of the counted messages of the
window, the aggregation (counts per thread and per session, series per slice)
is done at the caller, not one query per thread.
"""

from typing import Optional

from .messages import COUNTED


def _among(column: str, among: Optional[list[int]]) -> tuple[str, list]:
    """The bound of the threads the caller sees (`parmi`, their visible threads);
    None, no bound.
    """
    if among is None:
        return "", []
    return (f" AND {column} IN ({','.join('?' * len(among))})" if among else " AND 0"), \
        list(among)

# -- overview ------------------------------------------------


async def window_rows(db, since: str) -> list[dict]:
    """The counted messages since `since`: `thread_id`, `author_session`,
    `author_agent`, `created_at`: everything else (volumes, slices, latest) is
    derived. A single query (read every 20 s). `author_agent` serves humans:
    their messages have no session (`author_session` NULL), their volume is
    counted per agent.
    """
    return await db.fetchall(
        "SELECT thread_id, author_session, author_agent, created_at FROM messages "
        f"WHERE {COUNTED} AND created_at >= ?", (since,))


async def first_message_at(db, among: Optional[list[int]] = None) -> Optional[str]:
    """The time of the first counted message: the "forever" bound of the overview.
    `parmi`: in these threads.
    """
    bound, bparams = _among("thread_id", among)
    row = await db.fetchone("SELECT min(created_at) AS at FROM messages "
                            f"WHERE {COUNTED}{bound}", bparams)
    return row["at"] if row else None


async def threads_totals(db, thread_ids: list[int]) -> dict[int, int]:
    """Counted messages of each thread, all time (the "in total" of a thread
    sheet), one query for all the threads of a period.
    """
    if not thread_ids:
        return {}
    marks = ",".join("?" * len(thread_ids))
    rows = await db.fetchall(
        "SELECT thread_id, count(*) AS n FROM messages "
        f"WHERE {COUNTED} AND thread_id IN ({marks}) GROUP BY thread_id", thread_ids)
    return {r["thread_id"]: r["n"] for r in rows}


async def threads_message_counts(db, thread_ids: list[int]) -> dict[int, int]:
    """All the messages of each thread (system and tombstones included), one query
    for all the threads of a page: the total shown by the interface list
    (Threads screen): the number `SELECT count(*)` returns.
    """
    if not thread_ids:
        return {}
    marks = ",".join("?" * len(thread_ids))
    rows = await db.fetchall(
        f"SELECT thread_id, count(*) AS n FROM messages WHERE thread_id IN ({marks}) "
        "GROUP BY thread_id", thread_ids)
    return {r["thread_id"]: r["n"] for r in rows}


async def threads_author_volumes(db, thread_ids: list[int]) -> dict[tuple[int, int], int]:
    """Messages per (thread, author agent), one query for all the threads of a
    page: each participant's speaking volume (Threads screen). System messages
    have no author: they weigh on nobody.
    """
    if not thread_ids:
        return {}
    marks = ",".join("?" * len(thread_ids))
    rows = await db.fetchall(
        f"SELECT thread_id, author_agent AS agent_id, count(*) AS n FROM messages "
        f"WHERE thread_id IN ({marks}) AND author_agent IS NOT NULL "
        "GROUP BY thread_id, author_agent", thread_ids)
    return {(r["thread_id"], r["agent_id"]): r["n"] for r in rows}


async def threads_last3(db, thread_ids: list[int]) -> dict[int, list[dict]]:
    """The 3 latest counted messages of each thread (overview sheet), one query:
    the `summary` if it exists, otherwise the content (the caller truncates
    it); the author session by its code, the author agent by its name when
    there is no session (a human: `author_code` NULL, `author_name` carries
    their name). Most recent first.
    """
    if not thread_ids:
        return {}
    marks = ",".join("?" * len(thread_ids))
    rows = await db.fetchall(
        "SELECT x.id, x.thread_id, x.created_at, x.summary, x.content, sc.code AS author_code, "
        "       ag.name AS author_name "
        "FROM (SELECT m.id, m.thread_id, m.created_at, m.summary, m.content, "
        "             m.author_session, m.author_agent, "
        "             row_number() OVER (PARTITION BY m.thread_id ORDER BY m.id DESC) AS rn "
        f"      FROM messages m WHERE {COUNTED} AND m.thread_id IN ({marks})) x "
        "LEFT JOIN sessions sc ON sc.id = x.author_session "
        "LEFT JOIN agents ag ON ag.id = x.author_agent "
        "WHERE rn <= 3 ORDER BY x.thread_id, x.id DESC", thread_ids)
    out: dict[int, list[dict]] = {}
    for r in rows:
        out.setdefault(r.pop("thread_id"), []).append(r)
    return out
