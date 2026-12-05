"""Read-only SQL queries for Network overview sharing metadata (availabilities,
teams, team members, and organizations visible to a user).
"""


async def fetch_overview_availabilities(db, user_id: int, now_iso: str):
    """Return active availabilities owned by user_id or belonging to non-guest teams
    user_id is a member of, without selecting private machine/repository fields.
    """
    return await db.fetchall(
        "SELECT av.id, av.agent_id, a.name AS agent_name, a.agent_type, "
        "       mc.owner_user_id, COALESCE(NULLIF(u.display_name, ''), u.login) AS owner_display_name, "
        "       av.team_id, tm.name AS team_name, org.id AS org_id, org.name AS org_name, "
        "       av.direction, av.expires_at, "
        "       av.liaison_session_id, s.code AS liaison_code, COALESCE(s.role, '') AS liaison_role, "
        "       s.ended_at AS liaison_ended_at "
        "FROM availabilities av "
        "JOIN agents a ON a.id = av.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id "
        "JOIN users u ON u.id = mc.owner_user_id "
        "JOIN teams tm ON tm.id = av.team_id "
        "JOIN organizations org ON org.id = tm.organization_id "
        "LEFT JOIN sessions s ON s.id = av.liaison_session_id "
        "WHERE av.revoked_at IS NULL "
        "  AND (av.expires_at IS NULL OR av.expires_at > ?) "
        "  AND ( "
        "    mc.owner_user_id = ? "
        "    OR EXISTS ( "
        "      SELECT 1 "
        "      FROM team_members tmem "
        "      LEFT JOIN memberships mb ON mb.organization_id = tm.organization_id AND mb.user_id = tmem.user_id "
        "      WHERE tmem.team_id = av.team_id "
        "        AND tmem.user_id = ? "
        "        AND COALESCE(mb.role, 'member') <> 'guest' "
        "    ) "
        "  ) "
        "ORDER BY av.team_id ASC, a.name ASC, av.id ASC",
        (now_iso, user_id, user_id),
    )


async def fetch_user_non_guest_teams(db, user_id: int):
    """Return teams that user_id belongs to with a non-guest organization membership."""
    return await db.fetchall(
        "SELECT tm.id, tm.name, tm.is_default, org.id AS org_id, org.name AS org_name "
        "FROM teams tm "
        "JOIN organizations org ON org.id = tm.organization_id "
        "JOIN team_members tmem ON tmem.team_id = tm.id AND tmem.user_id = ? "
        "LEFT JOIN memberships mb ON mb.organization_id = org.id AND mb.user_id = ? "
        "WHERE COALESCE(mb.role, 'member') <> 'guest' "
        "ORDER BY org.id ASC, tm.is_default DESC, tm.name ASC, tm.id ASC",
        (user_id, user_id),
    )


async def fetch_team_members_overview(db, team_ids: list[int]):
    """Return display names and machine presence flags for members of team_ids."""
    placeholders = ",".join("?" * len(team_ids))
    return await db.fetchall(
        "SELECT tmem.team_id, u.id AS user_id, "
        "       COALESCE(NULLIF(u.display_name, ''), u.login) AS display_name, "
        "       EXISTS ( "
        "         SELECT 1 "
        "         FROM machines m "
        "         WHERE m.owner_user_id = u.id "
        "           AND m.kind = 'machine' "
        "           AND m.is_operator = 0 "
        "           AND m.interface = 0 "
        "           AND m.retired_at IS NULL "
        "       ) AS has_machine "
        "FROM team_members tmem "
        "JOIN users u ON u.id = tmem.user_id "
        f"WHERE tmem.team_id IN ({placeholders}) "
        "ORDER BY tmem.team_id ASC, COALESCE(NULLIF(u.display_name, ''), u.login) ASC, u.id ASC",
        tuple(team_ids),
    )


async def fetch_organizations_overview(db, org_ids: list[int]):
    """Return organization summaries (member and team counts) for org_ids."""
    org_ph = ",".join("?" * len(org_ids))
    return await db.fetchall(
        "SELECT org.id, org.name, "
        "       (SELECT COUNT(*) FROM memberships mb WHERE mb.organization_id = org.id AND mb.role <> 'guest') AS member_count, "
        "       (SELECT COUNT(*) FROM teams t WHERE t.organization_id = org.id) AS team_count "
        "FROM organizations org "
        f"WHERE org.id IN ({org_ph}) "
        "ORDER BY org.id ASC",
        tuple(org_ids),
    )
