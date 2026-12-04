"""Machines, tokens, enrollments, refusals (§1.1 of the design).

Foundation: authenticate a token, trace a refusal, bootstrap a machine, list
refusals. Then: enrollments (request, poll, decision, handover), machine list,
revocation.

The plaintext token never enters here: the functions only receive its
fingerprint. Handover and revocation are each a transaction: a token handed
over twice, or a revocation leaving sessions open, cannot exist.
"""

import re
from typing import Optional

from ..compat import values
from .people import owner_or_default

SCHEMA = """
-- Une ligne par machine ou application, stable dans le temps : un re-enrolement change
-- le jeton, pas la machine. Forme v32 : la v33 (`_MACHINES_V33` de
-- `db/schema.py`, jouee aussi sur une base neuve) ajoute `owner_user_id NOT NULL` et
-- l'unicite (owner_user_id, name).
CREATE TABLE machines (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 63),
    kind        TEXT NOT NULL CHECK (kind IN ('machine','application')),
    is_operator INTEGER NOT NULL DEFAULT 0 CHECK (is_operator IN (0,1)),
    created_at  TEXT NOT NULL
) STRICT;

-- Jetons : seule l'empreinte sha-256 est stockee. Un seul jeton actif par machine.
CREATE TABLE machine_tokens (
    id             INTEGER PRIMARY KEY,
    machine_id     INTEGER NOT NULL REFERENCES machines(id),
    token_hash     TEXT NOT NULL UNIQUE,
    issued_at      TEXT NOT NULL,
    issued_via     TEXT NOT NULL CHECK (issued_via IN ('enrolement','amorce')),
    enrollment_id  INTEGER REFERENCES enrollments(id),
    revoked_at     TEXT,
    revoked_by     TEXT,
    revoked_reason TEXT,
    last_ip        TEXT,
    last_used_at   TEXT,
    uses_count     INTEGER NOT NULL DEFAULT 0,
    CHECK ((revoked_at IS NULL) = (revoked_reason IS NULL))
) STRICT;
CREATE UNIQUE INDEX ux_machine_tokens_actif ON machine_tokens(machine_id) WHERE revoked_at IS NULL;

-- Enrolement par code court (RFC 8628). device_code stocke hache ; jeton jamais stocke en clair.
CREATE TABLE enrollments (
    id               INTEGER PRIMARY KEY,
    device_code_hash TEXT NOT NULL UNIQUE,
    user_code        TEXT NOT NULL CHECK (length(user_code) = 6),
    machine_name     TEXT NOT NULL,
    kind             TEXT NOT NULL CHECK (kind IN ('machine','application')),
    state            TEXT NOT NULL DEFAULT 'en_attente'
                     CHECK (state IN ('en_attente','approuve','refuse','remis','expire')),
    requested_at     TEXT NOT NULL,
    expires_at       TEXT NOT NULL,
    requested_ip     TEXT,
    interval_s       INTEGER NOT NULL,
    last_poll_at     TEXT,
    polls_count      INTEGER NOT NULL DEFAULT 0,
    decided_at       TEXT,
    decided_by       TEXT,
    decision_note    TEXT,
    replace_active   INTEGER NOT NULL DEFAULT 0 CHECK (replace_active IN (0,1)),
    delivered_at     TEXT
) STRICT;
CREATE UNIQUE INDEX ux_enrollments_code_vivant ON enrollments(user_code) WHERE state IN ('en_attente','approuve');
CREATE INDEX ix_enrollments_etat ON enrollments(state, expires_at);

-- Refus d'authentification et d'enrolement, agreges (un etat, pas un journal).
CREATE TABLE auth_refusals (
    reason    TEXT NOT NULL,
    subject   TEXT NOT NULL,
    source_ip TEXT NOT NULL,
    first_at  TEXT NOT NULL,
    last_at   TEXT NOT NULL,
    count     INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (reason, subject, source_ip)
) STRICT, WITHOUT ROWID;
"""

# The machine name: checked in Python (the database only checks the length).
# `agora` is reserved: `<name>@agora` is a human's address
# (`domain/identity.INTERFACE`), no machine masks it.
RE_MACHINE = re.compile(r"^(?!agora$)[a-z0-9][a-z0-9-]{0,62}$")

# (v63) A retired machine stays in the database, hidden from the list by
# default. NULL: visible. ALTER only: the v33 CREATE is frozen.
SQL_V63 = (
    "ALTER TABLE machines ADD COLUMN retired_at TEXT",
)


