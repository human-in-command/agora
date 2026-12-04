"""Secrets entrusted from the interface (v50): the tables and their accesses. Pure
rules: `domain/secrets.py`; send, acknowledgement and erasure:
`services/secrets.py`.

Three tables:
- `secrets`: the secret without its plaintext: the thread message announcing
  it, the visible note, who entrusted it and when, the deadline (24 h), the
  number of recipient sessions and of receipts, the erasure and its reason. It
  stays.
- `secret_clairs`: the plaintext ALONE, one row per secret, inserted once at
  send and deleted once at erasure. No other write touches its page: the
  plaintext is not copied into the free space of a page rewritten for a
  counter. With `secure_delete` (set by `Database.connect`), deletion zeroes
  the cell.
- `secret_destinataires`: the recipient sessions, frozen at send, and when each
  received it (its connector's acknowledgement beyond the message).

The thread message (`messages.content`) only carries the masked text: nothing
here is joined to common reads (`db/messages.COLS` only reads the secret's
state, never `secret_clairs`).
"""

from __future__ import annotations

from typing import Optional

from ..domain import secrets as rules
from . import messages

_RAISONS = ",".join(f"'{r}'" for r in rules.REASONS)

# One statement per element: the migration runs them one by one in ITS
# transaction, a new database receives them in the full script. The bounds are
# those of `domain/secrets` (test_secrets.py checks it).
SQL_V50 = (
    f"""CREATE TABLE secrets (
    id             INTEGER PRIMARY KEY,
    message_id     INTEGER NOT NULL UNIQUE REFERENCES messages(id),
    thread_id      INTEGER NOT NULL REFERENCES threads(id),
    note           TEXT CHECK (note IS NULL OR length(note) <= {rules.NOTE_MAX}),
    confie_par     INTEGER NOT NULL REFERENCES agents(id),
    confie_le      TEXT NOT NULL,
    expire_le      TEXT NOT NULL CHECK (expire_le > confie_le),
    destinataires  INTEGER NOT NULL CHECK (destinataires > 0),
    recus          INTEGER NOT NULL DEFAULT 0 CHECK (recus BETWEEN 0 AND destinataires),
    efface_le      TEXT,
    raison         TEXT CHECK (raison IS NULL OR raison IN ({_RAISONS})),
    CHECK ((efface_le IS NULL) = (raison IS NULL))
) STRICT""",
    f"""CREATE TABLE secret_clairs (
    secret_id  INTEGER PRIMARY KEY REFERENCES secrets(id),
    clair      TEXT NOT NULL CHECK (length(clair) BETWEEN 1 AND {rules.SECRET_MAX})
) STRICT""",
    """CREATE TABLE secret_destinataires (
    secret_id   INTEGER NOT NULL REFERENCES secrets(id),
    session_id  INTEGER NOT NULL REFERENCES sessions(id),
    recu_le     TEXT,
    PRIMARY KEY (secret_id, session_id)
) STRICT, WITHOUT ROWID""",
    "CREATE INDEX ix_secrets_en_attente ON secrets(expire_le) WHERE efface_le IS NULL",
)

TABLES_V50 = ("secrets", "secret_clairs", "secret_destinataires")


async def recipients(db, thread_id: int, type_human: str) -> list[dict]:
    """The OPEN agent sessions served by their connector whose inbox receives a
    line of this thread (participation at session level, or of the whole agent:
    the rule of `db/delivery/inbox._MSG_VISIBLE`). Scope is checked again
    afterwards (`services/secrets`).
    """
    return await db.fetchall(
        "SELECT DISTINCT s.id AS session_id, s.agent_id "
        "FROM thread_participants p JOIN agents a ON a.id = p.agent_id AND a.agent_type <> ? "
        "JOIN sessions s ON s.agent_id = p.agent_id AND s.ended_at IS NULL "
        "  AND (p.session_id IS NULL OR p.session_id = s.id) AND s.deliverer = 'connecteur' "
        "WHERE p.thread_id = ? ORDER BY s.id", (type_human, thread_id))


async def create(db, thread_id: int, agent_id: int, contenu: str, note: Optional[str],
                plain: str, sessions: list[int], now: str, expired: str) -> tuple[int, int]:
    """The thread message (masked text, signed by the human `agent_id`, without a
    session), the secret, its plaintext and its recipients, in ONE transaction.
    Returns (secret id, message id).
    """
    async with db.transaction() as con:
        mid = await messages.inserer(con, thread_id, agent_id, None, contenu, None, None,
                                     False, [], [], now)
        cur = await con.execute(
            "INSERT INTO secrets (message_id, thread_id, note, entrusted_by, entrusted_at, "
            "expires_on, recipients) VALUES (?, ?, ?, ?, ?, ?, ?)",
            (mid, thread_id, note, agent_id, now, expired, len(sessions)))
        sid = cur.lastrowid
        await con.execute("INSERT INTO secret_plaintexts (secret_id, plaintext) VALUES (?, ?)",
                          (sid, plain))
        await con.executemany(
            "INSERT INTO secret_recipients (secret_id, session_id) VALUES (?, ?)",
            [(sid, s) for s in sessions])
    return sid, mid


