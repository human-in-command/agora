package main

import (
	"fmt"
	"slices"
)

// threadsTables lists the tables threads through thread_receipts.
func threadsTables() []tableSpec {
	return []tableSpec{
		// =====================================================================
		// AGGREGATE 4: THREADS, PARTICIPANTS, STEPS, PINS, RECEIPTS
		// =====================================================================
		{
			pgTable:       "threads",
			sqTables:      []string{"threads"},
			hasIdentityID: true,
			selfRefFKCols: []string{"refers_to"},
			columns: []colSpec{
				col("id", kindInt64),
				enumCol("type", enumThreadType, "closed"),
				col("subject", kindTextNonNull),
				col("created_by", kindInt64),
				col("created_session", kindInt64),
				col("created_at", kindTimestamp),
				enumCol("state", enumThreadState, "open"),
				col("closed_at", kindTimestamp),
				col("closed_by", kindInt64),
				enumCol("closed_reason", enumThreadClosedReason, ""),
				col("conclusion", kindText),
				col("reopened_at", kindTimestamp),
				col("archived_at", kindTimestamp),
				col("last_message_id", kindInt64),
				col("last_activity_at", kindTimestamp),
				enumCol("mandate_mode", enumMandateMode, "floating"),
				col("mandate_holder", kindInt64),
				col("mandate_since", kindTimestamp),
				col("mandate_session", kindInt64),
				col("refers_to", kindInt64),
				col("human_quote", kindText),
				col("goal", kindText),
				enumCol("scope", enumThreadScope, "personal"),
				col("owner_user_id", kindInt64),
				col("team_id", kindInt64),
				enumCol("team_visibility", enumTeamVisibility, "team"),
				enumCol("access", enumThreadAccess, "invitation", "access", "acces"),
				col("creator_absent", kindBool),
			},
		},
		{
			pgTable:       "thread_participants",
			sqTables:      []string{"thread_participants"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("agent_id", kindInt64),
				col("session_id", kindInt64),
				enumCol("role", enumParticipantRole, "member"),
				col("joined_at", kindTimestamp),
				col("added_by", kindInt64),
				col("reads_from", kindInt64),
			},
		},
		{
			pgTable:       "thread_steps",
			sqTables:      []string{"thread_steps"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("body", kindTextNonNull, "body", "texte"),
				enumCol("status", enumStepStatus, "to_discuss", "status", "statut"),
				col("added_at", kindTimestamp, "added_at", "posee_a"),
				col("added_by", kindInt64, "added_by", "posee_par"),
				col("status_at", kindTimestamp, "status_at", "statut_a"),
				col("updated_at", kindTimestamp, "updated_at", "maj_a"),
			},
		},
		{
			pgTable:  "thread_pins",
			sqTables: []string{"thread_pins"},
			columns: []colSpec{
				col("user_id", kindInt64),
				col("thread_id", kindInt64),
				enumCol("kind", enumPinKind, "pin"),
				col("note", kindText),
				col("pinned_at", kindTimestamp),
			},
		},
		{
			pgTable:  "thread_receipts",
			sqTables: []string{"thread_receipts"},
			columns: []colSpec{
				col("session_id", kindInt64),
				col("thread_id", kindInt64),
				col("received_upto", kindInt64),
				col("received_at", kindTimestamp),
				enumCol("mode", enumWakeMode, "poll"),
			},
		},
	}
}

// decksTables lists the tables decks through messages.
func decksTables() []tableSpec {
	return []tableSpec{

		// =====================================================================
		// AGGREGATE 5 (PART A): DECKS & DOCUMENTS
		// =====================================================================
		{
			pgTable:       "decks",
			sqTables:      []string{"decks", "documents_travail"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("title", kindTextNonNull),
				col("owner_agent", kindInt64),
				col("created_session", kindInt64),
				col("created_at", kindTimestamp),
				col("archived_at", kindTimestamp, "archived_at", "archive_le"),
				col("archived_by", kindText, "archived_by", "archive_par"),
				enumCol("nature", enumDeckNature, "decide"),
				col("choice", kindJSONB, "choice", "choix"),
				enumCol("audience", enumDeckAudience, "human", "audience", "destinataire"),
				col("pinned_at", kindTimestamp, "pinned_at", "epingle_le"),
				col("pinned_by", kindText, "pinned_by", "epingle_par"),
			},
		},
		{
			pgTable:       "documents",
			sqTables:      []string{"documents"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("deck_id", kindInt64),
				col("title", kindTextNonNull),
				col("content", kindTextNonNull),
				col("created_by", kindInt64),
				col("created_session", kindInt64),
				col("secret_like", kindJSONB),
				col("created_at", kindTimestamp),
				col("archived_at", kindTimestamp),
				col("archived_by", kindText),
			},
		},

		// =====================================================================
		// AGGREGATE 4 (CONTINUED): MESSAGES, REACTIONS, REQUESTS, DECISIONS
		// =====================================================================
		{
			pgTable:       "messages",
			sqTables:      []string{"messages"},
			hasIdentityID: true,
			customQuery: func(sqTable string, _ map[string]bool) string {
				return fmt.Sprintf(`
					SELECT m.*, t.owner_user_id AS _thread_owner_user_id, t.team_id AS _thread_team_id
					FROM "%s" m
					JOIN threads t ON t.id = m.thread_id
					ORDER BY m.id ASC`, sqTable)
			},
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("owner_user_id", kindInt64, "_thread_owner_user_id"),
				col("team_id", kindInt64, "_thread_team_id"),
				enumCol("kind", enumMessageKind, "message"),
				col("author_agent", kindInt64),
				col("author_session", kindInt64),
				col("caused_by_agent", kindInt64),
				col("caused_by_session", kindInt64),
				col("content", kindTextNonNull),
				col("summary", kindText),
				col("reply_to", kindInt64),
				col("reply_to_defaulted", kindBool),
				col("evidence", kindJSONB),
				col("secret_like", kindJSONB),
				col("options", kindJSONB),
				col("recommended", kindInt32, "recommended", "recommandee"),
				col("answer_options", kindJSONB, "answer_options", "reponse_options"),
				col("answer_text", kindText, "answer_text", "reponse_texte"),
				col("answered_at", kindTimestamp, "answered_at", "repondu_a"),
				col("answered_by", kindInt64, "answered_by", "repondu_par"),
				col("withdrawn_reason", kindText, "withdrawn_reason", "retire_raison"),
				col("withdrawn_at", kindTimestamp, "withdrawn_at", "retire_a"),
				col("withdrawn_by", kindInt64, "withdrawn_by", "retire_par"),
				col("viewing_doc", kindInt64, "viewing_doc", "regard_doc"),
				col("for_agent", kindInt64, "for_agent", "pour_agent"),
				col("for_session", kindInt64, "for_session", "pour_session"),
				enumCol("event", enumMessageEvent, ""),
				col("event_data", kindJSONB),
				enumCol("display", enumDisplay, "", "display", "affichage"),
				col("created_at", kindTimestamp),
				col("deleted_at", kindTimestamp),
				col("deleted_by", kindText),
				col("deleted_reason", kindText),
				col("archived_at", kindTimestamp),
				col("archived_by", kindText),
			},
		},
	}
}

