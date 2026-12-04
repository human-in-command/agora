"""Thread attachments (v47): the `pieces` table and its accesses. The rules (type,
size, name, carrier message, reading) are pure: `domain/attachments.py`.

The bytes live on disk, next to the database (`pieces.dossier` of the config,
`pieces/` by default, backed up by restic like the database); the file bears
the attachment id, never the original name. The table keeps the metadata:
thread, carrier message, cleaned name, type recognized from content, size,
fingerprint, author, date.

A deposit writes the attachment, its carrier message and the file in the same
transaction: the received file (temporary name) takes its final name just
before commit; a rolled back transaction leaves at most a `<id>` file that the
next deposit of the same id replaces. `message_id` is set in the same
transaction (the attachment is inserted first: the carrier text quotes its id):
never NULL once committed for an attachment joined to the thread. An attachment
deposited directly into a working document has no carrier message (`message_id`
NULL); it lives in its block (`db/decks.deposer_fichier`), outside the
thread's attachment list.
"""

from __future__ import annotations

import os
from pathlib import Path
from typing import Optional

from . import messages
from .window import window_id

# Hard cap of an attachment, in bytes (the config, `pieces.taille_max`, stays
# below): no path writes beyond.
TAILLE_CAP = 100 * 1024 * 1024

# One statement per line: the migration runs them one by one in ITS
# transaction, a new database receives them in the full script. The types and
# the name bound are those of `domain/attachments.TYPES` and `NOM_MAX` in the
# current shape, `SQL_V72` (test_tout_type_677.py checks it).
SQL_V47 = (
    f"""CREATE TABLE pieces (
    id              INTEGER PRIMARY KEY,
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    message_id      INTEGER UNIQUE REFERENCES messages(id),
    nom             TEXT NOT NULL CHECK (length(nom) BETWEEN 1 AND 120),
    type            TEXT NOT NULL CHECK (type IN ('image/png','image/jpeg','image/gif',
                                                  'image/webp','application/pdf')),
    taille          INTEGER NOT NULL CHECK (taille BETWEEN 1 AND {TAILLE_CAP}),
    sha256          TEXT NOT NULL CHECK (length(sha256) = 64),
    created_by      INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    created_at      TEXT NOT NULL
) STRICT""",
    "CREATE INDEX ix_pieces_fil ON pieces(thread_id, id)",
)

TABLES_V47 = ("pieces",)

# (v51) The table rebuilt to admit `application/zip` in the type CHECK, the
# only change; same columns, copied as is, same index. Nothing references
# `pieces`: the migration keeps foreign keys active. The text of `SQL_V47`
# stays the original (base of migration tests); the current shape is this one.
COLS_V51 = ("id", "thread_id", "message_id", "nom", "type", "taille", "sha256", "created_by",
            "created_session", "created_at")

SQL_V51 = (
    f"""CREATE TABLE pieces_neuve (
    id              INTEGER PRIMARY KEY,
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    message_id      INTEGER UNIQUE REFERENCES messages(id),
    nom             TEXT NOT NULL CHECK (length(nom) BETWEEN 1 AND 120),
    type            TEXT NOT NULL CHECK (type IN ('image/png','image/jpeg','image/gif',
                                                  'image/webp','application/pdf',
                                                  'application/zip')),
    taille          INTEGER NOT NULL CHECK (taille BETWEEN 1 AND {TAILLE_CAP}),
    sha256          TEXT NOT NULL CHECK (length(sha256) = 64),
    created_by      INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    created_at      TEXT NOT NULL
) STRICT""",
    f"INSERT INTO pieces_neuve ({', '.join(COLS_V51)}) SELECT {', '.join(COLS_V51)} FROM pieces",
    "DROP TABLE pieces",
    "ALTER TABLE pieces_neuve RENAME TO pieces",
    "CREATE INDEX ix_pieces_fil ON pieces(thread_id, id)",
)


