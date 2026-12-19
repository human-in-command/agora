package main

import (
	"fmt"
	"slices"
)

// machinesTables lists the tables machines through agents.
func machinesTables() []tableSpec {
	return []tableSpec{
		// =====================================================================
		// AGGREGATE 2: FLEET, MACHINES, AGENTS
		// =====================================================================
		{
			pgTable:       "machines",
			sqTables:      []string{"machines"},
			hasIdentityID: true,
			selfRefFKCols: []string{"merged_into_machine_id"},
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("name", kindTextNonNull),
				col("kind", kindTextNonNull),
				col("is_operator", kindBool),
				col("is_interface", kindBool, "interface", "is_interface"),
				col("system", kindJSONB, "system", "systeme"),
				col("capabilities", kindJSONB, "capabilities", "capacites"),
				col("merged_into_machine_id", kindInt64),
				col("created_at", kindTimestamp),
				col("retired_at", kindTimestamp),
			},
		},
		{
			pgTable:       "enrollments",
			sqTables:      []string{"enrollments"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("device_code_hash", kindTextNonNull),
				col("user_code", kindTextNonNull),
				col("machine_name", kindTextNonNull),
				col("account", kindText, "account", "compte"),
				col("kind", kindTextNonNull),
				enumCol("state", enumEnrollmentState, "pending"),
				col("requested_at", kindTimestamp),
				col("expires_at", kindTimestamp),
				col("requested_ip", kindText),
				col("interval_seconds", kindInt32, "interval_s", "interval_seconds"),
				col("last_poll_at", kindTimestamp),
				col("polls_count", kindInt32),
				col("decided_at", kindTimestamp),
				col("decided_by", kindText),
				col("decision_note", kindText),
				col("replace_active", kindBool),
				col("delivered_at", kindTimestamp),
			},
		},
		{
			pgTable:       "machine_tokens",
			sqTables:      []string{"machine_tokens"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("machine_id", kindInt64),
				col("token_hash", kindTextNonNull),
				col("issued_at", kindTimestamp),
				enumCol("issued_via", enumIssuedVia, "enrollment"),
				col("enrollment_id", kindInt64),
				col("revoked_at", kindTimestamp),
				col("revoked_by", kindText),
				col("revoked_reason", kindText),
				col("last_ip", kindText),
				col("last_used_at", kindTimestamp),
				col("uses_count", kindInt64),
			},
		},
		{
			pgTable:       "installation_codes",
			sqTables:      []string{"installation_codes"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("code_hash", kindTextNonNull),
				col("machine_id", kindInt64),
				col("created_at", kindTimestamp),
				col("created_by", kindTextNonNull),
				col("expires_at", kindTimestamp),
				col("used_at", kindTimestamp),
				col("used_machine", kindText),
				col("used_ip", kindText),
				col("token_id", kindInt64),
			},
		},
		{
			pgTable:       "agents",
			sqTables:      []string{"agents"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("machine_id", kindInt64),
				enumCol("agent_type", enumAgentType, "agent"),
				col("name", kindTextNonNull),
				col("repo", kindTextNonNull),
				col("user_id", kindInt64),
				enumCol("display", enumDisplay, "", "display", "affichage"),
				col("created_at", kindTimestamp),
				col("last_seen_at", kindTimestamp),
			},
		},
	}
}