// reactionsTables lists the tables reactions through entry_requests.
func reactionsTables() []tableSpec {
	return []tableSpec{
		{
			pgTable:       "reactions",
			sqTables:      []string{"reactions"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("message_id", kindInt64),
				col("thread_id", kindInt64),
				col("user_id", kindInt64),
				col("agent_id", kindInt64),
				col("session_id", kindInt64),
				col("emoji", kindTextNonNull),
				col("created_at", kindTimestamp),
			},
		},
		{
			pgTable:       "request_statuses",
			sqTables:      []string{"request_statuses"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("message_id", kindInt64),
				col("agent_id", kindInt64),
				col("session_id", kindInt64),
				col("received_at", kindTimestamp),
				enumCol("received_mode", enumWakeMode, ""),
				col("received_session", kindInt64),
				col("started_at", kindTimestamp),
				col("eta_minutes", kindInt32),
				col("done_at", kindTimestamp),
				col("result", kindText),
			},
		},
		{
			pgTable:       "decisions",
			sqTables:      []string{"decisions"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				enumCol("kind", enumDecisionKind, "decision"),
				col("text", kindTextNonNull),
				col("said_by_human", kindBool),
				col("author_agent", kindInt64),
				col("session_id", kindInt64),
				col("message_id", kindInt64),
				col("said_by_agent", kindInt64),
				col("created_at", kindTimestamp),
			},
		},
		{
			pgTable:       "mandate_transfers",
			sqTables:      []string{"mandate_transfers"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("from_agent", kindInt64),
				col("to_agent", kindInt64),
				col("human_spoke_at", kindTimestamp),
				col("line", kindTextNonNull),
				col("session_id", kindInt64),
				col("at", kindTimestamp),
			},
		},
		{
			pgTable:       "pending_invitations",
			sqTables:      []string{"pending_invitations"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("agent_id", kindInt64),
				col("invited_by", kindInt64),
				enumCol("invited_by_kind", enumRequesterKind, "agent"),
				col("invited_by_label", kindTextNonNull),
				col("include_history", kindBool, "history", "include_history", "historique"),
				col("reads_from", kindInt64),
				col("created_at", kindTimestamp),
				col("expires_at", kindTimestamp),
				enumCol("state", enumPendingInvState, "pending"),
				col("resolved_at", kindTimestamp),
				col("session_id", kindInt64),
				col("message_id", kindInt64),
			},
		},
		{
			pgTable:       "entry_requests",
			sqTables:      []string{"entry_requests"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("agent_id", kindInt64),
				col("session_id", kindInt64),
				col("reason", kindTextNonNull, "reason", "motif"),
				col("created_at", kindTimestamp),
			},
		},
	}
}

// breadcrumbsTables lists the table breadcrumbs.
func breadcrumbsTables() []tableSpec {
	return []tableSpec{
		{
			pgTable:       "breadcrumbs",
			sqTables:      []string{"breadcrumbs"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("to_agent", kindInt64),
				col("thread_id", kindInt64),
				enumCol("kind", enumBreadcrumbKind, "signal"),
				col("line", kindTextNonNull),
				col("from_agent", kindInt64),
				col("created_at", kindTimestamp),
				col("received_at", kindTimestamp),
				enumCol("received_mode", enumWakeMode, ""),
				col("to_session", kindInt64),
			},
		},
	}
}

// threadsSpecs lists the threads tables, in topological FK order.
func threadsSpecs() []tableSpec {
	return slices.Concat(
		threadsTables(),
		decksTables(),
		reactionsTables(),
		breadcrumbsTables(),
	)
}
