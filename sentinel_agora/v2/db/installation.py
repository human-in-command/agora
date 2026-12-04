"""Installation codes (migration v27). The pure rules live in
`domain/installation.py`, the routes in `routes/installation.py`.

One table, `installation_codes`: one code per row, created by the user in their
interface, kept by its FINGERPRINT only. It is exchanged once for a machine
token (`echanger`, one transaction: the code is marked used and the token set
together, or nothing). A code may be TIED to an existing machine ("Reinstall"):
the exchange then replaces its active token and ends its open sessions, like an
enrollment approved with replacement.

The set token carries `issued_via = 'enrollment'` (the `machine_tokens`
constraint only admits `enrolement` and `amorce`; rebuilding it for a label was
not worth the risk) and NULL `enrollment_id`; the code row carries `token_id`:
it is what says "through installation".

A new database receives these statements after the full schema
(`schema.full_sql`): the shape of the production database, migrated to v27.
"""

from __future__ import annotations

from typing import Optional

TABLES = ("installation_codes",)

SQL = (
    """CREATE TABLE IF NOT EXISTS installation_codes (
    id           INTEGER PRIMARY KEY,
    code_hash    TEXT NOT NULL UNIQUE CHECK (length(code_hash) = 64),
    -- Code lie : reinstaller CETTE machine (son jeton actif est remplace).
    machine_id   INTEGER REFERENCES machines(id),
    created_at   TEXT NOT NULL,
    created_by   TEXT NOT NULL CHECK (length(created_by) BETWEEN 1 AND 100),
    expires_at   TEXT NOT NULL,
    used_at      TEXT,
    used_machine TEXT,
    used_ip      TEXT,
    token_id     INTEGER REFERENCES machine_tokens(id),
    CHECK ((used_at IS NULL) = (token_id IS NULL))
) STRICT""",
    "CREATE INDEX IF NOT EXISTS ix_installation_codes_vivants "
    "ON installation_codes(used_at, expires_at)",
)
SCHEMA = "".join(stmt + ";\n" for stmt in SQL)


async def alive(db, now: str, proprietaire: Optional[int]) -> int:
    """The still exchangeable codes (neither used nor due) of `proprietaire`
    (another user's codes do not eat into the limit of theirs; without an
    owner, those that have none).
    """
    row = await db.fetchone(
        "SELECT count(*) AS n FROM installation_codes WHERE used_at IS NULL AND expires_at > ? "
        "AND owner_user_id IS ?", (now, proprietaire))
    return row["n"]


async def create(db, code_hash: str, machine_id: Optional[int], by: str, now: str,
                expires_at: str, proprietaire: Optional[int] = None) -> int:
    """Raises sqlite3.IntegrityError if the fingerprint already exists (to be
    withdrawn). `proprietaire`: the user creating the code, to whom the
    enrolled machine will belong.
    """
    return await db.write(
        "INSERT INTO installation_codes (code_hash, machine_id, created_at, created_by, "
        "expires_at, owner_user_id) VALUES (?, ?, ?, ?, ?, ?)",
        (code_hash, machine_id, now, by[:100], expires_at, proprietaire))


async def find(db, code_hash: str) -> Optional[dict]:
    return await db.fetchone(
        "SELECT c.id, c.machine_id, m.name AS machine_liee, c.expires_at, c.used_at, "
        "       c.used_machine, c.owner_user_id "
        "FROM installation_codes c LEFT JOIN machines m ON m.id = c.machine_id "
        "WHERE c.code_hash = ?", (code_hash,))


async def exchange(db, code_id: int, machine: str, linked: bool, token_hash: str, now: str,
                   ip: str) -> dict:
    """Exchanges a code (already judged exchangeable) for a token, in ONE
    transaction. `machine`: the name to enroll (that of the tied machine if
    `liee`), looked up at the code's owner (uniqueness is (owner, name); a
    machine of the same name at another user is not theirs, they enroll a new
    one). Returns `{"status": ...}`:

    - `ok` (+ `machine`, `replaced`, `sessions_ended`, `sessions_ended_ids` (it
      is up to the caller to make them leave their threads), `token_id`);
    - `deja_utilise`: another exchange took it just before (race);
    - `machine_existe`: the machine has an active token and the code is not
      tied to it: nothing is kept, the code stays exchangeable.
    """
    from .machines import end_sessions, revoke_active
    from .people import owner_or_default
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT id, owner_user_id FROM installation_codes WHERE id = ? AND used_at IS NULL",
            (code_id,))
        code = await cur.fetchone()
        if code is None:
            return {"status": "deja_utilise"}
        proprietaire = await owner_or_default(con, code[1])
        cur = await con.execute("SELECT id FROM machines WHERE name = ? AND owner_user_id = ? "
                                "AND interface = 0", (machine, proprietaire))
        row = await cur.fetchone()
        replaced, ended_ids = False, []
        if row is None:
            cur = await con.execute(
                "INSERT INTO machines (name, kind, is_operator, created_at, owner_user_id) "
                "VALUES (?, 'machine', 0, ?, ?)", (machine, now, proprietaire))
            machine_id = cur.lastrowid
        else:
            machine_id = row[0]
            cur = await con.execute(
                "SELECT id FROM machine_tokens WHERE machine_id = ? AND revoked_at IS NULL",
                (machine_id,))
            if await cur.fetchone() is not None:
                if not linked:
                    return {"status": "machine_existe", "machine": machine}
                await revoke_active(con, machine_id, "installation",
                                     f"remplace par le code d'installation #{code_id}", now)
                ended_ids = await end_sessions(con, machine_id, now)
                replaced = True
        cur = await con.execute(
            "INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via) "
            "VALUES (?, ?, ?, 'enrollment')", (machine_id, token_hash, now))
        token_id = cur.lastrowid
        cur = await con.execute(
            "UPDATE installation_codes SET used_at = ?, used_machine = ?, used_ip = ?, "
            "token_id = ? WHERE id = ? AND used_at IS NULL",
            (now, machine, ip, token_id, code_id))
        if cur.rowcount != 1:     # pragma: no cover - garde par le SELECT sous verrou
            raise RuntimeError("code d'installation pris pendant l'echange")
    return {"status": "ok", "machine": machine, "replaced": replaced,
            "sessions_ended": len(ended_ids), "sessions_ended_ids": ended_ids,
            "token_id": token_id}
