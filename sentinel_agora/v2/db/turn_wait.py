"""The reads of the ⏳ line (`services/turn_wait.py`)."""

from __future__ import annotations

from typing import Optional


async def message_threads(db, message_ids: list[int], agent_id: int,
                            session_id: int) -> dict[int, int]:
    """`{message_id: thread_id}` of the quoted messages the session sees: those of
    a thread where it participates (agent level, or this session). A message
    absent from the result is unknown, or outside its threads.
    """
    if not message_ids:
        return {}
    marks = ",".join("?" * len(message_ids))
    rows = await db.fetchall(
        f"SELECT m.id, m.thread_id FROM messages m WHERE m.id IN ({marks}) AND EXISTS ("
        "SELECT 1 FROM thread_participants p WHERE p.thread_id = m.thread_id "
        "AND p.agent_id = ? AND (p.session_id IS NULL OR p.session_id = ?))",
        (*message_ids, agent_id, session_id))
    return {r["id"]: r["thread_id"] for r in rows}


async def session_line(db, row_id: int, event: str, session_id: int) -> Optional[dict]:
    """The system line `event` set for the session (`caused_by_session`): `{id,
    thread_id}`, or None.
    """
    return await db.fetchone(
        "SELECT id, thread_id FROM messages WHERE id = ? AND kind = 'systeme' "
        "AND event = ? AND caused_by_session = ?", (row_id, event, session_id))
