"""The repositories a machine proposes and the user ignores (v83).

One row per machine and per repository (`cle`: its normalized path,
`domain/lancement.cle_depot`, like the approval box of `choix_inventaire`).
Ignoring is INDEPENDENT of the box: it no longer counts the repository among
those "to approve" (`depots_a_cocher`), it approves nothing and changes no
spawn. Reversible: "Stop ignoring" deletes the row.
"""

from __future__ import annotations

# Additive: one statement per line (the migration runs them one by one, a new
# database receives them in the full script).
SQL_V84 = (
    """CREATE TABLE depots_ignores (
    machine_id INTEGER NOT NULL REFERENCES machines(id),
    cle        TEXT NOT NULL CHECK (length(cle) BETWEEN 1 AND 1024),
    ignore_le  TEXT NOT NULL,
    ignore_par TEXT NOT NULL CHECK (length(ignore_par) BETWEEN 1 AND 100),
    PRIMARY KEY (machine_id, cle)
) STRICT""",
)
TABLES_V84 = ("depots_ignores",)


async def dismiss(db, machine_id: int, key_value: str, now: str, by: str) -> None:
    await db.write(
        "INSERT INTO ignored_repositories (machine_id, key, ignored_at, ignored_by) "
        "VALUES (?,?,?,?) ON CONFLICT(machine_id, key) DO UPDATE SET "
        "ignored_at = excluded.ignored_at, ignored_by = excluded.ignored_by",
        (machine_id, key_value, now, by))


async def stop_dismissing(db, machine_id: int, key_value: str) -> None:
    await db.write("DELETE FROM ignored_repositories WHERE machine_id = ? AND key = ?",
                   (machine_id, key_value))
