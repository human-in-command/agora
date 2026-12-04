"""The automatic handoff (v89): the columns and their reads. Pure rules:
`domain/releve_auto.py`; the sequence: `services/releve_auto.py`.

Columns added with ALTER (one statement per element: migration 88 -> 89 runs
them one by one in ITS transaction, a new database receives them at the end of
the full script):

- `users.releve_auto` (0/1, off by default) and `users.releve_auto_seuil`
  (tokens, NULL: the default of 300,000; bound 150,000 - 900,000): the user's
  setting, for all the sessions of their machines;
- `sessions.releve_auto_exclue` (0/1): the session's "Do not hand off
  automatically" exception; `sessions.releve_auto_refus_le`: the last refusal
  of the handoff mechanics for an automatic handoff (no new attempt for 1 h);
- `relais.declencheur` (`manuel` | `auto`, `manuel` for all earlier handoffs),
  `relais.contexte_declenche` and `relais.seuil_declenche` (the measurement and
  threshold at the time of the automatic trigger); `relais.fin_attente_le`:
  since when the end of the former one has been waiting for the end of its turn
  (wait bounded to 5 min).
"""

from __future__ import annotations

import json

from typing import Iterable, Optional

from ..domain import auto_successor as dra

SQL_V89 = (
    "ALTER TABLE users ADD COLUMN releve_auto INTEGER NOT NULL DEFAULT 0 "
    "CHECK (releve_auto IN (0, 1))",
    "ALTER TABLE users ADD COLUMN releve_auto_seuil INTEGER CHECK (releve_auto_seuil IS NULL "
    f"OR releve_auto_seuil BETWEEN {dra.THRESHOLD_MIN} AND {dra.THRESHOLD_MAX})",
    "ALTER TABLE sessions ADD COLUMN releve_auto_exclue INTEGER NOT NULL DEFAULT 0 "
    "CHECK (releve_auto_exclue IN (0, 1))",
    "ALTER TABLE sessions ADD COLUMN releve_auto_refus_le TEXT",
    "ALTER TABLE relais ADD COLUMN declencheur TEXT NOT NULL DEFAULT 'manuel' "
    "CHECK (declencheur IN ('manuel', 'auto'))",
    "ALTER TABLE relais ADD COLUMN contexte_declenche INTEGER",
    "ALTER TABLE relais ADD COLUMN seuil_declenche INTEGER",
    "ALTER TABLE relais ADD COLUMN fin_attente_le TEXT",
    "CREATE INDEX ix_relais_auto ON relais(demande_le) WHERE declencheur = 'auto'",
)

# What the migration adds, for its safeguards.
COLUMNS_V89 = {"users": ("releve_auto", "releve_auto_seuil"),
                "sessions": ("releve_auto_exclue", "releve_auto_refus_le"),
                "relais": ("declencheur", "contexte_declenche", "seuil_declenche",
                           "fin_attente_le")}


# -- the setting
# --------------------------------------------------------------------------------

async def setting(db, user_id: Optional[int]) -> dict:
    """The user's setting (`{actif, seuil, on_quota}`, the defaults without one)."""
    if user_id is None:
        return dra.setting(False, None)
    r = await db.fetchone("SELECT auto_successor AS releve_auto, auto_successor_threshold AS releve_auto_seuil, "
                          "auto_switch_on_quota AS on_quota FROM users WHERE id = ?",
                          (user_id,))
    return dra.setting(r["releve_auto"] if r else False, r["releve_auto_seuil"] if r else None,
                       r["on_quota"] if r else False)


async def poser(db, user_id: int, *, actif: Optional[bool] = None,
                seuil: Optional[int] = None, on_quota: Optional[bool] = None) -> None:
    sets, args = [], []
    if actif is not None:
        sets.append("auto_successor = ?")
        args.append(1 if actif else 0)
    if seuil is not None:
        sets.append("auto_successor_threshold = ?")
        args.append(int(seuil))
    if on_quota is not None:
        sets.append("auto_switch_on_quota = ?")
        args.append(1 if on_quota else 0)
    if sets:
        await db.write(f"UPDATE users SET {', '.join(sets)} WHERE id = ?", (*args, user_id))


# -- the session
# ------------------------------------------------------------------------------

async def state_session(db, session_id: int) -> dict:
    """`{exclue, refus_le}` of the session (exclue: False if unknown)."""
    r = await db.fetchone("SELECT auto_successor_excluded AS releve_auto_exclue, "
                          "auto_successor_refused_at AS releve_auto_refus_le "
                          "FROM sessions WHERE id = ?", (session_id,))
    return {"exclue": bool(r and r["releve_auto_exclue"]),
            "refus_le": r["releve_auto_refus_le"] if r else None}