# (v72) The table rebuilt to admit the generic file
# (`application/octet-stream`) in the type CHECK, the only change; same columns
# as v65 (`archive_le`, `archive_par` included), copied by name, same index.
# `pieces` is referenced (`blocs.piece_id`, `blocs_versions.piece_id`): the
# migration disables foreign keys outside a transaction (pattern of 67 -> 68).
# The copy first (`SQL_V72_COPIE`), compared row by row to the original before
# the switch.
COLS_V72 = COLS_V51 + ("archive_le", "archive_par")

_TYPES_V72 = ",".join(f"'{t}'" for t in ("image/png", "image/jpeg", "image/gif", "image/webp",
                                         "application/pdf", "application/zip",
                                         "application/octet-stream"))

SQL_V72_COPY = (
    f"""CREATE TABLE pieces_v72 (
    id              INTEGER PRIMARY KEY,
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    message_id      INTEGER UNIQUE REFERENCES messages(id),
    nom             TEXT NOT NULL CHECK (length(nom) BETWEEN 1 AND 120),
    type            TEXT NOT NULL CHECK (type IN ({_TYPES_V72})),
    taille          INTEGER NOT NULL CHECK (taille BETWEEN 1 AND {TAILLE_CAP}),
    sha256          TEXT NOT NULL CHECK (length(sha256) = 64),
    created_by      INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    created_at      TEXT NOT NULL,
    archive_le      TEXT,
    archive_par     TEXT
) STRICT""",
    f"INSERT INTO pieces_v72 ({', '.join(COLS_V72)}) SELECT {', '.join(COLS_V72)} FROM pieces",
)

SQL_V72_SWITCH = (
    "DROP TABLE pieces",
    "ALTER TABLE pieces_v72 RENAME TO pieces",
    "CREATE INDEX ix_pieces_fil ON pieces(thread_id, id)",
)

SQL_V72 = SQL_V72_COPY + SQL_V72_SWITCH


# (v86: v85 is taken by `threads.creator_absent`) The table rebuilt to admit
# video (`video/mp4`, `video/webm`) in the type CHECK, the only change, same
# columns as v72, copied by name, same index. `pieces` is referenced (`blocs`,
# `blocs_versions`): the migration disables foreign keys outside a transaction,
# like v72. No row changes: the attachments deposited before stay as they are
# (their type is recomputed on reading, `services/attachments.py`).
COLS_V86 = COLS_V72

_TYPES_V86 = ",".join(f"'{t}'" for t in ("image/png", "image/jpeg", "image/gif", "image/webp",
                                         "application/pdf", "application/zip",
                                         "video/mp4", "video/webm",
                                         "application/octet-stream"))

SQL_V86_COPY = (
    f"""CREATE TABLE pieces_v86 (
    id              INTEGER PRIMARY KEY,
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    message_id      INTEGER UNIQUE REFERENCES messages(id),
    nom             TEXT NOT NULL CHECK (length(nom) BETWEEN 1 AND 120),
    type            TEXT NOT NULL CHECK (type IN ({_TYPES_V86})),
    taille          INTEGER NOT NULL CHECK (taille BETWEEN 1 AND {TAILLE_CAP}),
    sha256          TEXT NOT NULL CHECK (length(sha256) = 64),
    created_by      INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    created_at      TEXT NOT NULL,
    archive_le      TEXT,
    archive_par     TEXT
) STRICT""",
    f"INSERT INTO pieces_v86 ({', '.join(COLS_V86)}) SELECT {', '.join(COLS_V86)} FROM pieces",
)

SQL_V86_SWITCH = (
    "DROP TABLE pieces",
    "ALTER TABLE pieces_v86 RENAME TO pieces",
    "CREATE INDEX ix_pieces_fil ON pieces(thread_id, id)",
)

SQL_V86 = SQL_V86_COPY + SQL_V86_SWITCH


# (v87: v86 is taken by video) The table rebuilt to admit audio (`audio/mpeg`,
# `audio/wav`, `audio/mp4`, `audio/ogg`, `audio/flac`) and text (`text/plain`)
# in the type CHECK, the only change, same columns as v86, copied by name, same
# index. `pieces` is referenced (`blocs`, `blocs_versions`): the migration
# disables foreign keys outside a transaction, like v72. No row changes: the
# attachments deposited before stay as they are (their type is recomputed on
# reading, `services/attachments.py`).
COLS_V87 = COLS_V86