async def for_the_inbox(db, message_ids: list[int], session_id: int) -> dict[int, dict]:
    """Per message of the page that announces a secret: the plaintext if it still
    exists, the note, and whether `session_id` is a recipient. Read by the
    inbox only (`db/delivery/inbox.inbox_page`).
    """
    if not message_ids:
        return {}
    marks = ",".join("?" * len(message_ids))
    rows = await db.fetchall(
        "SELECT s.message_id, s.note, c.plaintext AS clair, EXISTS (SELECT 1 FROM secret_recipients d "
        "  WHERE d.secret_id = s.id AND d.session_id = ?) AS destinataire "
        "FROM secrets s LEFT JOIN secret_plaintexts c ON c.secret_id = s.id "
        f"WHERE s.message_id IN ({marks})", (session_id, *message_ids))
    return {r["message_id"]: r for r in rows}


async def record_received(db, session_id: int, upto: int, now: str) -> list[int]:
    """The session's acknowledgement has passed `upto`: each non-erased secret of
    which it is a recipient and whose message is below is received. Returns the
    touched secrets. A read first (through non-erased secrets, partial index):
    an acknowledgement without a pending secret opens no transaction.
    """
    sql = ("SELECT d.secret_id FROM secrets s JOIN secret_recipients d "
           "ON d.secret_id = s.id AND d.session_id = ? "
           "WHERE s.erased_at IS NULL AND d.received_on IS NULL AND s.message_id <= ?")
    if not await db.fetchall(sql, (session_id, upto)):
        return []
    async with db.transaction() as con:
        cur = await con.execute(sql, (session_id, upto))
        ids = [r[0] for r in await cur.fetchall()]
        for sid in ids:
            await con.execute("UPDATE secret_recipients SET received_on = ? "
                              "WHERE secret_id = ? AND session_id = ?", (now, sid, session_id))
            await con.execute("UPDATE secrets SET received = received + 1 WHERE id = ?", (sid,))
    return ids


async def pending(db, ids: Optional[list[int]] = None) -> list[dict]:
    """The non-erased secrets (or those of `ids`), with the state of each
    recipient: `etats` = [(received, open)].
    """
    filter_clause, params = "", ()
    if ids is not None:
        if not ids:
            return []
        filter_clause, params = f" AND s.id IN ({','.join('?' * len(ids))})", tuple(ids)
    rows = await db.fetchall(
        "SELECT s.id, s.expires_on AS expire_le, d.received_on IS NOT NULL AS recu, ss.ended_at IS NULL AS ouverte "
        "FROM secrets s JOIN secret_recipients d ON d.secret_id = s.id "
        "JOIN sessions ss ON ss.id = d.session_id "
        f"WHERE s.erased_at IS NULL{filter_clause} ORDER BY s.id", params)
    out: dict[int, dict] = {}
    for r in rows:
        x = out.setdefault(r["id"], {"id": r["id"], "expire_le": r["expire_le"], "etats": []})
        x["etats"].append((bool(r["recu"]), bool(r["ouverte"])))
    return list(out.values())


async def thread_states(db, thread_id: int, limit: int = 20) -> dict[int, dict]:
    """The state of the latest secrets of the thread, by message (never the
    plaintext): the interface digest, which refreshes "pending" -> "erased" on
    an already displayed message.
    """
    rows = await db.fetchall(
        "SELECT message_id, note, recipients AS destinataires, received AS recus, "
        "expires_on AS expire_le, erased_at AS efface_le, reason AS raison "
        "FROM secrets WHERE thread_id = ? ORDER BY id DESC LIMIT ?", (thread_id, limit))
    return {r["message_id"]: rules.vue(r["destinataires"], r["recus"], r["note"],
                                         r["expire_le"], r["efface_le"], r["raison"])
            for r in rows}


async def of_message(db, message_id: int) -> Optional[int]:
    row = await db.fetchone("SELECT id FROM secrets WHERE message_id = ? AND erased_at IS NULL",
                            (message_id,))
    return row["id"] if row else None


async def erase(db, secret_id: int, raison: str, now: str) -> bool:
    """The plaintext deleted and the erasure set, in ONE transaction. False if it
    was already erased.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE secrets SET erased_at = ?, reason = ? WHERE id = ? AND erased_at IS NULL",
            (now, raison, secret_id))
        if cur.rowcount != 1:
            return False
        await con.execute("DELETE FROM secret_plaintexts WHERE secret_id = ?", (secret_id,))
    return True


async def purge_journal(db) -> bool:
    """The WAL journal brought back to zero bytes (`wal_checkpoint(TRUNCATE)`):
    the page images carrying an erased plaintext do not stay in it. True if the
    checkpoint succeeded (no reader was holding it).
    """
    async with db.write_lock:
        cur = await db.con.execute("PRAGMA wal_checkpoint(TRUNCATE)")
        row = await cur.fetchone()
        await cur.close()
    return row is not None and row[0] == 0
