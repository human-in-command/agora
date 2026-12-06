"""Reads and writes about people. The rules are pure, in `domain/personnes.py`:
called here, never reimplemented.
"""

from __future__ import annotations

import sqlite3
from typing import Optional

from ...domain.refus import RefusDomaine
from ...domain.people import (DEFAULT_TEAM, OwnerNotFound, display_name_of,
                                 free_display_name,
                                 default_owner as _choose)


async def default_owner(con) -> int:
    """The owner of a creation made before the per-user sign-in: the only active
    platform admin. `con`: the connection of the caller's transaction (the read
    and the following write see the same state). Raises
    `ProprietaireIntrouvable`.
    """
    cur = await con.execute(
        "SELECT id FROM users WHERE platform_admin = 1 AND state = 'active' ORDER BY id")
    return _choose([r[0] for r in await cur.fetchall()])


async def owner_or_default(con, proprietaire: Optional[int]) -> int:
    """The owner of a creation: the user the caller acts for (signed in to the
    interface, or owner of the calling machine); without one (command-line
    administration tool, row from before v34), the rule of the single admin.
    """
    return proprietaire if proprietaire is not None else await default_owner(con)


async def is_platform_admin(db, user_id: Optional[int]) -> bool:
    """Is the user a platform admin (and active)?"""
    if user_id is None:
        return False
    r = await db.fetchone("SELECT platform_admin FROM users WHERE id = ? AND state = 'active'",
                          (user_id,))
    return bool(r and r["platform_admin"])


async def user_by_login(con, login: str) -> Optional[int]:
    cur = await con.execute("SELECT id FROM users WHERE login = ?", (login,))
    r = await cur.fetchone()
    return r[0] if r is not None else None


async def account_exists(db, login: str) -> bool:
    """Return True when a user account with this login exists."""
    r = await db.fetchone("SELECT id FROM users WHERE login = ?", (login,))
    return r is not None


async def display_names(con) -> list[str]:
    """The displayed names already taken."""
    cur = await con.execute("SELECT display_name FROM users")
    return [r[0] for r in await cur.fetchall()]


async def user_by_email(con, email: str) -> Optional[int]:
    """The account of this address (case-insensitive), or None."""
    cur = await con.execute("SELECT id FROM users WHERE lower(email) = lower(?)", (email,))
    r = await cur.fetchone()
    return r[0] if r is not None else None


class AddressTaken(RuntimeError):
    """The address already belongs to another account."""


async def set_user(con, login: str, display_name: str, platform_admin: bool,
                            now: str, email: Optional[str] = None) -> int:
    """`email` (normalized by the caller, `domain/personnes`) is required by the
    database for any new account (`tr_users_email_requise`). An already taken
    address raises `AdressePrise`.
    """
    if email is not None and await user_by_email(con, email) is not None:
        raise AddressTaken(f"address {email} already belongs to another account")
    cur = await con.execute(
        "INSERT INTO users (login, display_name, email, platform_admin, state, created_at) "
        "VALUES (?, ?, ?, ?, 'active', ?)",
        (login, display_name, email, int(platform_admin), now))
    return cur.lastrowid


async def set_email(db, user_id: int, email: str, now: str) -> Optional[str]:
    """Sets (or replaces) the address of `user_id` and logs it (`audit_log`,
    `user.email`: the old and the new). Returns the old one (None: the account
    had none). `AdressePrise` if ANOTHER account has it. The database refuses
    to remove it (`tr_users_email_gardee`).
    """
    async with db.transaction() as con:
        other = await user_by_email(con, email)
        if other is not None and other != user_id:
            raise AddressTaken(f"address {email} already belongs to another account")
        cur = await con.execute("SELECT email FROM users WHERE id = ?", (user_id,))
        before = (await cur.fetchone())[0]
        try:
            await con.execute("UPDATE users SET email = ? WHERE id = ?", (email, user_id))
        except sqlite3.IntegrityError as e:   # a race with another write
            raise AddressTaken(f"address {email} already belongs to another account") from e
        await con.execute(
            "INSERT INTO audit_log (at, actor_kind, action, object_type, object_id, details) "
            "VALUES (?, 'system', 'user.email', 'user', ?, json_object('avant', ?, 'apres', ?))",
            (now, user_id, before, email))
        return before


