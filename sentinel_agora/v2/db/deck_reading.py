"""(v64) A human's last visit to a working document (`lectures_travail`), and the
rows whose news `domain/deck_reading` counts. One row per user and document;
agents are not there.

The marker keeps the largest identifiers of the whole database at the time of
the visit (`blocs.id`, `blocs_remarques.id`, `blocs_versions.rowid`): what is
beyond, in this document, came after.

(v82) The human's list. `ouvert_le` (their last opening; null: never opened),
`range_le` and `range_comment` (how they filed it: `lu`, `sans_ouvrir`,
`tranche`), `sorti_le` (taken out of "Filed" or set back to "new": automatic
filing, computed, only plays again if the thread was closed afterwards),
`signe_le` (the grouped delivery signal of the filing has gone, or did not have
to go; null with `range_le`: pending,
`services/deck_reading.signer_rangements`). Filing also sets the marker: a
filed document only comes back on news that came after.
"""

from __future__ import annotations

from typing import Optional

from ..domain.declaration import HUMAN_TYPE
from .decks import BLOCKS_ALIVE

# One statement per line: the migration runs them one by one in ITS
# transaction, a new database receives them in the full script.
SQL_V64 = (
    """CREATE TABLE lectures_travail (
    user_id            INTEGER NOT NULL REFERENCES users(id),
    document_id        INTEGER NOT NULL REFERENCES documents_travail(id),
    vu_le              TEXT NOT NULL,
    bloc_id_max        INTEGER NOT NULL CHECK (bloc_id_max >= 0),
    remarque_id_max    INTEGER NOT NULL CHECK (remarque_id_max >= 0),
    -- `blocs_versions.rowid` : une reconstruction de `blocs_versions` doit
    -- garder ses rowid (INSERT ... SELECT rowid, ...), sinon ce repere ment.
    version_rowid_max  INTEGER NOT NULL CHECK (version_rowid_max >= 0),
    PRIMARY KEY (user_id, document_id)
) STRICT""",
    "CREATE INDEX ix_lectures_travail_document ON lectures_travail(document_id)",
)

TABLES_V64 = ("lectures_travail",)

# Additive, one statement per line (same rule as v64).
SQL_V82 = (
    "ALTER TABLE lectures_travail ADD COLUMN ouvert_le TEXT",
    "ALTER TABLE lectures_travail ADD COLUMN range_le TEXT",
    "ALTER TABLE lectures_travail ADD COLUMN range_comment TEXT "
    "CHECK (range_comment IN ('lu','sans_ouvrir','tranche'))",
    "ALTER TABLE lectures_travail ADD COLUMN sorti_le TEXT",
    "ALTER TABLE lectures_travail ADD COLUMN signe_le TEXT",
)

# The v82 takeover: a real visit (the front end set it on opening, for the
# `trancher` ones only) becomes `ouvert_le`. The v64 seeding gave each existing
# document the same `vu_le`, the oldest of the table: those rows do not mean an
# opening. A row visited since carries a more recent `vu_le`.
SQL_V82_RESUME = (
    "UPDATE lectures_travail SET ouvert_le = vu_le "
    "WHERE vu_le > (SELECT min(vu_le) FROM lectures_travail)",
)

_MAXIMA = ("(SELECT coalesce(max(id), 0) FROM blocks), "
           "(SELECT coalesce(max(id), 0) FROM block_remarks), "
           "(SELECT coalesce(max(rowid), 0) FROM block_versions)")

# The v64 seeding: each user who has a human row receives, for each existing
# document, a marker at the state of the moment.
PRIME = (
    "INSERT INTO lectures_travail (user_id, document_id, vu_le, bloc_id_max, "
    f"remarque_id_max, version_rowid_max) SELECT u.id, d.id, ?, {_MAXIMA} "
    "FROM users u CROSS JOIN documents_travail d WHERE EXISTS ("
    "SELECT 1 FROM agents a WHERE a.user_id = u.id AND a.agent_type = ?)")

_SET = (
    "INSERT INTO deck_reads (user_id, document_id, seen_on, max_block_id, "
    f"max_remark_id, max_version_rowid) VALUES (?, ?, ?, {_MAXIMA}) "
    "ON CONFLICT (user_id, document_id) DO UPDATE SET seen_on = excluded.seen_on, "
    "max_block_id = excluded.max_block_id, max_remark_id = excluded.max_remark_id, "
    "max_version_rowid = excluded.max_version_rowid")


