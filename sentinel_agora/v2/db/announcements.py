"""The announcement and its take, in the database (the rules:
`domain/announcements.py`).

Two tables next to `request_statuses`, in English (glossary names):

- `announcements`: a request that targets the whole team of a team thread: the
  request message (key) and the targeted team. It is attached to its message,
  hence to its thread, which carries the scope.
- `announcement_takes`: each take (who, when) and its end (given back by the
  taker, or withdrawal of their availability). The partial unique index
  `ux_announcement_takes_current` makes the take **unique**: the database
  settles two simultaneous takes, the second fails (`IntegrityError`) and the
  service returns "already taken by …".

An announcement has no `request_statuses` row: it has no named recipient.
"""

from __future__ import annotations

import sqlite3
from typing import Awaitable, Callable, Iterable, Optional

from ..domain import announcements as da
from .communs import PROPRIETAIRE_AGENT

SQL_V40 = (
    """CREATE TABLE announcements (
    message_id INTEGER PRIMARY KEY REFERENCES messages(id),
    team_id    INTEGER NOT NULL REFERENCES teams(id),
    created_at TEXT NOT NULL
) STRICT""",
    """CREATE TABLE announcement_takes (
    id              INTEGER PRIMARY KEY,
    message_id      INTEGER NOT NULL REFERENCES announcements(message_id),
    agent_id        INTEGER NOT NULL REFERENCES agents(id),
    session_id      INTEGER REFERENCES sessions(id),
    taken_at        TEXT NOT NULL,
    released_at     TEXT,
    released_reason TEXT CHECK (released_reason IN ('released','revoked')),
    CHECK ((released_at IS NULL) = (released_reason IS NULL))
) STRICT""",
    "CREATE INDEX ix_announcements_team ON announcements(team_id)",
    "CREATE UNIQUE INDEX ux_announcement_takes_current ON announcement_takes(message_id) "
    "WHERE released_at IS NULL",
    "CREATE INDEX ix_announcement_takes_agent ON announcement_takes(agent_id) "
    "WHERE released_at IS NULL",
)

TABLES_V40 = ("announcements", "announcement_takes")

# The take keeps the id of its 1-1 thread, opened in the same transaction
# (`prendre_et_ouvrir`); before, it was found by its subject, which a renaming
# breaks.
SQL_V43 = (
    "ALTER TABLE announcement_takes ADD COLUMN liaison_thread_id INTEGER "
    "REFERENCES threads(id)",
)

# The takeover of takes from before v43: the 1-1 thread as it was set up then
# (a team thread opened by the taker, referring back to the announcement
# thread, subject "Annonce N" or "Annonce N : …"), the most recent one.
# Migration only.
RESUME_V43 = (
    "UPDATE announcement_takes SET liaison_thread_id = (SELECT max(t.id) FROM threads t "
    "JOIN announcements an ON an.message_id = announcement_takes.message_id "
    "JOIN messages m ON m.id = an.message_id "
    "WHERE t.refers_to = m.thread_id AND t.scope = 'team' AND t.team_id = an.team_id "
    "AND t.created_by = announcement_takes.agent_id "
    "AND (t.subject = 'Annonce ' || an.message_id "
    "OR t.subject LIKE 'Annonce ' || an.message_id || ' : %')) "
    "WHERE liaison_thread_id IS NULL"
)

# An announcement still up for grabs: no current take (SQL fragment, the
# message under alias `m`).
TO_TAKE = ("EXISTS (SELECT 1 FROM announcements an WHERE an.message_id = m.id "
             "AND NOT EXISTS (SELECT 1 FROM announcement_takes tk "
             "WHERE tk.message_id = an.message_id AND tk.released_at IS NULL))")


def announcement_open(thread_ref: str) -> str:
    """`NOT EXISTS (...)`: thread `thread_ref` (SQL expression) carries no
    announcement up for grabs (neither deleted nor withdrawn). The sweeper does
    not cold-close a thread that carries one: an unanswered announcement stays
    open, without delay.
    """
    return ("NOT EXISTS (SELECT 1 FROM messages m JOIN announcements an "
            "ON an.message_id = m.id WHERE m.thread_id = " + thread_ref + " "
            "AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL AND NOT EXISTS ("
            "SELECT 1 FROM announcement_takes tk WHERE tk.message_id = m.id "
            "AND tk.released_at IS NULL))")


async def _lire(x, sql: str, params=()) -> list[dict]:
    if hasattr(x, "fetchall"):  # Database
        return await x.fetchall(sql, params)
    cur = await x.execute(sql, params)  # connection of a transaction
    try:
        return [dict(r) for r in await cur.fetchall()]
    finally:
        await cur.close()


