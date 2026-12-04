"""Session measurements. Split out of `db/capabilities.py`."""

from __future__ import annotations

import json
from typing import Optional


def _set_one(conn, session_id: int, m, host: Optional[dict], now: str) -> Optional[dict]:
    """The statements of a session, on the writer's sqlite3 connection."""
    if host is not None:
        conn.execute(
            "UPDATE sessions SET capabilities = json_set(coalesce(capabilities, '{}'), '$.poste', "
            "json(?)) WHERE id = ?", (json.dumps(host, ensure_ascii=False), session_id))
    if m is None:
        return None
    before_value = conn.execute(
        "SELECT context_used AS contexte_utilise, measured_at AS mesure_le FROM sessions WHERE id = ?", (session_id,)).fetchone()
    en_tour = None if m.en_tour is None else int(bool(m.en_tour))
    # A session whose activity says "background job" is not in a turn, whatever
    # the measurement says (Claude Code: `shell`).
    conn.execute(
        "UPDATE sessions SET model = ?, context_used = ?, context_max = ?, "
        "in_turn = CASE WHEN activity_detail = 'job de fond' AND ? = 1 THEN 0 ELSE ? END, "
        "measured_at = ?, measured_for = ?, reasoning = ?, "
        "nature = ?, metric_state = ?, metric_reason = ? WHERE id = ?",
        (m.modele, m.contexte_utilise, m.contexte_max, en_tour, en_tour, now, m.mesure_du,
         m.raisonnement, m.nature, m.etat, m.raison, session_id))
    return {"contexte_utilise": before_value[0], "mesure_le": before_value[1]} if before_value else None


def _set_batch(conn, sends: list, now: str) -> tuple[list, Optional[Exception]]:
    """One session after another, each under its savepoint: the one that fails
    does not undo the previous ones (the error is returned, and raised after
    commit).
    """
    earlier_values: list = []
    for session_id, m, host in sends:
        conn.execute("SAVEPOINT mesure")
        try:
            earlier_values.append(_set_one(conn, session_id, m, host, now))
        except Exception as e:  # noqa: BLE001 — raised again by the caller
            conn.execute("ROLLBACK TO mesure")
            conn.execute("RELEASE mesure")
            return earlier_values, e
        conn.execute("RELEASE mesure")
    return earlier_values, None


async def set_mesures(db, sends: list, now: str) -> list[Optional[dict]]:
    """The measurements of a machine send: `envois` = [(session_id, measurement or
    None, declaration)]. Each measurement REPLACES the last one of its session
    (a state, not a journal); returns, in order, the previous one
    (`contexte_utilise`, `mesure_le`) to observe a compaction, None without a
    measurement. `now`: the reception; `mesure_du`: when the value was taken,
    as told by the machine (None: the age falls back on the reception);
    `raisonnement`; `nature`/`etat`/`raison`: the measurement contract. The
    declaration (`poste` key of `sessions.capacites`) is written with the
    measurement.

    ONE transaction and a single pass through the writer's thread for the whole
    send: before, one transaction per session (47 sessions: 47 takes of the
    write lock and as many commits).
    """
    if not sends:
        return []
    async with db.transaction() as con:
        earlier_values, error = await con._execute(_set_batch, con._conn, sends, now)
    if error is not None:
        raise error
    return earlier_values