async def prime(con, now: str) -> int:
    cur = await con.execute(PRIME, (now, HUMAN_TYPE))
    return cur.rowcount


async def _read(x, sql: str, params=()) -> list[dict]:
    if hasattr(x, "fetchall"):
        return await x.fetchall(sql, params)
    cur = await x.execute(sql, params)
    try:
        return [dict(r) for r in await cur.fetchall()]
    finally:
        await cur.close()


def _marks(ids) -> str:
    return ", ".join("?" * len(ids))


async def documents(x, user_id: int, thread_ids: list[int],
                    archives: bool = False) -> list[dict]:
    """The live documents of these threads (neither document nor thread archived),
    with their marker for `user_id` (`vu_le` null: never visited), their live
    blocks and what is needed to date their last activity. Their list
    (`ouvert_le`, `range_le`, `range_comment`, `sorti_le`), the thread state
    and its closing (automatic filing); the author agent (`auteur`) and its
    session role (`auteur_role`); `archives`: archived documents too (the
    archived thread stays out).
    """
    if not thread_ids:
        return []
    guard = "" if archives else "d.archived_at IS NULL AND "
    return await _read(
        x, "SELECT d.id, d.thread_id, t.subject AS thread_subject, d.title, d.nature, "
           "d.audience AS destinataire, d.created_at, d.archived_at AS archive_le, d.pinned_at AS epingle_le, d.pinned_by AS epingle_par, d.owner_agent, "
           "t.state AS thread_state, t.closed_at AS thread_closed_at, "
           # The author, for the filter and sort of the Documents view.
           "(SELECT a.name FROM agents a WHERE a.id = d.owner_agent) AS auteur, "
           "(SELECT s.role FROM sessions s WHERE s.id = d.created_session) AS auteur_role, "
           "l.seen_on AS vu_le, l.max_block_id AS bloc_id_max, l.max_remark_id AS remarque_id_max, l.max_version_rowid AS version_rowid_max, "
           "l.opened_at AS ouvert_le, l.filed_at AS range_le, l.filed_comment AS range_comment, l.dismissed_at AS sorti_le, "
           f"{BLOCKS_ALIVE} AS blocs_vivants, "
           "(SELECT coalesce(max(b.version), 1) FROM blocks b WHERE b.document_id = d.id AND b.archived_at IS NULL) AS version_max, "
           "(EXISTS (SELECT 1 FROM blocks b WHERE b.document_id = d.id AND b.archived_at IS NULL AND b.status = 'a_refaire') "
           " OR EXISTS (SELECT 1 FROM block_remarks r JOIN agents a ON a.id = r.by_agent "
           "  WHERE r.document_id = d.id AND a.agent_type = ? AND r.resolved_on IS NULL "
           "  AND r.at >= coalesce((SELECT max(b2.updated_at) FROM blocks b2 WHERE b2.document_id = d.id AND b2.updated_by <> r.by_agent), ''))) AS attente_agent, "
           "(SELECT max(b.updated_at) FROM blocks b WHERE b.document_id = d.id) AS bloc_modifie_le, "
           "(SELECT max(r.at) FROM block_remarks r WHERE r.document_id = d.id) AS remarque_le "
           "FROM decks d JOIN threads t ON t.id = d.thread_id "
           "LEFT JOIN deck_reads l ON l.document_id = d.id AND l.user_id = ? "
           f"WHERE {guard}t.state <> 'archive' AND d.thread_id IN ({_marks(thread_ids)})",
        (HUMAN_TYPE, user_id, *thread_ids))


async def deck_context(x, document_ids: list[int]) -> list[dict]:
    """For these documents, `touche` (a human has already decided a block or left
    a remark), the author agent (`auteur`, its session role `auteur_role`) and
    the start of the first content block (`extrait`).
    """
    if not document_ids:
        return []
    return await _read(
        x, "SELECT d.id, "
           "(EXISTS (SELECT 1 FROM blocks b WHERE b.document_id = d.id AND b.archived_at IS NULL "
           "  AND b.status IS NOT NULL AND b.status <> 'a_voir') "
           " OR EXISTS (SELECT 1 FROM block_remarks r JOIN agents a ON a.id = r.by_agent "
           "  WHERE r.document_id = d.id AND a.agent_type = ?)) AS touche, "
           "(SELECT a.name FROM agents a WHERE a.id = d.owner_agent) AS auteur, "
           "(SELECT s.role FROM sessions s WHERE s.id = d.created_session) AS auteur_role, "
           "(SELECT coalesce(nullif(b.content, ''), b.caption) FROM blocks b WHERE b.document_id = d.id "
           "  AND b.archived_at IS NULL AND b.type <> 'section' ORDER BY b.position LIMIT 1) AS extrait "
           f"FROM decks d WHERE d.id IN ({_marks(document_ids)})",
        (HUMAN_TYPE, *document_ids))


