"""The code gateway table (v95; rules: `domain/passerelle.py`). One row per code:
the thread it opens, the guest's name, the light agent row that signs their
messages, the fingerprint of the code and that of the guest token (never the
plaintext), the deadline and revocation.
"""

from __future__ import annotations

from typing import Optional

SQL_V95 = (
    """CREATE TABLE passerelles (
    id            INTEGER PRIMARY KEY,
    thread_id     INTEGER NOT NULL REFERENCES threads(id),
    nom           TEXT NOT NULL CHECK (length(nom) BETWEEN 2 AND 40),
    agent_id      INTEGER NOT NULL REFERENCES agents(id),
    sel           TEXT NOT NULL,
    code_hash     TEXT NOT NULL UNIQUE,
    jeton_hash    TEXT UNIQUE,
    cree_par      TEXT NOT NULL,
    cree_par_user INTEGER REFERENCES users(id),
    cree_le       TEXT NOT NULL,
    expire_le     TEXT NOT NULL,
    active_le     TEXT,
    vu_le         TEXT,
    revoque_le    TEXT,
    revoque_par   TEXT
) STRICT""",
    "CREATE INDEX passerelles_fil ON passerelles(thread_id)",
)

# v96: the history choice (1: the whole thread; 0: since their entry,
# `depuis_msg` = the thread's last message at activation, set then).
SQL_V96 = (
    "ALTER TABLE passerelles ADD COLUMN historique INTEGER NOT NULL DEFAULT 1 "
    "CHECK (historique IN (0, 1))",
    "ALTER TABLE passerelles ADD COLUMN depuis_msg INTEGER",
)

# v97: the guest's presence: the call before last (`vu_le` - `appel_prec`:
# their pace) and the last message returned to them (the read acknowledgement).
SQL_V97 = (
    "ALTER TABLE passerelles ADD COLUMN appel_prec TEXT",
    "ALTER TABLE passerelles ADD COLUMN lu_jusqu INTEGER",
)

_COLS = ("p.id, p.thread_id, p.name AS nom, p.agent_id, p.salt AS sel, p.created_by AS cree_par, p.created_at AS cree_le, p.expires_on AS expire_le, "
         "p.activated_at AS active_le, p.seen_on AS vu_le, p.revoked_on AS revoque_le, p.revoked_by_user AS revoque_par, p.history AS historique, p.since_message AS depuis_msg, "
         "p.previous_call AS appel_prec, p.read_up_to AS lu_jusqu")


async def guest_machine(con, user_id: int, now: str) -> int:
    """The interface machine of `user_id` (`machines.interface` = 1), created if
    needed: it carries the guest rows they create (theirs, without a token,
    outside machine lists).
    """
    from .machines import INTERFACE_MACHINE
    cur = await con.execute(
        "SELECT id FROM machines WHERE owner_user_id = ? AND interface = 1 ORDER BY id LIMIT 1",
        (user_id,))
    row = await cur.fetchone()
    if row is not None:
        return row[0]
    cur = await con.execute(
        "INSERT INTO machines (name, kind, is_operator, created_at, owner_user_id, interface) "
        "VALUES (?, 'application', 0, ?, ?, 1)", (INTERFACE_MACHINE, now, user_id))
    return cur.lastrowid


async def create_new(db, *, thread_id: int, nom: str, agent_name: str, salt: str, code_hash: str,
                created_by: str, user_id: int, now: str, expire_le: str,
                guest_type: str, historique: bool = True) -> int:
    """The gateway and its light agent row (on the creator's interface machine,
    unique name suffixed if needed), in one transaction. Returns the id.
    """
    async with db.transaction() as con:
        machine_id = await guest_machine(con, user_id, now)
        line_name, n = agent_name, 1
        while True:
            cur = await con.execute("SELECT 1 FROM agents WHERE machine_id = ? AND name = ?",
                                    (machine_id, line_name))
            if await cur.fetchone() is None:
                break
            n += 1
            line_name = f"{agent_name} {n}"
        cur = await con.execute(
            "INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at, "
            "user_id) VALUES (?, ?, ?, 'aucun', ?, ?, NULL)",
            (machine_id, guest_type, line_name, now, now))
        agent_id = cur.lastrowid
        cur = await con.execute(
            "INSERT INTO gateways (thread_id, name, agent_id, salt, code_hash, created_by, "
            "created_by_user, created_at, expires_on, history) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (thread_id, nom, agent_id, salt, code_hash, created_by, user_id, now, expire_le,
             1 if historique else 0))
        return cur.lastrowid


