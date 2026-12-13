package main

import (
	"fmt"
	"strings"

	"agora/server/internal/domain"
)

type colKind int

const (
	kindText colKind = iota
	kindTextNonNull
	kindInt64
	kindInt32
	kindFloat64
	kindBool
	kindTimestamp
	kindJSONB
	kindJSONBNonNullObj
	kindJSONBNonNullArr
	kindEnum
	kindConst
)

type colSpec struct {
	pgName     string
	sqNames    []string // preferred SQLite column names (first match wins)
	kind       colKind
	enumMap    map[string]string
	defaultVal any // used for kindConst or fallback for non-null defaults
}

type tableSpec struct {
	pgTable       string
	sqTables      []string // preferred SQLite table names (first match wins)
	hasIdentityID bool
	sqIDExpr      string // defaults to "id" when hasIdentityID is true
	selfRefFKCols []string
	customQuery   func(sqTable string, cols map[string]bool) string
	countQuery    func(sqTable string) string
	maxIDQuery    func(sqTable string) string
	columns       []colSpec
	postRow       func(ctx *migrateCtx, raw map[string]any, row []any) error
}

// Common FR -> EN value domain mappings for legacy SQLite databases.
var (
	enumAgentType = map[string]string{
		"humain": "human",
	}
	enumUserState = map[string]string{
		"actif": "active", "suspendu": "suspended",
	}
	enumDisplay = map[string]string{
		"ligne": "inline", "grand": "large",
	}
	enumOrgRole = map[string]string{
		"proprietaire": "owner", "membre": "member", "invite": "guest",
	}
	enumFactorAlertAction = map[string]string{
		"ajout": "added", "retrait": "removed",
	}
	enumPresetPlace = map[string]string{
		"fil": "thread", "pourtoi": "for_you", "deux": "both",
	}
	enumEnrollmentState = map[string]string{
		"en_attente": "pending", "approuve": "approved", "refuse": "rejected",
		"remis": "delivered", "expire": "expired",
	}
	enumIssuedVia = map[string]string{
		"enrolement": "enrollment", "amorce": "bootstrap",
	}
	enumToolAccountType = map[string]string{
		"abonnement": "subscription",
	}
	enumChoiceState = map[string]string{
		"confirme": "confirmed", "exclu": "excluded",
	}
	enumInventoryKind = map[string]string{
		"outil": "tool", "racine": "root", "compte": "tool_account",
		"depot": "repository", "racine_confiance": "trusted_root", "racine_fiable": "trusted_root",
		"depot_zdr": "repository_zdr",
	}
	enumQuotaReliability = map[string]string{
		"officiel": "official", "observe": "observed", "suppose": "assumed",
	}
	enumWakeMode = map[string]string{
		"poussee": "push", "sondage": "poll",
	}
	enumSessionEndReason = map[string]string{
		"relancee": "restarted", "detachee": "detached",
		"expiree": "expired", "jeton_revoque": "token_revoked",
	}
	enumRelaunchState = map[string]string{
		"sans_objet": "none", "relance": "restarted", "parallele": "parallel",
	}
	enumDeliverer = map[string]string{
		"connecteur": "connector",
	}
	enumMetricNature = map[string]string{
		"remplissage": "fill", "cumul": "cumulative",
	}
	enumMetricState = map[string]string{
		"echec": "failed",
	}
	enumActorKind = map[string]string{
		"utilisateur": "user", "systeme": "system",
	}
	enumThreadType = map[string]string{
		"ferme": "closed",
	}
	enumThreadState = map[string]string{
		"ouvert": "open", "ferme": "closed", "archive": "archived",
	}
	enumThreadClosedReason = map[string]string{
		"volontaire": "voluntary", "froid": "cold", "operateur": "operator",
	}
	enumMandateMode = map[string]string{
		"flottant": "floating", "fixe": "fixed",
	}
	enumThreadScope = map[string]string{
		"personnel": "personal", "equipe": "team",
	}
	enumTeamVisibility = map[string]string{
		"equipe": "team",
	}
	enumThreadAccess = map[string]string{
		"libre": "free",
	}
	enumParticipantRole = map[string]string{
		"createur": "creator", "membre": "member",
	}
	enumStepStatus = map[string]string{
		"a_discuter": "to_discuss", "en_cours": "in_progress", "termine": "done",
	}
	enumPinKind = map[string]string{
		"epingle": "pin", "attente": "waiting", "fond": "background",
	}
	enumDeckNature = map[string]string{
		"lire": "read", "trancher": "decide",
	}
	enumDeckAudience = map[string]string{
		"humain": "human",
	}
	enumMessageKind = map[string]string{
		"demande": "request", "systeme": "system",
	}
	enumMessageEvent = map[string]string{
		"ouverture": "opened", "invitation": "invited", "jointure": "joined",
		"retrait": "removed", "fermeture": "closed", "fermeture_froid": "closed_cold",
		"reouverture": "reopened", "renommage": "renamed", "but": "goal",
		"etape_ajout": "step_added", "etape_statut": "step_status", "etape_retrait": "step_removed",
		"mandat": "mandate", "document": "document",
		"lancement": "launch", "lancement_fait": "launch_done", "lancement_echec": "launch_failed",
		"fin_demandee": "end_requested", "fin_faite": "end_done", "fin_echec": "end_failed", "fin_prevenue": "end_warned",
		"effort": "effort", "demande_retiree": "request_withdrawn", "question_close": "question_closed",
		"reveil": "wake", "depart": "left",
		"bloc_statut": "block_status", "bloc_remarque": "block_remark",
		"document_remarque": "document_remark", "attente_tour": "waiting_turn",
	}
	enumDecisionKind = map[string]string{
		"mandat": "mandate", "renommage": "rename", "fermeture": "close", "reouverture": "reopen",
	}
	enumRequesterKind = map[string]string{
		"humain": "human", "operateur": "operator",
	}
	enumPendingInvState = map[string]string{
		"en_attente": "pending", "acceptee": "accepted", "expiree": "expired", "annulee": "cancelled",
	}
	enumBreadcrumbKind = map[string]string{
		"signe": "life_sign", "signe_vie": "life_sign", "relance": "restart",
	}
	enumBlockType = map[string]string{
		"texte": "text", "piece": "attachment",
	}
	enumBlockStatus = map[string]string{
		"a_voir": "to_review", "retenu": "kept", "ecarte": "discarded", "a_refaire": "to_redo",
	}
	enumProposalOp = map[string]string{
		"modification": "edit", "modifier": "edit", "archivage": "archive", "archiver": "archive",
	}
	enumProposalState = map[string]string{
		"ouverte": "open", "acceptee": "accepted", "refusee": "rejected", "retiree": "withdrawn",
	}
	enumBlockVersionOp = map[string]string{
		"ajout": "add", "modification": "edit", "deplacement": "move",
		"archivage": "archive", "statut": "status", "restauration": "restore",
	}
	enumFiledComment = map[string]string{
		"lu": "read", "sans_ouvrir": "unopened", "tranche": "decided",
	}
	enumSecretErasedReason = map[string]string{
		"livre": "delivered", "delai": "timeout",
		"sessions_closes": "sessions_closed", "message_supprime": "message_deleted",
	}
	enumActionState = map[string]string{
		"demandee": "requested", "refusee": "rejected", "en_cours": "in_progress",
		"faite": "done", "echouee": "failed", "annulee": "cancelled",
	}
	enumHandoffState = map[string]string{
		"passation": "handoff_note", "lancement": "launch", "hiberne": "hibernated", "hibernated": "hibernated",
		"fait": "done", "abandonne": "abandoned",
	}
	enumHandoffEndMode = map[string]string{
		"terminee": "terminated", "fermee": "closed", "marquee": "marked",
	}
	enumHandoffTrigger = map[string]string{
		"manuel": "manual", "hibernate": "hibernate",
	}
	enumWakeupState = map[string]string{
		"actif": "active", "fini": "done", "retire": "withdrawn", "arrete": "stopped",
	}
)

