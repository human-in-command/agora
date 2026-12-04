"""The permission requests, in the `actions` table (type `permission_demande`, no
new column). The rules are pure (`domain/permission_request.py`); here, their
read and write, and the audit log of each request and answer.
"""

from __future__ import annotations

import json
from typing import Optional

from . import communs
from ..domain import permission_request as dpd

_COLS = ("x.id, x.state AS etat, x.parameters AS parametres, x.result AS resultat, x.target_session AS cible_session, x.requested_at AS demande_le, x.finished_at AS fini_le, "
         "s.ended_at AS session_ended_at, s.code AS session_code, s.role AS session_role, "
         "a.name, a.agent_type, m.name AS machine, m.id AS machine_id, "
         f"{communs.PROPRIETAIRE_AGENT} AS proprietaire")
_JOINED = f"FROM actions x JOIN sessions s ON s.id = x.target_session {communs.JOINT_AGENT_DE_SESSION}"


def _line(r) -> Optional[dict]:
    if r is None:
        return None
    d = dict(r)
    d["parametres"] = json.loads(d["parametres"] or "{}")
    d["resultat"] = json.loads(d["resultat"]) if d.get("resultat") else None
    return d


async def journaliser(con, now: str, action: str, *, actor_kind: str,
                      actor_user_id: Optional[int], for_whom: Optional[int], session_id: Optional[int],
                      object_id: int, details: dict) -> None:
    """A line of the audit log (§ 6): who, when, what, from which address
    (`details.ip` for an answer).
    """
    await con.execute(
        "INSERT INTO audit_log (at, actor_kind, actor_user_id, actor_session_id, "
        "on_behalf_of_user_id, action, object_type, object_id, details) "
        "VALUES (?, ?, ?, ?, ?, ?, 'action', ?, ?)",
        (now, actor_kind, actor_user_id, session_id, for_whom, action, object_id,
         json.dumps(details, ensure_ascii=False, sort_keys=True)))


async def by_request_id(db, machine_id: int, demande_id: str) -> Optional[dict]:
    """Request `demande_id` of a session of machine `machine_id` (None otherwise:
    another machine's does not exist for it).
    """
    return _line(await db.fetchone(
        f"SELECT {_COLS} {_JOINED} WHERE x.type = ? AND m.id = ? "
        "AND json_extract(x.parameters, '$.demande_id') = ? ORDER BY x.id DESC LIMIT 1",
        (dpd.TYPE, machine_id, demande_id)))


async def by_id(db, action_id: int) -> Optional[dict]:
    return _line(await db.fetchone(f"SELECT {_COLS} {_JOINED} WHERE x.type = ? AND x.id = ?",
                                    (dpd.TYPE, action_id)))


async def create(db, d: dpd.PermissionRequest, *, machine_id: int, machine: str, handle: str,
                proprietaire: Optional[int], now: str) -> tuple[dict, bool]:
    """Sets the request (one transaction); returns (row, created). The same
    `demande_id` already set by this machine returns the existing row, writing
    nothing (the connector replays its send).
    """
    async with db.transaction() as con:
        cur = await con.execute(
            f"SELECT {_COLS} {_JOINED} WHERE x.type = ? AND m.id = ? "
            "AND json_extract(x.parameters, '$.demande_id') = ? LIMIT 1",
            (dpd.TYPE, machine_id, d.demande_id))
        r = await cur.fetchone()
        if r is not None:
            return _line(dict(zip([c[0] for c in cur.description], r))), False
        params = {**d.parametres(machine), "machine_id": machine_id}
        cur = await con.execute(
            "INSERT INTO actions (type, target_session, requester_kind, requester_handle, "
            "depth, state, parameters, requested_at) VALUES (?, ?, 'operateur', ?, 1, "
            "'demandee', ?, ?)",
            (dpd.TYPE, d.session_id, handle[:200], json.dumps(params, ensure_ascii=False), now))
        aid = cur.lastrowid
        await journaliser(con, now, "permission.demande", actor_kind="service", actor_user_id=None,
                          for_whom=proprietaire, session_id=d.session_id, object_id=aid,
                          details={"demande_id": d.demande_id, "session_id": d.session_id,
                                   "machine": machine, "outil": d.outil, "commande": d.command,
                                   "entree_sha256": d.entree_sha256, "options": list(d.options),
                                   "depuis": d.depuis, "expire_le": d.expire_le})
    return await by_id(db, aid), True


async def close_all(db, action_id: int, etat: str, resultat: dict, now: str, *,
                 audit: dict) -> bool:
    """Closes a still open request (the first wins: False if it no longer was).
    `etat`: that of the request (`autorisee`…); the input and command are
    erased from the card (kept in the journal). `audit`: `{action, actor_kind,
    actor_user_id, pour, details}`.
    """
    table_state = "faite" if etat in (dpd.ALLOWED_STATE, dpd.DENIED_STATE) else "annulee"
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE actions SET state = ?, result = ?, finished_at = ?, "
            "parameters = json_remove(parameters, '$.entree', '$.commande') "
            "WHERE id = ? AND type = ? AND state = 'demandee'",
            (table_state, json.dumps({**resultat, "etat": etat}, ensure_ascii=False), now,
             action_id, dpd.TYPE))
        if cur.rowcount != 1:
            return False
        await journaliser(con, now, audit["action"], actor_kind=audit["actor_kind"],
                          actor_user_id=audit.get("actor_user_id"), for_whom=audit.get("pour"),
                          session_id=audit.get("session_id"), object_id=action_id,
                          details={**audit.get("details", {}), "etat": etat})
        return True


async def mark_delivered(db, action_id: int, now: str) -> None:
    """The answer has been handed to the connector (the first time only)."""
    await db.write(
        "UPDATE actions SET result = json_set(result, '$.livree_le', ?) "
        "WHERE id = ? AND type = ? AND result IS NOT NULL "
        "AND json_extract(result, '$.livree_le') IS NULL", (now, action_id, dpd.TYPE))


async def open_of_session(db, session_id: int) -> list[dict]:
    return [_line(r) for r in await db.fetchall(
        f"SELECT {_COLS} {_JOINED} WHERE x.type = ? AND x.target_session = ? "
        "AND x.state = 'demandee'", (dpd.TYPE, session_id))]


async def to_sweep(db, now: str) -> list[dict]:
    """The open requests whose session has ended or whose deadline has passed."""
    return [_line(r) for r in await db.fetchall(
        f"SELECT {_COLS} {_JOINED} WHERE x.type = ? AND x.state = 'demandee' "
        "AND (s.ended_at IS NOT NULL OR json_extract(x.parameters, '$.expire_le') <= ?)",
        (dpd.TYPE, now))]