async def deck_preview_blocks(x, document_ids: list[int]) -> list[dict]:
    """Return live blocks and their attachment metadata for these decks, ordered
    by deck, position, and block id, to build list preview fields.
    """
    if not document_ids:
        return []
    return await _read(
        x, "SELECT b.document_id, b.type, coalesce(b.content, '') AS content, "
           "b.piece_id, coalesce(a.name, '') AS attachment_name, "
           "coalesce(a.type, '') AS attachment_type "
           "FROM blocks b LEFT JOIN attachments a ON a.id = b.piece_id "
           f"WHERE b.document_id IN ({_marks(document_ids)}) "
           "AND b.archived_at IS NULL "
           "ORDER BY b.document_id ASC, b.position ASC, b.id ASC",
        tuple(document_ids))


async def new_items(x, user_id: int, document_ids: list[int]) -> tuple[list, list, list]:
    """The rows beyond the marker of `user_id` (beyond 0 without a marker), for
    these documents: (blocks, versions other than adds, remarks), each with its
    `document_id`.
    """
    if not document_ids:
        return [], [], []
    m, ids = _marks(document_ids), tuple(document_ids)
    joint = "LEFT JOIN deck_reads l ON l.document_id = {doc} AND l.user_id = ?"
    blocks = await _read(
        x, "SELECT b.id, b.document_id, b.created_by FROM blocks b "
           + joint.format(doc="b.document_id")
           + f" WHERE b.document_id IN ({m}) AND b.id > coalesce(l.max_block_id, 0)",
        (user_id, *ids))
    versions = await _read(
        x, "SELECT v.rowid AS rowid, v.block_id AS bloc_id, b.document_id, v.operation AS geste, v.by_agent AS par_agent "
           "FROM block_versions v JOIN blocks b ON b.id = v.block_id "
           + joint.format(doc="b.document_id")
           + f" WHERE b.document_id IN ({m}) AND v.rowid > coalesce(l.max_version_rowid, 0) "
           "AND v.operation <> 'ajout'",
        (user_id, *ids))
    remarks = await _read(
        x, "SELECT r.id, r.document_id, r.by_agent AS par_agent, a.agent_type = ? AS humain "
           "FROM block_remarks r JOIN agents a ON a.id = r.by_agent "
           + joint.format(doc="r.document_id")
           + f" WHERE r.document_id IN ({m}) AND r.id > coalesce(l.max_remark_id, 0)",
        (HUMAN_TYPE, user_id, *ids))
    return blocks, versions, remarks


async def landmark(x, user_id: int, document_id: int) -> Optional[dict]:
    rows = await _read(x, "SELECT seen_on AS vu_le, max_block_id AS bloc_id_max, max_remark_id AS remarque_id_max, max_version_rowid AS version_rowid_max, "
                          "opened_at AS ouvert_le, filed_at AS range_le, filed_comment AS range_comment, dismissed_at AS sorti_le, signalled_at AS signe_le "
                          "FROM deck_reads WHERE user_id = ? AND document_id = ?",
                       (user_id, document_id))
    return rows[0] if rows else None


# -- the human's list -----------------------------------------------------

# A new row with its marker, without touching an existing row.
_AMORCER_LINE = (
    "INSERT INTO deck_reads (user_id, document_id, seen_on, max_block_id, "
    f"max_remark_id, max_version_rowid) VALUES (?, ?, ?, {_MAXIMA}) "
    "ON CONFLICT (user_id, document_id) DO NOTHING")


async def open_up(con, user_id: int, document_id: int, now: str, came_back: bool) -> None:
    """The visit (`_POSER`) and the opening: `ouvert_le`. `ressorti`: the document
    was filed and has changed since: opening it puts it back in the list
    ("opened"), without a signal.
    """
    await con.execute(_SET, (user_id, document_id, now))
    output = ", filed_at = NULL, filed_comment = NULL, signalled_at = NULL" if came_back else ""
    await con.execute(f"UPDATE deck_reads SET opened_at = ?{output} "
                      "WHERE user_id = ? AND document_id = ?", (now, user_id, document_id))


