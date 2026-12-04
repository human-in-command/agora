"""Availabilities (glossary): the `availabilities` table and what is read from it.
The rules live in `domain/availability.py`; this module decides nothing.

One row per availability of an agent to a team:
- `direction`: the direction (`listen`, `open`, `both`); no consumption limit;
- `expires_at`: optional (format of `clock`);
- `granted_by`: the owner of the agent who granted it; `revoked_at`,
  `revoked_by`: its withdrawal (the row stays, for the trace);
- `liaison_session_id`: the session that holds it, set when the spawned session
  declares itself, or designated among the agent's open sessions.

A single non-withdrawn row per (agent, team): the partial unique index. The
table is attached to a table carrying a scope (`teams`) and to an agent that
has an owner (that of its machine).
"""

from __future__ import annotations

from typing import Iterable, Optional

from ..domain import availability as dd

SQL_V39 = (
    """CREATE TABLE availabilities (
    id                 INTEGER PRIMARY KEY,
    agent_id           INTEGER NOT NULL REFERENCES agents(id),
    team_id            INTEGER NOT NULL REFERENCES teams(id),
    direction          TEXT NOT NULL CHECK (direction IN ('listen','open','both')),
    expires_at         TEXT,
    granted_by         INTEGER NOT NULL REFERENCES users(id),
    granted_at         TEXT NOT NULL,
    updated_at         TEXT,
    revoked_at         TEXT,
    revoked_by         INTEGER REFERENCES users(id),
    liaison_session_id INTEGER REFERENCES sessions(id),
    CHECK ((revoked_at IS NULL) = (revoked_by IS NULL))
) STRICT""",
    "CREATE UNIQUE INDEX ux_availabilities_active ON availabilities(agent_id, team_id) "
    "WHERE revoked_at IS NULL",
    "CREATE INDEX ix_availabilities_team ON availabilities(team_id) WHERE revoked_at IS NULL",
    "CREATE INDEX ix_availabilities_liaison ON availabilities(liaison_session_id) "
    "WHERE liaison_session_id IS NOT NULL",
)

TABLES_V39 = ("availabilities",)

# Is the agent's owner (that of its machine) still a member of the team?
# (`domain/availability.active`, rule 8.)
_COLS = ("av.id, av.agent_id, av.team_id, av.direction, av.expires_at, av.revoked_at, "
         "av.liaison_session_id, av.granted_by, av.granted_at, av.updated_at, "
         "mc.owner_user_id AS proprietaire, "
         "EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = av.team_id "
         "AND tm.user_id = mc.owner_user_id) AS owner_member")
_FROM = ("availabilities av JOIN agents a ON a.id = av.agent_id "
         "JOIN machines mc ON mc.id = a.machine_id")


async def _read(x, sql: str, params=()) -> list[dict]:
    if hasattr(x, "fetchall"):  # Database
        return await x.fetchall(sql, params)
    cur = await x.execute(sql, params)  # connection of a transaction
    try:
        return [dict(r) for r in await cur.fetchall()]
    finally:
        await cur.close()


def availability_row_of(r: dict) -> dd.Availability:
    return dd.Availability(id=r["id"], agent_id=r["agent_id"], team_id=r["team_id"],
                          direction=r["direction"], expires_at=r["expires_at"],
                          revoked_at=r["revoked_at"],
                          liaison_session_id=r["liaison_session_id"],
                          owner_member=bool(r["owner_member"]))


async def unremoved_of_agents(x, agent_ids: Iterable[int]) -> dict[int, list[dd.Availability]]:
    """Agent -> its non-withdrawn availabilities (active or expired)."""
    ids = sorted({a for a in agent_ids if a is not None})
    if not ids:
        return {}
    rows = await _read(x, f"SELECT {_COLS} FROM {_FROM} WHERE av.revoked_at IS NULL "
                          f"AND av.agent_id IN ({','.join('?' * len(ids))})", tuple(ids))
    out: dict[int, list] = {}
    for r in rows:
        out.setdefault(r["agent_id"], []).append(availability_row_of(r))
    return out


async def unremoved(x) -> dict[int, list[dd.Availability]]:
    """All the non-withdrawn availabilities, by agent (the table is small: one row
    per agent and team).
    """
    rows = await _read(x, f"SELECT {_COLS} FROM {_FROM} WHERE av.revoked_at IS NULL")
    out: dict[int, list] = {}
    for r in rows:
        out.setdefault(r["agent_id"], []).append(availability_row_of(r))
    return out