_TYPES_V87 = ",".join(f"'{t}'" for t in ("image/png", "image/jpeg", "image/gif", "image/webp",
                                         "application/pdf", "application/zip",
                                         "video/mp4", "video/webm",
                                         "audio/mpeg", "audio/wav", "audio/mp4",
                                         "audio/ogg", "audio/flac",
                                         "text/plain",
                                         "application/octet-stream"))

SQL_V87_COPY = (
    f"""CREATE TABLE pieces_v87 (
    id              INTEGER PRIMARY KEY,
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    message_id      INTEGER UNIQUE REFERENCES messages(id),
    nom             TEXT NOT NULL CHECK (length(nom) BETWEEN 1 AND 120),
    type            TEXT NOT NULL CHECK (type IN ({_TYPES_V87})),
    taille          INTEGER NOT NULL CHECK (taille BETWEEN 1 AND {TAILLE_CAP}),
    sha256          TEXT NOT NULL CHECK (length(sha256) = 64),
    created_by      INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    created_at      TEXT NOT NULL,
    archive_le      TEXT,
    archive_par     TEXT
) STRICT""",
    f"INSERT INTO pieces_v87 ({', '.join(COLS_V87)}) SELECT {', '.join(COLS_V87)} FROM pieces",
)

SQL_V87_SWITCH = (
    "DROP TABLE pieces",
    "ALTER TABLE pieces_v87 RENAME TO pieces",
    "CREATE INDEX ix_pieces_fil ON pieces(thread_id, id)",
)

SQL_V87 = SQL_V87_COPY + SQL_V87_SWITCH


def file(dossier: Path, piece_id: int) -> Path:
    """An attachment's file: its id, nothing else."""
    return dossier / str(int(piece_id))


async def create(db, thread_id: int, agent_id: int, nom: str, type_: str, taille: int,
                 sha256: str, received_one: Path, dossier: Path, texte, now: str,
                 secret_like: Optional[list[str]] = None,
                 session_id: Optional[int] = None,
                 affichage: Optional[str] = None) -> tuple[int, int]:
    """Deposits the attachment: the row, its carrier message (signed by
    `agent_id`: the human without a session, or the session `session_id` of an
    agent; `texte(piece_id)` gives its content), then the received file `recu`
    renamed `<dossier>/<id>`, in ONE transaction. `secret_like`: the guard
    patterns covered by the escape hatch (the name), carried by the message as
    for any message. `affichage`: that of the carrier. Returns (attachment id,
    message id).
    """
    async with db.transaction() as con:
        pid = await inserer(con, thread_id, agent_id, nom, type_, taille, sha256, now,
                            session_id)
        mid = await messages.inserer(con, thread_id, agent_id, session_id, texte(pid), None, None,
                                     False, [], secret_like or [], now, affichage=affichage)
        await con.execute("UPDATE attachments SET message_id = ? WHERE id = ?", (mid, pid))
        os.replace(received_one, file(dossier, pid))
    return pid, mid


async def inserer(con, thread_id: int, agent_id: int, nom: str, type_: str, taille: int,
                  sha256: str, now: str, session_id: Optional[int] = None) -> int:
    """The attachment row, without a carrier message, inside the caller's
    transaction; returns its id. `create` adds the carrier; an attachment
    deposited into a working document has none (`message_id` stays NULL, its
    place is its block).
    """
    cur = await con.execute(
        "INSERT INTO attachments (thread_id, name, type, size, sha256, created_by, "
        "created_session, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
        (thread_id, nom, type_, taille, sha256, agent_id, session_id, now))
    return cur.lastrowid


async def get(db, piece_id: int) -> Optional[dict]:
    """An attachment, with the erasure of its carrier message; None if it does not
    exist. The thread is compared afterwards (`domain/attachments.decider_lecture`).
    """
    return await db.fetchone(
        f"SELECT {_COLS}, m.deleted_at AS message_deleted_at FROM attachments p "
        "LEFT JOIN messages m ON m.id = p.message_id WHERE p.id = ?", (piece_id,))


