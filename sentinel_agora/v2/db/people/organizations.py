"""Organizations, members, teams, invitations and audit log. Reads and writes
only: the rules are pure, in `domain/personnes.py`, and `services/personnes.py`
applies them.

Writes take the connection `con` of the caller's transaction; reads outside a
transaction take the `Database`. No function here sees an invitation code: only
its fingerprint.
"""

from __future__ import annotations

import json
from typing import Optional

from .. import communs
from ...domain.people import DEFAULT_TEAM


async def _one(con, sql: str, params=()) -> Optional[dict]:
    cur = await con.execute(sql, params)
    r = await cur.fetchone()
    return dict(r) if r is not None else None


async def _all(con, sql: str, params=()) -> list[dict]:
    cur = await con.execute(sql, params)
    return [dict(r) for r in await cur.fetchall()]


# -- reads
# -----------------------------------------------------------------------------------


async def user(con, user_id: int) -> Optional[dict]:
    return await _one(con, "SELECT id, login, display_name, email, platform_admin, state "
                          "FROM users WHERE id = ?", (user_id,))


async def organization(con, org_id: int) -> Optional[dict]:
    return await _one(con, "SELECT id, name, state, created_at FROM organizations WHERE id = ?",
                     (org_id,))


async def organization_by_name(con, name: str) -> Optional[dict]:
    return await _one(con, "SELECT id FROM organizations WHERE name = ?", (name,))


async def role_in(con, org_id: int, user_id: int) -> Optional[str]:
    r = await _one(con, "SELECT role FROM memberships WHERE organization_id = ? AND user_id = ?",
                  (org_id, user_id))
    return r["role"] if r else None


async def owner_count(con, org_id: int) -> int:
    r = await _one(con, "SELECT count(*) AS n FROM memberships WHERE organization_id = ? "
                       "AND role = 'owner'", (org_id,))
    return r["n"]


async def team_row(con, team_id: int) -> Optional[dict]:
    return await _one(con, "SELECT id, organization_id, name, is_default FROM teams WHERE id = ?",
                     (team_id,))


async def default_team(con, org_id: int) -> Optional[int]:
    """The organization's default team ("Général")."""
    r = await _one(con, "SELECT id FROM teams WHERE organization_id = ? AND is_default = 1",
                  (org_id,))
    return r["id"] if r else None


async def team_by_name(con, org_id: int, name: str) -> Optional[dict]:
    return await _one(con, "SELECT id FROM teams WHERE organization_id = ? AND name = ?",
                     (org_id, name))


async def organizations_of(con, user_id: int) -> list[dict]:
    """The organizations the user is a member of, with their role, by name."""
    return await _all(
        con, "SELECT o.id, o.name, o.state, mb.role FROM memberships mb "
             "JOIN organizations o ON o.id = mb.organization_id "
             "WHERE mb.user_id = ? ORDER BY o.name", (user_id,))


async def all_organizations(con) -> list[dict]:
    """All organizations, with their accounts (the platform admin's view: nothing
    of their content).
    """
    return await _all(
        con, "SELECT o.id, o.name, o.state, "
             "(SELECT count(*) FROM memberships mb WHERE mb.organization_id = o.id) "
             "  AS member_count, "
             "(SELECT count(*) FROM teams t WHERE t.organization_id = o.id) AS team_count "
             "FROM organizations o ORDER BY o.name")


async def membres(con, org_id: int) -> list[dict]:
    return await _all(
        con, "SELECT u.id, u.login, u.display_name, u.email, u.state, mb.role, mb.created_at "
             "FROM memberships mb JOIN users u ON u.id = mb.user_id "
             "WHERE mb.organization_id = ? ORDER BY u.login", (org_id,))


async def equipes(con, org_id: int) -> list[dict]:
    """The organization's teams, default team first, each with the logins of its
    members.
    """
    teams = await _all(
        con, "SELECT id, name, is_default, created_at FROM teams WHERE organization_id = ? "
             "ORDER BY is_default DESC, name", (org_id,))
    rows = await _all(
        con, "SELECT tm.team_id, u.login FROM team_members tm "
             "JOIN users u ON u.id = tm.user_id JOIN teams t ON t.id = tm.team_id "
             "WHERE t.organization_id = ? ORDER BY u.login", (org_id,))
    by_team: dict[int, list[str]] = {}
    for r in rows:
        by_team.setdefault(r["team_id"], []).append(r["login"])
    return [{**t, "members": by_team.get(t["id"], [])} for t in teams]


async def invitations(con, org_id: int) -> list[dict]:
    """The organization's invitations, most recent first (without the code
    fingerprint).
    """
    return await _all(
        con, "SELECT i.id, i.role, i.label, i.email, i.team_id, t.name AS team, i.created_at, "
             "i.expires_at, i.used_at, i.revoked_at, c.login AS created_by, "
             "u.login AS used_by FROM invitations i "
             "JOIN users c ON c.id = i.created_by_user_id "
             "LEFT JOIN users u ON u.id = i.used_by_user_id "
             "LEFT JOIN teams t ON t.id = i.team_id "
             "WHERE i.organization_id = ? ORDER BY i.created_at DESC, i.id DESC", (org_id,))


