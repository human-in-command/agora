"""Reads and writes of the per-user sign-in: "code" factors and interface
sessions; sign-in journal and counters of the attempt limit (v48). The rules
are pure, in `domain/connexion.py`; fingerprints are derived in `interface.py`.
No function here sees a code or cookie in plaintext: only their fingerprints.
"""

from __future__ import annotations

import json
from typing import Optional

from ... import clock
from ...domain.connexion import ToolAccount, Counter

CODE = "code"


async def accounts(db) -> list[ToolAccount]:
    """The active users that have a code, by id (with their address: the sign-in
    screen accepts it as an identifier).
    """
    rows = await db.fetchall(
        "SELECT u.id, u.login, u.display_name, u.email, f.data FROM auth_factors f "
        "JOIN users u ON u.id = f.user_id "
        "WHERE f.kind = ? AND u.state = 'active' ORDER BY u.id", (CODE,))
    return [ToolAccount(r["id"], r["login"], r["display_name"], json.loads(r["data"]),
                   r["email"].lower() if r["email"] else None)
            for r in rows]


async def set_code(con, user_id: int, facteur: dict, now: str) -> None:
    """Sets (or replaces) the code of `user_id`, inside the caller's transaction.
    Replacing the code signs out all their sessions.
    """
    await con.execute("DELETE FROM auth_factors WHERE user_id = ? AND kind = ?", (user_id, CODE))
    await con.execute(
        "INSERT INTO auth_factors (user_id, kind, data, created_at) VALUES (?, ?, ?, ?)",
        (user_id, CODE, json.dumps(facteur, sort_keys=True), now))
    await con.execute("DELETE FROM ui_sessions WHERE user_id = ?", (user_id,))


async def set_session(con, token_hash: str, user_id: int, now: str, expires_at: str,
                        code_court: bool = False) -> None:
    await con.execute(
        "INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at, short_code) "
        "VALUES (?, ?, ?, ?, ?)", (token_hash, user_id, now, expires_at, int(code_court)))


async def open_session(db, token_hash: str, user_id: int, now: str, expires_at: str,
                         code_court: bool = False) -> None:
    """Opens a session; expired sessions go along the way."""
    async with db.transaction() as con:
        await con.execute("DELETE FROM ui_sessions WHERE expires_at <= ?", (now,))
        await set_session(con, token_hash, user_id, now, expires_at, code_court)


async def session(db, token_hash: str, now: str) -> Optional[dict]:
    """The user of a still valid session (`user_id`, `login`, `display_name`,
    `email`, `code_court`), or None: unknown, expired, suspended user.
    """
    return await db.fetchone(
        "SELECT u.id AS user_id, u.login, u.display_name, u.email, s.short_code AS code_court "
        "FROM ui_sessions s "
        "JOIN users u ON u.id = s.user_id "
        "WHERE s.token_hash = ? AND s.expires_at > ? AND u.state = 'active'",
        (token_hash, now), light=True)


async def close_session(db, token_hash: str) -> None:
    await db.write("DELETE FROM ui_sessions WHERE token_hash = ?", (token_hash,))


# -- attempt limit
# ---------------------------------------------------------------


async def compteurs(db, keys: list[str]) -> dict:
    """The counters of these keys (absent: new). `updated_at` is the time of the
    last failure (the net's window; a success erases the row).
    """
    rows = await db.fetchall(
        f"SELECT key AS cle, failures AS echecs, locks AS verrous, until AS jusqu_a, updated_at FROM ui_login_limits "
        f"WHERE key IN ({','.join('?' * len(keys))})", tuple(keys))
    return {r["cle"]: Counter(r["echecs"], r["verrous"], r["jusqu_a"],
                               clock.parse(r["updated_at"]).timestamp()) for r in rows}


async def write_counters(db, changes: dict, now: str) -> None:
    """Writes the changed counters (`Limite.a_ecrire`); None erases the key."""
    if not changes:
        return
    async with db.transaction() as con:
        for key_value, c in changes.items():
            if c is None:
                await con.execute("DELETE FROM ui_login_limits WHERE key = ?", (key_value,))
            else:
                await con.execute(
                    "INSERT INTO ui_login_limits (key, failures, locks, until, updated_at) "
                    "VALUES (?, ?, ?, ?, ?) ON CONFLICT (key) DO UPDATE SET "
                    "failures = excluded.failures, locks = excluded.locks, "
                    "until = excluded.until, updated_at = excluded.updated_at",
                    (key_value, c.failures, c.locks, c.until, now))


# -- sign-in journal -------------------------------------------------------


async def known_ips(db, user_id: int) -> set:
    """The IPs `user_id` has already signed in from."""
    rows = await db.fetchall(
        "SELECT DISTINCT ip FROM ui_logins WHERE ok = 1 AND user_id = ?", (user_id,))
    return {r["ip"] for r in rows}