async def create_record(con, message_id: int, team_id: int, now: str) -> None:
    """Marks message `message_id` as an announcement of the team (inside the
    transaction that writes the message).
    """
    await con.execute("INSERT INTO announcements (message_id, team_id, created_at) "
                      "VALUES (?, ?, ?)", (message_id, team_id, now))


_TAKEN = ("SELECT tk.message_id, tk.agent_id, tk.session_id, tk.taken_at, a.name, "
          "a.agent_type, a.repo, mc.name AS machine, u.display_name, s.code AS session_code, "
          "s.role AS session_role FROM announcement_takes tk "
          "JOIN agents a ON a.id = tk.agent_id JOIN machines mc ON mc.id = a.machine_id "
          "LEFT JOIN users u ON u.id = a.user_id LEFT JOIN sessions s ON s.id = tk.session_id ")


def taken_row(r: Optional[dict]) -> Optional[da.Claim]:
    """The current take of a row of `annonces`; its name: the user's displayed
    name for a human, the agent name otherwise.
    """
    if r is None or r.get("taken_at") is None:
        return None
    return da.Claim(agent_id=r["agent_id"], session_id=r["session_id"],
                    taken_at=r["taken_at"], nom=r.get("display_name") or r["name"])


async def announcements(x, message_ids: Iterable[int]) -> dict[int, dict]:
    """The announcements among these messages: message -> {team_id, team_name, and
    the current take (columns of `_PRISE`, NULL if up for grabs)}.
    """
    ids = sorted({i for i in message_ids if i is not None})
    if not ids:
        return {}
    marks = ",".join("?" * len(ids))
    rows = await _lire(
        x, "SELECT an.message_id, an.team_id, t.name AS team_name, p.agent_id, p.session_id, "
           "p.taken_at, p.name, p.agent_type, p.repo, p.machine, p.display_name, "
           "p.session_code, p.session_role "
           "FROM announcements an JOIN teams t ON t.id = an.team_id "
           f"LEFT JOIN ({_TAKEN}WHERE tk.released_at IS NULL) p "
           f"ON p.message_id = an.message_id WHERE an.message_id IN ({marks})", tuple(ids))
    return {r["message_id"]: r for r in rows}


async def prise_en_cours(x, message_id: int) -> Optional[dict]:
    rows = await _lire(x, _TAKEN + "WHERE tk.message_id = ? AND tk.released_at IS NULL",
                       (message_id,))
    return rows[0] if rows else None


async def take_and_open(db, message_id: int, agent_id: int, session_id: Optional[int],
                            now: str, ouvrir: Callable[..., Awaitable[int]]
                            ) -> tuple[bool, Optional[int]]:
    """Sets the take and opens its 1-1 thread in ONE transaction: `ouvrir(con)`
    creates the thread on the transaction's connection and returns its id, kept
    on the take (`liaison_thread_id`). If it raises (thread refused, shutdown),
    nothing is written: no take without a thread. `(False, None)` if another
    take got there first (the partial unique index settles it); `(True, thread
    id)` otherwise.
    """
    async with db.transaction() as con:
        try:
            cur = await con.execute(
                "INSERT INTO announcement_takes (message_id, agent_id, session_id, taken_at) "
                "VALUES (?, ?, ?, ?)", (message_id, agent_id, session_id, now))
        except sqlite3.IntegrityError:
            return False, None
        taken_row = cur.lastrowid
        tid = await ouvrir(con)
        await con.execute("UPDATE announcement_takes SET liaison_thread_id = ? WHERE id = ?",
                          (tid, taken_row))
    return True, tid