async def invitation(con, inv_id: int) -> Optional[dict]:
    return await _one(con, "SELECT id, organization_id, team_id, role, created_by_user_id, "
                          "expires_at, used_at, revoked_at FROM invitations WHERE id = ?",
                     (inv_id,))


async def invitation_by_fingerprint(con, code_hash: str) -> Optional[dict]:
    return await _one(con, "SELECT id, organization_id, team_id, role, email, expires_at, "
                          "used_at, revoked_at FROM invitations WHERE code_hash = ?", (code_hash,))


# The same reads outside a transaction (`db.fetchone`, cursor closed), to check
# an invitation before the scrypt.
async def read_invitation(db, code_hash: str) -> Optional[dict]:
    return await db.fetchone("SELECT id, organization_id, team_id, role, expires_at, used_at, "
                             "revoked_at FROM invitations WHERE code_hash = ?", (code_hash,))


async def read_organization(db, org_id: int) -> Optional[dict]:
    return await db.fetchone("SELECT id, name, state, created_at FROM organizations "
                             "WHERE id = ?", (org_id,))


async def team_participations(con, org_id: int, user_id: int) -> list[dict]:
    """The participations in the organization's team threads of what belongs to
    the user (their human row, the agents of their machines): one row per
    (thread, agent), with the thread's team.
    """
    return await _all(
        con, "SELECT DISTINCT tp.thread_id, tp.agent_id, a.name, m.name AS machine, "
             "th.mandate_holder, th.team_id FROM thread_participants tp "
             "JOIN threads th ON th.id = tp.thread_id "
             "JOIN agents a ON a.id = tp.agent_id JOIN machines m ON m.id = a.machine_id "
             "WHERE th.scope = 'team' "
             "AND th.team_id IN (SELECT id FROM teams WHERE organization_id = ?) "
             f"AND ({communs.PROPRIETAIRE_AGENT}) = ? ORDER BY tp.thread_id, tp.agent_id",
        (org_id, user_id))


# -- writes (inside the caller's transaction)
# ----------------------------------------------


async def set_organization_only(con, name: str, now: str) -> tuple[int, int]:
    """Organization `name` and its default team, without a member (its first owner
    arrives by invitation). Returns (organization, team).
    """
    cur = await con.execute(
        "INSERT INTO organizations (name, state, created_at) VALUES (?, 'active', ?)",
        (name, now))
    org = cur.lastrowid
    cur = await con.execute(
        "INSERT INTO teams (organization_id, name, is_default, created_at) VALUES (?, ?, 1, ?)",
        (org, DEFAULT_TEAM, now))
    return org, cur.lastrowid


async def set_team(con, org_id: int, name: str, now: str) -> int:
    cur = await con.execute(
        "INSERT INTO teams (organization_id, name, is_default, created_at) VALUES (?, ?, 0, ?)",
        (org_id, name, now))
    return cur.lastrowid


async def create_invitation(con, code_hash: str, org_id: int, team_id: Optional[int], role: str,
                           label: Optional[str], created_by: int, now: str,
                           expires_at: str, email: Optional[str] = None) -> int:
    """`email`, the address the invitation targets (the service requires it;
    copied into the account at arrival).
    """
    cur = await con.execute(
        "INSERT INTO invitations (code_hash, organization_id, team_id, role, label, email, "
        "created_by_user_id, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
        (code_hash, org_id, team_id, role, label, email, created_by, now, expires_at))
    return cur.lastrowid


async def use_invitation(con, inv_id: int, user_id: int, now: str) -> bool:
    """Marks the invitation used; false if it was no longer up for grabs (already
    used or withdrawn meanwhile).
    """
    cur = await con.execute(
        "UPDATE invitations SET used_at = ?, used_by_user_id = ? "
        "WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL", (now, user_id, inv_id))
    return cur.rowcount == 1


async def cancel_invitation(con, inv_id: int, now: str) -> bool:
    cur = await con.execute(
        "UPDATE invitations SET revoked_at = ? "
        "WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL", (now, inv_id))
    return cur.rowcount == 1


async def add_member(con, org_id: int, user_id: int, role: str, now: str) -> None:
    await con.execute(
        "INSERT INTO memberships (organization_id, user_id, role, created_at) "
        "VALUES (?, ?, ?, ?)", (org_id, user_id, role, now))


async def add_to_team(con, team_id: int, user_id: int, now: str) -> bool:
    cur = await con.execute(
        "INSERT OR IGNORE INTO team_members (team_id, user_id, created_at) VALUES (?, ?, ?)",
        (team_id, user_id, now))
    return cur.rowcount == 1


async def remove_from_team(con, team_id: int, user_id: int) -> bool:
    cur = await con.execute("DELETE FROM team_members WHERE team_id = ? AND user_id = ?",
                            (team_id, user_id))
    return cur.rowcount == 1