async def log(db, *, at: str, ok: bool, user_id: Optional[int], ip: str,
                      origine: str, navigateur: str, ip_nouvelle: bool = False,
                      methode: str = CODE) -> int:
    """`methode`: `code` or `passkey`."""
    return await db.write(
        "INSERT INTO ui_logins (at, ok, user_id, ip, origin, browser, new_ip, method) "
        "VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
        (at, int(ok), user_id, ip, origine, navigateur, int(ip_nouvelle), methode))


_LINE = ("SELECT l.id, l.at, l.ok, l.ip, l.origin AS origine, l.browser AS navigateur, l.new_ip AS ip_nouvelle, l.seen_at AS vu_at, "
          "l.method AS methode, "
          "u.login, u.display_name FROM ui_logins l LEFT JOIN users u ON u.id = l.user_id ")


async def journal(db, limit: int, user_id: Optional[int] = None) -> list[dict]:
    """The latest journal rows, most recent first: all (`user_id` None, the
    platform admin), or those of `user_id`.
    """
    if user_id is None:
        return await db.fetchall(_LINE + "ORDER BY l.id DESC LIMIT ?", (limit,))
    return await db.fetchall(_LINE + "WHERE l.user_id = ? ORDER BY l.id DESC LIMIT ?",
                             (user_id, limit))


async def alerts(db, user_id: int) -> list[dict]:
    """The sign-ins of `user_id` from a new IP, not yet seen."""
    return await db.fetchall(
        _LINE + "WHERE l.user_id = ? AND l.new_ip = 1 AND l.seen_at IS NULL "
        "ORDER BY l.id DESC", (user_id,))


