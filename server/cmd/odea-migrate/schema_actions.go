package main

import (
	"slices"
)

// actionsTables lists the tables actions through wakeups.
func actionsTables() []tableSpec {
	return []tableSpec{
		// =====================================================================
		// AGGREGATE 3 (PART B) & AGGREGATE 6: ACTIONS, HANDOFFS & WAKEUPS
		// =====================================================================
		{
			pgTable:       "actions",
			sqTables:      []string{"actions"},
			hasIdentityID: true,
			selfRefFKCols: []string{"parent_action_id"},
			columns: []colSpec{
				col("id", kindInt64),
				col("type", kindTextNonNull),
				col("target_session_id", kindInt64, "target_session", "target_session_id", "cible_session"),
				col("target_installation_id", kindInt64, "target_installation", "target_installation_id", "cible_installation"),
				col("target_tool_account_id", kindInt64, "target_tool_account", "target_tool_account_id", "cible_compte"),
				enumCol("requester_kind", enumRequesterKind, "agent", "requester_kind", "demandeur_kind"),
				col("requester_agent_id", kindInt64, "requester_agent", "requester_agent_id", "demandeur_agent"),
				col("requester_session_id", kindInt64, "requester_session", "requester_session_id", "demandeur_session"),
				col("requester_handle", kindTextNonNull, "requester_handle", "demandeur_handle"),
				col("origin_thread_id", kindInt64, "origin_thread", "origin_thread_id", "fil_origine"),
				col("parent_action_id", kindInt64, "parent_action", "parent_action_id"),
				col("depth", kindInt32, "depth", "profondeur"),
				enumCol("state", enumActionState, "requested", "state", "etat"),
				col("parameters", kindJSONB, "parameters", "parametres"),
				col("result", kindJSONB, "result", "resultat"),
				col("requested_at", kindTimestamp, "requested_at", "demande_le"),
				col("finished_at", kindTimestamp, "finished_at", "fini_le"),
			},
		},
		{
			pgTable:       "handoffs",
			sqTables:      []string{"handoffs", "relais"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("session_id", kindInt64),
				col("agent_id", kindInt64),
				enumCol("state", enumHandoffState, "handoff_note", "state", "etat"),
				enumCol("requester_kind", enumRequesterKind, "agent", "requester_kind", "demandeur_kind"),
				col("requester_agent_id", kindInt64, "requester_agent", "requester_agent_id", "demandeur_agent"),
				col("requester_session_id", kindInt64, "requester_session", "requester_session_id", "demandeur_session"),
				col("requester_handle", kindTextNonNull, "requester_handle", "demandeur_handle"),
				col("requester_name", kindText, "requester_name", "demandeur_nom"),
				col("owner_user_id", kindInt64, "owner", "owner_user_id", "proprietaire"),
				col("parameters", kindJSONB, "parameters", "parametres"),
				col("handoff_note", kindText, "handoff_note", "passation"),
				col("action_id", kindInt64),
				col("successor_session_id", kindInt64, "successor_session", "successor_session_id", "releve_session"),
				enumCol("end_mode", enumHandoffEndMode, "", "end_mode", "fin_mode"),
				col("end_action_id", kindInt64, "end_action", "end_action_id", "fin_action"),
				col("reason", kindText, "reason", "raison"),
				col("requested_at", kindTimestamp, "requested_at", "demande_le"),
				col("due_at", kindTimestamp, "due_at", "echeance"),
				col("deposited_at", kindTimestamp, "deposited_at", "depose_le"),
				col("done_at", kindTimestamp, "done_at", "fait_le"),
				col("abandoned_at", kindTimestamp, "abandoned_at", "abandonne_le"),
				col("seen_at", kindTimestamp, "seen_on", "seen_at", "vu_le"),
				enumCol("trigger_kind", enumHandoffTrigger, "manual", "trigger", "trigger_kind", "declencheur"),
				col("trigger_context", kindInt32, "trigger_context", "contexte_declenche"),
				col("trigger_threshold", kindInt32, "trigger_threshold", "seuil_declenche"),
				col("wait_ends_at", kindTimestamp, "wait_ends_at", "fin_attente_le"),
			},
		},
		{
			pgTable:       "wakeups",
			sqTables:      []string{"wakeups", "reveils"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("number", kindInt32, "number", "numero"),
				col("body", kindTextNonNull, "body", "texte"),
				col("first_fire_at", kindTimestamp, "first_at_time", "first_fire_at", "premier_a"),
				col("interval_seconds", kindInt32, "interval_seconds", "intervalle_s"),
				col("days", kindText, "days", "jours"),
				col("ends_at", kindTimestamp, "ends_at", "fin_a"),
				col("next_fire_at", kindTimestamp, "next_at", "next_fire_at", "prochain_a"),
				col("fire_count", kindInt32, "times", "fire_count", "fois"),
				col("last_fired_at", kindTimestamp, "last_at_time", "last_fired_at", "dernier_a"),
				col("last_message_id", kindInt64, "last_message", "last_message_id", "dernier_message"),
				col("last_delivered_count", kindInt32, "last_delivered_at", "last_delivered_count", "dernier_livre_a"),
				col("set_by_agent", kindInt64, "set_by_agent", "pose_par_agent"),
				col("set_by_session", kindInt64, "set_by_session", "pose_par_session"),
				col("set_at", kindTimestamp, "set_on", "set_at", "pose_le"),
				enumCol("state", enumWakeupState, "active", "state", "etat"),
				col("end_reason", kindText, "end_reason", "fin_raison"),
				col("finished_at", kindTimestamp, "finished_at", "fini_le"),
			},
		},
	}
}

