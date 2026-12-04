"""The probes of `GET /v2/health` (§2.8): the SQL, moved out of
`routes/health.py`.
"""

from typing import Optional


async def probe_write(con, subject: str, now: str) -> None:
    """A row inserted then deleted, inside the caller's transaction."""
    await con.execute(
        "INSERT INTO auth_refusals (reason, subject, source_ip, first_at, last_at) "
        "VALUES ('sonde', ?, '-', ?, ?)", (subject, now, now))
    await con.execute(
        "DELETE FROM auth_refusals WHERE reason = 'sonde' AND subject = ?", (subject,))


async def user_version(db) -> int:
    return (await db.fetchone("PRAGMA user_version"))["user_version"]


async def tables(db) -> list[dict]:
    """The tables of the database (name, STRICT), excluding sqlite's internal
    tables.
    """
    return await db.fetchall(
        "SELECT name, strict FROM pragma_table_list WHERE schema = 'main' "
        "AND name NOT LIKE 'sqlite_%'")


async def machines_count(db) -> int:
    return (await db.fetchone("SELECT count(*) AS n FROM machines WHERE interface = 0"))["n"]


async def token_uses(db, machine_id: int) -> Optional[dict]:
    return await db.fetchone(
        "SELECT uses_count FROM machine_tokens WHERE machine_id = ?", (machine_id,))
