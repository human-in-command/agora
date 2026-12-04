"""A machine's system and a session's shell in the database (migration v22). The
meaning and validation live in `domain/systeme.py`.

Two columns at the end of tables, `machines.systeme` (JSON) and
`sessions.shell`, with ALTER: a new database receives these statements after
the full schema (`schema.full_sql`), the shape of the production database,
migrated to v22.
"""

from __future__ import annotations

import json
from typing import Optional

# (table, column, definition)
COLUMNS = (
    ("machines", "systeme", "TEXT CHECK (systeme IS NULL OR json_valid(systeme))"),
    ("sessions", "shell", "TEXT CHECK (shell IS NULL OR length(shell) BETWEEN 1 AND 40)"),
)
ALTERS = tuple(f"ALTER TABLE {t} ADD COLUMN {c} {d}" for t, c, d in COLUMNS)
SCHEMA = "".join(stmt + ";\n" for stmt in ALTERS)


async def post_system(db, machine_id: int, systeme: dict) -> None:
    """The last declarer wins (hook or machine service)."""
    await db.write("UPDATE machines SET system = ? WHERE id = ?",
                   (json.dumps(systeme, ensure_ascii=False), machine_id))


async def set_shell(db, session_id: int, shell: Optional[str]) -> None:
    await db.write("UPDATE sessions SET shell = ? WHERE id = ?", (shell, session_id))


async def system_of(db, machine_id: int) -> Optional[dict]:
    """The system declared by the machine (welcome sheet), None if it did not say."""
    r = await db.fetchone("SELECT system AS systeme FROM machines WHERE id = ?", (machine_id,))
    return lire(r["systeme"]) if r else None


def lire(v: Optional[str]) -> Optional[dict]:
    if not v:
        return None
    try:
        d = json.loads(v)
    except ValueError:
        return None
    return d if isinstance(d, dict) else None