// gatewaysTables lists the tables gateways through announcement_takes.
func gatewaysTables() []tableSpec {
	return []tableSpec{

		// =====================================================================
		// AGGREGATE 7: GATEWAYS, AVAILABILITIES & ANNOUNCEMENTS
		// =====================================================================
		{
			pgTable:       "gateways",
			sqTables:      []string{"gateways", "passerelles"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("name", kindTextNonNull, "name", "nom"),
				col("agent_id", kindInt64),
				col("salt", kindTextNonNull, "salt", "sel"),
				col("code_hash", kindTextNonNull),
				col("token_hash", kindText, "token_hash", "jeton_hash"),
				col("created_by", kindTextNonNull, "created_by", "cree_par"),
				col("created_by_user_id", kindInt64, "created_by_user", "created_by_user_id", "cree_par_user"),
				col("created_at", kindTimestamp, "created_at", "cree_le"),
				col("expires_at", kindTimestamp, "expires_on", "expires_at", "expire_le"),
				col("activated_at", kindTimestamp, "activated_at", "active_le"),
				col("last_seen_at", kindTimestamp, "seen_on", "last_seen_at", "vu_le"),
				col("revoked_at", kindTimestamp, "revoked_on", "revoked_at", "revoque_le"),
				col("revoked_by_user", kindText, "revoked_by_user", "revoque_par"),
				col("include_history", kindBool, "history", "include_history", "historique"),
				col("since_message_id", kindInt64, "since_message", "since_message_id", "depuis_msg"),
				col("previous_call_at", kindTimestamp, "previous_call", "previous_call_at", "appel_prec"),
				col("read_up_to", kindInt64, "read_up_to", "lu_jusqu"),
			},
		},
		{
			pgTable:       "availabilities",
			sqTables:      []string{"availabilities"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("agent_id", kindInt64),
				col("team_id", kindInt64),
				col("direction", kindTextNonNull),
				col("expires_at", kindTimestamp),
				col("granted_by", kindInt64),
				col("granted_at", kindTimestamp),
				col("updated_at", kindTimestamp),
				col("revoked_at", kindTimestamp),
				col("revoked_by", kindInt64),
				col("liaison_session_id", kindInt64),
			},
		},
		{
			pgTable:  "announcements",
			sqTables: []string{"announcements"},
			columns: []colSpec{
				col("message_id", kindInt64),
				col("team_id", kindInt64),
				col("created_at", kindTimestamp),
			},
		},
		{
			pgTable:       "announcement_takes",
			sqTables:      []string{"announcement_takes"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("message_id", kindInt64),
				col("agent_id", kindInt64),
				col("session_id", kindInt64),
				col("taken_at", kindTimestamp),
				col("released_at", kindTimestamp),
				col("released_reason", kindText),
				col("liaison_thread_id", kindInt64),
			},
		},
	}
}

// actionsSpecs lists the actions tables, in topological FK order.
func actionsSpecs() []tableSpec {
	return slices.Concat(
		actionsTables(),
		gatewaysTables(),
	)
}
