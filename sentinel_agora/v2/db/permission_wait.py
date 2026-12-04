"""The cards of a pending permission, in the `actions` table (type
`permission_attente`, no new column). The rule is pure
(`domain/permission_wait.py`); here, its read and write.
"""

from __future__ import annotations

import json
from typing import Optional

from ..domain import permission_wait as dpa
from . import communs
from .capabilities.decode_json import decode_json


async def apply_change(db, session_id: int, etat: Optional[str], bucket_key: Optional[str],
                    permission: Optional[dpa.Permission], now, now_s: str,
                    seuil_min: float) -> dict:
    """What an activity send does with the session's cards, in ONE transaction
    (two concurrent sends do not make two cards): the cards of a finished
    blockage closed (`faite`, the description erased), the card of the current
    blockage created if it lasts long enough and never had one, its description
    set if missing. Returns `{fermees, creee}`.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT id, json_extract(parameters, '$.depuis') AS depuis, "
            "json_extract(parameters, '$.description') AS description, parameters AS parametres "
            "FROM actions WHERE type = ? AND target_session = ? AND state = 'demandee'",
            (dpa.TYPE, session_id))
        opened_ones = [dict(zip([d[0] for d in cur.description], r)) for r in await cur.fetchall()]
        already = False
        if bucket_key is not None:
            cur = await con.execute(
                "SELECT 1 FROM actions WHERE type = ? AND target_session = ? "
                "AND json_extract(parameters, '$.depuis') = ? LIMIT 1",
                (dpa.TYPE, session_id, bucket_key))
            already = await cur.fetchone() is not None
        close_all, create = dpa.decide(etat, bucket_key, opened_ones, already, now, seuil_min)
        for aid in close_all:
            await _close(con, aid, "faite", {"constate": "reprise", "par": "agora"}, now_s)
        created = None
        if create:
            params = {"depuis": bucket_key, "outil": permission.outil if permission else None,
                      "description": permission.description if permission else None}
            cur = await con.execute(
                "INSERT INTO actions (type, target_session, requester_kind, requester_handle, "
                "depth, state, parameters, requested_at) VALUES (?, ?, 'operateur', 'agora', "
                "1, 'demandee', ?, ?)",
                (dpa.TYPE, session_id, json.dumps(params, ensure_ascii=False), now_s))
            created = cur.lastrowid
        elif permission is not None and permission.description:
            # The connector read the command after the fact: the card takes it.
            for o in opened_ones:
                if o["depuis"] == bucket_key and not o["description"] and o["id"] not in close_all:
                    params = {**json.loads(o["parametres"] or "{}"),
                              "outil": permission.outil, "description": permission.description}
                    await con.execute("UPDATE actions SET parameters = ? WHERE id = ?",
                                      (json.dumps(params, ensure_ascii=False), o["id"]))
    return {"fermees": close_all, "creee": created}


async def _close(con, action_id: int, etat: str, resultat: dict, now_s: str) -> bool:
    """Closes a still open card and erases its description (the command: content
    of the conversation, no longer useful once the blockage is over).
    """
    cur = await con.execute(
        "UPDATE actions SET state = ?, result = ?, finished_at = ?, "
        "parameters = json_remove(parameters, '$.description') "
        "WHERE id = ? AND type = ? AND state = 'demandee'",
        (etat, json.dumps(resultat, ensure_ascii=False), now_s, action_id, dpa.TYPE))
    return cur.rowcount == 1


async def marquer_vue(db, action_id: int, by: str, now_s: str) -> bool:
    """"Seen" on the card. It leaves "For You" but stays open (and keeps the
    command) as long as the blockage lasts: the session's thread still shows
    it. False: already seen, or already closed.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE actions SET parameters = json_set(parameters, '$.vue', json(?)) "
            "WHERE id = ? AND type = ? AND state = 'demandee' "
            "AND json_extract(parameters, '$.vue') IS NULL",
            (json.dumps({"par": by, "le": now_s}, ensure_ascii=False), action_id, dpa.TYPE))
        return cur.rowcount == 1


async def close_all(db, action_id: int, etat: str, resultat: dict, now_s: str) -> bool:
    async with db.transaction() as con:
        return await _close(con, action_id, etat, resultat, now_s)


async def thread_waits(db, thread_id: int) -> list[dict]:
    """The open sessions of the thread (session row, or their agent's) whose last
    stated activity is a permission wait, with what is needed to name them and
    their owner. Staleness (a silent machine) is judged afterwards, by
    `domain/activity.vue_activite`.
    """
    marked = ",".join("?" * len(dpa.PERMISSION_DETAILS))
    rows = await db.fetchall(
        "SELECT s.id, s.code, s.role, s.ended_at, s.capabilities AS capacites, s.activity_state AS activite_etat, "
        "s.activity_detail AS activite_detail, s.activity_since AS activite_depuis, s.activity_at AS activite_le, a.agent_type, a.name, "
        f"m.name AS machine, {communs.PROPRIETAIRE_AGENT} AS proprietaire "
        f"{communs.SESSIONS_AGENTS_MACHINES} "
        "WHERE s.ended_at IS NULL AND s.activity_state = ? "
        f"AND s.activity_detail IN ({marked}) "
        "AND EXISTS (SELECT 1 FROM thread_participants p WHERE p.thread_id = ? "
        "AND p.agent_id = s.agent_id AND (p.session_id IS NULL OR p.session_id = s.id)) "
        "ORDER BY s.activity_since, s.id",
        (dpa.AWAITS, *dpa.PERMISSION_DETAILS, thread_id))
    return [{**dict(r), "capacites": decode_json(r["capacites"])} for r in rows]


async def open_of_finished_sessions(db) -> list[dict]:
    """The open cards whose session has ended."""
    return await db.fetchall(
        "SELECT x.id, s.ended_at FROM actions x JOIN sessions s ON s.id = x.target_session "
        "WHERE x.type = ? AND x.state = 'demandee' AND s.ended_at IS NOT NULL", (dpa.TYPE,))
