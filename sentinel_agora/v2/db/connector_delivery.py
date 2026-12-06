"""Who delivers a session: its machine's connector, once it has claimed it
(migration v26). The pure meaning and sorting live in `domain/connector_delivery.py`,
the assembly in `services/connector_delivery.py`.

Two columns of `sessions`, at the end of the table (plus the two of the
blockage, `SQL_V99`):
- `livreur`: `connecteur` once claimed, NULL otherwise ("not claimed yet";
  before migration v28, the default was the value `relais`, name of the old
  delivering process: any read comparing it to `connecteur` now reads NULL the
  same way);
- `livreur_le`: the time of the last claim (the machine stream derives from it
  "a session has just been claimed, re-read your list").

On the machine, only the holder of the session's delivery lock claims it,
through `POST /v2/poste/sessions/{id}/livreur`.

A new database receives these statements after the full schema
(`schema.full_sql`): the shape of the production database, migrated to v28.
"""

from __future__ import annotations

from typing import Iterable, Optional

CONNECTOR = "connecteur"
# Value admitted by `poser_livreur` (a claim): NULL is never set explicitly, it
# is the default as long as no connector has taken it.
DELIVERERS = (CONNECTOR,)

# (column, definition): `livreur` without a default (NULL: not claimed yet,
# since migration v28; before, `relais`).
COLUMNS = (
    ("livreur", "TEXT CHECK (livreur IS NULL OR livreur = 'connecteur')"),
    ("livreur_le", "TEXT"),
)
ALTERS = tuple(f"ALTER TABLE sessions ADD COLUMN {c} {d}" for c, d in COLUMNS)
SCHEMA = "".join(stmt + ";\n" for stmt in ALTERS)

# (v99) The delivery of a session blocked by a definitive refusal of its
# connector's guard ("never gemini outside a git repository…"): the reason,
# said in the machine stream (field `bloque`), and since when. NULL: nothing
# blocks.
SQL_V99 = (
    "ALTER TABLE sessions ADD COLUMN livraison_bloquee TEXT CHECK (livraison_bloquee IS NULL "
    "OR length(livraison_bloquee) BETWEEN 1 AND 200)",
    "ALTER TABLE sessions ADD COLUMN livraison_bloquee_a TEXT",
)


_COLS = ("s.id AS session_id, s.agent_id, s.code, s.session_key, s.adapter, s.wake_mode, "
         "s.started_at, s.ended_at, s.end_reason, s.inbox_msg_cursor, s.inbox_bc_cursor, "
         "s.push_paused_at, s.deliverer AS livreur, s.deliverer_at AS livreur_le, s.delivery_blocked AS livraison_bloquee, "
         "a.machine_id, a.agent_type")
_FROM = "FROM sessions s JOIN agents a ON a.id = s.agent_id"


async def sessions(db, session_ids: Iterable[int]) -> dict[int, dict]:
    """The requested sessions (what is needed to sort a connector request:
    machine, end, delivering process, cursors, pause), by id.
    """
    ids = sorted({int(i) for i in session_ids})
    if not ids:
        return {}
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(f"SELECT {_COLS} {_FROM} WHERE s.id IN ({marks})", tuple(ids))
    return {r["session_id"]: r for r in rows}


async def session(db, session_id: int) -> Optional[dict]:
    return (await sessions(db, [session_id])).get(int(session_id))


async def set_deliverer(db, session_id: int, livreur: str, now: str) -> None:
    """The session is from now on served by `livreur` (claim)."""
    if livreur not in DELIVERERS:
        raise ValueError(f"unknown deliverer: {livreur!r}")
    await db.write("UPDATE sessions SET deliverer = ?, deliverer_at = ? WHERE id = ?",
                   (livreur, now, session_id))


async def claimed_since(db, machine_id: int, depuis: str,
                              except_value: Iterable[int] = ()) -> list[int]:
    """The open sessions of the machine claimed by the connector since `depuis`
    (ISO), excluding `sauf`: the current stream does not serve them yet, it
    returns so that the connector re-reads its list.
    """
    rows = await db.fetchall(
        f"SELECT s.id {_FROM} WHERE a.machine_id = ? AND s.ended_at IS NULL "
        "AND s.deliverer = 'connecteur' AND s.deliverer_at >= ? ORDER BY s.id",
        (machine_id, depuis))
    excluded_rows = {int(x) for x in except_value}
    return [r["id"] for r in rows if r["id"] not in excluded_rows]
