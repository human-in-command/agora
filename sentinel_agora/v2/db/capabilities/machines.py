"""Machines and installations. Split out of `db/capabilities.py`.

No migration: the earlier tables are enough. The machine service declares its
installations (`installations.capabilities`: the declaration, plus `depots` and
`permission`); `installations.measured_at` is its last wait for actions (alive or
not). A spawn action targets an installation; its `resultat` carries what the
machine returned (`session_key`, `job`…) and, once the session is declared,
`session_id`.
"""

from __future__ import annotations

import json
from typing import Optional

from .decode_json import decode_json

_INSTALLATION_AS_READ = ("i.id, i.machine_id, m.name AS machine, i.tool AS outil, i.version, "
                         "i.tool_account_id AS compte_id, i.capabilities AS capacites, "
                         "i.measured_at AS mesure_le")


async def machines(db) -> list[dict]:
    rows = await db.fetchall(
        "SELECT id, name, kind, is_operator, system AS systeme, capabilities AS capacites, "
        # The Machines view only shows each one their own. Never the interface
        # machine (neither machine nor tool).
        "owner_user_id AS proprietaire FROM machines WHERE interface = 0 ORDER BY name")
    for r in rows:
        r["systeme"] = decode_json(r["systeme"])
        r["capacites"] = decode_json(r["capacites"])     # the connector
    return rows


async def put_machine(db, machine_id: int, declaration: dict) -> None:
    """What the connector declares about its machine (replaces the previous
    declaration).
    """
    await db.write("UPDATE machines SET capabilities = ? WHERE id = ?",
                   (json.dumps(declaration, ensure_ascii=False), machine_id))


async def installations(db) -> list[dict]:
    """All installations; `proprietaire`: that of their machine, to spawn only at
    one's own.
    """
    rows = await db.fetchall(
        f"SELECT {_INSTALLATION_AS_READ}, m.owner_user_id AS proprietaire "
        "FROM installations i JOIN machines m ON m.id = i.machine_id "
        "ORDER BY m.name, i.tool")
    for r in rows:
        r["capacites"] = decode_json(r["capacites"])
    return rows


async def put_installation(db, machine_id: int, tool: str, version: Optional[str],
                             declaration: dict, now: str) -> int:
    """The machine service declares a tool of its machine (replaces the previous
    declaration); returns the installation id.
    """
    decl = json.dumps(declaration, ensure_ascii=False)
    await db.write(
        "INSERT INTO installations (machine_id, tool, version, capabilities, measured_at) "
        "VALUES (?,?,?,?,?) ON CONFLICT(machine_id, tool) DO UPDATE SET "
        "version = excluded.version, capabilities = excluded.capabilities, "
        "measured_at = excluded.measured_at", (machine_id, tool, version, decl, now))
    r = await db.fetchone("SELECT id FROM installations WHERE machine_id = ? AND tool = ?",
                          (machine_id, tool))
    return r["id"]


async def host_seen(db, machine_id: int, now: str) -> None:
    """The machine service is waiting for its actions: it is alive. The wait
    probes every second; `measured_at` is only rewritten beyond
    `presence_ecrite.DELAI_S` since the last write by this process.
    """
    from ... import clock
    from ...domain import written_presence as pe
    mem, t = pe.memory(db), clock.parse(now)
    if not pe.to_write(mem.get(("poste", machine_id)), t):
        return
    mem[("poste", machine_id)] = t
    await db.write("UPDATE installations SET measured_at = ? WHERE machine_id = ? "
                   "AND capabilities IS NOT NULL", (now, machine_id))


async def installation(db, installation_id: int) -> Optional[dict]:
    r = await db.fetchone(
        f"SELECT {_INSTALLATION_AS_READ} "
        "FROM installations i JOIN machines m ON m.id = i.machine_id "
        "WHERE i.id = ?", (installation_id,))
    if r:
        r["capacites"] = decode_json(r["capacites"])
    return r


async def installation_capabilities(db, machine_id: int, tool: str) -> Optional[dict]:
    """What the connector of `machine_id` declared about tool `outil`
    (`installations.capabilities`), or None.
    """
    r = await db.fetchone("SELECT capabilities AS capacites FROM installations "
                          "WHERE machine_id = ? AND tool = ?",
                          (machine_id, tool))
    return decode_json(r["capacites"]) if r else None


async def machine_by_name(db, name_value: str, owner: int) -> Optional[dict]:
    """Machine `nom` of `proprietaire` (names are unique per owner, never searched
    alone).
    """
    r = await db.fetchone("SELECT id, name, kind, capabilities AS capacites FROM machines "
                          "WHERE name = ? AND owner_user_id = ? AND interface = 0",
                          (name_value, owner))
    if r:
        r["capacites"] = decode_json(r["capacites"])
    return r


async def machine_capabilities(db, machine_id: int) -> Optional[dict]:
    """What the machine's connector declared (`machines.capabilities`), or None. The
    connector version lives there (`connecteur.version`, compared with the
    served version in the long-poll of actions).
    """
    r = await db.fetchone("SELECT capabilities AS capacites FROM machines WHERE id = ?", (machine_id,))
    return decode_json(r["capacites"]) if r else None


async def session_capabilities(db, session_id: int) -> Optional[dict]:
    """What the connector of the session's machine declared
    (`machines.capabilities`), or None. The version is `connecteur.version`: the
    one `agora postes` shows. The machine is that of the agent
    (`agents.machine_id`), the same as the token of the call.
    """
    r = await db.fetchone(
        "SELECT m.capabilities AS capacites FROM sessions s "
        "JOIN agents a ON a.id = s.agent_id "
        "JOIN machines m ON m.id = a.machine_id WHERE s.id = ?", (session_id,))
    if r is None:
        return None
    return decode_json(r["capacites"])


async def machine_owner(db, machine_id: int) -> Optional[int]:
    """The owner of machine `machine_id`."""
    r = await db.fetchone("SELECT owner_user_id FROM machines WHERE id = ?", (machine_id,))
    return r["owner_user_id"] if r else None
