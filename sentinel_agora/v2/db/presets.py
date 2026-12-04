"""The operator's message presets: the CRUD SQL, moved out of `routes/admin.py`.
The DDL lives in `db/schema.py` (`PRESETS_SQL`), single source of the bounds.
"""

from typing import Optional

from .people import owner_or_default

_COLS = "id, title, content, created_at, updated_at, owner_user_id, place AS lieu"


async def count(db, proprietaire: Optional[int]) -> int:
    """The presets of `proprietaire`; `None`: none."""
    return (await db.fetchone("SELECT count(*) AS n FROM presets WHERE owner_user_id = ?",
                              (proprietaire,)))["n"]


async def page(db, limit: int, offset: int, proprietaire: Optional[int]) -> list[dict]:
    """Those of `proprietaire`, by title (ties by id)."""
    return await db.fetchall(
        f"SELECT {_COLS} FROM presets WHERE owner_user_id = ? "
        f"ORDER BY title, id LIMIT {int(limit)} OFFSET {int(offset)}", (proprietaire,))


async def get(db, preset_id: int) -> Optional[dict]:
    return await db.fetchone(f"SELECT {_COLS} FROM presets WHERE id = ?", (preset_id,))


async def create(db, title: str, content: str, now: str,
                 proprietaire: Optional[int] = None, lieu: str = "fil") -> int:
    """The preset belongs to `proprietaire` (the user the operator acts for);
    without one, to the only platform admin (`ProprietaireIntrouvable`
    otherwise).
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "INSERT INTO presets (title, content, created_at, updated_at, owner_user_id, place) "
            "VALUES (?, ?, ?, ?, ?, ?)",
            (title, content, now, now, await owner_or_default(con, proprietaire), lieu))
        return cur.lastrowid


async def update(db, preset_id: int, fields: dict, now: str) -> None:
    """`fields`: columns `title`, `content`, `lieu` (fixed names, never those of a
    request body); `updated_at` advances.
    """
    assert set(fields) <= {"title", "content", "lieu"}
    sets = ", ".join(f"{'place' if k == 'lieu' else k} = ?" for k in fields)
    await db.write(f"UPDATE presets SET {sets}, updated_at = ? WHERE id = ?",
                   (*fields.values(), now, preset_id))


async def delete(db, preset_id: int, proprietaire: int) -> bool:
    """Only if it belongs to `proprietaire`."""
    async with db.transaction() as con:
        cur = await con.execute("DELETE FROM presets WHERE id = ? AND owner_user_id = ?",
                                (preset_id, proprietaire))
        return cur.rowcount > 0