# (v90) The account that the machine of an `agora enroler` request will belong
# to: only that account approves it. NULL: a request from before v90, refused
# at approval. ALTER only.
SQL_V90 = (
    "ALTER TABLE enrollments ADD COLUMN compte TEXT "
    "CHECK (compte IS NULL OR length(compte) BETWEEN 1 AND 63)",
)


# (v94) A user's interface machine, carrier of their human row when they have
# no machine of their own (a newcomer who only reads and writes). Named `agora`
# (reserved name: `RE_MACHINE`, and a human's handle is already `name@agora`),
# never a token, never listed or found by its name: only their human row sees
# it, through `agents.machine_id`. ALTER only.
INTERFACE_MACHINE = "agora"
SQL_V94 = (
    "ALTER TABLE machines ADD COLUMN interface INTEGER NOT NULL DEFAULT 0 "
    "CHECK (interface IN (0, 1))",
)


# Since schema 101 the database spells the enrollment state, the way a token was
# issued and the account column in English. The layers above still read the
# previous words: this module translates both ways.
_STATE = "enrollments.state"
_ISSUED = "machine_tokens.issued_via"


def _enrollment(row: Optional[dict]) -> Optional[dict]:
    if row is None:
        return None
    return {**dict(row), "state": values.to_old(_STATE, row["state"])}


def _listed(row: Optional[dict]) -> Optional[dict]:
    if row is None:
        return None
    return {**dict(row), "issued_via": values.to_old(_ISSUED, row["issued_via"])}


def list_filter(include_withdrawn: bool) -> str:
    """The filter of `GET /v2/admin/machines` (alias `m`). The operator is never
    in it, nor is the interface machine. Without `inclure_retirees`, retired
    machines neither. The row rule is `domain.removal.visible`.
    """
    clause = "m.is_operator = 0 AND m.interface = 0"
    if not include_withdrawn:
        clause += " AND m.retired_at IS NULL"
    return clause


async def find_token(db, token_hash: str) -> Optional[dict]:
    """The token, its machine and its owner, by fingerprint; None if unknown. With
    the state of the owner's account (`user_state`), in the same query.
    """
    return await db.fetchone(
        "SELECT t.id AS token_id, t.revoked_at, t.revoked_reason, t.revoked_by, t.issued_at, "
        "       m.id AS machine_id, m.name AS machine, m.kind, m.is_operator, "
        "       u.id AS user_id, u.login AS user_login, u.display_name AS user_name, "
        "       u.state AS user_state "
        "FROM machine_tokens t JOIN machines m ON m.id = t.machine_id "
        "LEFT JOIN users u ON u.id = m.owner_user_id "
        "WHERE t.token_hash = ?",
        (token_hash,), light=True,
    )


async def find_token_by_id(db, token_id: int) -> Optional[dict]:
    return await db.fetchone(
        "SELECT id, machine_id, issued_at, revoked_at FROM machine_tokens WHERE id = ?",
        (token_id,))


async def touch_token(db, token_id: int, now: str, source_ip: str) -> None:
    """The token usage (`last_used_at`, `uses_count`, `last_ip`). Rewritten beyond
    `presence_ecrite.DELAI_S` since the last write by this process, or right
    away if the IP changes; skipped usages are added to `uses_count` at the
    next write (a service stop loses at most those of the last `DELAI_S`
    seconds).
    """
    from .. import clock
    from ..domain import written_presence as pe
    mem, t = pe.memory(db), clock.parse(now)
    latest, ip, pending = mem.get(("jeton", token_id), (None, None, 0))
    if not pe.to_write(latest, t, transition=ip is not None and ip != source_ip):
        mem[("jeton", token_id)] = (latest, ip, pending + 1)
        return
    mem[("jeton", token_id)] = (t, source_ip, 0)
    await db.write(
        "UPDATE machine_tokens SET last_used_at = ?, uses_count = uses_count + ?, "
        "last_ip = ? WHERE id = ?",
        (now, pending + 1, source_ip, token_id),
    )


async def note_refusal(db, reason: str, subject: str, source_ip: str, now: str) -> None:
    await db.write(
        "INSERT INTO auth_refusals (reason, subject, source_ip, first_at, last_at) "
        "VALUES (?, ?, ?, ?, ?) "
        "ON CONFLICT (reason, subject, source_ip) "
        "DO UPDATE SET last_at = excluded.last_at, count = count + 1",
        (reason, subject, source_ip, now, now),
    )


async def active_token(db, machine: str, owner_user_id: int) -> Optional[dict]:
    """The active token of machine `machine` of `owner_user_id` (never by name
    alone).
    """
    return await db.fetchone(
        "SELECT t.id, t.issued_at FROM machine_tokens t JOIN machines m ON m.id = t.machine_id "
        "WHERE m.name = ? AND m.owner_user_id = ? AND m.interface = 0 "
        "AND t.revoked_at IS NULL",
        (machine, owner_user_id),
    )


