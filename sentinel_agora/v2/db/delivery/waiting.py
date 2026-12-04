"""Wait and pulse (columns of `sessions`, §1.5: the pulse has no table). See
`db/delivery/__init__.py` for the overview of the package.
"""

from typing import Optional


async def set_waiting(db, session_id: int, until: Optional[str]) -> None:
    await db.write("UPDATE sessions SET waiting_until = ? WHERE id = ?", (until, session_id))


async def mark_read(db, session_id: int, now: str) -> None:
    await db.write("UPDATE sessions SET last_read_at = ? WHERE id = ?", (now, session_id))


async def pulse(db, session_id: int, state: str, now: str) -> None:
    await db.write("UPDATE sessions SET last_pulse_at = ?, pulse_state = ? WHERE id = ?",
                   (now, state, session_id))