async def rendre(db, message_id: int, agent_id: int, session_id: Optional[int],
                 now: str) -> bool:
    """The taker gives back their take: the announcement is up for grabs again.
    False if the current take was not (or no longer) theirs.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE announcement_takes SET released_at = ?, released_reason = ? "
            "WHERE message_id = ? AND released_at IS NULL AND agent_id = ? "
            "AND session_id IS ?", (now, da.HANDED_BACK, message_id, agent_id, session_id))
        return cur.rowcount == 1


async def release_after_removal(x, agent_id: int, team_id: int, now: str) -> int:
    """The withdrawal (or expiry) of an availability: the agent's current takes on
    the team's announcements become up for grabs again. Returns the number of
    takes given back.
    """
    sql = ("UPDATE announcement_takes SET released_at = ?, released_reason = ? "
           "WHERE released_at IS NULL AND agent_id = ? AND message_id IN "
           "(SELECT message_id FROM announcements WHERE team_id = ?)")
    params = (now, da.REMOVAL, agent_id, team_id)
    if hasattr(x, "transaction"):  # Database
        async with x.transaction() as con:
            return (await con.execute(sql, params)).rowcount
    return (await x.execute(sql, params)).rowcount


async def release_from_owner(con, user_id: int, now: str, *, team_id: Optional[int] = None,
                                  org_id: Optional[int] = None) -> int:
    """The user leaves team `team_id` (or all the teams of organization `org_id`):
    the current takes of what belongs to them (their human row, the agents of
    their machines) on the announcements of those teams become up for grabs
    again. Inside the caller's transaction; returns the number of takes given
    back.
    """
    team_rows = ("?" if team_id is not None
               else "SELECT id FROM teams WHERE organization_id = ?")
    cur = await con.execute(
        "UPDATE announcement_takes SET released_at = ?, released_reason = ? "
        "WHERE released_at IS NULL AND agent_id IN (SELECT a.id FROM agents a "
        f"JOIN machines m ON m.id = a.machine_id WHERE ({PROPRIETAIRE_AGENT}) = ?) "
        "AND message_id IN (SELECT message_id FROM announcements "
        f"WHERE team_id IN ({team_rows}))",
        (now, da.REMOVAL, user_id, team_id if team_id is not None else org_id))
    return cur.rowcount


# -- delivery: the team's announcements to the listening liaisons
# -----------------------------


def outside_participation(teams: Iterable[int]) -> tuple[str, list]:
    """The filter of the announcements delivered to a session listening to the
    teams `teams` in threads where it does not participate (the message under
    `m`, the agent then session parameters following): those of these teams,
    neither deleted nor withdrawn. Those of threads where it participates
    already arrive through its participation.
    """
    ids = sorted(set(teams))
    return ("m.id IN (SELECT message_id FROM announcements WHERE team_id IN ("
            + ",".join("?" * len(ids)) + ")) AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL "
            "AND NOT EXISTS (SELECT 1 FROM thread_participants p WHERE p.thread_id = m.thread_id "
            "AND p.agent_id = ? AND (p.session_id IS NULL OR p.session_id = ?))"), ids


# -- the "<team> activity" card of an availability -------------------

ACTIVITY_MAX = 20  # the most recent ones; beyond that, the thread list is authoritative

# An agent's name (the user's for a human row) and its owner's name (that of
# its machine); never the machine. `{a}`: the agent alias, `{mc}` that of its
# machine.
_NAME = ("CASE WHEN {a}.user_id IS NOT NULL THEN (SELECT display_name FROM users "
        "WHERE id = {a}.user_id) ELSE {a}.name END")
_OWNER_ROW = ("(SELECT display_name FROM users WHERE id = coalesce({a}.user_id, "
            "{mc}.owner_user_id))")


async def activity_of(x, agent_id: int, team_id: int) -> tuple[list, list, dict]:
    """The team announcements the agent launched or took (the `ACTIVITE_MAX` most
    recent, neither deleted nor withdrawn), all their takes, and the 1-1 thread
    of each take: what is needed to compose the card
    (`domain/partage.activite`). The 1-1 thread is the one the take keeps
    (`liaison_thread_id`): a renaming no longer loses it.
    """
    announcements = await _lire(
        x, "SELECT m.id AS message_id, m.thread_id, t.subject, m.author_agent, "
           "an.created_at, substr(m.content, 1, 140) AS extrait, "
           f"{_NAME.format(a='a')} AS author_name, "
           f"{_OWNER_ROW.format(a='a', mc='mc')} AS author_owner "
           "FROM announcements an JOIN messages m ON m.id = an.message_id "
           "JOIN threads t ON t.id = m.thread_id "
           "LEFT JOIN agents a ON a.id = m.author_agent "
           "LEFT JOIN machines mc ON mc.id = a.machine_id "
           "WHERE an.team_id = ? AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL "
           "AND (m.author_agent = ? OR EXISTS (SELECT 1 FROM announcement_takes tk "
           "WHERE tk.message_id = an.message_id AND tk.agent_id = ?)) "
           "ORDER BY an.message_id DESC LIMIT ?", (team_id, agent_id, agent_id, ACTIVITY_MAX))
    ids = [a["message_id"] for a in announcements]
    if not ids:
        return [], [], {}
    marks = ",".join("?" * len(ids))
    claims = await _lire(
        x, "SELECT tk.message_id, tk.agent_id, tk.taken_at, tk.released_at, "
           f"tk.released_reason, {_NAME.format(a='a')} AS name, "
           f"{_OWNER_ROW.format(a='a', mc='mc')} AS owner "
           "FROM announcement_takes tk JOIN agents a ON a.id = tk.agent_id "
           "JOIN machines mc ON mc.id = a.machine_id "
           f"WHERE tk.message_id IN ({marks}) ORDER BY tk.id", tuple(ids))
    threads = await _lire(
        x, "SELECT message_id, agent_id AS created_by, max(liaison_thread_id) AS thread_id "
           f"FROM announcement_takes WHERE message_id IN ({marks}) "
           "AND liaison_thread_id IS NOT NULL GROUP BY message_id, agent_id", tuple(ids))
    return announcements, claims, {(f["message_id"], f["created_by"]): f["thread_id"] for f in threads}