async def set_type(db, piece_id: int, type_: str) -> None:
    """The recomputed type of a generic attachment (the video was not recognized
    at deposit). The condition on the generic type guards the race with a
    concurrent deposit or write: a type set at deposit is never changed.
    """
    await db.write("UPDATE attachments SET type = ? WHERE id = ? AND type = ?",
                   (type_, piece_id, "application/octet-stream"))


# The author of an attachment (the human who joined it), join of the pattern of
# `db/documents.py`.
# The stored columns under the names the services read.
_COLS = ("p.id, p.thread_id, p.message_id, p.name AS nom, p.type, p.size AS taille, p.sha256, "
         "p.created_by, p.created_session, p.created_at, p.archived_at AS archive_le, "
         "p.archived_by AS archive_par")
_COLS_LIST = (f"{_COLS}, a.name AS author_name, a.agent_type AS author_type, "
               "a.repo AS author_repo, mc.name AS author_machine")
_FROM_LIST = ("attachments p JOIN messages m ON m.id = p.message_id "
               "LEFT JOIN agents a ON a.id = p.created_by "
               "LEFT JOIN machines mc ON mc.id = a.machine_id")


async def page(db, thread_id: int, after: Optional[int], limit: int,
               recent: bool = False, archives: bool = False,
               since: Optional[str] = None) -> tuple[list[dict], int, bool]:
    """The READABLE attachments of the thread by increasing id, after the cursor
    (`recent`: by decreasing id, before the cursor); those whose carrier
    message is erased are not part of it (reading rule, like `lire`). Archived
    ones only with `archives`. `depuis`, those deposited from that instant.
    (rows, total, there are more).
    """
    guard = "" if archives else " AND p.archived_at IS NULL"
    params: tuple = ()
    if since is not None:
        guard += " AND p.created_at >= ?"
        params = (since,)
    total = (await db.fetchone(
        f"SELECT count(*) AS n FROM {_FROM_LIST} "
        f"WHERE p.thread_id = ? AND m.deleted_at IS NULL{guard}", (thread_id, *params)))["n"]
    op, direction, bound = window_id(after, recent)
    rows = await db.fetchall(
        f"SELECT {_COLS_LIST} FROM {_FROM_LIST} WHERE p.thread_id = ? AND p.id {op} ? "
        f"AND m.deleted_at IS NULL{guard} ORDER BY p.id {direction} LIMIT {limit + 1}",
        (thread_id, bound, *params))
    return rows[:limit], total, len(rows) > limit


async def set_archive(db, piece_id: int, at: Optional[str], by: Optional[str]) -> bool:
    """Archives (`le` and `par`) or restores (None) the attachment; the file does
    not move. Returns False if it was already in that state.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE attachments SET archived_at = ?, archived_by = ? WHERE id = ? "
            "AND (archived_at IS NULL) = (? IS NOT NULL)", (at, by, piece_id, at))
        return cur.rowcount == 1


async def remove_item(db, piece: dict, dossier: Path, deleted_by: str, reason: str,
                    now: str) -> bool:
    """Erases the attachment for good: the message that carried it is deleted
    (content erased, the line says who, when, why: the thread shows "attachment
    deleted"), then the file is removed from disk. The `pieces` row stays
    (name, type, size: what is needed to say which attachment was deleted,
    without a byte of content). Returns True if the file was removed (False: it
    was no longer there). Replayable: an already deleted message keeps its
    first trace, the remaining file is removed.
    """
    if piece.get("message_id") is not None:
        async with db.transaction() as con:
            await con.execute(
                "UPDATE messages SET content = '', summary = NULL, evidence = NULL, "
                "deleted_at = ?, deleted_by = ?, deleted_reason = ? "
                "WHERE id = ? AND deleted_at IS NULL",
                (now, deleted_by, reason, piece["message_id"]))
    try:
        file(dossier, piece["id"]).unlink()
        return True
    except FileNotFoundError:
        return False