async def set_organization(con, user_id: int, name: str, now: str) -> int:
    """Organization `name`, its default team, `user_id` owner of the former and
    member of the latter (glossary §4).
    """
    cur = await con.execute(
        "INSERT INTO organizations (name, state, created_at) VALUES (?, 'active', ?)",
        (name, now))
    org = cur.lastrowid
    await con.execute(
        "INSERT INTO memberships (organization_id, user_id, role, created_at) "
        "VALUES (?, ?, 'owner', ?)", (org, user_id, now))
    cur = await con.execute(
        "INSERT INTO teams (organization_id, name, is_default, created_at) VALUES (?, ?, 1, ?)",
        (org, DEFAULT_TEAM, now))
    await con.execute(
        "INSERT INTO team_members (team_id, user_id, created_at) VALUES (?, ?, ?)",
        (cur.lastrowid, user_id, now))
    return org


class PlatformAlreadyInstalled(RuntimeError):
    pass


async def user_count(db) -> int:
    """Total number of user accounts (0 on a blank database)."""
    r = await db.fetchone("SELECT count(*) AS n FROM users")
    return int(r["n"]) if r else 0


async def create_first_user(db, login: str, display_name: Optional[str],
                                    now: str, email: Optional[str] = None) -> int:
    """A new database has nobody: its first user is platform admin, owner of their
    organization (named like them) and member of the default team. Refuses if a
    user already exists (the next ones arrive by invitation).
    """
    async with db.transaction() as con:
        cur = await con.execute("SELECT count(*) FROM users")
        if (await cur.fetchone())[0]:
            raise PlatformAlreadyInstalled(
                "the platform already has users: only the first user can be created here")
        nom = display_name or display_name_of(login)
        uid = await set_user(con, login, nom, True, now, email)
        await set_organization(con, uid, nom, now)
        return uid


async def initialize_platform(db, login: str, display_name: Optional[str],
                                 organization_name: Optional[str], email: str,
                                 facteur: dict, now: str) -> dict:
    """(First-run setup) Initializes a blank database (`users == 0`) in a single
    atomic transaction: first user, platform admin, their organization and its
    team "Général", their interface human identity (ready to write without a
    machine) and their personal access code. Raises `PlateformeDejaInstallee`
    as soon as a user exists.
    """
    from . import connexion as cdb
    async with db.transaction() as con:
        cur = await con.execute("SELECT count(*) FROM users")
        if (await cur.fetchone())[0]:
            raise PlatformAlreadyInstalled(
                "the platform is already initialized: initial setup is disabled")
        nom = (display_name or "").strip() or display_name_of(login)
        org_name = (organization_name or "").strip() or nom
        uid = await set_user(con, login, nom, True, now, email)
        org_id = await set_organization(con, uid, org_name, now)
        # Interface human identity ready from the very first moment.
        cur = await con.execute(
            "INSERT INTO machines (name, kind, is_operator, created_at, owner_user_id, interface) "
            "VALUES (?, 'application', 0, ?, ?, 1)",
            (f"interface-{login}"[:63], now, uid))
        mid = cur.lastrowid
        await con.execute(
            "INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at, user_id) "
            "VALUES (?, 'humain', ?, 'aucun', ?, ?, ?)",
            (mid, login, now, now, uid))
        await cdb.set_code(con, uid, facteur, now)
        await con.execute(
            "INSERT INTO audit_log (at, actor_kind, action, object_type, object_id, details) "
            "VALUES (?, 'system', 'platform.first_run_setup', 'organization', ?, json_object('login', ?, 'org', ?))",
            (now, org_id, login, org_name))
        return {"user_id": uid, "login": login, "display_name": nom, "email": email,
                "organization": {"id": org_id, "name": org_name}}


class LoginTaken(RuntimeError):
    pass


class DisplayNameTaken(RuntimeError):
    pass


async def create_user(db, login: str, display_name: Optional[str], now: str,
                            email: Optional[str] = None) -> int:
    """One more user (for acceptance testing, before invitations): neither
    platform admin nor organization: they only have their account, their
    machines will come from them. Refuses a taken login.
    """
    async with db.transaction() as con:
        if await user_by_login(con, login) is not None:
            raise LoginTaken(f"login `{login}` is already taken")
        nom = display_name or display_name_of(login)
        try:
            free_display_name(nom, await display_names(con))
        except RefusDomaine as e:
            raise DisplayNameTaken(e.body["why"]) from e
        return await set_user(con, login, nom, False, now, email)


__all__ = ["OwnerNotFound", "PlatformAlreadyInstalled", "LoginTaken", "DisplayNameTaken",
           "AddressTaken", "user_by_email", "set_email",
           "display_names", "user_count", "initialize_platform",
           "is_platform_admin",
           "default_owner", "owner_or_default", "user_by_login", "set_user",
           "set_organization", "create_first_user", "create_user"]