async def create_with_token(db, name: str, kind: str, is_operator: bool,
                            token_hash: str, via: str, now: str,
                            proprietaire: Optional[int] = None) -> int:
    """Creates the machine if needed and sets it an active token, in one
    transaction.

    Raises `ValueError` if the name is invalid; the partial unique index
    refuses a second active token (sqlite3.IntegrityError). A created machine
    belongs to `proprietaire`, otherwise to the only platform admin
    (`ProprietaireIntrouvable` otherwise, nothing is written); the existing
    machine is looked up at theirs.
    """
    if not RE_MACHINE.match(name):
        raise ValueError(f"nom de machine invalide : {name!r} (attendu : ^[a-z0-9][a-z0-9-]*$, 63 max)")
    async with db.transaction() as con:
        proprietaire = await owner_or_default(con, proprietaire)
        cur = await con.execute(
            "SELECT id, is_operator FROM machines WHERE name = ? AND owner_user_id = ? "
            "AND interface = 0",
            (name, proprietaire))
        row = await cur.fetchone()
        if row is None:
            cur = await con.execute(
                "INSERT INTO machines (name, kind, is_operator, created_at, owner_user_id) "
                "VALUES (?, ?, ?, ?, ?)",
                (name, kind, int(is_operator), now, proprietaire),
            )
            machine_id = cur.lastrowid
        else:
            machine_id = row[0]
            if is_operator and not row[1]:
                await con.execute("UPDATE machines SET is_operator = 1 WHERE id = ?", (machine_id,))
        await con.execute(
            "INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via) "
            "VALUES (?, ?, ?, ?)",
            (machine_id, token_hash, now, values.forward(_ISSUED).get(via, via)),
        )
    return machine_id


async def delete_machine(db, machine_id: int) -> None:
    """Erases a machine and its tokens. Reserved for the health probe: a real
    machine is revoked, not erased. The memory of its tokens' usages is
    forgotten too (an erased id may come back: the next probe must see its
    first usage written).
    """
    from ..domain import written_presence as pe
    async with db.transaction() as con:
        cur = await con.execute("SELECT id FROM machine_tokens WHERE machine_id = ?",
                                (machine_id,))
        mem = pe.memory(db)
        for r in await cur.fetchall():
            mem.pop(("jeton", r[0]), None)
        await con.execute("DELETE FROM machine_tokens WHERE machine_id = ?", (machine_id,))
        await con.execute("DELETE FROM machines WHERE id = ?", (machine_id,))


async def count_refusals(db) -> int:
    row = await db.fetchone("SELECT count(*) AS n FROM auth_refusals", ())
    return row["n"]


async def list_refusals(db, limit: int, offset: int) -> list[dict]:
    return await db.fetchall(
        "SELECT reason, subject, source_ip, first_at, last_at, count FROM auth_refusals "
        "ORDER BY last_at DESC, reason, subject, source_ip LIMIT ? OFFSET ?",
        (limit, offset),
    )


async def purge_refusals(db, avant: str, plafond: int) -> int:
    """Removes the refusals whose last attempt dates from before `avant` (90 days
    by default, `purge.garde_j`), then beyond `plafond` rows the oldest ones;
    returns the number of rows removed. An aggregated state, not a journal:
    nothing is lost that must stay. (WITHOUT ROWID table: the cap goes through
    the primary key.)
    """
    async with db.transaction() as con:
        cur = await con.execute("DELETE FROM auth_refusals WHERE last_at < ?", (avant,))
        n = cur.rowcount
        cur = await con.execute(
            "DELETE FROM auth_refusals WHERE (reason, subject, source_ip) IN ("
            "  SELECT reason, subject, source_ip FROM auth_refusals"
            "  ORDER BY last_at DESC, reason, subject, source_ip LIMIT -1 OFFSET ?)",
            (plafond,))
        return n + cur.rowcount


# ---------------------------------------------------------------------------
# Enrollments
# ---------------------------------------------------------------------------

_ENROLLMENT_COLS = (
    "id, user_code, machine_name, kind, state, requested_at, expires_at, requested_ip, "
    "interval_s, last_poll_at, polls_count, decided_at, decided_by, decision_note, "
    "replace_active, delivered_at, account AS compte")


async def expire_stale(db, now: str) -> int:
    """Marks `expire` the live codes that are due (lazy update): they free their
    `user_code` and no longer count in `max_pending`.
    """
    async with db.write_lock:
        cur = await db.con.execute(
            "UPDATE enrollments SET state = 'expired' "
            "WHERE state IN ('pending','approved') AND expires_at <= ?", (now,))
        return cur.rowcount


