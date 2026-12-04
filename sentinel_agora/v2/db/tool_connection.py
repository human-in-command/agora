"""The cards of a disconnected tool, in the `actions` table (type
`outil_deconnecte`, `cible_installation`, no new column). The rule is pure
(`domain/tool_connection.py`); here, its read and write. The type is never
offered to the machine (`actions_pour_poste` filters by type): it is not an
action to perform, it is an observation.
"""

from __future__ import annotations

import json
from typing import Any, Mapping, Optional

from ..domain import tool_connection as dco


async def apply_change(db, machine_id: int, item: Mapping[str, Any], now_s: str) -> dict:
    """What the tool state told by the machine does, in ONE transaction (two
    concurrent pushes do not make two cards). Returns `{outil, pris, geste,
    carte}`; `pris` false (`raison`) if the tool is not installed on this
    machine for Agora.
    """
    outil = item["outil"]
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT id FROM installations WHERE machine_id = ? AND tool = ?",
            (machine_id, outil))
        r = await cur.fetchone()
        if r is None:
            return {"outil": outil, "pris": False, "raison": "outil_non_declare"}
        inst = r[0]
        cur = await con.execute(
            "SELECT id, parameters AS parametres FROM actions WHERE type = ? AND target_installation = ? "
            "AND state = 'demandee' ORDER BY id LIMIT 1", (dco.TYPE, inst))
        r = await cur.fetchone()
        opened = {"id": r[0], "parametres": json.loads(r[1] or "{}")} if r else None
        closed = None
        if opened is None and item.get("etat") == dco.DISCONNECTED and item.get("depuis"):
            cur = await con.execute(
                "SELECT id FROM actions WHERE type = ? AND target_installation = ? "
                "AND state <> 'demandee' AND json_extract(parameters, '$.depuis') = ? "
                "ORDER BY id DESC LIMIT 1", (dco.TYPE, inst, item["depuis"]))
            r = await cur.fetchone()
            closed = r[0] if r else None
        operation, aid = dco.decide(item.get("etat"), opened, closed, item)
        if operation == "creer":
            cur = await con.execute(
                "INSERT INTO actions (type, target_installation, requester_kind, requester_handle, "
                "depth, state, parameters, requested_at) VALUES (?, ?, 'operateur', 'agora', "
                "1, 'demandee', ?, ?)",
                (dco.TYPE, inst, _json(dco.parametres(outil, item)), now_s))
            aid = cur.lastrowid
        elif operation == "rouvrir":
            cur = await con.execute("SELECT parameters AS parametres FROM actions WHERE id = ?", (aid,))
            avant = json.loads((await cur.fetchone())[0] or "{}")
            await con.execute(
                "UPDATE actions SET state = 'demandee', result = NULL, finished_at = NULL, "
                "parameters = ? WHERE id = ?", (_json(dco.parametres(outil, item, avant)), aid))
        elif operation == "completer":
            await con.execute("UPDATE actions SET parameters = ? WHERE id = ?",
                              (_json(dco.parametres(outil, item, opened["parametres"])), aid))
        elif operation == "fermer":
            await con.execute(
                "UPDATE actions SET state = 'faite', result = ?, finished_at = ? "
                "WHERE id = ? AND state = 'demandee'",
                (_json({"constate": "reconnecte", "par": "connecteur"}), now_s, aid))
    return {"outil": outil, "pris": True, "geste": operation, "carte": aid}


async def opened_ones(db) -> list[dict]:
    """The outages in progress, all machines: the card, the tool, the machine and
    its owner.
    """
    rows = await db.fetchall(
        "SELECT x.id, x.parameters AS parametres, x.requested_at AS demande_le, i.machine_id, i.tool AS outil, "
        "m.name AS machine, m.owner_user_id AS proprietaire "
        "FROM actions x JOIN installations i ON i.id = x.target_installation "
        "JOIN machines m ON m.id = i.machine_id "
        "WHERE x.type = ? AND x.state = 'demandee' ORDER BY x.id", (dco.TYPE,))
    return [{**dict(r), "parametres": json.loads(r["parametres"] or "{}")} for r in rows]


async def open_card(db, carte: int) -> Optional[dict]:
    """An outage in progress by its number: the tool, the machine and its owner
    (Reconnect, `services/reconnect.py`).
    """
    r = await db.fetchone(
        "SELECT x.id, x.parameters AS parametres, i.machine_id, i.tool AS outil, m.name AS machine, "
        "m.owner_user_id AS proprietaire FROM actions x "
        "JOIN installations i ON i.id = x.target_installation "
        "JOIN machines m ON m.id = i.machine_id "
        "WHERE x.id = ? AND x.type = ? AND x.state = 'demandee'", (carte, dco.TYPE))
    return None if r is None else {**dict(r), "parametres": json.loads(r["parametres"] or "{}")}


def _json(v: Optional[dict]) -> str:
    return json.dumps(v, ensure_ascii=False)
