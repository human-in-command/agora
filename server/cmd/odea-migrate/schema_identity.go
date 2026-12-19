package main

import (
	"slices"
	"strings"
)

// usersTables lists the tables users through invitations.
func usersTables() []tableSpec {
	return []tableSpec{
		// =====================================================================
		// AGGREGATE 1: IDENTITY, TENANTS & AUTHENTICATION
		// =====================================================================
		{
			pgTable:       "users",
			sqTables:      []string{"users"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("login", kindTextNonNull),
				col("display_name", kindTextNonNull),
				col("email", kindText), // normalized in postRow
				col("platform_admin", kindBool),
				enumCol("state", enumUserState, "active"),
				enumCol("display", enumDisplay, "", "display", "affichage"),
				col("auto_successor", kindBool, "auto_successor", "releve_auto"),
				col("auto_successor_threshold", kindInt32, "auto_successor_threshold", "releve_auto_seuil"),
				col("auto_switch_on_quota", kindBool),
				col("auto_switch_on_unavailable", kindBool, "auto_switch_on_unavailable", "auto_switch_on_quota"),
				constCol("wakeups_paused", false),
				constCol("warm_hibernate_enabled", false),
				constCol("warm_hibernate_idle_minutes", int32(45)),
				constCol("warm_hibernate_context_min", int32(50000)),
				constCol("warm_hibernate_fallback_requests", nil),
				constCol("warm_hibernate_fallback_tokens", nil),
				col("created_at", kindTimestamp),
			},
			postRow: func(_ *migrateCtx, raw map[string]any, row []any) error {
				login := asNonNullString(raw["login"], "user")
				row[3] = normalizeEmail(raw["email"], login)
				return nil
			},
		},
		{
			pgTable:       "organizations",
			sqTables:      []string{"organizations"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("name", kindTextNonNull),
				enumCol("state", enumUserState, "active"),
				col("created_at", kindTimestamp),
			},
		},
		{
			pgTable:  "memberships",
			sqTables: []string{"memberships"},
			columns: []colSpec{
				col("organization_id", kindInt64),
				col("user_id", kindInt64),
				enumCol("role", enumOrgRole, "member"),
				col("created_at", kindTimestamp),
			},
		},
		{
			pgTable:       "teams",
			sqTables:      []string{"teams"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("organization_id", kindInt64),
				col("name", kindTextNonNull),
				col("is_default", kindBool),
				col("created_at", kindTimestamp),
			},
		},
		{
			pgTable:  "team_members",
			sqTables: []string{"team_members"},
			columns: []colSpec{
				col("team_id", kindInt64),
				col("user_id", kindInt64),
				col("created_at", kindTimestamp),
			},
		},
		{
			pgTable:       "invitations",
			sqTables:      []string{"invitations"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("code_hash", kindTextNonNull),
				col("organization_id", kindInt64),
				col("team_id", kindInt64),
				enumCol("role", enumOrgRole, "member"),
				col("label", kindText),
				col("email", kindText),
				col("created_by_user_id", kindInt64),
				col("created_at", kindTimestamp),
				col("expires_at", kindTimestamp),
				col("used_at", kindTimestamp),
				col("used_by_user_id", kindInt64),
				col("revoked_at", kindTimestamp),
			},
			postRow: func(_ *migrateCtx, raw map[string]any, row []any) error {
				if s, ok := asString(raw["email"]); ok && strings.TrimSpace(s) != "" {
					row[6] = strings.ToLower(strings.TrimSpace(s))
				} else {
					row[6] = nil
				}
				return nil
			},
		},
	}
}

// authFactorsTables lists the tables auth_factors through presets.
func authFactorsTables() []tableSpec {
	return []tableSpec{
		{
			pgTable:       "auth_factors",
			sqTables:      []string{"auth_factors"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("user_id", kindInt64),
				col("kind", kindTextNonNull),
				col("data", kindJSONBNonNullObj),
				col("label", kindText),
				col("credential_id", kindText),
				col("created_at", kindTimestamp),
				col("last_used_at", kindTimestamp),
			},
		},
		{
			pgTable:  "ui_sessions",
			sqTables: []string{"ui_sessions"},
			columns: []colSpec{
				col("token_hash", kindTextNonNull),
				col("user_id", kindInt64),
				col("short_code", kindBool, "short_code", "code_court"),
				col("created_at", kindTimestamp),
				col("expires_at", kindTimestamp),
			},
		},
		{
			pgTable:       "ui_logins",
			sqTables:      []string{"ui_logins"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("at", kindTimestamp),
				col("ok", kindBool),
				col("user_id", kindInt64),
				col("ip", kindTextNonNull),
				col("origin", kindTextNonNull, "origin", "origine"),
				col("browser", kindTextNonNull, "browser", "navigateur"),
				col("new_ip", kindBool, "new_ip", "ip_nouvelle"),
				col("method", kindTextNonNull, "method", "methode"),
				col("seen_at", kindTimestamp, "seen_at", "vu_at"),
			},
		},
		{
			pgTable:       "ui_factor_alerts",
			sqTables:      []string{"ui_factor_alerts"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("user_id", kindInt64),
				col("at", kindTimestamp),
				enumCol("action", enumFactorAlertAction, "added"),
				col("kind", kindTextNonNull),
				col("label", kindText),
				col("ip", kindTextNonNull),
				col("origin", kindTextNonNull, "origin", "origine"),
				col("browser", kindTextNonNull, "browser", "navigateur"),
				col("seen_at", kindTimestamp, "seen_at", "vu_at"),
			},
		},
		{
			pgTable:  "auth_refusals",
			sqTables: []string{"auth_refusals"},
			columns: []colSpec{
				col("reason", kindTextNonNull),
				col("subject", kindTextNonNull),
				col("source_ip", kindTextNonNull),
				col("first_at", kindTimestamp),
				col("last_at", kindTimestamp),
				col("count", kindInt32),
			},
		},
		{
			pgTable:  "platform_settings",
			sqTables: []string{"platform_settings"},
			columns: []colSpec{
				col("key", kindTextNonNull),
				col("value", kindTextNonNull),
				col("updated_at", kindTimestamp),
			},
		},
		{
			pgTable:       "presets",
			sqTables:      []string{"presets"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("title", kindTextNonNull),
				col("content", kindTextNonNull),
				enumCol("place", enumPresetPlace, "thread", "place", "lieu"),
				col("created_at", kindTimestamp),
				col("updated_at", kindTimestamp),
			},
		},
	}
}

// repoColorsTables lists the tables repo_colors through forge_aliases.
func repoColorsTables() []tableSpec {
	return []tableSpec{
		{
			pgTable:  "repo_colors",
			sqTables: []string{"repo_colors"},
			columns: []colSpec{
				col("owner_user_id", kindInt64),
				col("repo", kindTextNonNull),
				col("slot", kindInt32),
				col("color", kindText, "color", "couleur"),
				col("set_by", kindText),
				col("set_at", kindTimestamp),
			},
		},
		{
			pgTable:       "forge_aliases",
			sqTables:      []string{"forge_aliases"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("alias_host", kindTextNonNull),
				col("canonical_host", kindTextNonNull),
				col("created_at", kindTimestamp),
				col("created_by", kindTextNonNull),
			},
		},
	}
}

// identitySpecs lists the identity tables, in topological FK order.
func identitySpecs() []tableSpec {
	return slices.Concat(
		usersTables(),
		authFactorsTables(),
		repoColorsTables(),
	)
}