func col(pgName string, kind colKind, sqNames ...string) colSpec {
	if len(sqNames) == 0 {
		sqNames = []string{pgName}
	}
	return colSpec{pgName: pgName, sqNames: sqNames, kind: kind}
}

func enumCol(pgName string, mapping map[string]string, fallback string, sqNames ...string) colSpec {
	if len(sqNames) == 0 {
		sqNames = []string{pgName}
	}
	return colSpec{pgName: pgName, sqNames: sqNames, kind: kindEnum, enumMap: mapping, defaultVal: fallback}
}

func constCol(pgName string, val any) colSpec {
	return colSpec{pgName: pgName, kind: kindConst, defaultVal: val}
}

const sessionMetricsWhereClause = `
	context_used IS NOT NULL OR context_max IS NOT NULL OR
	tokens_input IS NOT NULL OR tokens_output IS NOT NULL OR
	tokens_cache_read IS NOT NULL OR tokens_cache_write IS NOT NULL OR
	tokens_request_count IS NOT NULL OR tokens_at IS NOT NULL OR
	nature IS NOT NULL OR metric_state IS NOT NULL OR
	metric_reason IS NOT NULL OR measured_at IS NOT NULL OR
	measured_for IS NOT NULL`

// allTableSpecs returns all 75 PostgreSQL durable tables in topological FK order.
func allTableSpecs() []tableSpec {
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

		// =====================================================================
		// AGGREGATE 5 (PART B): ATTACHMENTS, BLOCKS, PROPOSALS, VERSIONS, SECRETS
		// =====================================================================
		{
			pgTable:       "attachments",
			sqTables:      []string{"attachments", "pieces"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("thread_id", kindInt64),
				col("message_id", kindInt64),
				col("name", kindTextNonNull, "name", "nom"),
				col("content_type", kindTextNonNull, "type", "content_type"),
				col("size_bytes", kindInt64, "size", "size_bytes", "taille"),
				col("sha256", kindTextNonNull),
				constCol("object_key", ""), // populated in postRow
				col("created_by", kindInt64),
				col("created_session", kindInt64),
				col("created_at", kindTimestamp),
				col("archived_at", kindTimestamp),
				col("archived_by", kindText),
			},
			postRow: func(mctx *migrateCtx, raw map[string]any, row []any) error {
				attID, _, err := asInt64(raw["id"])
				if err != nil {
					return err
				}
				threadID, _, err := asInt64(raw["thread_id"])
				if err != nil {
					return err
				}
				name := asNonNullString(row[3], "attachment")
				contentType := domain.NormalizeAttachmentContentType(asNonNullString(row[4], "application/octet-stream"))
				row[4] = contentType
				objKey := formatAttachmentObjectKey(threadID, attID, name)
				row[7] = objKey
				mctx.attachments = append(mctx.attachments, attachmentMeta{
					id:          attID,
					objectKey:   objKey,
					contentType: contentType,
				})
				return nil
			},
		},
		{
			pgTable:       "blocks",
			sqTables:      []string{"blocks", "blocs"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("deck_id", kindInt64, "document_id", "deck_id", "travail_id"),
				col("thread_id", kindInt64),
				col("position", kindInt32),
				enumCol("type", enumBlockType, "text"),
				col("content", kindText, "content", "contenu"),
				col("attachment_id", kindInt64, "piece_id", "attachment_id"),
				col("caption", kindText, "caption", "legende"),
				enumCol("status", enumBlockStatus, "", "status", "statut"),
				col("version", kindInt32),
				col("created_by", kindInt64),
				col("created_session", kindInt64),
				col("created_at", kindTimestamp),
				col("owner_agent", kindInt64),
				col("updated_by", kindInt64),
				col("updated_session", kindInt64),
				col("updated_at", kindTimestamp),
				col("archived_at", kindTimestamp),
				col("archived_by", kindInt64),
				col("secret_like", kindJSONB),
			},
		},
		{
			pgTable:       "block_proposals",
			sqTables:      []string{"block_proposals", "blocs_propositions"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("block_id", kindInt64, "block_id", "bloc_id"),
				col("deck_id", kindInt64, "document_id", "deck_id", "travail_id"),
				col("thread_id", kindInt64),
				enumCol("operation", enumProposalOp, "edit", "operation", "geste"),
				col("content", kindText, "content", "contenu"),
				col("caption", kindText, "caption", "legende"),
				col("reason", kindText, "reason", "motif"),
				col("version_base", kindInt32),
				enumCol("state", enumProposalState, "open", "state", "etat"),
				col("by_agent", kindInt64, "by_agent", "par_agent"),
				col("by_session", kindInt64, "by_session", "par_session"),
				col("at", kindTimestamp, "at", "le"),
				col("decided_by", kindInt64, "decided_by", "decide_par"),
				col("decided_session", kindInt64, "decided_session", "decide_session"),
				col("decided_at", kindTimestamp, "decided_at", "decide_le"),
				col("decision_reason", kindText, "decision_reason", "raison"),
				col("result_version", kindInt32, "result_version", "version_resultat"),
				col("secret_like", kindJSONB),
			},
		},
		{
			pgTable:       "block_versions",
			sqTables:      []string{"block_versions", "blocs_versions"},
			hasIdentityID: true,
			sqIDExpr:      "rowid",
			customQuery: func(sqTable string, _ map[string]bool) string {
				return fmt.Sprintf(`SELECT rowid AS id, * FROM "%s" ORDER BY rowid ASC`, sqTable)
			},
			maxIDQuery: func(sqTable string) string {
				return fmt.Sprintf(`SELECT COALESCE(MAX(rowid), 0) FROM "%s"`, sqTable)
			},
			columns: []colSpec{
				col("id", kindInt64),
				col("block_id", kindInt64, "block_id", "bloc_id"),
				col("version", kindInt32),
				enumCol("operation", enumBlockVersionOp, "add", "operation", "geste"),
				col("content", kindText, "content", "contenu"),
				col("attachment_id", kindInt64, "piece_id", "attachment_id"),
				col("caption", kindText, "caption", "legende"),
				col("position", kindInt32),
				col("archived", kindBool, "archived", "archive"),
				enumCol("status", enumBlockStatus, "", "status", "statut"),
				col("proposal_id", kindInt64, "proposal_id", "proposition_id"),
				col("by_agent", kindInt64, "by_agent", "par_agent"),
				col("by_session", kindInt64, "by_session", "par_session"),
				col("at", kindTimestamp, "at", "le"),
			},
		},
		{
			pgTable:       "block_remarks",
			sqTables:      []string{"block_remarks", "blocs_remarques"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("block_id", kindInt64, "block_id", "bloc_id"),
				col("deck_id", kindInt64, "document_id", "deck_id", "travail_id"),
				col("thread_id", kindInt64),
				col("body", kindTextNonNull, "body", "texte"),
				col("by_agent", kindInt64, "by_agent", "par_agent"),
				col("by_session", kindInt64, "by_session", "par_session"),
				col("at", kindTimestamp, "at", "le"),
				col("secret_like", kindJSONB),
				col("anchor", kindJSONB, "anchor", "ancre"),
				col("anchor_version", kindInt32, "anchor_version", "ancre_version"),
				col("resolved_at", kindTimestamp, "resolved_on", "resolved_at", "resolue_le"),
				col("resolved_by", kindText, "resolved_by", "resolue_par"),
			},
		},
		{
			pgTable:  "deck_reads",
			sqTables: []string{"deck_reads", "lectures_travail"},
			columns: []colSpec{
				col("user_id", kindInt64),
				col("deck_id", kindInt64, "document_id", "deck_id", "travail_id"),
				col("seen_at", kindTimestamp, "seen_on", "seen_at", "vu_le"),
				col("max_block_id", kindInt64, "max_block_id", "bloc_id_max"),
				col("max_remark_id", kindInt64, "max_remark_id", "remarque_id_max"),
				col("max_version_id", kindInt64, "max_version_rowid", "max_version_id", "version_rowid_max"),
				col("opened_at", kindTimestamp, "opened_at", "ouvert_le"),
				col("filed_at", kindTimestamp, "filed_at", "range_le"),
				enumCol("filed_comment", enumFiledComment, "", "filed_comment", "range_comment"),
				col("dismissed_at", kindTimestamp, "dismissed_at", "sorti_le"),
				col("signalled_at", kindTimestamp, "signalled_at", "signe_le"),
			},
		},
		{
			pgTable:       "secrets",
			sqTables:      []string{"secrets"},
			hasIdentityID: true,
			columns: []colSpec{
				col("id", kindInt64),
				col("message_id", kindInt64),
				col("thread_id", kindInt64),
				col("note", kindText),
				col("entrusted_by", kindInt64, "entrusted_by", "confie_par"),
				col("entrusted_at", kindTimestamp, "entrusted_at", "confie_le"),
				col("expires_at", kindTimestamp, "expires_on", "expires_at", "expire_le"),
				col("recipient_count", kindInt32, "recipients", "recipient_count", "destinataires"),
				col("received_count", kindInt32, "received", "received_count", "recus"),
				col("erased_at", kindTimestamp, "erased_at", "efface_le"),
				enumCol("erased_reason", enumSecretErasedReason, "", "reason", "erased_reason", "raison"),
			},
		},
		{
			pgTable:  "secret_plaintexts",
			sqTables: []string{"secret_plaintexts", "secret_clairs"},
			customQuery: func(sqTable string, _ map[string]bool) string {
				return fmt.Sprintf(`
					SELECT sp.*, s.thread_id AS _secret_thread_id
					FROM "%s" sp
					JOIN secrets s ON s.id = sp.secret_id`, sqTable)
			},
			columns: []colSpec{
				col("secret_id", kindInt64),
				constCol("ciphertext", nil), // sealed in postRow
				constCol("nonce", nil),      // sealed in postRow
				constCol("key_id", ""),      // sealed in postRow
			},
			postRow: func(mctx *migrateCtx, raw map[string]any, row []any) error {
				threadID, _, err := asInt64(raw["_secret_thread_id"])
				if err != nil {
					return err
				}
				plain := asNonNullString(raw["plaintext"], "")
				if plain == "" {
					plain = asNonNullString(raw["clair"], "")
				}
				aad := []byte(fmt.Sprintf("agora:secret:thread:%d", threadID))
				env, err := domain.SealSecret(mctx.secretKeys, aad, []byte(plain))
				if err != nil {
					return fmt.Errorf("seal secret plaintext: %w", err)
				}
				row[1] = env.Ciphertext
				row[2] = env.Nonce
				row[3] = env.KeyID
				return nil
			},
		},
		{
			pgTable:  "secret_recipients",
			sqTables: []string{"secret_recipients", "secret_destinataires"},
			columns: []colSpec{
				col("secret_id", kindInt64),
				col("session_id", kindInt64),
				col("received_at", kindTimestamp, "received_on", "received_at", "recu_le"),
			},
		},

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