async def count_pending(db, now: str) -> int:
    row = await db.fetchone(
        "SELECT count(*) AS n FROM enrollments WHERE state = 'pending' AND expires_at > ?",
        (now,))
    return row["n"]


async def count_pending_from(db, now: str, source_ip: str) -> int:
    """The pending requests from this IP."""
    row = await db.fetchone(
        "SELECT count(*) AS n FROM enrollments WHERE state = 'pending' AND expires_at > ? "
        "AND requested_ip = ?", (now, source_ip))
    return row["n"]


async def login_of(db, user_id: Optional[int]) -> Optional[str]:
    """A user's identifier (the one approving)."""
    if user_id is None:
        return None
    row = await db.fetchone("SELECT login FROM users WHERE id = ?", (user_id,))
    return row["login"] if row else None


async def create_enrollment(db, device_code_hash: str, user_code: str, machine: str,
                            kind: str, now: str, expires_at: str, source_ip: str,
                            interval_s: int, compte: str) -> int:
    """Raises sqlite3.IntegrityError if `user_code` is already live (to be
    withdrawn). `compte`: the account the machine will belong to.
    """
    return await db.write(
        "INSERT INTO enrollments (device_code_hash, user_code, machine_name, kind, "
        "requested_at, expires_at, requested_ip, interval_s, account) "
        "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
        (device_code_hash, user_code, machine, kind, now, expires_at, source_ip, interval_s,
         compte))


async def find_enrollment_by_device(db, device_code_hash: str) -> Optional[dict]:
    return _enrollment(await db.fetchone(
        f"SELECT {_ENROLLMENT_COLS} FROM enrollments WHERE device_code_hash = ?",
        (device_code_hash,)))


async def find_enrollment_by_code(db, user_code: str) -> Optional[dict]:
    """The live code if it exists, otherwise the most recent one that carried this
    code (to say `deja_decide` or `code_expire` rather than `code_inconnu`).
    """
    return _enrollment(await db.fetchone(
        f"SELECT {_ENROLLMENT_COLS} FROM enrollments WHERE user_code = ? "
        "ORDER BY (state IN ('pending','approved')) DESC, id DESC LIMIT 1",
        (user_code,)))


async def record_poll(db, enrollment_id: int, now: str, interval_s: int) -> None:
    await db.write(
        "UPDATE enrollments SET last_poll_at = ?, polls_count = polls_count + 1, "
        "interval_s = ? WHERE id = ?", (now, interval_s, enrollment_id))


async def mark_expired(db, enrollment_id: int) -> None:
    await db.write(
        "UPDATE enrollments SET state = 'expired' "
        "WHERE id = ? AND state IN ('pending','approved')", (enrollment_id,))


async def approve_enrollment(db, enrollment_id: int, machine: str, replace: bool,
                             by: str, now: str, proprietaire: Optional[int] = None) -> bool:
    """False if the code is no longer pending (decided meanwhile). `proprietaire`:
    to whom the machine created at handover will belong.
    """
    async with db.write_lock:
        cur = await db.con.execute(
            "UPDATE enrollments SET state = 'approved', machine_name = ?, replace_active = ?, "
            "decided_at = ?, decided_by = ?, owner_user_id = ? "
            "WHERE id = ? AND state = 'pending'",
            (machine, int(replace), now, by, proprietaire, enrollment_id))
        return cur.rowcount == 1


async def deny_enrollment(db, enrollment_id: int, by: str, note: str, now: str) -> bool:
    async with db.write_lock:
        cur = await db.con.execute(
            "UPDATE enrollments SET state = 'rejected', decided_at = ?, decided_by = ?, "
            "decision_note = ? WHERE id = ? AND state = 'pending'",
            (now, by, note, enrollment_id))
        return cur.rowcount == 1


async def machine_by_name(db, name: str, owner_user_id: Optional[int] = None) -> Optional[dict]:
    """Machine `name`; with `owner_user_id`, only if it belongs to that user.
    Never the interface machine: neither revoked, nor retired, nor reinstalled
    by its name.
    """
    if owner_user_id is not None:
        return await db.fetchone(
            "SELECT id, name, kind, is_operator, created_at, retired_at, merged_into_machine_id "
            "FROM machines WHERE name = ? AND owner_user_id = ? AND interface = 0",
            (name, owner_user_id))
    return await db.fetchone(
        "SELECT id, name, kind, is_operator, created_at, retired_at, merged_into_machine_id "
        "FROM machines WHERE name = ? AND interface = 0", (name,))


