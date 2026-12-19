package main

import (
	"slices"
)

// repositoryKeyAliasesTables lists the tables repository_key_aliases through repository_merges.
func repositoryKeyAliasesTables() []tableSpec {
	return []tableSpec{
		// =====================================================================
		// AGGREGATE 8 (CONTINUED): REPOSITORY DIRECTORY, SHEETS, DRIFTS, MANDATES
		// =====================================================================
		{
			pgTable:       "repository_key_aliases",
			sqTables:      []string{"repository_key_aliases"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("repository_id", kindInt64),
				col("alias_key", kindTextNonNull),
				col("created_at", kindTimestamp),
			},
		},
		{
			pgTable:       "repository_sheet_versions",
			sqTables:      []string{"repository_sheet_versions"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("repository_id", kindInt64),
				col("version", kindInt32),
				col("title", kindTextNonNull),
				col("mission", kindTextNonNull),
				col("purpose", kindTextNonNull),
				col("what_to_ask", kindJSONBNonNullArr),
				col("responsibilities", kindTextNonNull),
				col("out_of_scope", kindJSONBNonNullArr),
				col("status", kindTextNonNull),
				col("references_data", kindJSONBNonNullArr, "references_json", "references_data"),
				col("project_key", kindText),
				enumCol("author_kind", enumAgentType, "agent"),
				col("author_label", kindTextNonNull),
				col("author_agent_id", kindInt64),
				col("author_session_id", kindInt64),
				col("author_machine", kindText),
				col("reason", kindTextNonNull),
				col("preflight_ok", kindBool),
				col("preflight_issues", kindJSONBNonNullArr),
				col("restored_from", kindInt32),
				col("created_at", kindTimestamp),
			},
		},
		{
			pgTable:       "repository_presences",
			sqTables:      []string{"repository_presences"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("repository_id", kindInt64),
				col("machine_id", kindInt64),
				col("path", kindTextNonNull),
				col("role", kindTextNonNull),
				col("archived_at", kindTimestamp),
				col("updated_at", kindTimestamp),
				col("updated_by", kindTextNonNull),
				col("measured", kindJSONBNonNullObj, "measured_json", "measured"),
				col("measured_at", kindTimestamp),
				col("measured_by", kindText),
			},
		},
		{
			pgTable:       "repository_alerts",
			sqTables:      []string{"repository_alerts"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("repository_id", kindInt64),
				col("kind", kindTextNonNull),
				col("base_version", kindInt32),
				col("new_version", kindInt32),
				col("actor_label", kindTextNonNull),
				col("reason", kindTextNonNull),
				col("diff", kindJSONBNonNullArr, "diff_json", "diff"),
				col("dispute_at", kindTimestamp),
				col("created_at", kindTimestamp),
				col("resolved_at", kindTimestamp),
				col("resolved_by", kindText),
				col("resolution", kindText),
			},
		},
		{
			pgTable:       "repository_merges",
			sqTables:      []string{"repository_merges"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("source_repository_id", kindInt64),
				col("target_repository_id", kindInt64),
				col("transferred_aliases", kindJSONBNonNullArr, "transferred_aliases_json", "transferred_aliases"),
				col("copied_presences", kindJSONBNonNullArr, "copied_presences_json", "copied_presences"),
				col("merged_at", kindTimestamp),
				col("merged_by", kindTextNonNull),
				col("reverted_at", kindTimestamp),
				col("reverted_by", kindText),
			},
		},
	}
}

// repositoryDriftsTables lists the tables repository_drifts through repository_mandates.
func repositoryDriftsTables() []tableSpec {
	return []tableSpec{
		{
			pgTable:       "repository_drifts",
			sqTables:      []string{"repository_drifts"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("repository_id", kindInt64),
				col("machine_id", kindInt64),
				col("fingerprint", kindTextNonNull),
				col("kind", kindTextNonNull),
				col("subject", kindTextNonNull),
				col("summary", kindTextNonNull),
				col("details", kindJSONBNonNullObj, "details_json", "details"),
				col("detected_at", kindTimestamp),
				col("created_at", kindTimestamp),
				col("resolved_at", kindTimestamp),
				col("resolved_by", kindText),
				col("resolution", kindText),
			},
		},
		{
			pgTable:       "thread_sheet_visibility",
			sqTables:      []string{"thread_sheet_visibility"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("repository_id", kindInt64),
				col("owner_user_id", kindInt64),
				col("state", kindTextNonNull),
				col("decided_at", kindTimestamp),
				col("decided_by", kindTextNonNull),
			},
		},
		{
			pgTable:       "published_services",
			sqTables:      []string{"published_services"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("repository_id", kindInt64),
				col("public_name", kindTextNonNull),
				col("description", kindTextNonNull),
				col("audience_kind", kindTextNonNull),
				col("audience_target", kindTextNonNull),
				col("state", kindTextNonNull),
				col("exposure", kindJSONB, "exposure_json", "exposure"),
				col("exposure_measured_at", kindTimestamp),
				col("exposure_measured_by", kindText),
				col("exposure_audit", kindJSONB, "exposure_audit_json", "exposure_audit"),
				col("created_at", kindTimestamp),
				col("created_by", kindTextNonNull),
				col("updated_at", kindTimestamp),
				col("published_at", kindTimestamp),
				col("published_by", kindText),
				col("withdrawn_at", kindTimestamp),
				col("withdrawn_by", kindText),
			},
		},
		{
			pgTable:       "repository_mandates",
			sqTables:      []string{"repository_mandates"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("owner_user_id", kindInt64),
				col("repository_id", kindInt64),
				col("scope", kindTextNonNull),
				col("exceptions", kindTextNonNull),
				col("granted_at", kindTimestamp),
				col("granted_by", kindTextNonNull),
				col("revoked_at", kindTimestamp),
				col("revoked_by", kindText),
			},
		},
	}
}

// repositoriesSpecs lists the repositories tables, in topological FK order.
func repositoriesSpecs() []tableSpec {
	return slices.Concat(
		repositoryKeyAliasesTables(),
		repositoryDriftsTables(),
	)
}
