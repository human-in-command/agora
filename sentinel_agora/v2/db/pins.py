"""Per-user thread marks (v45; v46): the `thread_pins` table and its accesses. The
rules (who may mark, which mark and note) are pure: `domain/pins.py`.

One row per (user, thread), hence one mark: `epingle`, `attente` (with its
optional note) or `fond`. Marking twice doubles nothing, removing the mark of
an unmarked thread does nothing. `pinned_at` is the date the mark was set
("since"): changing the note of a wait keeps it, changing the mark resets it.
Neither an agent nor a session: the mark is an interface preference.
"""

from __future__ import annotations

from typing import Optional

# One statement per line: the migration runs them one by one in ITS
# transaction, a new database receives them in the full script.
SQL_V45 = (
    """CREATE TABLE thread_pins (
    user_id    INTEGER NOT NULL REFERENCES users(id),
    thread_id  INTEGER NOT NULL REFERENCES threads(id),
    pinned_at  TEXT NOT NULL,
    PRIMARY KEY (user_id, thread_id)
) STRICT""",
)

TABLES_V45 = ("thread_pins",)

# (v46) The mark type and the note of a wait. A CHECK cannot be added with
# ALTER: rebuild through a new table, the existing pin becomes `epingle` (same
# set date). Nothing references `thread_pins`. The same statements for the
# migration and for the new database (which starts from the v45 shape, empty).
# The three marks and the note bound are those of `domain/pins.MARQUES` and
# `NOTE_MAX` (test_epingles.py checks it).
COLS_V46 = ("user_id", "thread_id", "kind", "note", "pinned_at")
SQL_V46 = (
    """CREATE TABLE thread_pins_neuve (
    user_id    INTEGER NOT NULL REFERENCES users(id),
    thread_id  INTEGER NOT NULL REFERENCES threads(id),
    kind       TEXT NOT NULL DEFAULT 'epingle' CHECK (kind IN ('epingle','attente','fond')),
    note       TEXT,
    pinned_at  TEXT NOT NULL,
    PRIMARY KEY (user_id, thread_id),
    CHECK (note IS NULL OR (kind = 'attente' AND length(note) <= 120))
) STRICT""",
    f"INSERT INTO thread_pins_neuve ({', '.join(COLS_V46)}) "
    "SELECT user_id, thread_id, 'epingle', NULL, pinned_at FROM thread_pins",
    "DROP TABLE thread_pins",
    "ALTER TABLE thread_pins_neuve RENAME TO thread_pins",
)


async def mark_it(db, user_id: int, thread_id: int, kind: str, note: Optional[str],
                  now: str) -> Optional[str]:
    """Sets the (already validated) mark; returns the previous mark, or None. The
    set date does not move if the mark stays the same.
    """
    before_value = await db.fetchone("SELECT kind FROM thread_pins WHERE user_id = ? AND thread_id = ?",
                              (user_id, thread_id))
    await db.write(
        "INSERT INTO thread_pins (user_id, thread_id, kind, note, pinned_at) VALUES (?, ?, ?, ?, ?) "
        "ON CONFLICT (user_id, thread_id) DO UPDATE SET "
        "pinned_at = CASE WHEN thread_pins.kind = excluded.kind THEN thread_pins.pinned_at "
        "ELSE excluded.pinned_at END, kind = excluded.kind, note = excluded.note",
        (user_id, thread_id, kind, note, now))
    return before_value["kind"] if before_value else None


async def pin_item(db, user_id: int, thread_id: int, now: str) -> bool:
    """Pins the thread for the user (another mark becomes the pin); returns False
    if it already was.
    """
    return await mark_it(db, user_id, thread_id, "epingle", None, now) != "epingle"


async def unpin_item(db, user_id: int, thread_id: int) -> None:
    """Removes the thread's mark, whatever it is."""
    await db.write("DELETE FROM thread_pins WHERE user_id = ? AND thread_id = ?",
                   (user_id, thread_id))


def vue(kind: str, note: Optional[str], pinned_at: str) -> dict:
    """The mark as the view carries it: `{kind, note, depuis}`."""
    return {"kind": kind, "note": note, "depuis": pinned_at}


async def de(db, user_id: Optional[int]) -> dict[int, dict]:
    """The user's marks, by thread (none without a user)."""
    if user_id is None:
        return {}
    rows = await db.fetchall(
        "SELECT thread_id, kind, note, pinned_at FROM thread_pins WHERE user_id = ?", (user_id,))
    return {r["thread_id"]: vue(r["kind"], r["note"], r["pinned_at"]) for r in rows}