async def end_sessions(con, machine_id: int, now: str) -> list[int]:
    """Ends the open sessions of the machine's identities (`jeton_revoque`);
    returns their ids (the caller, outside this transaction, passes them to
    `services.thread_actions.fin_de_sessions` so that they leave the threads they
    participated in).
    """
    cur = await con.execute(
        "SELECT id FROM sessions WHERE ended_at IS NULL "
        "AND agent_id IN (SELECT id FROM agents WHERE machine_id = ?)", (machine_id,))
    ids = [r[0] for r in await cur.fetchall()]
    if ids:
        marks = ",".join("?" * len(ids))
        await con.execute(
            f"UPDATE sessions SET ended_at = ?, end_reason = 'jeton_revoque' "
            f"WHERE id IN ({marks})", (now, *ids))
    return ids


async def revoke_active(con, machine_id: int, by: str, reason: str, now: str) -> Optional[int]:
    cur = await con.execute(
        "UPDATE machine_tokens SET revoked_at = ?, revoked_by = ?, revoked_reason = ? "
        "WHERE machine_id = ? AND revoked_at IS NULL RETURNING id",
        (now, by, reason, machine_id))
    row = await cur.fetchone()
    return row[0] if row else None


async def deliver(db, enrollment_id: int, token_hash: str, now: str) -> dict:
    """Hands over the token of an approved enrollment, in one transaction.

    Returns `{"status": ...}`:
    - `ok` (+ `machine`, `kind`, `replaced`, `sessions_ended`,
      `sessions_ended_ids`, so that the caller makes them leave their threads):
      the token is set, the enrollment becomes `remis` (handed over);
    - `deja_remis`: another poll handed it over just before (race);
    - `machine_active`: the machine received a token since the approval, and
      the approval did not plan to replace it; the enrollment becomes `refuse`
      (nothing is replaced without a decision).
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT machine_name, kind, replace_active, decided_by, owner_user_id "
            "FROM enrollments WHERE id = ? AND state = 'approved'", (enrollment_id,))
        e = await cur.fetchone()
        if e is None:
            return {"status": "deja_remis"}
        machine, kind, replace, decided_by = e[0], e[1], bool(e[2]), e[3]
        # who approved; the machine is looked up at theirs, never by its name
        # alone.
        proprietaire = await owner_or_default(con, e[4])
        cur = await con.execute("SELECT id FROM machines WHERE name = ? AND owner_user_id = ? "
                                "AND interface = 0", (machine, proprietaire))
        row = await cur.fetchone()
        replaced = False
        ended_ids: list[int] = []
        if row is None:
            cur = await con.execute(
                "INSERT INTO machines (name, kind, is_operator, created_at, owner_user_id) "
                "VALUES (?, ?, 0, ?, ?)", (machine, kind, now, proprietaire))
            machine_id = cur.lastrowid
        else:
            machine_id = row[0]
            cur = await con.execute(
                "SELECT id FROM machine_tokens WHERE machine_id = ? AND revoked_at IS NULL",
                (machine_id,))
            if await cur.fetchone() is not None:
                if not replace:
                    await con.execute(
                        "UPDATE enrollments SET state = 'rejected', decision_note = ? WHERE id = ?",
                        ("machine_active a la remise : jeton pose entre l'approbation et la "
                         "remise, remplacement non demande", enrollment_id))
                    return {"status": "machine_active", "machine": machine}
                await revoke_active(con, machine_id, decided_by or "-",
                                     f"remplace par l'enrolement #{enrollment_id}", now)
                ended_ids = await end_sessions(con, machine_id, now)
                replaced = True
        await con.execute(
            "INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via, "
            "enrollment_id) VALUES (?, ?, ?, 'enrollment', ?)",
            (machine_id, token_hash, now, enrollment_id))
        # A handed-over token brings the machine back into the list.
        await con.execute(
            "UPDATE machines SET retired_at = NULL WHERE id = ?", (machine_id,))
        await con.execute(
            "UPDATE enrollments SET state = 'delivered', delivered_at = ? WHERE id = ?",
            (now, enrollment_id))
    return {"status": "ok", "machine": machine, "kind": kind, "replaced": replaced,
            "sessions_ended": len(ended_ids), "sessions_ended_ids": ended_ids}


async def count_enrollments(db, state: Optional[str]) -> int:
    if state is None:
        row = await db.fetchone("SELECT count(*) AS n FROM enrollments", ())
    else:
        row = await db.fetchone("SELECT count(*) AS n FROM enrollments WHERE state = ?",
                                (values.forward(_STATE).get(state, state),))
    return row["n"]


async def list_enrollments(db, state: Optional[str], limit: int, offset: int) -> list[dict]:
    where, params = (("", ()) if state is None else
                     ("WHERE state = ? ", (values.forward(_STATE).get(state, state),)))
    rows = await db.fetchall(
        f"SELECT {_ENROLLMENT_COLS} FROM enrollments {where}"
        "ORDER BY id DESC LIMIT ? OFFSET ?", params + (limit, offset))
    return [_enrollment(r) for r in rows]


# ---------------------------------------------------------------------------
# Machines and revocation
# ---------------------------------------------------------------------------

_LIST_COLS = (
    "m.id, m.name, m.kind, m.is_operator, m.created_at, m.retired_at, "
    "(SELECT tm.name FROM machines tm WHERE tm.id = m.merged_into_machine_id) AS merged_into, "
    "t.issued_at, t.issued_via, t.last_used_at, t.last_ip, t.uses_count, "
    # The last renewal by rotation (NULL: never).
    "(SELECT max(r.revoked_at) FROM machine_tokens r "
    " WHERE r.machine_id = m.id AND r.revoked_by = 'rotation') AS rotated_at"
)
_LIST_FROM = (
    "FROM machines m LEFT JOIN machine_tokens t "
    "ON t.machine_id = m.id AND t.revoked_at IS NULL "
)


async def count_machines(db, owner_user_id: int, *, retired: bool = False) -> int:
    """The machines of `owner_user_id` only. Neither the operator nor (except
    `retired`) the retired ones.
    """
    row = await db.fetchone(
        "SELECT count(*) AS n FROM machines m "
        f"WHERE m.owner_user_id = ? AND {list_filter(retired)}",
        (owner_user_id,))
    return row["n"]


async def list_machines(db, limit: int, offset: int, owner_user_id: int, *,
                        retired: bool = False) -> list[dict]:
    """The machines of `owner_user_id`, with their active token (LEFT JOIN: NULL
    if none). The operator is not there; `retired` brings back the retired
    machines.
    """
    rows = await db.fetchall(
        f"SELECT {_LIST_COLS} {_LIST_FROM}"
        f"WHERE m.owner_user_id = ? AND {list_filter(retired)} "
        "ORDER BY m.name LIMIT ? OFFSET ?", (owner_user_id, limit, offset))
    return [_listed(r) for r in rows]


async def operator_of(db, owner_user_id: int) -> Optional[dict]:
    """This user's operator row, with its active token, or None."""
    return _listed(await db.fetchone(
        f"SELECT {_LIST_COLS} {_LIST_FROM}"
        "WHERE m.owner_user_id = ? AND m.is_operator = 1 ORDER BY m.id LIMIT 1",
        (owner_user_id,)))