// ignoredRepositoriesTables lists the tables ignored_repositories through inventory_choices.
func ignoredRepositoriesTables() []tableSpec {
	return []tableSpec{
		{
			pgTable:  "ignored_repositories",
			sqTables: []string{"ignored_repositories", "depots_ignores"},
			columns: []colSpec{
				col("machine_id", kindInt64),
				col("key", kindTextNonNull, "key", "cle"),
				col("ignored_at", kindTimestamp, "ignored_at", "ignore_le"),
				col("ignored_by", kindTextNonNull, "ignored_by", "ignore_par"),
			},
		},

		// =====================================================================
		// AGGREGATE 3 (PART A): TOOL ACCOUNTS, INSTALLATIONS & QUOTAS
		// =====================================================================
		{
			pgTable:       "tool_accounts",
			sqTables:      []string{"tool_accounts", "comptes"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("provider", kindTextNonNull),
				col("label", kindTextNonNull, "label", "libelle"),
				enumCol("type", enumToolAccountType, "subscription"),
				col("capabilities", kindJSONB, "capabilities", "capacites"),
				col("key", kindTextNonNull, "key", "cle"),
				col("created_at", kindTimestamp, "created_at", "cree_le"),
				constCol("billing_tier", "paid"),
				constCol("preferred_tool", nil),
				constCol("billing_tier_override", nil),
				constCol("billing_tier_override_at", nil),
			},
		},
		{
			pgTable:  "tool_account_aliases",
			sqTables: []string{"tool_account_aliases", "comptes_alias"},
			columns: []colSpec{
				col("owner_user_id", kindInt64),
				col("key", kindTextNonNull, "key", "cle"),
				col("tool_account_id", kindInt64, "tool_account_id", "compte_id"),
				col("machine", kindTextNonNull),
				col("set_at", kindTimestamp, "set_on", "set_at", "pose_le"),
				col("set_by_user", kindTextNonNull, "set_by_user", "pose_par"),
			},
		},
		{
			pgTable:  "tool_account_choices",
			sqTables: []string{"tool_account_choices"},
			columns: []colSpec{
				col("tool_account_id", kindInt64),
				col("kind", kindTextNonNull),
				enumCol("state", enumChoiceState, "confirmed"),
				col("decided_at", kindTimestamp),
				col("decided_by", kindTextNonNull),
			},
		},
		{
			pgTable:       "installations",
			sqTables:      []string{"installations"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("machine_id", kindInt64),
				col("tool", kindTextNonNull, "tool", "outil"),
				col("version", kindText),
				col("tool_account_id", kindInt64, "tool_account_id", "compte_id"),
				col("capabilities", kindJSONB, "capabilities", "capacites"),
				col("measured_at", kindTimestamp, "measured_at", "mesure_le"),
				constCol("tested_min_version", nil),
				constCol("tested_max_version", nil),
				constCol("compat_status", "unknown"),
			},
		},
		{
			pgTable:       "inventory_choices",
			sqTables:      []string{"inventory_choices", "choix_inventaire"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("machine_id", kindInt64),
				enumCol("kind", enumInventoryKind, "tool", "kind", "genre"),
				col("key", kindTextNonNull, "key", "cle"),
				enumCol("state", enumChoiceState, "confirmed", "state", "etat"),
				col("decided_at", kindTimestamp, "decided_at", "decide_le"),
				col("decided_by", kindTextNonNull, "decided_by", "decide_par"),
			},
		},
	}
}

// quotasTables lists the tables quotas through quota_history.
func quotasTables() []tableSpec {
	return []tableSpec{
		{
			pgTable:       "quotas",
			sqTables:      []string{"quotas"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("tool_account_id", kindInt64, "tool_account_id", "compte_id"),
				col("scope", kindTextNonNull),
				col("window_name", kindTextNonNull, "window", "window_name", "fenetre"),
				col("utilization", kindFloat64, "utilization", "utilisation"),
				col("resets_at", kindTimestamp, "resets_at", "remise_le"),
				col("measured_at", kindTimestamp, "measured_at", "mesure_le"),
				col("source", kindTextNonNull),
				enumCol("reliability", enumQuotaReliability, "observed", "reliability", "fiabilite"),
				col("machine", kindText),
			},
		},
		{
			pgTable:       "quota_history",
			sqTables:      []string{"quota_history", "quotas_historique"},
			hasIdentityID: true,
			customQuery: func(sqTable string, _ map[string]bool) string {
				if sqTable == "quotas_historique" {
					return fmt.Sprintf(`
						SELECT qh.id, ta.owner_user_id, qh.compte_id AS tool_account_id, qh.scope,
						       qh.fenetre AS window, qh.utilisation AS utilization, qh.remise_le AS resets_at, qh.mesure_le AS measured_at
						FROM "%s" qh
						JOIN comptes ta ON ta.id = qh.compte_id
						ORDER BY qh.id ASC`, sqTable)
				}
				return fmt.Sprintf(`
					SELECT qh.id, ta.owner_user_id, qh.tool_account_id, qh.scope,
					       qh.window, qh.utilization, qh.resets_at, qh.measured_at
					FROM "%s" qh
					JOIN tool_accounts ta ON ta.id = qh.tool_account_id
					ORDER BY qh.id ASC`, sqTable)
			},
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("tool_account_id", kindInt64),
				col("scope", kindTextNonNull),
				col("window_name", kindTextNonNull, "window", "window_name"),
				col("utilization", kindFloat64),
				col("resets_at", kindTimestamp),
				col("measured_at", kindTimestamp),
			},
		},
	}
}

// fleetSpecs lists the fleet tables, in topological FK order.
func fleetSpecs() []tableSpec {
	return slices.Concat(
		machinesTables(),
		ignoredRepositoriesTables(),
		quotasTables(),
	)
}
