"""The activity of sessions and their tokens: the `sessions` columns (the current
state) and the per-minute table `activite_minutes` (the timeline), kept for
`domain.activity.GARDE_MINUTES_J` days.
"""

from __future__ import annotations

from typing import Mapping, Optional

from ..clock import format_dt
from ..domain import activity as da
from . import communs
from .capabilities.decode_json import decode_json

_STATE_NAMES = ", ".join(f"'{e}'" for e in da.STATES)
_INTEGER = "INTEGER CHECK ({c} IS NULL OR {c} >= 0)"

# v71: additive. The current-state columns, NULL until something is said.
SQL_V71 = (
    f"ALTER TABLE sessions ADD COLUMN activite_etat TEXT CHECK (activite_etat IS NULL OR "
    f"activite_etat IN ({_STATE_NAMES}))",
    f"ALTER TABLE sessions ADD COLUMN activite_detail TEXT CHECK (activite_detail IS NULL OR "
    f"length(activite_detail) BETWEEN 1 AND {da.DETAIL_MAX})",
    "ALTER TABLE sessions ADD COLUMN activite_depuis TEXT",
    "ALTER TABLE sessions ADD COLUMN activite_le TEXT",
    *(f"ALTER TABLE sessions ADD COLUMN tokens_{k} " + _INTEGER.format(c=f"tokens_{k}")
      for k in da.TOKEN_FIELDS),
    "ALTER TABLE sessions ADD COLUMN tokens_le TEXT",
    """CREATE TABLE activite_minutes (
    session_id  INTEGER NOT NULL REFERENCES sessions(id),
    minute      TEXT NOT NULL CHECK (length(minute) = 17),
    travail_s   INTEGER NOT NULL DEFAULT 0 CHECK (travail_s >= 0),
    entree      INTEGER NOT NULL DEFAULT 0 CHECK (entree >= 0),
    sortie      INTEGER NOT NULL DEFAULT 0 CHECK (sortie >= 0),
    cache_lu    INTEGER NOT NULL DEFAULT 0 CHECK (cache_lu >= 0),
    cache_ecrit INTEGER NOT NULL DEFAULT 0 CHECK (cache_ecrit >= 0),
    requetes    INTEGER NOT NULL DEFAULT 0 CHECK (requetes >= 0),
    PRIMARY KEY (session_id, minute)
) STRICT""",
    "CREATE INDEX activite_minutes_minute ON activite_minutes(minute)",
)
TABLES_V71 = ("activite_minutes",)
COLUMNS_V71 = (
    "activite_etat", "activite_detail", "activite_depuis", "activite_le",
    *(f"tokens_{k}" for k in da.TOKEN_FIELDS), "tokens_le",
)

_COLS_MINUTE = ("travail_s", *da.TOKEN_FIELDS)
# The token columns of `sessions`, in the order of `da.TOKEN_FIELDS`, read back
# under the names the services use.
_SESSION_TOKEN_COLUMNS = ("tokens_input", "tokens_output", "tokens_cache_read",
                          "tokens_cache_write", "tokens_request_count")


def _token_columns(prefix: str = "") -> str:
    return ", ".join(f"{prefix}{column} AS tokens_{key}"
                     for column, key in zip(_SESSION_TOKEN_COLUMNS, da.TOKEN_FIELDS))

# The names the per-minute table gives them, in the same order.
_MINUTE_TABLE_COLUMNS = ("working_seconds", "input", "output", "cache_read", "cache_write",
                         "requests")
_MINUTE_SUMS = ", ".join(f"sum({column}) AS {key}"
                         for column, key in zip(_MINUTE_TABLE_COLUMNS, _COLS_MINUTE))


def _tokens_of(row: Mapping) -> Optional[da.Tokens]:
    if row.get("tokens_le") is None:
        return None
    return da.Tokens(*(row.get(f"tokens_{k}") or 0 for k in da.TOKEN_FIELDS[:4]),
                     requetes=row.get("tokens_requetes"))