async def identities_of(db, machine_ids: list[int], now: Optional[str] = None,
                        since: Optional[str] = None) -> dict[int, list[dict]]:
    """The identities of these machines, with their open sessions and, if
    `now`/`since` are given, those whose delivering process is LISTENING
    (long-poll in progress, or pulse since `since`: the rule of
    domain/pulse.listening): an open session without a delivering process is
    not reachable.
    """
    if not machine_ids:
        return {}
    marks = ",".join("?" * len(machine_ids))
    rows = await db.fetchall(
        "SELECT a.machine_id, a.name, a.agent_type, a.repo, a.last_seen_at, "
        "       (SELECT count(*) FROM sessions s WHERE s.agent_id = a.id "
        "        AND s.ended_at IS NULL) AS sessions_open, "
        "       (SELECT count(*) FROM sessions s WHERE s.agent_id = a.id "
        "        AND s.ended_at IS NULL AND (s.waiting_until > ? OR s.last_pulse_at > ?)) "
        "        AS sessions_listening "
        f"FROM agents a WHERE a.machine_id IN ({marks}) ORDER BY a.name",
        (now or "9", since or "9", *machine_ids))
    out: dict[int, list[dict]] = {}
    for r in rows:
        out.setdefault(r.pop("machine_id"), []).append(r)
    return out


async def last_revocation(db, machine_id: int) -> Optional[dict]:
    return await db.fetchone(
        "SELECT revoked_at, revoked_by, revoked_reason FROM machine_tokens "
        "WHERE machine_id = ? AND revoked_at IS NOT NULL ORDER BY revoked_at DESC LIMIT 1",
        (machine_id,))