async def already_relayed(db, session_id: int, *, open_one: bool = True) -> bool:
    """Does the session have a `fait` handoff (it is the former one, whatever its
    trigger), and, with `ouverte`, is it not yet terminated: handed off, it
    awaits its end (soft, or its marking).
    """
    r = await db.fetchone("SELECT 1 FROM handoffs r JOIN sessions s ON s.id = r.session_id "
                          "WHERE r.session_id = ? AND r.state = 'fait'"
                          + (" AND s.ended_at IS NULL" if open_one else "") + " LIMIT 1",
                          (session_id,))
    return r is not None


async def excluded_rows(db, session_ids: Iterable[int]) -> set[int]:
    """The sessions that carry the exception, among `session_ids`."""
    ids = sorted(set(session_ids))
    if not ids:
        return set()
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(f"SELECT id FROM sessions WHERE id IN ({marks}) "
                             "AND auto_successor_excluded = 1", tuple(ids))
    return {r["id"] for r in rows}


async def exclure(db, session_id: int, exclue: bool) -> None:
    await db.write("UPDATE sessions SET auto_successor_excluded = ? WHERE id = ?",
                   (1 if exclue else 0, session_id))


async def record_refusal(db, session_id: int, now: str) -> None:
    await db.write("UPDATE sessions SET auto_successor_refused_at = ? WHERE id = ?",
                   (now, session_id))


# -- anti-loop
# ---------------------------------------------------------------------------

async def last_auto_at(db) -> Optional[str]:
    """The last automatic handoff requested, all sessions."""
    r = await db.fetchone("SELECT max(requested_at) AS le FROM handoffs WHERE trigger = 'auto'")
    return r["le"] if r else None


async def feedback_of(db, session_id: int) -> Optional[str]:
    """If the session is a successor: when it said it came back (its first message
    in a thread after the transfer), failing that the end of its handoff. None:
    it is not a successor.
    """
    r = await db.fetchone(
        "SELECT r.done_at AS fait_le, (SELECT min(m.created_at) FROM messages m "
        "WHERE m.author_session = r.successor_session AND m.kind IN ('message', 'demande') "
        "AND m.deleted_at IS NULL AND m.created_at >= r.done_at) AS retour_le "
        "FROM handoffs r WHERE r.successor_session = ? AND r.state = 'fait' "
        "ORDER BY r.id DESC LIMIT 1",
        (session_id,))
    if r is None:
        return None
    return r["retour_le"] or r["fait_le"]


async def last_ones(db, session_id: int, n: int = 5) -> list[dict]:
    """The latest handoffs of the session (it is the former one), most recent
    first: `{id, etat, declencheur, abandonne_le}`.
    """
    rows = await db.fetchall("SELECT id, state AS etat, trigger AS declencheur, "
                             "abandoned_at AS abandonne_le FROM handoffs "
                             "WHERE session_id = ? ORDER BY id DESC LIMIT ?", (session_id, n))
    return [dict(r) for r in rows]


async def last_abandonment_at(db, session_id: int) -> Optional[str]:
    r = await db.fetchone("SELECT max(abandoned_at) AS le FROM handoffs WHERE session_id = ? "
                          "AND state = 'abandonne'", (session_id,))
    return r["le"] if r else None


async def of_day(db, proprietaire: Optional[int], depuis: str) -> int:
    """The automatic handoffs requested since `depuis` (midnight) for the sessions
    of `proprietaire`: the "today" counter.
    """
    if proprietaire is None:
        return 0
    r = await db.fetchone("SELECT count(*) AS n FROM handoffs WHERE trigger = 'auto' "
                          "AND owner = ? AND requested_at >= ?", (proprietaire, depuis))
    return int(r["n"]) if r else 0


async def sessions_open_of(db, proprietaire: int) -> list[int]:
    """The ids of the owner's open sessions (ownership carried by the agent's
    machine, like `db/capabilities/sessions.py`).
    """
    rows = await db.fetchall(
        "SELECT s.id FROM sessions s "
        "JOIN agents a ON a.id = s.agent_id "
        "JOIN machines m ON m.id = a.machine_id "
        "WHERE s.ended_at IS NULL AND m.owner_user_id = ? ORDER BY s.id",
        (proprietaire,))
    return [r["id"] for r in rows]