async def drop_member(con, org_id: int, user_id: int) -> None:
    """The member leaves the organization: their teams of the organization, then
    their membership. Nothing else (neither machine, account nor message).
    """
    await con.execute(
        "DELETE FROM team_members WHERE user_id = ? "
        "AND team_id IN (SELECT id FROM teams WHERE organization_id = ?)", (user_id, org_id))
    await con.execute("DELETE FROM memberships WHERE organization_id = ? AND user_id = ?",
                      (org_id, user_id))


async def log(con, now: str, action: str, *, actor_user_id: Optional[int],
                      object_type: Optional[str] = None, object_id: Optional[int] = None,
                      details: Optional[dict] = None) -> None:
    """A line of the audit log. A user action is theirs and in their name; without
    a user (command-line administration tool), the system. `details`: readable
    values, never a secret.
    """
    kind = "user" if actor_user_id is not None else "system"
    await con.execute(
        "INSERT INTO audit_log (at, actor_kind, actor_user_id, on_behalf_of_user_id, action, "
        "object_type, object_id, details) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
        (now, kind, actor_user_id, actor_user_id, action, object_type, object_id,
         json.dumps(details, ensure_ascii=False, sort_keys=True) if details else None))


# -- rename the organization, disable an account
# ----------------------------------


async def change_organization_name(con, org_id: int, name: str) -> None:
    await con.execute("UPDATE organizations SET name = ? WHERE id = ?", (name, org_id))


async def account_as_seen_by(con, org_id: int, login: str) -> Optional[dict]:
    """Account `login` as seen from the organization: its role (None if removed),
    whether it is tied to it (member, or arrived by one of its invitations),
    how many OTHER organizations count it; None if it does not exist.
    """
    return await _one(
        con, "SELECT u.id, u.login, u.state, u.platform_admin, "
             "(SELECT role FROM memberships WHERE organization_id = ? AND user_id = u.id) "
             "  AS role, "
             "EXISTS (SELECT 1 FROM invitations WHERE organization_id = ? "
             "        AND used_by_user_id = u.id) AS invite_ici, "
             "(SELECT count(*) FROM memberships WHERE user_id = u.id "
             "        AND organization_id <> ?) AS autres "
             "FROM users u WHERE u.login = ?", (org_id, org_id, org_id, login))


async def active_managers(con, org_id: int) -> list[int]:
    """The ids of the organization's ACTIVE admins (owner, admin)."""
    rows = await _all(con, "SELECT u.id FROM memberships mb JOIN users u ON u.id = mb.user_id "
                            "WHERE mb.organization_id = ? AND mb.role IN ('owner','admin') "
                            "AND u.state = 'active'", (org_id,))
    return [r["id"] for r in rows]


async def set_account_state(con, user_id: int, state: str) -> bool:
    """Enables or disables (`suspended`) the account; disabled, its interface
    sessions drop (sign-in by code, passkey or cookie only reads active
    accounts: `db/personnes/connexion`). Returns True if the state changed.
    """
    cur = await con.execute("UPDATE users SET state = ? WHERE id = ? AND state <> ?",
                            (state, user_id, state))
    if state != "active":
        await con.execute("DELETE FROM ui_sessions WHERE user_id = ?", (user_id,))
    return cur.rowcount > 0


async def removed_accounts(con, org_id: int) -> list[dict]:
    """The accounts that arrived by an invitation of the organization and are no
    longer members, with their state and the number of organizations still
    counting them (one row per account).
    """
    return await _all(
        con, "SELECT u.id, u.login, u.display_name, u.email, u.state, "
             "(SELECT count(*) FROM memberships WHERE user_id = u.id) AS autres "
             "FROM users u WHERE u.platform_admin = 0 "
             "AND u.id IN (SELECT used_by_user_id FROM invitations "
             "             WHERE organization_id = ? AND used_by_user_id IS NOT NULL) "
             "AND u.id NOT IN (SELECT user_id FROM memberships WHERE organization_id = ?) "
             "ORDER BY u.login", (org_id, org_id))


async def all_logins(con) -> list[str]:
    cur = await con.execute("SELECT login FROM users")
    return [r[0] for r in await cur.fetchall()]


async def read_full_invitation(db, code_hash: str) -> Optional[dict]:
    """The invitation, with its address and the name of its organization, for the
    arrival preview (read-only, outside a transaction).
    """
    return await db.fetchone(
        "SELECT i.id, i.organization_id, i.team_id, i.role, i.email, i.expires_at, i.used_at, "
        "i.revoked_at, o.name AS organization, o.state AS organization_state "
        "FROM invitations i JOIN organizations o ON o.id = i.organization_id "
        "WHERE i.code_hash = ?", (code_hash,))


async def read_display_names(db) -> list[str]:
    """The displayed names already taken, outside a transaction (arrival preview)."""
    rows = await db.fetchall("SELECT display_name FROM users")
    return [r["display_name"] for r in rows]
