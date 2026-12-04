"""The silent sessions of the user's threads (the query moved out of
`routes/ui.py`). The rule (threshold, exclusions) is pure:
`domain/silent_sessions.py`.

One row per (open thread where a human participates, open agent session
participating in it). A session participates through its own row (session
level), or through the row of its whole agent (historical participant); in the
latter case only if it has already written in the thread: a sister session
working elsewhere is not reminded for a thread it never carried.
"""

from __future__ import annotations

from . import identities

_SQL = (
    "SELECT t.id AS thread_id, t.subject, s.id AS session_id, s.code, s.role, "
    "s.started_at, s.push_paused_at, s.presence, s.pulse_state, "
    "a.name, mc.name AS machine, mc.owner_user_id AS proprietaire, "
    "max(CASE WHEN p.session_id IS NOT NULL THEN p.joined_at END) AS joined_at, "
    "(SELECT max(m.created_at) FROM messages m WHERE m.thread_id = t.id "
    " AND m.author_session = s.id AND m.kind IN ('message','demande') "
    " AND m.deleted_at IS NULL) AS dernier_message_at, "
    "(SELECT max(m.created_at) FROM messages m JOIN agents h ON h.id = m.author_agent "
    " WHERE m.thread_id = t.id AND h.agent_type = :humain "
    " AND m.kind IN ('message','demande') AND m.deleted_at IS NULL) AS dernier_humain_at, "
    "EXISTS (SELECT 1 FROM messages m JOIN request_statuses r ON r.message_id = m.id "
    " JOIN agents h ON h.id = r.agent_id AND h.agent_type = :humain "
    " WHERE m.thread_id = t.id AND m.author_session = s.id AND m.kind = 'demande' "
    " AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL AND r.done_at IS NULL) AS attend_humain "
    "FROM threads t "
    "JOIN thread_participants p ON p.thread_id = t.id "
    "JOIN agents a ON a.id = p.agent_id AND a.agent_type <> :humain "
    "JOIN machines mc ON mc.id = a.machine_id "
    "JOIN sessions s ON s.agent_id = a.id AND s.ended_at IS NULL "
    " AND (s.id = p.session_id OR (p.session_id IS NULL AND EXISTS ("
    "  SELECT 1 FROM messages m2 WHERE m2.thread_id = t.id AND m2.author_session = s.id))) "
    "WHERE t.state = 'ouvert' AND EXISTS (SELECT 1 FROM thread_participants hp "
    " JOIN agents ha ON ha.id = hp.agent_id WHERE hp.thread_id = t.id "
    " AND ha.agent_type = :humain) "
    "GROUP BY t.id, s.id ORDER BY t.id, s.id")


async def lines(db) -> list[dict]:
    return await db.fetchall(_SQL, {"humain": identities.HUMAN_TYPE})