async def for_thread(db, thread_id: int) -> list[dict]:
    return await db.fetchall(
        f"SELECT {_COLS} FROM gateways p WHERE p.thread_id = ? ORDER BY p.id DESC",
        (thread_id,))


async def one(db, thread_id: int, pid: int) -> Optional[dict]:
    return await db.fetchone(
        f"SELECT {_COLS} FROM gateways p WHERE p.thread_id = ? AND p.id = ?",
        (thread_id, pid))


async def activate(db, code_hash: str, token_hash: str, now: str) -> Optional[dict]:
    # v96: without history, the floor is the thread's last message at
    # activation (the guest reads what comes after: their entry and what
    # follows).
    """Consumes the code (single use): sets the token fingerprint if the code is
    live (neither activated, revoked nor expired). Atomic: two simultaneous
    activations, only one wins. Returns the row, or None.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE gateways SET activated_at = ?, seen_on = ?, token_hash = ?, "
            "since_message = CASE WHEN history = 1 THEN NULL ELSE "
            "(SELECT coalesce(max(m.id), 0) FROM messages m WHERE m.thread_id = gateways.thread_id) END "
            "WHERE code_hash = ? AND activated_at IS NULL AND revoked_on IS NULL "
            "AND expires_on > ?", (now, now, token_hash, code_hash, now))
        if cur.rowcount != 1:
            return None
        cur = await con.execute(
            f"SELECT {_COLS} FROM gateways p WHERE p.code_hash = ?", (code_hash,))
        row = await cur.fetchone()
        return dict(row) if row is not None else None


async def by_token(db, token_hash: str) -> Optional[dict]:
    return await db.fetchone(f"SELECT {_COLS} FROM gateways p WHERE p.token_hash = ?",
                             (token_hash,))


async def revoke(db, pid: int, by: str, now: str) -> bool:
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE gateways SET revoked_on = ?, revoked_by_user = ? "
            "WHERE id = ? AND revoked_on IS NULL", (now, by, pid))
        return cur.rowcount == 1


async def rearm(db, pid: int, salt: str, code_hash: str, now: str, expire_le: str) -> bool:
    """A new code for the same gateway (the same guest, the same agent row): the
    former code and former token cease to be valid.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE gateways SET salt = ?, code_hash = ?, token_hash = NULL, activated_at = NULL, "
            "revoked_on = NULL, revoked_by_user = NULL, expires_on = ?, created_at = ? WHERE id = ?",
            (salt, code_hash, expire_le, now, pid))
        return cur.rowcount == 1


async def to_watch(db, now: str, horizon: str, depuis: str) -> list[dict]:
    """The non-revoked gateways that expire before `horizon` and after `depuis`
    (the recently due ones: the deadline line), with their thread. The sweeper
    sorts.
    """
    return await db.fetchall(
        f"SELECT {_COLS} FROM gateways p WHERE p.revoked_on IS NULL "
        "AND p.expires_on <= ? AND p.expires_on > ? ORDER BY p.id", (horizon, depuis))


async def already_said(db, thread_id: int, pid: int, etape: str, expire_le: str) -> bool:
    """Is the line `etape` of this gateway, for THIS deadline, already written?
    (an extension changes the deadline: a new warning).
    """
    row = await db.fetchone(
        "SELECT 1 FROM messages WHERE thread_id = ? AND kind = 'systeme' "
        "AND json_extract(event_data, '$.par') = 'passerelle' "
        "AND json_extract(event_data, '$.passerelle') = ? "
        "AND json_extract(event_data, '$.etape') = ? "
        "AND json_extract(event_data, '$.echeance') = ? LIMIT 1",
        (thread_id, pid, etape, expire_le))
    return row is not None


async def extend(db, pid: int, expire_le: str, now: str) -> bool:
    """Pushes back the deadline of an active gateway (same code, same token)."""
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE gateways SET expires_on = ? WHERE id = ? AND revoked_on IS NULL "
            "AND activated_at IS NOT NULL AND expires_on > ?", (expire_le, pid, now))
        return cur.rowcount == 1


async def call_row(db, pid: int, now: str) -> None:
    """A call by the guest: `vu_le` moves into `appel_prec`."""
    await db.write("UPDATE gateways SET previous_call = seen_on, seen_on = ? WHERE id = ?", (now, pid))


async def loaded(db, pid: int, until_value: int) -> None:
    """The read acknowledgement: the largest id returned to the guest."""
    await db.write("UPDATE gateways SET read_up_to = max(coalesce(read_up_to, 0), ?) WHERE id = ?",
                   (until_value, pid))