async def _base_conversation(con, session_id: int) -> Optional[da.Tokens]:
    """The last reading of another session of the same conversation (same agent,
    same `session_key`: a relaunch), None if there is none.
    """
    cur = await con.execute(
        "SELECT p.tokens_input AS tokens_entree, p.tokens_output AS tokens_sortie, p.tokens_cache_read AS tokens_cache_lu, p.tokens_cache_write AS tokens_cache_ecrit, "
        "p.tokens_request_count AS tokens_requetes, p.tokens_at AS tokens_le FROM sessions s JOIN sessions p "
        "ON p.agent_id = s.agent_id AND p.session_key = s.session_key AND p.id <> s.id "
        "WHERE s.id = ? AND s.session_key IS NOT NULL AND p.tokens_at IS NOT NULL "
        "ORDER BY p.tokens_at DESC LIMIT 1", (session_id,))
    r = await cur.fetchone()
    return _tokens_of(dict(zip([d[0] for d in cur.description], r))) if r else None


async def put(db, session_id: int, activity_row: Optional[da.Activity],
                tokens: Optional[da.Tokens], now) -> dict:
    """The send of a session, in ONE transaction: the previous state read, the
    time worked and the token difference put into the per-minute table, then
    the current state replaced. An absent block leaves its columns. Returns
    `{minutes, base}`: the minutes touched, and whether the tokens reset the
    base (a counter going backwards).

    The first send is poured in whole, except for a relaunch (same agent, same
    `session_key`, hence same transcript and same cumulative counters): its
    base is the last reading of the conversation's previous session, otherwise
    everything would be counted twice.
    """
    at = format_dt(now)
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT activity_state AS activite_etat, activity_at AS activite_le, tokens_input AS tokens_entree, tokens_output AS tokens_sortie, tokens_cache_read AS tokens_cache_lu, "
            "tokens_cache_write AS tokens_cache_ecrit, tokens_request_count AS tokens_requetes, tokens_at AS tokens_le FROM sessions WHERE id = ?",
            (session_id,))
        r = await cur.fetchone()
        before_value = dict(zip([d[0] for d in cur.description], r)) if r else {}
        work = {}
        if activity_row is not None:
            work = da.credited_work(before_value.get("activite_etat"), before_value.get("activite_le"), now)
        gap = None
        if tokens is not None:
            base = _tokens_of(before_value)
            if base is None:
                base = await _base_conversation(con, session_id)
            gap = da.gaps(base, tokens)
        lines = da.minute_lines(work, gap, now)
        for m, v in lines.items():
            vals = [v.get(k, 0) for k in _COLS_MINUTE]
            await con.execute(
                "INSERT INTO activity_minutes (session_id, minute, "
                f"{', '.join(_MINUTE_TABLE_COLUMNS)}) "
                f"VALUES (?, ?, {', '.join('?' * len(_COLS_MINUTE))}) "
                "ON CONFLICT (session_id, minute) DO UPDATE SET "
                + ", ".join(f"{c} = {c} + excluded.{c}" for c in _MINUTE_TABLE_COLUMNS),
                (session_id, m, *vals))
        # One UPDATE for both blocks: every statement of a transaction is a round trip
        # through the event loop while the write lock is held.
        sets, args = [], []
        if activity_row is not None:
            sets.append("activity_state = ?, activity_detail = ?, activity_since = ?, activity_at = ?")
            args += [activity_row.etat, activity_row.detail, activity_row.depuis, at]
            if activity_row.detail == "job de fond":
                # A background job is not a turn: the session is not "busy"
                # (the connector reported it in a turn).
                sets.append("in_turn = 0")
        if tokens is not None:
            sets.append("tokens_input = ?, tokens_output = ?, tokens_cache_read = ?, "
                        "tokens_cache_write = ?, tokens_request_count = ?, tokens_at = ?")
            args += [tokens.entree, tokens.sortie, tokens.cache_lu, tokens.cache_ecrit,
                     tokens.requetes, at]
        if sets:
            await con.execute(f"UPDATE sessions SET {', '.join(sets)} WHERE id = ?",
                              (*args, session_id))
    return {"minutes": sorted(lines), "base": tokens is not None and gap is None}


