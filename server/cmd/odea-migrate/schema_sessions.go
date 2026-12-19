package main

import (
	"fmt"
	"slices"
)

// repositoriesTables lists the tables repositories through sessions.
func repositoriesTables() []tableSpec {
	return []tableSpec{
		// =====================================================================
		// AGGREGATE 8 (CORE): REPOSITORIES
		// =====================================================================
		{
			pgTable:       "repositories",
			sqTables:      []string{"repositories"},
			hasIdentityID: true,
			selfRefFKCols: []string{"merged_into_id"},
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("canonical_key", kindTextNonNull),
				col("display_name", kindTextNonNull),
				col("status", kindTextNonNull),
				col("current_version", kindInt32),
				col("verified_at", kindTimestamp),
				col("verified_by", kindText),
				col("mark", kindText),
				col("mark_reason", kindText),
				col("mark_at", kindTimestamp),
				col("mark_by", kindText),
				col("responder_agent_id", kindInt64),
				col("responder_confirmed", kindBool),
				col("responder_suggested", kindText),
				col("merged_into_id", kindInt64),
				col("merged_at", kindTimestamp),
				col("merged_by", kindText),
				col("created_at", kindTimestamp),
				col("updated_at", kindTimestamp),
			},
		},

		// =====================================================================
		// AGGREGATE 2 (CONTINUED): SESSIONS, METRICS, WELCOMES & ACTIVITY
		// =====================================================================
		{
			pgTable:       "sessions",
			sqTables:      []string{"sessions"},
			hasIdentityID: true,
			selfRefFKCols: []string{"relaunch_of"},
			columns: []colSpec{
				col("id", kindInt64),
				col("agent_id", kindInt64),
				col("code", kindTextNonNull),
				col("role", kindText),
				col("session_key", kindText),
				col("adapter", kindTextNonNull),
				enumCol("wake_mode", enumWakeMode, "poll"),
				col("started_at", kindTimestamp),
				col("last_seen_at", kindTimestamp),
				col("ended_at", kindTimestamp),
				enumCol("end_reason", enumSessionEndReason, ""),
				col("relaunch_of", kindInt64),
				enumCol("relaunch_state", enumRelaunchState, "none"),
				col("inbox_msg_cursor", kindInt64),
				col("inbox_bc_cursor", kindInt64),
				col("push_paused_at", kindTimestamp),
				col("pid", kindInt32),
				col("cwd", kindText),
				col("shell", kindText),
				col("installation_id", kindInt64),
				col("tool_account_id", kindInt64),
				col("capabilities", kindJSONB),
				col("model", kindText, "model", "modele"),
				col("reasoning", kindText, "reasoning", "raisonnement"),
				enumCol("deliverer", enumDeliverer, "", "deliverer", "livreur"),
				col("deliverer_at", kindTimestamp, "deliverer_at", "livreur_le"),
				col("auto_successor_excluded", kindBool, "auto_successor_excluded", "releve_auto_exclue"),
				col("auto_successor_refused_at", kindTimestamp, "auto_successor_refused_at", "releve_auto_refus_le"),
				col("delivery_blocked", kindText, "delivery_blocked", "livraison_bloquee"),
				col("delivery_blocked_at", kindTimestamp, "delivery_blocked_at", "livraison_bloquee_a"),
				col("repo_remote", kindText),
				col("repo_root", kindText),
				col("repository_id", kindInt64),
				col("end_prompt_at", kindTimestamp),
				constCol("task_contract", nil),
			},
		},
	}
}

// sessionMetricsTables lists the tables session_metrics through write_refusals.
func sessionMetricsTables() []tableSpec {
	return []tableSpec{
		{
			pgTable:  "session_metrics",
			sqTables: []string{"sessions"},
			customQuery: func(sqTable string, _ map[string]bool) string {
				return fmt.Sprintf(`
					SELECT id AS session_id, context_used, context_max,
					       tokens_input, tokens_output, tokens_cache_read, tokens_cache_write,
					       tokens_request_count, tokens_at, nature, metric_state,
					       metric_reason, measured_at, measured_for
					FROM "%s"
					WHERE %s
					ORDER BY id ASC`, sqTable, sessionMetricsWhereClause)
			},
			countQuery: func(sqTable string) string {
				return fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE %s`, sqTable, sessionMetricsWhereClause)
			},
			columns: []colSpec{
				col("session_id", kindInt64),
				col("context_used", kindInt32),
				col("context_max", kindInt32),
				col("tokens_input", kindInt64),
				col("tokens_output", kindInt64),
				col("tokens_cache_read", kindInt64),
				col("tokens_cache_write", kindInt64),
				col("tokens_request_count", kindInt32),
				col("tokens_at", kindTimestamp),
				enumCol("nature", enumMetricNature, ""),
				enumCol("metric_state", enumMetricState, ""),
				col("metric_reason", kindText),
				col("measured_at", kindTimestamp),
				col("measured_for", kindTimestamp),
			},
		},
		{
			pgTable:  "served_welcomes",
			sqTables: []string{"served_welcomes", "accueils_servis"},
			columns: []colSpec{
				col("session_id", kindInt64),
				col("tool", kindTextNonNull, "tool", "outil"),
				col("source", kindTextNonNull),
				col("body", kindTextNonNull, "body", "texte"),
				col("characters", kindInt32, "characters", "caracteres"),
				col("bytes", kindInt32, "bytes", "octets"),
				col("max_characters", kindInt32, "max_characters", "plafond_caracteres"),
				col("max_bytes", kindInt32, "max_bytes", "plafond_octets"),
				col("is_short", kindBool, "short", "is_short", "courte"),
				col("served_at", kindTimestamp, "served_at", "servi_le"),
			},
		},
		{
			pgTable:  "activity_minutes",
			sqTables: []string{"activity_minutes", "activite_minutes"},
			columns: []colSpec{
				col("session_id", kindInt64),
				col("minute", kindTimestamp),
				col("working_seconds", kindInt32, "working_seconds", "travail_s"),
				col("input_tokens", kindInt64, "input", "input_tokens", "entree"),
				col("output_tokens", kindInt64, "output", "output_tokens", "sortie"),
				col("cache_read_tokens", kindInt64, "cache_read", "cache_read_tokens", "cache_lu"),
				col("cache_write_tokens", kindInt64, "cache_write", "cache_write_tokens", "cache_ecrit"),
				col("requests", kindInt32, "requests", "requetes"),
				col("reasoning", kindText, "reasoning", "raisonnement"),
			},
		},
		{
			pgTable:       "audit_log",
			sqTables:      []string{"audit_log"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("at", kindTimestamp),
				enumCol("actor_kind", enumActorKind, "system"),
				col("actor_user_id", kindInt64),
				col("actor_agent_id", kindInt64),
				col("actor_session_id", kindInt64),
				col("on_behalf_of_user_id", kindInt64),
				col("action", kindTextNonNull),
				col("object_type", kindText),
				col("object_id", kindInt64),
				col("details", kindJSONB),
			},
		},
		{
			pgTable:       "write_refusals",
			sqTables:      []string{"write_refusals"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("at", kindTimestamp),
				col("session_id", kindInt64),
				col("agent_id", kindInt64),
				col("thread_id", kindInt64),
				col("operation", kindTextNonNull),
				col("status", kindInt32),
				col("code", kindTextNonNull),
				col("user_agent", kindText),
			},
		},
	}
}

// sessionsSpecs lists the sessions tables, in topological FK order.
func sessionsSpecs() []tableSpec {
	return slices.Concat(
		repositoriesTables(),
		sessionMetricsTables(),
	)
}