async def of_the_session(x, session_id: int) -> list[dd.Availability]:
    """The non-withdrawn availabilities this session holds."""
    rows = await _read(x, f"SELECT {_COLS} FROM {_FROM} WHERE av.revoked_at IS NULL "
                          "AND av.liaison_session_id = ?", (session_id,))
    return [availability_row_of(r) for r in rows]


async def is_liaison(x, session_id: Optional[int]) -> bool:
    """Does this session hold (or has it held) an availability? A withdrawn
    liaison remains a liaison: it spawns nothing either.
    """
    if session_id is None:
        return False
    rows = await _read(x, "SELECT 1 FROM availabilities WHERE liaison_session_id = ? LIMIT 1",
                       (session_id,))
    return bool(rows)


async def line(x, availability_id: int) -> Optional[dict]:
    rows = await _read(x, f"SELECT {_COLS} FROM {_FROM} WHERE av.id = ?", (availability_id,))
    return rows[0] if rows else None


async def active_of(x, agent_id: int, team_id: int) -> Optional[dict]:
    """The non-withdrawn availability of this agent to this team."""
    rows = await _read(x, f"SELECT {_COLS} FROM {_FROM} WHERE av.revoked_at IS NULL "
                          "AND av.agent_id = ? AND av.team_id = ?", (agent_id, team_id))
    return rows[0] if rows else None


async def of_the_team(x, team_id: int) -> list[dict]:
    """The non-withdrawn availabilities of a team, with the agent name, its owner
    and the liaison state, never the machine ("Team agents").
    """
    return await _read(
        x, f"SELECT {_COLS}, a.name AS agent_name, u.login AS owner_login, "
           "u.display_name AS owner_name, s.ended_at AS liaison_ended "
           f"FROM {_FROM} JOIN users u ON u.id = mc.owner_user_id "
           "LEFT JOIN sessions s ON s.id = av.liaison_session_id "
           "WHERE av.revoked_at IS NULL AND av.team_id = ? ORDER BY a.name, av.id", (team_id,))


async def of_owner(x, user_id: int) -> list[dict]:
    """The non-withdrawn availabilities of the agents of this user."""
    return await _read(
        x, f"SELECT {_COLS}, a.name AS agent_name, mc.name AS machine, t.name AS team_name, "
           "o.name AS organization, s.code AS liaison_code, s.role AS liaison_role, "
           "s.ended_at AS liaison_ended "
           f"FROM {_FROM} JOIN teams t ON t.id = av.team_id "
           "JOIN organizations o ON o.id = t.organization_id "
           "LEFT JOIN sessions s ON s.id = av.liaison_session_id "
           "WHERE av.revoked_at IS NULL AND mc.owner_user_id = ? ORDER BY av.id", (user_id,))


async def expired_ones(x, now: str) -> list[int]:
    """The non-withdrawn availabilities whose expiry has passed."""
    rows = await _read(x, "SELECT id FROM availabilities WHERE revoked_at IS NULL "
                          "AND expires_at IS NOT NULL AND expires_at <= ? ORDER BY id", (now,))
    return [r["id"] for r in rows]


async def create(con, agent_id: int, team_id: int, direction: str, expires_at: Optional[str],
                granted_by: int, now: str, liaison_session_id: Optional[int]) -> int:
    cur = await con.execute(
        "INSERT INTO availabilities (agent_id, team_id, direction, expires_at, granted_by, "
        "granted_at, liaison_session_id) VALUES (?, ?, ?, ?, ?, ?, ?)",
        (agent_id, team_id, direction, expires_at, granted_by, now, liaison_session_id))
    return cur.lastrowid


async def edit(con, availability_id: int, direction: str, expires_at: Optional[str],
                   now: str, liaison_session_id: Optional[int]) -> None:
    await con.execute(
        "UPDATE availabilities SET direction = ?, expires_at = ?, updated_at = ?, "
        "liaison_session_id = ? WHERE id = ? AND revoked_at IS NULL",
        (direction, expires_at, now, liaison_session_id, availability_id))


async def remove(con, availability_id: int, by: int, now: str) -> bool:
    cur = await con.execute(
        "UPDATE availabilities SET revoked_at = ?, revoked_by = ? "
        "WHERE id = ? AND revoked_at IS NULL", (now, by, availability_id))
    return cur.rowcount == 1