async def sessions_ouvertes(db) -> list[dict]:
    """The open sessions, with their activity, counters and what is needed to name
    them, by machine then agent.
    """
    rows = await db.fetchall(
        "SELECT s.id, s.code, s.role, s.ended_at, s.capabilities AS capacites, s.activity_state AS activite_etat, "
        "s.activity_detail AS activite_detail, s.activity_since AS activite_depuis, s.activity_at AS activite_le, "
        + _token_columns("s.") + ", s.tokens_at AS tokens_le, "
        "s.in_turn AS en_tour, s.measured_at AS mesure_le, a.agent_type, a.name, a.repo, m.name AS machine, "
        f"{communs.PROPRIETAIRE_AGENT} AS proprietaire {communs.SESSIONS_AGENTS_MACHINES} "
        "WHERE s.ended_at IS NULL ORDER BY m.name, a.name, s.id")
    out = []
    for r in rows:
        r = dict(r)
        r["capacites"] = decode_json(r.get("capacites"))
        out.append(r)
    return out


async def sums_since(db, minute_min: str, session_ids: list[int]) -> dict[int, dict]:
    """Per session, the sum of the per-minute table since `minute_min`."""
    ids = sorted(set(session_ids))
    if not ids:
        return {}
    rows = await db.fetchall(
        f"SELECT session_id, {_MINUTE_SUMS}"
        f" FROM activity_minutes WHERE minute >= ? AND session_id IN ({','.join('?' * len(ids))}) "
        "GROUP BY session_id", (minute_min, *ids))
    return {r["session_id"]: dict(r) for r in rows}


async def history(db, minute_min: str, step_min: int) -> list[dict]:
    """The per-minute table since `minute_min`, SUMMED per session and per slice
    of `pas_min` minutes (`minute`: the first of the slice, which
    `domain/activity.tranches` puts in the same one), with what is needed to
    name the session (open or ended); by machine, agent, session and minute.

    Before, all the minute rows went into Python, joined one by one: the 7-day
    timeline held a reader for 1.2 s and the loop for 1 s. `INDEXED BY`:
    without it SQLite scans the whole table (30 days) to group by session, even
    for the last hour.
    """
    rows = await db.fetchall(
        "SELECT am.*, s.code, s.role, s.ended_at, a.agent_type, a.name, m.name AS machine, "
        f"{communs.PROPRIETAIRE_AGENT} AS proprietaire "
        f"FROM (SELECT session_id, min(minute) AS minute, {_MINUTE_SUMS} "
        "      FROM activity_minutes INDEXED BY activite_minutes_minute "
        "      WHERE minute >= ? "
        "      GROUP BY session_id, (strftime('%s', minute) - strftime('%s', ?)) / ?) am "
        "JOIN sessions s ON s.id = am.session_id "
        f"{communs.JOINT_AGENT_DE_SESSION} "
        "ORDER BY m.name, a.name, am.session_id, am.minute",
        (minute_min, minute_min, step_min * 60))
    return [dict(r) for r in rows]


async def purger(db, minute_max: str) -> int:
    """Removes the minutes older than `minute_max`; returns their number."""
    async with db.transaction() as con:
        cur = await con.execute("DELETE FROM activity_minutes WHERE minute < ?", (minute_max,))
        return cur.rowcount


async def open_summary(db) -> list[dict]:
    """Light summary of the open sessions (without decoding `capacites`), to
    compute the real-time fingerprint `activite_rev` of `/v2/ui/recents`.
    """
    rows = await db.fetchall(
        "SELECT s.id, s.activity_state AS activite_etat, s.activity_detail AS activite_detail, s.activity_at AS activite_le, s.in_turn AS en_tour, s.measured_at AS mesure_le, "
        f"a.agent_type, {communs.PROPRIETAIRE_AGENT} AS proprietaire "
        f"{communs.SESSIONS_AGENTS_MACHINES} WHERE s.ended_at IS NULL ORDER BY s.id")
    return [dict(r) for r in rows]


async def token_values(db, session_id: int) -> Optional[dict]:
    """The current token counters of a session (`tokens_*`, `tokens_le`), for
    `agora contexte`.
    """
    return await db.fetchone(
        "SELECT " + _token_columns()
        + ", tokens_at AS tokens_le FROM sessions WHERE id = ?", (session_id,))