async def revoke_token(db, machine_id: int, token_id: int, by: str, reason: str,
                       now: str) -> Optional[dict]:
    """Revokes THIS token (if still active) and ends the machine's open sessions,
    in one transaction. None if it no longer is.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE machine_tokens SET revoked_at = ?, revoked_by = ?, revoked_reason = ? "
            "WHERE id = ? AND machine_id = ? AND revoked_at IS NULL RETURNING id",
            (now, by, reason, token_id, machine_id))
        if await cur.fetchone() is None:
            return None
        ended_ids = await end_sessions(con, machine_id, now)
    return {"token_id": token_id, "sessions_ended": len(ended_ids),
            "sessions_ended_ids": ended_ids}


async def revoke_machine(db, machine_id: int, by: str, reason: str, now: str) -> Optional[dict]:
    """Revokes the active token and ends the machine's open sessions, in one
    transaction. None if the machine has no active token. `sessions_ended_ids`:
    it is up to the caller to make them leave their threads
    (`services.thread_actions.fin_de_sessions`), outside this transaction.
    """
    async with db.transaction() as con:
        token_id = await revoke_active(con, machine_id, by, reason, now)
        if token_id is None:
            return None
        ended_ids = await end_sessions(con, machine_id, now)
    return {"token_id": token_id, "sessions_ended": len(ended_ids),
            "sessions_ended_ids": ended_ids}


async def retire_machine(db, machine_id: int, by: str, reason: str, now: str) -> Optional[dict]:
    """Hides the machine (`retired_at`) and, if still active, revokes its token in
    the same transaction. None if it is the operator or already retired: no
    write in that case. `sessions_ended_ids`: like `revoke_machine`, for the
    caller to make them leave their threads.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT is_operator, retired_at FROM machines WHERE id = ?", (machine_id,))
        row = await cur.fetchone()
        if row is None or row[0] or row[1] is not None:
            return None
        token_id = await revoke_active(con, machine_id, by, reason, now)
        ended_ids = await end_sessions(con, machine_id, now) if token_id is not None else []
        await con.execute(
            "UPDATE machines SET retired_at = ? WHERE id = ? AND is_operator = 0 "
            "AND retired_at IS NULL", (now, machine_id))
        await con.execute(
            "UPDATE repository_presences SET archived_at = ?, updated_at = ?, updated_by = ? "
            "WHERE machine_id = ? AND archived_at IS NULL",
            (now, now, by[:120], machine_id))
        if token_id is not None:
            revoked_at = now
        else:
            cur = await con.execute(
                "SELECT revoked_at FROM machine_tokens WHERE machine_id = ? "
                "AND revoked_at IS NOT NULL ORDER BY revoked_at DESC LIMIT 1",
                (machine_id,))
            last = await cur.fetchone()
            revoked_at = last[0] if last else None
    return {"retired_at": now, "revoked_at": revoked_at, "revoked_now": token_id is not None,
            "sessions_ended": len(ended_ids), "sessions_ended_ids": ended_ids}


async def merge_machine(
    db,
    source_id: int,
    target_id: int,
    by: str,
    reason: str,
    now: str,
) -> dict:
    """Merges a duplicate machine enrollment (`source_id`) into `target_id`.

    In one transaction:
    - revokes any active token on `source_id` and ends its open sessions;
    - marks `source_id` as retired (`retired_at` if unset) and sets
      `merged_into_machine_id = target_id`;
    - consolidates `repository_presences` onto `target_id` (transferring missing
      presences or filling an empty role) and archives all `source_id` presences;
    - copies `ignored_repositories` entries to `target_id`.
    """
    actor_label = (by or "owner")[:120]
    async with db.transaction() as con:
        token_id = await revoke_active(con, source_id, actor_label, reason, now)
        ended_ids = await end_sessions(con, source_id, now) if token_id is not None else []
        await con.execute(
            "UPDATE machines SET retired_at = coalesce(retired_at, ?), "
            "merged_into_machine_id = ? WHERE id = ?",
            (now, target_id, source_id),
        )

        cur = await con.execute(
            "SELECT id, repository_id, path, role, archived_at "
            "FROM repository_presences WHERE machine_id = ?",
            (source_id,),
        )
        src_presences = [dict(r) for r in await cur.fetchall()]
        transferred = 0
        for p in src_presences:
            cur_t = await con.execute(
                "SELECT id, role, archived_at FROM repository_presences "
                "WHERE repository_id = ? AND machine_id = ?",
                (p["repository_id"], target_id),
            )
            existing = await cur_t.fetchone()
            if existing is None:
                await con.execute(
                    "INSERT INTO repository_presences "
                    "(repository_id, machine_id, path, role, archived_at, updated_at, updated_by) "
                    "VALUES (?, ?, ?, ?, ?, ?, ?)",
                    (p["repository_id"], target_id, p["path"], p["role"], p["archived_at"], now, actor_label),
                )
                transferred += 1
            else:
                tgt_id, tgt_role, tgt_archived = existing[0], existing[1], existing[2]
                if tgt_archived is not None and p["archived_at"] is None:
                    await con.execute(
                        "UPDATE repository_presences SET path = ?, role = ?, archived_at = NULL, "
                        "updated_at = ?, updated_by = ? WHERE id = ?",
                        (p["path"], tgt_role or p["role"], now, actor_label, tgt_id),
                    )
                    transferred += 1
                elif not tgt_role and p["role"]:
                    await con.execute(
                        "UPDATE repository_presences SET role = ?, updated_at = ?, updated_by = ? "
                        "WHERE id = ?",
                        (p["role"], now, actor_label, tgt_id),
                    )

        cur_arch = await con.execute(
            "UPDATE repository_presences SET archived_at = coalesce(archived_at, ?), "
            "updated_at = ?, updated_by = ? WHERE machine_id = ? AND archived_at IS NULL",
            (now, now, actor_label, source_id),
        )
        archived_count = cur_arch.rowcount

        cur_ign = await con.execute(
            "INSERT OR IGNORE INTO ignored_repositories (machine_id, key, ignored_at, ignored_by) "
            "SELECT ?, key, ignored_at, ignored_by FROM ignored_repositories WHERE machine_id = ?",
            (target_id, source_id),
        )
        ignored_transferred = cur_ign.rowcount

        cur_ret = await con.execute("SELECT retired_at FROM machines WHERE id = ?", (source_id,))
        retired_row = await cur_ret.fetchone()
        retired_at = retired_row[0] if retired_row else now

    return {
        "retired_at": retired_at,
        "revoked_now": token_id is not None,
        "sessions_ended": len(ended_ids),
        "sessions_ended_ids": ended_ids,
        "presences_archived": archived_count,
        "presences_transferred": transferred,
        "ignored_transferred": ignored_transferred,
    }


