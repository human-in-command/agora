"""Emoji reactions on a message (v73): the `reactions` table and its accesses. The
rules (the set, the extract, the notification, the chips) are pure:
`domain/reactions.py`.

One row per (message, user, emoji): setting twice doubles nothing, removing
what is not set does nothing. `agent_id`: the human row that set it (its
address signs the notification). `thread_id` copies the message's thread: the
interface reads the reactions of the whole thread on each beat (index on the
thread). The emoji set is not a CHECK: it lives in `domain/reactions.JEU`, to
change without migration.

(v74) An agent session reacts too. The row carries either `user_id` (the
interface human) or `session_id` (the session that reacted), never both
(CHECK); `agent_id` stays the `agents` row that set it (human, or the session's
agent). One per (message, session, emoji) as per (message, user, emoji): SQLite
holds NULLs as distinct, each UNIQUE only constrains the rows of its kind.
"""

from __future__ import annotations

from typing import Optional

EMOJI_MAX = 16

# One statement per element: the migration runs them one by one in ITS
# transaction, a new database receives them in the full script.
SQL_V73 = (
    f"""CREATE TABLE reactions (
    id         INTEGER PRIMARY KEY,
    message_id INTEGER NOT NULL REFERENCES messages(id),
    thread_id  INTEGER NOT NULL REFERENCES threads(id),
    user_id    INTEGER NOT NULL REFERENCES users(id),
    agent_id   INTEGER NOT NULL REFERENCES agents(id),
    emoji      TEXT NOT NULL CHECK (length(emoji) BETWEEN 1 AND {EMOJI_MAX}),
    created_at TEXT NOT NULL,
    UNIQUE (message_id, user_id, emoji)
) STRICT""",
    "CREATE INDEX ix_reactions_fil ON reactions(thread_id, message_id)",
)
COLS_V73 = ("id", "message_id", "thread_id", "user_id", "agent_id", "emoji", "created_at")

# (v74) The table rebuilt (pattern of v73 for `breadcrumbs`): `user_id` becomes
# optional, `session_id` is added, one or the other. All reactions taken over
# identically (human, NULL `session_id`). Nothing references `reactions`.
SQL_V74 = (
    f"""CREATE TABLE reactions_neuve (
    id         INTEGER PRIMARY KEY,
    message_id INTEGER NOT NULL REFERENCES messages(id),
    thread_id  INTEGER NOT NULL REFERENCES threads(id),
    user_id    INTEGER REFERENCES users(id),
    agent_id   INTEGER NOT NULL REFERENCES agents(id),
    emoji      TEXT NOT NULL CHECK (length(emoji) BETWEEN 1 AND {EMOJI_MAX}),
    created_at TEXT NOT NULL,
    session_id INTEGER REFERENCES sessions(id),
    CHECK ((user_id IS NULL) <> (session_id IS NULL)),
    UNIQUE (message_id, user_id, emoji),
    UNIQUE (message_id, session_id, emoji)
) STRICT""",
    f"INSERT INTO reactions_neuve ({', '.join(COLS_V73)}) "
    f"SELECT {', '.join(COLS_V73)} FROM reactions",
    "DROP TABLE reactions",
    "ALTER TABLE reactions_neuve RENAME TO reactions",
    "CREATE INDEX ix_reactions_fil ON reactions(thread_id, message_id)",
)


async def poser(db, message_id: int, thread_id: int, user_id: int, agent_id: int,
                emoji: str, now: str) -> bool:
    """Sets the reaction; returns False if it already was."""
    async with db.transaction() as con:
        cur = await con.execute(
            "INSERT INTO reactions (message_id, thread_id, user_id, agent_id, emoji, created_at) "
            "VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (message_id, user_id, emoji) DO NOTHING",
            (message_id, thread_id, user_id, agent_id, emoji, now))
        return cur.rowcount == 1


async def set_session(db, message_id: int, thread_id: int, session_id: int, agent_id: int,
                        emoji: str, now: str) -> bool:
    """An agent session's reaction; False if already set."""
    async with db.transaction() as con:
        cur = await con.execute(
            "INSERT INTO reactions (message_id, thread_id, session_id, agent_id, emoji, created_at) "
            "VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (message_id, session_id, emoji) DO NOTHING",
            (message_id, thread_id, session_id, agent_id, emoji, now))
        return cur.rowcount == 1


async def remove_session(db, message_id: int, session_id: int, emoji: str) -> bool:
    async with db.transaction() as con:
        cur = await con.execute(
            "DELETE FROM reactions WHERE message_id = ? AND session_id = ? AND emoji = ?",
            (message_id, session_id, emoji))
        return cur.rowcount == 1


async def remove_record(db, message_id: int, user_id: int, emoji: str) -> bool:
    """Removes the reaction; returns False if it was not set."""
    async with db.transaction() as con:
        cur = await con.execute(
            "DELETE FROM reactions WHERE message_id = ? AND user_id = ? AND emoji = ?",
            (message_id, user_id, emoji))
        return cur.rowcount == 1


# A session's row carries what is needed to name it
# (`domain/reactions.nom_reacteur`): role, code, repository, agent name.
_LINES = ("SELECT r.message_id, r.emoji, r.user_id, r.session_id, r.created_at, "
           "u.display_name AS nom, s.role AS session_role, s.code AS session_code, "
           "a.repo AS repo, a.name AS agent_name FROM reactions r "
           "LEFT JOIN users u ON u.id = r.user_id "
           "LEFT JOIN sessions s ON s.id = r.session_id "
           "JOIN agents a ON a.id = r.agent_id "
           "JOIN messages m ON m.id = r.message_id ")


async def of_thread(db, thread_id: int) -> list[dict]:
    """The reactions of the thread's non-erased messages, for
    `domain/reactions.pastilles`.
    """
    return await db.fetchall(
        _LINES + "WHERE r.thread_id = ? AND m.deleted_at IS NULL "
        "ORDER BY r.message_id, r.created_at, r.id", (thread_id,))


async def of_message(db, message_id: int) -> list[dict]:
    return await db.fetchall(_LINES + "WHERE r.message_id = ? ORDER BY r.created_at, r.id",
                             (message_id,))