async def mark_seen(db, login_id: int, user_id: int, now: str) -> bool:
    """The alert `login_id` of `user_id` is seen (idempotent); False if it is not
    an alert of theirs.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE ui_logins SET seen_at = COALESCE(seen_at, ?) "
            "WHERE id = ? AND user_id = ? AND new_ip = 1", (now, login_id, user_id))
        return cur.rowcount > 0


# -- passkeys
# ---------------------------------------------------------------------------

PASSKEY = "passkey"
_FACTOR = ("SELECT id, user_id, kind, data, created_at, label, credential_id, last_used_at "
            "FROM auth_factors ")


def _factor(r) -> Optional[dict]:
    if r is None:
        return None
    return {**dict(r), "data": json.loads(r["data"])}


async def factors(db, user_id: int) -> list[dict]:
    """The sign-in means of `user_id` (code, passkeys), from oldest to most
    recent; `data` decoded.
    """
    return [_factor(r) for r in await db.fetchall(
        _FACTOR + "WHERE user_id = ? ORDER BY id", (user_id,))]


async def passkey_by_credential(db, credential_id: str) -> Optional[dict]:
    """The passkey of this identifier (base64url), with its account state."""
    r = await db.fetchone(
        "SELECT f.id, f.user_id, f.kind, f.data, f.created_at, f.label, f.credential_id, "
        "f.last_used_at, u.login, u.display_name, u.state FROM auth_factors f "
        "JOIN users u ON u.id = f.user_id WHERE f.kind = ? AND f.credential_id = ?",
        (PASSKEY, credential_id))
    return _factor(r)


async def credentials_of(db, user_id: int) -> list[str]:
    """The identifiers of the passkeys of `user_id` (to exclude from a new
    registration: the same device does not register twice).
    """
    rows = await db.fetchall("SELECT credential_id FROM auth_factors "
                             "WHERE user_id = ? AND kind = ?", (user_id, PASSKEY))
    return [r["credential_id"] for r in rows]


class PasskeyAlreadyKnown(RuntimeError):
    """This passkey identifier is already registered."""


async def _alert(con, user_id: int, now: str, action: str, kind: str, label: Optional[str],
                  ip: str, origine: str, navigateur: str) -> None:
    await con.execute(
        "INSERT INTO ui_factor_alerts (user_id, at, action, kind, label, ip, origin, browser) "
        "VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
        (user_id, now, action, kind, label, ip, origine, navigateur))


async def set_passkey(db, user_id: int, credential_id: str, data: dict, label: str, now: str,
                        *, ip: str, origine: str, navigateur: str) -> int:
    """Adds the passkey and its "For You" alert, in a transaction.
    `PasskeyDejaConnue` if the identifier already exists.
    """
    async with db.transaction() as con:
        cur = await con.execute("SELECT 1 FROM auth_factors WHERE credential_id = ?",
                                (credential_id,))
        if await cur.fetchone() is not None:
            raise PasskeyAlreadyKnown(credential_id)
        cur = await con.execute(
            "INSERT INTO auth_factors (user_id, kind, data, created_at, label, credential_id) "
            "VALUES (?, ?, ?, ?, ?, ?)",
            (user_id, PASSKEY, json.dumps(data, sort_keys=True), now, label, credential_id))
        fid = cur.lastrowid
        await _alert(con, user_id, now, "ajout", PASSKEY, label, ip, origine, navigateur)
        return fid


async def rename_passkey(db, user_id: int, factor_id: int, label: str) -> bool:
    """False if it is not a passkey of `user_id`."""
    async with db.transaction() as con:
        cur = await con.execute("UPDATE auth_factors SET label = ? "
                                "WHERE id = ? AND user_id = ? AND kind = ?",
                                (label, factor_id, user_id, PASSKEY))
        return cur.rowcount > 0


async def remove_passkey(db, user_id: int, factor_id: int, now: str, can_remove, *,
                          ip: str, origine: str, navigateur: str) -> Optional[str]:
    """Removes passkey `factor_id` of `user_id` and sets the alert, in a
    transaction; returns its name, None if it is not a passkey of theirs.
    `peut_retirer(nb_facteurs)` (`domain/passkeys`) raises before any removal
    of the last factor: the count is read in the same transaction.
    """
    async with db.transaction() as con:
        cur = await con.execute("SELECT label FROM auth_factors "
                                "WHERE id = ? AND user_id = ? AND kind = ?",
                                (factor_id, user_id, PASSKEY))
        r = await cur.fetchone()
        if r is None:
            return None
        cur = await con.execute("SELECT count(*) FROM auth_factors WHERE user_id = ?",
                                (user_id,))
        can_remove((await cur.fetchone())[0])
        await con.execute("DELETE FROM auth_factors WHERE id = ?", (factor_id,))
        label = r[0] or "Passkey"
        await _alert(con, user_id, now, "retrait", PASSKEY, label, ip, origine, navigateur)
        return label


async def used_passkey(db, factor_id: int, data: dict, now: str) -> None:
    """The signature counter and time of last use."""
    await db.write("UPDATE auth_factors SET data = ?, last_used_at = ? WHERE id = ?",
                   (json.dumps(data, sort_keys=True), now, factor_id))


async def alerts_factors(db, user_id: int) -> list[dict]:
    """The additions and removals of sign-in means of `user_id`, not yet seen,
    most recent first.
    """
    return await db.fetchall(
        "SELECT id, at, action, kind, label, ip, origin AS origine, browser AS navigateur FROM ui_factor_alerts "
        "WHERE user_id = ? AND seen_at IS NULL ORDER BY id DESC", (user_id,))


async def mark_factor_alert_seen(db, alerte_id: int, user_id: int, now: str) -> bool:
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE ui_factor_alerts SET seen_at = COALESCE(seen_at, ?) "
            "WHERE id = ? AND user_id = ?", (now, alerte_id, user_id))
        return cur.rowcount > 0


# -- purge
# -------------------------------------------------------------------------------


async def purge_journal(db, before: str, plafond: int) -> int:
    """Removes the journal rows older than `avant` (90 days by default,
    `purge.garde_j`), then beyond `plafond` rows the oldest ones; returns the
    number of rows removed. The "new IP" alerts not yet seen stay (as long as
    "For You" reads them), and the cap is kept above the window of the
    "Sign-ins" screen (500 rows at most, validated at load). A user's known IPs
    (`ips_connues`) are lost beyond the retention period: a sign-in from one of
    them becomes "new IP" again, one more alert.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "DELETE FROM ui_logins WHERE at < ? AND NOT (new_ip = 1 AND seen_at IS NULL)",
            (before,))
        n = cur.rowcount
        cur = await con.execute(
            "DELETE FROM ui_logins WHERE id NOT IN ("
            "  SELECT id FROM ui_logins ORDER BY at DESC, id DESC LIMIT ?) "
            "AND NOT (new_ip = 1 AND seen_at IS NULL)", (plafond,))
        return n + cur.rowcount


async def purge_limits(db, before: str, now_value: float, plafond: int) -> int:
    """Removes the inactive attempt counters whose last failure dates from before
    `avant`, then beyond `plafond` rows the oldest ones, NEVER a still active
    lock (`jusqu_a` in the future: the attempt limit must survive the sweep).
    `maintenant`: epoch (`time.time()`), the format of `jusqu_a`.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "DELETE FROM ui_login_limits WHERE updated_at < ? AND until <= ?",
            (before, now_value))
        n = cur.rowcount
        cur = await con.execute(
            "DELETE FROM ui_login_limits WHERE key IN ("
            "  SELECT key AS cle FROM ui_login_limits WHERE until <= ?"
            "  ORDER BY updated_at DESC LIMIT -1 OFFSET ?)", (now_value, plafond))
        return n + cur.rowcount


__all__ = ["CODE", "accounts", "set_code", "set_session", "open_session", "session",
           "close_session", "compteurs", "write_counters", "known_ips", "log",
           "journal", "alerts", "mark_seen", "purge_journal", "purge_limits",
           "PASSKEY", "factors", "passkey_by_credential", "credentials_of",
           "PasskeyAlreadyKnown", "set_passkey", "rename_passkey", "remove_passkey",
           "used_passkey", "alerts_factors", "mark_factor_alert_seen"]