# ---------------------------------------------------------------------------
# Token rotation (rules in `domain/rotation.py`)
# ---------------------------------------------------------------------------


async def overlap_valid(db, row: dict, right_now, overlap_s: int) -> bool:
    """Does the revoked token `row` (from `find_token`) still count through
    overlap? Yes if it was revoked by rotation less than `recouvrement_s`
    seconds ago AND its successor is still the active token (otherwise:
    revocation, retirement or re-enrollment since).
    """
    from ..domain import rotation
    from .. import clock
    next_one = rotation.successor(row["revoked_by"], row["revoked_reason"])
    if next_one is None or not rotation.in_overlap(
            clock.parse(row["revoked_at"]), right_now, overlap_s):
        return False
    s = await db.fetchone(
        "SELECT 1 AS ok FROM machine_tokens WHERE id = ? AND machine_id = ? "
        "AND revoked_at IS NULL", (next_one, row["machine_id"]))
    return s is not None


async def rotate_token(db, machine_id: int, token_id: int, token_hash: str,
                       now: str) -> Optional[dict]:
    """Replaces the machine's token `token_id` by `token_hash`, in one
    transaction, without touching the sessions.

    - `token_id` is the active token: it is revoked by rotation, the new one
      becomes active;
    - `token_id` is a token in overlap (revoked by rotation, its successor
      active): the successor, which the connector never received, is dropped
      and another replaces it; the former keeps its revocation date (the
      overlap does not extend) and points to the new one.

    None if `token_id` is neither.
    """
    from ..domain import rotation
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT revoked_at, revoked_by, revoked_reason FROM machine_tokens "
            "WHERE id = ? AND machine_id = ?", (token_id, machine_id))
        t = await cur.fetchone()
        if t is None:
            return None
        if t[0] is None:
            await con.execute(
                "UPDATE machine_tokens SET revoked_at = ?, revoked_by = ?, "
                "revoked_reason = ? WHERE id = ?",
                (now, rotation.BY, rotation.raison(0), token_id))
        else:
            next_one = rotation.successor(t[1], t[2])
            if next_one is None:
                return None
            cur = await con.execute(
                "UPDATE machine_tokens SET revoked_at = ?, revoked_by = ?, revoked_reason = ? "
                "WHERE id = ? AND machine_id = ? AND revoked_at IS NULL RETURNING id",
                (now, rotation.ABANDONED_BY, "jeton de rotation jamais recu, remplace",
                 next_one, machine_id))
            if await cur.fetchone() is None:
                return None
        cur = await con.execute(
            "INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via) "
            "VALUES (?, ?, ?, 'enrollment')", (machine_id, token_hash, now))
        new_one = cur.lastrowid
        await con.execute(
            "UPDATE machine_tokens SET revoked_reason = ? WHERE id = ?",
            (rotation.raison(new_one), token_id))
    return {"token_id": new_one, "issued_at": now}