async def sessions_with_human(db, session_ids: Iterable[int]) -> set[int]:
    """Among `session_ids`, those participating at session level in at least one
    open (non-archived) thread where a human also appears. Allows giving
    priority no. 1 to coordinators at the wall (100 %) and shedding sub-agents
    first in preventive mode, in a single SQL query.
    """
    ids = sorted({int(i) for i in (session_ids or ()) if i is not None})
    if not ids or db is None or not hasattr(db, "fetchall"):
        return set()
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(
        "SELECT DISTINCT tp.session_id "
        "FROM thread_participants tp "
        "JOIN threads t ON t.id = tp.thread_id "
        "JOIN thread_participants tph ON tph.thread_id = t.id "
        "JOIN agents ah ON ah.id = tph.agent_id "
        f"WHERE tp.session_id IN ({marks}) "
        "AND t.state = 'ouvert' AND t.archived_at IS NULL "
        "AND ah.agent_type = 'humain'",
        tuple(ids),
    )
    return {int(r["session_id"]) for r in rows if r.get("session_id") is not None}


async def sessions_activity_for_failover(db, session_ids: Iterable[int]) -> dict[int, dict]:
    """Activity snapshot of `session_ids` in a single query for warm-cache
    credit failover: `activity_state`, `last_own_message_at` (latest non-system
    message authored by the session) and `last_incoming_at` (latest real
    message or ringing wake-up from someone else in an open, non-archived
    thread where the session participates at session level).
    """
    ids = sorted({int(i) for i in (session_ids or ()) if i is not None})
    if not ids or db is None or not hasattr(db, "fetchall"):
        return {}
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(
        "SELECT s.id AS session_id, s.activity_state, "
        "(SELECT max(m.created_at) FROM messages m "
        " WHERE m.author_session = s.id AND m.kind <> 'systeme' "
        " AND m.deleted_at IS NULL) AS last_own_message_at, "
        "(SELECT max(m.created_at) "
        " FROM thread_participants tp "
        " JOIN threads t ON t.id = tp.thread_id "
        " JOIN messages m ON m.thread_id = tp.thread_id "
        " WHERE tp.session_id = s.id "
        " AND t.state = 'ouvert' AND t.archived_at IS NULL "
        " AND m.deleted_at IS NULL AND m.archived_at IS NULL "
        " AND m.id >= tp.reads_from "
        " AND (m.author_session IS NULL OR m.author_session <> s.id) "
        " AND (m.kind <> 'systeme' OR (m.event = 'reveil' AND m.caused_by_session IS NULL))"
        ") AS last_incoming_at "
        f"FROM sessions s WHERE s.id IN ({marks})",
        tuple(ids),
    )
    return {
        int(r["session_id"]): {
            "activity_state": r.get("activity_state"),
            "last_own_message_at": r.get("last_own_message_at"),
            "last_incoming_at": r.get("last_incoming_at"),
        }
        for r in rows
        if r.get("session_id") is not None
    }


# -- the soft end
# ----------------------------------------------------------------------------

async def set_pending_end(db, relais_id: int, now: str) -> None:
    await db.write("UPDATE handoffs SET wait_ends_at = ? WHERE id = ? AND wait_ends_at IS NULL",
                   (now, relais_id))


async def pending_ends(db) -> list[dict]:
    """The completed handoffs whose former session is awaiting its end (soft end)."""
    rows = await db.fetchall("SELECT id, session_id, successor_session AS releve_session, "
                             "wait_ends_at AS fin_attente_le FROM handoffs "
                             "WHERE state = 'fait' AND end_mode IS NULL "
                             "AND wait_ends_at IS NOT NULL ORDER BY id")
    return [dict(r) for r in rows]


async def pending_ends_among(db, session_ids: list[int]) -> set[int]:
    """Those of these sessions whose soft end is waiting (`fin_en_attente_de`, in
    one query for a send of measurements).
    """
    rows = await db.fetchall(
        "SELECT session_id FROM handoffs WHERE session_id IN (SELECT value FROM json_each(?)) "
        "AND state = 'fait' AND end_mode IS NULL AND wait_ends_at IS NOT NULL",
        (json.dumps(session_ids),))
    return {r["session_id"] for r in rows}


async def pending_end_of(db, session_id: int) -> Optional[dict]:
    r = await db.fetchone("SELECT id, session_id, successor_session AS releve_session, "
                          "wait_ends_at AS fin_attente_le FROM handoffs "
                          "WHERE session_id = ? AND state = 'fait' AND end_mode IS NULL "
                          "AND wait_ends_at IS NOT NULL ORDER BY id DESC LIMIT 1",
                          (session_id,))
    return dict(r) if r else None


async def take_end(db, relais_id: int) -> bool:
    """Takes the awaited end of the former session, once (the sweeper and the
    reception of measurements may cross there): true for the first.
    """
    async with db.transaction() as con:
        cur = await con.execute("UPDATE handoffs SET wait_ends_at = NULL WHERE id = ? "
                                "AND state = 'fait' AND end_mode IS NULL "
                                "AND wait_ends_at IS NOT NULL", (relais_id,))
        return cur.rowcount == 1