async def file(con, user_id: int, document_id: int, now: str,
                 comment: Optional[str] = None, signal: bool = False) -> None:
    """Files the document for `user_id` and sets the marker. `comment` absent:
    `lu` if it was opened, `sans_ouvrir` otherwise. `signe`: the signal has
    already gone ("I have decided"); otherwise it waits for
    `signer_rangements`.
    """
    await con.execute(_SET, (user_id, document_id, now))
    await con.execute(
        "UPDATE deck_reads SET filed_at = ?, filed_comment = coalesce(?, "
        "CASE WHEN opened_at IS NULL THEN 'sans_ouvrir' ELSE 'lu' END), "
        "signalled_at = ? WHERE user_id = ? AND document_id = ?",
        (now, comment, now if signal else None, user_id, document_id))


async def sortir(con, user_id: int, document_id: int, now: str, new: bool) -> None:
    """Takes the document out of the filed ones ("Undo", "take out of Filed"); a
    pending signal no longer goes. `nouveau`: it becomes never opened again.
    `sorti_le` also sets aside automatic filing. Without a row: a new row,
    marker included.
    """
    await con.execute(_AMORCER_LINE, (user_id, document_id, now))
    is_open = ", opened_at = NULL" if new else ""
    await con.execute(
        "UPDATE deck_reads SET filed_at = NULL, filed_comment = NULL, signalled_at = NULL, "
        f"dismissed_at = ?{is_open} WHERE user_id = ? AND document_id = ?",
        (now, user_id, document_id))


async def pending_filings(x) -> list[dict]:
    """The filings whose signal has not gone (`signe_le` null), of all users, with
    what is needed to group (author, thread) and write the line; oldest first.
    """
    return await _read(
        x, "SELECT l.user_id, l.document_id, l.filed_at AS range_le, l.filed_comment AS range_comment, d.thread_id, "
           "t.subject AS thread_subject, d.title, d.nature, d.audience AS destinataire, d.owner_agent, "
           "d.created_session FROM deck_reads l "
           "JOIN decks d ON d.id = l.document_id "
           "JOIN threads t ON t.id = d.thread_id "
           "WHERE l.filed_at IS NOT NULL AND l.signalled_at IS NULL "
           "ORDER BY l.filed_at, l.document_id")


async def mark_signes(con, user_id: int, document_ids: list[int], now: str) -> int:
    """The signal of these filings has gone (or did not have to). Only those still
    filed and pending: an "Undo" arriving meanwhile stays without a signal.
    """
    if not document_ids:
        return 0
    cur = await con.execute(
        f"UPDATE deck_reads SET signalled_at = ? WHERE user_id = ? "
        f"AND document_id IN ({_marks(document_ids)}) AND filed_at IS NOT NULL "
        "AND signalled_at IS NULL", (now, user_id, *document_ids))
    return cur.rowcount


async def reads_of(x, user_id: int, document_ids: list[int]) -> list[dict]:
    """The list of `user_id` for these documents, what agents read
    (`etat_humain`); a document without a row is not in it.
    """
    if not document_ids:
        return []
    return await _read(
        x, "SELECT document_id, seen_on AS vu_le, max_block_id AS bloc_id_max, max_remark_id AS remarque_id_max, max_version_rowid AS version_rowid_max, "
           "opened_at AS ouvert_le, filed_at AS range_le, filed_comment AS range_comment, dismissed_at AS sorti_le FROM deck_reads "
           f"WHERE user_id = ? AND document_id IN ({_marks(document_ids)})",
        (user_id, *document_ids))


async def thread_human(x, thread_id: int) -> Optional[dict]:
    """The user of the thread's first human row (that of
    `services/documents.nom_de_l_humain`), whose list agents read: `user_id`,
    `nom`, the thread state and its closing.
    """
    rows = await _read(
        x, "SELECT a.user_id, coalesce(u.display_name, a.name) AS nom, "
           "t.state AS thread_state, t.closed_at AS thread_closed_at "
           "FROM thread_participants p JOIN agents a ON a.id = p.agent_id "
           "JOIN threads t ON t.id = p.thread_id LEFT JOIN users u ON u.id = a.user_id "
           "WHERE p.thread_id = ? AND a.agent_type = ? AND a.user_id IS NOT NULL "
           "ORDER BY p.joined_at, a.id LIMIT 1", (thread_id, HUMAN_TYPE))
    return rows[0] if rows else None
