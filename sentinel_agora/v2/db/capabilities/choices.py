"""The owner's choices on the inventory, and their carry-over onto what is already
declared. Split out of `db/capabilities.py`.

A choice (confirm, exclude) holds right away: in the same transaction, what the
connector had declared is bounded by the choice (an action of a tool that is no
longer confirmed becomes "no", an excluded root leaves the roots, the inventory
state follows). The computation is pure, at the caller (`services/capabilities`);
here, the read and the write inside the transaction.
"""

from __future__ import annotations

import json
from typing import Optional

from .decode_json import decode_json

_CHOICE_AS_READ = ("machine_id, kind AS genre, key AS cle, state AS etat, "
                   "decided_at AS decide_le, decided_by AS decide_par")


async def choice(db, machine_id: Optional[int] = None) -> list[dict]:
    """What the user has confirmed or excluded (all machines, or one)."""
    where, params = ("WHERE machine_id = ?", (machine_id,)) if machine_id is not None else ("", ())
    return await db.fetchall(
        f"SELECT {_CHOICE_AS_READ} FROM inventory_choices "
        f"{where} ORDER BY machine_id, kind, key", params)


async def ignored_repository_rows(db, machine_id: Optional[int] = None) -> dict[int, set[str]]:
    """`{machine_id: {key}}` of the repositories the user ignores (all machines,
    or one; table `depots_ignores`, v84).
    """
    where, params = ("WHERE machine_id = ?", (machine_id,)) if machine_id is not None else ("", ())
    out: dict[int, set[str]] = {}
    for r in await db.fetchall(f"SELECT machine_id, key AS cle FROM ignored_repositories {where}",
                              params):
        out.setdefault(r["machine_id"], set()).add(r["cle"])
    return out


async def choice_con(con, machine_id: int) -> list[dict]:
    """The choices of a machine, read INSIDE a transaction (`con`)."""
    cur = await con.execute(
        f"SELECT {_CHOICE_AS_READ} FROM inventory_choices "
        "WHERE machine_id = ? ORDER BY kind, key", (machine_id,))
    names_list = ("machine_id", "genre", "cle", "etat", "decide_le", "decide_par")
    return [dict(zip(names_list, r)) for r in await cur.fetchall()]


async def put_choice(con, machine_id: int, kind: str, key_value: str, state: str, now: str,
                      by: str) -> None:
    """The owner's choice on an inventory element (replaces the previous one),
    INSIDE the caller's transaction.
    """
    await con.execute(
        "INSERT INTO inventory_choices (machine_id, kind, key, state, decided_at, decided_by) "
        "VALUES (?,?,?,?,?,?) ON CONFLICT(machine_id, kind, key) DO UPDATE SET "
        "state = excluded.state, decided_at = excluded.decided_at, "
        "decided_by = excluded.decided_by",
        (machine_id, kind, key_value, state, now, by))


async def carry_choice(db, machine_id: int, kind: str, of_: str, to_value: str, now: str,
                         by: str) -> bool:
    """The owner's choice on `de` now holds for `vers` (same element, new key),
    unless `vers` already has its own. True if carried over.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT state FROM inventory_choices WHERE machine_id = ? AND kind = ? AND key = ?",
            (machine_id, kind, of_))
        r = await cur.fetchone()
        if r is None:
            return False
        cur = await con.execute(
            "INSERT INTO inventory_choices (machine_id, kind, key, state, decided_at, decided_by) "
            "VALUES (?,?,?,?,?,?) ON CONFLICT(machine_id, kind, key) DO NOTHING",
            (machine_id, kind, to_value, r[0], now, by[:100]))
        return cur.rowcount == 1


def host_accounts(lines, owner: Optional[int], name_value: Optional[str]) -> dict:
    """Among `lignes` (id, owner, declaration), the accounts that machine `nom` of
    `proprietaire` consumes -> {id: declaration}. Another user's account is
    never one of them, even if its declaration names a machine of the same
    name. Pure; nothing without an owner or a name.
    """
    if owner is None or not name_value:
        return {}
    return {i: d for i, p, d in lines
            if p == owner and isinstance(d, dict) and name_value in (d.get("postes") or {})}


async def machine_declarations(con, machine_id: int) -> dict:
    """The machine (its declaration), its installations and the accounts it
    consumes, INSIDE a transaction: `{machine, installations: {id: decl},
    comptes: {id: decl}}`. The accounts are those of the machine's owner.
    """
    cur = await con.execute(
        "SELECT name, capabilities, owner_user_id FROM machines WHERE id = ?", (machine_id,))
    m = await cur.fetchone()
    cur = await con.execute(
        "SELECT id, tool, capabilities FROM installations WHERE machine_id = ?", (machine_id,))
    inst = {r[0]: {"outil": r[1], "capacites": decode_json(r[2])} for r in await cur.fetchall()}
    name_value, owner = (m[0], m[2]) if m else (None, None)
    cur = await con.execute("SELECT id, owner_user_id, capabilities FROM tool_accounts "
                            "WHERE owner_user_id = ?", (owner,))
    lines = [(r[0], r[1], decode_json(r[2])) for r in await cur.fetchall()]
    return {"nom": name_value, "machine": decode_json(m[1]) if m else None, "installations": inst,
            "comptes": host_accounts(lines, owner, name_value)}


async def forget_tool_sessions(con, machine_id: int, tool: str) -> int:
    """A tool excluded by the user: what the connector had declared about its open
    sessions (the `poste` key of `sessions.capacites`) is forgotten: it no
    longer declares them. INSIDE the caller's transaction; returns the number
    of sessions touched.
    """
    cur = await con.execute(
        "UPDATE sessions SET capabilities = json_remove(capabilities, '$.poste') "
        "WHERE ended_at IS NULL AND capabilities IS NOT NULL "
        "AND json_type(capabilities, '$.poste') IS NOT NULL AND agent_id IN "
        "(SELECT id FROM agents WHERE machine_id = ? AND agent_type = ?)", (machine_id, tool))
    return cur.rowcount


async def write_declarations(con, machine_id: int, machine: Optional[dict],
                              installations: dict, account_rows: dict) -> None:
    """Writes what `declarations_de_machine` read, once bounded (only the given
    elements), INSIDE the caller's transaction.
    """
    if machine is not None:
        await con.execute("UPDATE machines SET capabilities = ? WHERE id = ?",
                          (json.dumps(machine, ensure_ascii=False), machine_id))
    for iid, decl in installations.items():
        await con.execute("UPDATE installations SET capabilities = ? WHERE id = ? AND machine_id = ?",
                          (json.dumps(decl, ensure_ascii=False), iid, machine_id))
    for cid, decl in account_rows.items():
        await con.execute(
            "UPDATE tool_accounts SET capabilities = ? WHERE id = ? AND owner_user_id = "
            "(SELECT owner_user_id FROM machines WHERE id = ?)",
            (json.dumps(decl, ensure_ascii=False), cid, machine_id))
