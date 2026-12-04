"""The guests of the code gateway as seen by the Network view: a grouped read,
apart from `db/passerelles` (held by the gateway).
"""

from __future__ import annotations

import json


async def seen(db, thread_set, authors, now: str) -> list[dict]:
    """The guest rows of the threads `fils` that wrote during the period (their
    agent in `auteurs`) or whose gateway is active at `now` (code consumed,
    neither revoked nor due), with their machine and THE thread they open. One
    row per guest agent (the most recent gateway).
    """
    rows = await db.fetchall(
        "SELECT a.id, a.name, a.agent_type, a.repo, a.last_seen_at, m.name AS machine, "
        "p.thread_id, p.name AS nom, p.activated_at AS active_le, p.revoked_on AS revoque_le, p.expires_on AS expire_le, p.id AS pid, p.seen_on AS vu_le, "
        "p.previous_call AS appel_prec, p.read_up_to AS lu_jusqu, "
        "(p.activated_at IS NOT NULL AND p.revoked_on IS NULL AND p.expires_on > ?) AS active "
        "FROM gateways p JOIN agents a ON a.id = p.agent_id "
        "JOIN machines m ON m.id = a.machine_id "
        "WHERE p.thread_id IN (SELECT value FROM json_each(?)) "
        "AND (p.agent_id IN (SELECT value FROM json_each(?)) "
        "OR (p.activated_at IS NOT NULL AND p.revoked_on IS NULL AND p.expires_on > ?)) "
        "ORDER BY p.id DESC",
        (now, json.dumps(sorted(thread_set)), json.dumps(sorted(authors)), now))
    out: dict[int, dict] = {}
    for r in rows:
        out.setdefault(r["id"], dict(r))
    return list(out.values())
