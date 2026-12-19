package main

import "slices"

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
	return slices.Concat(
		identitySpecs(),
		fleetSpecs(),
		sessionsSpecs(),
		threadsSpecs(),
		contentSpecs(),
		actionsSpecs(),
		repositoriesSpecs(),
	)
}
