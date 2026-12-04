"""A tool disconnected on a machine. The rule is pure
(`domain/tool_connection.py`), the write in `db/tool_connection.py`; this
service plugs them in:
- `PUT /v2/poste/connexions` (`du_poste`): the state of each tool, on every
  beat of the connector, opens, completes or closes the card;
- "For You" (`pour_toi`): the outages of the user's machines;
- the pulse and the write response (`par_outil`): the sessions of the tool cut
  off on that machine are `injoignable` (unreachable), with the reason.
"""

from __future__ import annotations

from typing import Optional

from .. import clock
from ..db import tool_connection as cdb
from ..domain import tool_connection as dco
from ..domain import ownership
from ..domain import reconnect as dr
from . import reconnect as reconnect_svc


async def du_poste(db, machine_id: int, items: list[dict]) -> dict:
    """The connection state of the machine's tools, as told by its connector."""
    now_s = clock.now()
    return {"connexions": [await cdb.apply_change(db, machine_id, it, now_s) for it in items]}


def seen_card(r: dict, now, user_id: Optional[int] = None) -> dict:
    """The card; `reconnectable` (the Reconnect button) and `reconnexion`, the
    flow in progress or just finished on that machine (never with the code).
    """
    p = r["parametres"]
    return {"reconnectable": bool(p.get("reconnexion")) and dr.reconnectable_tool(r["outil"]),
            "reconnexion": reconnect_svc.du_poste(r["machine_id"], r["outil"], user_id),
            "id": r["id"], "type": dco.TYPE, "outil": r["outil"],
            "outil_nom": dco.tool_name(r["outil"]), "machine": r["machine"],
            "depuis": p.get("depuis") or r["demande_le"], "raison": p.get("raison"),
            "en_attente": p.get("en_attente"),
            "texte": dco.card_sentence(r["outil"], r["machine"], p.get("depuis") or r["demande_le"],
                                      p.get("en_attente"), now),
            "consigne": dco.instruction(r["outil"], r["machine"]),
            "demande_le": r["demande_le"]}


async def pour_toi(db, *, user_id: Optional[int]) -> list[dict]:
    """The outages in progress on the user's machines, the oldest first."""
    now = clock.now_dt()
    out = [seen_card(r, now, user_id) for r in ownership.their_own(user_id, await cdb.opened_ones(db))]
    return sorted(out, key=lambda c: c["depuis"] or "")


async def by_tool(db) -> dict[tuple[int, str], dict]:
    """The outages in progress, by `(machine_id, outil)`: `{texte, depuis, outil,
    machine}`: what the pulse and the write response say about a session of
    that tool on that machine.
    """
    now = clock.now_dt()
    out = {}
    for r in await cdb.opened_ones(db):
        depuis = r["parametres"].get("depuis") or r["demande_le"]
        out[(r["machine_id"], r["outil"])] = {
            "texte": dco.text_value(r["outil"], r["machine"], depuis, now),
            "depuis": depuis, "outil": r["outil"], "machine": r["machine"]}
    return out