async def remove_from_owner(con, user_id: int, by: int, now: str, *,
                                  team_id: Optional[int] = None,
                                  org_id: Optional[int] = None) -> list[dict]:
    """The owner leaves team `team_id` (or all those of organization `org_id`):
    their non-withdrawn availabilities to those teams are withdrawn
    (`revoked_at`, `revoked_by`), inside the caller's transaction. Returns the
    withdrawn rows, with the agent and team names.
    """
    teams = "?" if team_id is not None else "SELECT id FROM teams WHERE organization_id = ?"
    rows = await _read(
        con, "SELECT av.id, av.agent_id, av.team_id, a.name AS agent_name, "
             "t.name AS team_name FROM availabilities av JOIN agents a ON a.id = av.agent_id "
             "JOIN machines mc ON mc.id = a.machine_id JOIN teams t ON t.id = av.team_id "
             f"WHERE av.revoked_at IS NULL AND mc.owner_user_id = ? AND av.team_id IN ({teams}) "
             "ORDER BY av.id", (user_id, team_id if team_id is not None else org_id))
    for r in rows:
        await con.execute("UPDATE availabilities SET revoked_at = ?, revoked_by = ? "
                          "WHERE id = ? AND revoked_at IS NULL", (now, by, r["id"]))
    return rows


async def link_liaison(db, availability_id: int, session_id: int, agent_id: int) -> bool:
    """The session spawned for an availability holds it, if it belongs to its
    agent and the availability is neither withdrawn nor already held by another
    open session.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE availabilities SET liaison_session_id = ? WHERE id = ? AND agent_id = ? "
            "AND revoked_at IS NULL AND (liaison_session_id IS NULL OR liaison_session_id IN "
            "(SELECT id FROM sessions WHERE ended_at IS NOT NULL))",
            (session_id, availability_id, agent_id))
        return cur.rowcount == 1


async def team_or_joined_threads(x, agent_id: int, team_id: int) -> list[dict]:
    """The (non-archived) threads of the team where the agent has a participation
    row, whatever the level, with the mandate.
    """
    return await _read(
        x, "SELECT DISTINCT t.id AS thread_id, t.mandate_holder FROM thread_participants p "
           "JOIN threads t ON t.id = p.thread_id WHERE p.agent_id = ? AND t.scope = 'team' "
           "AND t.team_id = ? AND t.state <> 'archive' ORDER BY t.id", (agent_id, team_id))


# -- reads of the actions (`services/availability.py`)
# --------------------------------------------

_AGENT = ("a.id, a.name, a.agent_type, a.repo, a.user_id, mc.name AS machine, "
          "mc.owner_user_id AS proprietaire FROM agents a JOIN machines mc "
          "ON mc.id = a.machine_id")


async def agent_by_id(x, agent_id: int) -> Optional[dict]:
    rows = await _read(x, f"SELECT {_AGENT} WHERE a.id = ?", (agent_id,))
    return rows[0] if rows else None


async def own_agent(x, name: str, machine: str, user_id: Optional[int]) -> Optional[dict]:
    """The agent `name@machine` among those of the user's machines (a machine name
    is only unique at its owner).
    """
    rows = await _read(x, f"SELECT {_AGENT} WHERE a.name = ? AND mc.name = ? "
                          "AND mc.owner_user_id IS ?", (name, machine, user_id))
    return rows[0] if rows else None


async def equipe(x, team_id: int) -> Optional[dict]:
    rows = await _read(x, "SELECT t.id, t.name, o.name AS organization FROM teams t "
                          "JOIN organizations o ON o.id = t.organization_id WHERE t.id = ?",
                       (team_id,))
    return rows[0] if rows else None


async def user_name(x, user_id: Optional[int]) -> Optional[str]:
    if user_id is None:
        return None
    rows = await _read(x, "SELECT display_name FROM users WHERE id = ?", (user_id,))
    return rows[0]["display_name"] if rows else None


async def team_targets(x, team_id: int) -> list[dict]:
    """The agents available to the team, with what is needed to designate them in
    one of its threads (name, machine, type, repository) and their liaison
    (code, role, closed).
    """
    return await _read(
        x, "SELECT av.id, a.id AS agent_id, a.name, a.agent_type, a.repo, mc.name AS machine, "
           "s.code AS session_code, s.role AS session_role, s.ended_at AS session_ended "
           "FROM availabilities av JOIN agents a ON a.id = av.agent_id "
           "JOIN machines mc ON mc.id = a.machine_id "
           "LEFT JOIN sessions s ON s.id = av.liaison_session_id "
           "WHERE av.revoked_at IS NULL AND av.team_id = ? ORDER BY av.id", (team_id,))


async def short_session(x, session_id: int) -> Optional[dict]:
    """The agent, code and end of a session."""
    rows = await _read(x, "SELECT id, agent_id, code, ended_at FROM sessions WHERE id = ?",
                       (session_id,))
    return rows[0] if rows else None
