"""The reversible migrations of the database, after the historical chain of
`db/schema.py`.

A lot appends its `Migration` to `MIGRATIONS`, numbered after the last one, and
sets `LATEST` to its arrival version.

`db/schema.ensure` calls `upgrade` at startup. Going back is explicit, with the
code that knows the migration, before older code is put in service:

    python -m sentinel_agora.v2.compat.migrations status DATABASE
    python -m sentinel_agora.v2.compat.migrations down DATABASE VERSION
"""

from __future__ import annotations

import sqlite3
import sys
from contextlib import closing
from pathlib import Path
from typing import Optional

from . import names, values
from .migration import (AddCheckValue, AddColumn, AddColumnToUnique, ConvertValues, CreateTable,
                        Migration, MigrationError, RenameColumn, RenameTable)
from ..db import repositories as rdb
from ..db.capabilities import schema as cap_schema

# Enrollment states, the way a token was issued and the account an enrollment
# request names. The queries of `db/machines.py` and `db/installation.py` match.
ENROLLMENT = Migration(100, 101, (
    ConvertValues("enrollments", "state", values.forward("enrollments.state")),
    ConvertValues("machine_tokens", "issued_via",
                  values.forward("machine_tokens.issued_via")),
    RenameColumn("enrollments", "compte", "account"),
))

# The tables only documents, attachments, decks and secrets write, and the
# columns of the secret and attachment tables. The queries of the `db` modules
# match; their historical definitions in `db/schema.py` keep the old names.
DECKS = Migration(101, 102, (
    RenameColumn("secrets", "confie_par", "entrusted_by"),
    RenameColumn("secrets", "confie_le", "entrusted_at"),
    RenameColumn("secrets", "expire_le", "expires_on"),
    RenameColumn("secrets", "destinataires", "recipients"),
    RenameColumn("secrets", "recus", "received"),
    RenameColumn("secrets", "efface_le", "erased_at"),
    RenameColumn("secrets", "raison", "reason"),
    RenameColumn("secret_clairs", "clair", "plaintext"),
    RenameColumn("secret_destinataires", "recu_le", "received_on"),
    RenameColumn("pieces", "nom", "name"),
    RenameColumn("pieces", "taille", "size"),
    RenameColumn("pieces", "archive_le", "archived_at"),
    RenameColumn("pieces", "archive_par", "archived_by"),
    *(RenameTable(old, names.table_name(old)) for old in (
        "secret_clairs", "secret_destinataires", "pieces", "documents_travail", "blocs",
        "blocs_versions", "blocs_remarques", "blocs_propositions", "lectures_travail")),
))

# The columns of threads, messages and join requests. Their queries alias them back
# to the names the services read; enumerated values and the data of system lines are
# left as stored.
THREADS = Migration(102, 103, (
    RenameColumn("threads", "acces", "access"),
    RenameColumn("messages", "recommandee", "recommended"),
    RenameColumn("messages", "reponse_options", "answer_options"),
    RenameColumn("messages", "reponse_texte", "answer_text"),
    RenameColumn("messages", "repondu_a", "answered_at"),
    RenameColumn("messages", "repondu_par", "answered_by"),
    RenameColumn("messages", "retire_raison", "withdrawn_reason"),
    RenameColumn("messages", "retire_a", "withdrawn_at"),
    RenameColumn("messages", "retire_par", "withdrawn_by"),
    RenameColumn("messages", "regard_doc", "viewing_doc"),
    RenameColumn("messages", "pour_agent", "for_agent"),
    RenameColumn("messages", "pour_session", "for_session"),
    RenameColumn("messages", "archive_le", "archived_at"),
    RenameColumn("messages", "archive_par", "archived_by"),
    RenameColumn("messages", "affichage", "display"),
    RenameColumn("entry_requests", "motif", "reason"),
))

# The tables only capabilities, tool accounts, quotas, inventory and activity write,
# and the two declaration columns of `machines`. Their queries alias the columns back
# to the names the services read. The columns of `sessions`, shared with spawns and
# handoffs, and enumerated values are left as stored.
CAPABILITIES = Migration(103, 104, (
    RenameColumn("activite_minutes", "travail_s", "working_seconds"),
    RenameColumn("activite_minutes", "entree", "input"),
    RenameColumn("activite_minutes", "sortie", "output"),
    RenameColumn("activite_minutes", "cache_lu", "cache_read"),
    RenameColumn("activite_minutes", "cache_ecrit", "cache_write"),
    RenameColumn("activite_minutes", "requetes", "requests"),
    RenameColumn("choix_inventaire", "genre", "kind"),
    RenameColumn("choix_inventaire", "cle", "key"),
    RenameColumn("choix_inventaire", "etat", "state"),
    RenameColumn("choix_inventaire", "decide_le", "decided_at"),
    RenameColumn("choix_inventaire", "decide_par", "decided_by"),
    RenameColumn("comptes", "libelle", "label"),
    RenameColumn("comptes", "capacites", "capabilities"),
    RenameColumn("comptes", "cree_le", "created_at"),
    RenameColumn("comptes", "cle", "key"),
    RenameColumn("comptes_alias", "cle", "key"),
    RenameColumn("comptes_alias", "compte_id", "tool_account_id"),
    RenameColumn("comptes_alias", "pose_le", "set_on"),
    RenameColumn("comptes_alias", "pose_par", "set_by_user"),
    RenameColumn("depots_ignores", "cle", "key"),
    RenameColumn("depots_ignores", "ignore_le", "ignored_at"),
    RenameColumn("depots_ignores", "ignore_par", "ignored_by"),
    RenameColumn("installations", "outil", "tool"),
    RenameColumn("installations", "compte_id", "tool_account_id"),
    RenameColumn("installations", "capacites", "capabilities"),
    RenameColumn("installations", "mesure_le", "measured_at"),
    RenameColumn("quotas", "compte_id", "tool_account_id"),
    RenameColumn("quotas", "fenetre", "window"),
    RenameColumn("quotas", "utilisation", "utilization"),
    RenameColumn("quotas", "remise_le", "resets_at"),
    RenameColumn("quotas", "mesure_le", "measured_at"),
    RenameColumn("quotas", "fiabilite", "reliability"),
    RenameColumn("quotas_historique", "compte_id", "tool_account_id"),
    RenameColumn("quotas_historique", "fenetre", "window"),
    RenameColumn("quotas_historique", "utilisation", "utilization"),
    RenameColumn("quotas_historique", "remise_le", "resets_at"),
    RenameColumn("quotas_historique", "mesure_le", "measured_at"),
    RenameColumn("machines", "systeme", "system"),
    RenameColumn("machines", "capacites", "capabilities"),
    *(RenameTable(old, names.table_name(old)) for old in (
        "activite_minutes", "choix_inventaire", "comptes", "comptes_alias",
        "depots_ignores", "quotas_historique")),
))

# The tables and columns only handoffs, wake-ups and automatic handoff write.
# Their queries alias the columns back to the names the services read. `actions`,
# shared with other domains, and the enumerated values are left as stored.
LAUNCH = Migration(104, 105, (
    RenameColumn("relais", "etat", "state"),
    RenameColumn("relais", "demandeur_kind", "requester_kind"),
    RenameColumn("relais", "demandeur_agent", "requester_agent"),
    RenameColumn("relais", "demandeur_session", "requester_session"),
    RenameColumn("relais", "demandeur_handle", "requester_handle"),
    RenameColumn("relais", "demandeur_nom", "requester_name"),
    RenameColumn("relais", "proprietaire", "owner"),
    RenameColumn("relais", "parametres", "parameters"),
    RenameColumn("relais", "passation", "handoff_note"),
    RenameColumn("relais", "releve_session", "successor_session"),
    RenameColumn("relais", "fin_mode", "end_mode"),
    RenameColumn("relais", "fin_action", "end_action"),
    RenameColumn("relais", "raison", "reason"),
    RenameColumn("relais", "demande_le", "requested_at"),
    RenameColumn("relais", "echeance", "due_at"),
    RenameColumn("relais", "depose_le", "deposited_at"),
    RenameColumn("relais", "fait_le", "done_at"),
    RenameColumn("relais", "abandonne_le", "abandoned_at"),
    RenameColumn("relais", "vu_le", "seen_on"),
    RenameColumn("relais", "declencheur", "trigger"),
    RenameColumn("relais", "contexte_declenche", "trigger_context"),
    RenameColumn("relais", "seuil_declenche", "trigger_threshold"),
    RenameColumn("relais", "fin_attente_le", "wait_ends_at"),
    RenameColumn("reveils", "numero", "number"),
    RenameColumn("reveils", "texte", "body"),
    RenameColumn("reveils", "premier_a", "first_at_time"),
    RenameColumn("reveils", "intervalle_s", "interval_seconds"),
    RenameColumn("reveils", "jours", "days"),
    RenameColumn("reveils", "fin_a", "ends_at"),
    RenameColumn("reveils", "prochain_a", "next_at"),
    RenameColumn("reveils", "fois", "times"),
    RenameColumn("reveils", "dernier_a", "last_at_time"),
    RenameColumn("reveils", "dernier_message", "last_message"),
    RenameColumn("reveils", "dernier_livre_a", "last_delivered_at"),
    RenameColumn("reveils", "pose_par_agent", "set_by_agent"),
    RenameColumn("reveils", "pose_par_session", "set_by_session"),
    RenameColumn("reveils", "pose_le", "set_on"),
    RenameColumn("reveils", "etat", "state"),
    RenameColumn("reveils", "fin_raison", "end_reason"),
    RenameColumn("reveils", "fini_le", "finished_at"),
    RenameColumn("users", "releve_auto", "auto_successor"),
    RenameColumn("users", "releve_auto_seuil", "auto_successor_threshold"),
    RenameColumn("sessions", "releve_auto_exclue", "auto_successor_excluded"),
    RenameColumn("sessions", "releve_auto_refus_le", "auto_successor_refused_at"),
    *(RenameTable(old, names.table_name(old)) for old in ("relais", "reveils")),
))

# The columns left in the old spelling: actions, sessions, decks and their blocks,
# documents, gateways, sign-in tables and a few single columns, and the two tables
# still named in it. Queries alias the columns back to the names the services read;
# enumerated values and JSON keys are left as stored. `decks` already had unused
# `archived_at` and `archived_by` columns, moved aside before the used ones take
# their names.
REMAINING = Migration(105, 106, (
    RenameColumn("accueils_servis", "outil", "tool"),
    RenameColumn("accueils_servis", "texte", "body"),
    RenameColumn("accueils_servis", "caracteres", "characters"),
    RenameColumn("accueils_servis", "octets", "bytes"),
    RenameColumn("accueils_servis", "plafond_caracteres", "max_characters"),
    RenameColumn("accueils_servis", "plafond_octets", "max_bytes"),
    RenameColumn("accueils_servis", "courte", "short"),
    RenameColumn("accueils_servis", "servi_le", "served_at"),
    RenameColumn("actions", "cible_session", "target_session"),
    RenameColumn("actions", "cible_installation", "target_installation"),
    RenameColumn("actions", "cible_compte", "target_tool_account"),
    RenameColumn("actions", "demandeur_kind", "requester_kind"),
    RenameColumn("actions", "demandeur_agent", "requester_agent"),
    RenameColumn("actions", "demandeur_session", "requester_session"),
    RenameColumn("actions", "demandeur_handle", "requester_handle"),
    RenameColumn("actions", "fil_origine", "origin_thread"),
    RenameColumn("actions", "profondeur", "depth"),
    RenameColumn("actions", "etat", "state"),
    RenameColumn("actions", "parametres", "parameters"),
    RenameColumn("actions", "resultat", "result"),
    RenameColumn("actions", "demande_le", "requested_at"),
    RenameColumn("actions", "fini_le", "finished_at"),
    RenameColumn("agents", "affichage", "display"),
    RenameColumn("block_proposals", "bloc_id", "block_id"),
    RenameColumn("block_proposals", "geste", "operation"),
    RenameColumn("block_proposals", "contenu", "content"),
    RenameColumn("block_proposals", "legende", "caption"),
    RenameColumn("block_proposals", "motif", "reason"),
    RenameColumn("block_proposals", "etat", "state"),
    RenameColumn("block_proposals", "par_agent", "by_agent"),
    RenameColumn("block_proposals", "par_session", "by_session"),
    RenameColumn("block_proposals", "le", "at"),
    RenameColumn("block_proposals", "decide_par", "decided_by"),
    RenameColumn("block_proposals", "decide_session", "decided_session"),
    RenameColumn("block_proposals", "decide_le", "decided_at"),
    RenameColumn("block_proposals", "raison", "decision_reason"),
    RenameColumn("block_proposals", "version_resultat", "result_version"),
    RenameColumn("block_remarks", "bloc_id", "block_id"),
    RenameColumn("block_remarks", "texte", "body"),
    RenameColumn("block_remarks", "par_agent", "by_agent"),
    RenameColumn("block_remarks", "par_session", "by_session"),
    RenameColumn("block_remarks", "le", "at"),
    RenameColumn("block_remarks", "ancre", "anchor"),
    RenameColumn("block_remarks", "ancre_version", "anchor_version"),
    RenameColumn("block_remarks", "resolue_le", "resolved_on"),
    RenameColumn("block_remarks", "resolue_par", "resolved_by"),
    RenameColumn("block_versions", "bloc_id", "block_id"),
    RenameColumn("block_versions", "geste", "operation"),
    RenameColumn("block_versions", "contenu", "content"),
    RenameColumn("block_versions", "legende", "caption"),
    RenameColumn("block_versions", "archive", "archived"),
    RenameColumn("block_versions", "statut", "status"),
    RenameColumn("block_versions", "proposition_id", "proposal_id"),
    RenameColumn("block_versions", "par_agent", "by_agent"),
    RenameColumn("block_versions", "par_session", "by_session"),
    RenameColumn("block_versions", "le", "at"),
    RenameColumn("blocks", "contenu", "content"),
    RenameColumn("blocks", "legende", "caption"),
    RenameColumn("blocks", "statut", "status"),
    RenameColumn("deck_reads", "vu_le", "seen_on"),
    RenameColumn("deck_reads", "bloc_id_max", "max_block_id"),
    RenameColumn("deck_reads", "remarque_id_max", "max_remark_id"),
    RenameColumn("deck_reads", "version_rowid_max", "max_version_rowid"),
    RenameColumn("deck_reads", "ouvert_le", "opened_at"),
    RenameColumn("deck_reads", "range_le", "filed_at"),
    RenameColumn("deck_reads", "range_comment", "filed_comment"),
    RenameColumn("deck_reads", "sorti_le", "dismissed_at"),
    RenameColumn("deck_reads", "signe_le", "signalled_at"),
    RenameColumn("decks", "archived_at", "unused_archived_at"),
    RenameColumn("decks", "archived_by", "unused_archived_by"),
    RenameColumn("decks", "archive_le", "archived_at"),
    RenameColumn("decks", "archive_par", "archived_by"),
    RenameColumn("decks", "choix", "choice"),
    RenameColumn("decks", "destinataire", "audience"),
    RenameColumn("decks", "epingle_le", "pinned_at"),
    RenameColumn("decks", "epingle_par", "pinned_by"),
    RenameColumn("documents", "archive_le", "archived_at"),
    RenameColumn("documents", "archive_par", "archived_by"),
    RenameColumn("documents", "travail_id", "deck_id"),
    RenameColumn("passerelles", "nom", "name"),
    RenameColumn("passerelles", "sel", "salt"),
    RenameColumn("passerelles", "jeton_hash", "token_hash"),
    RenameColumn("passerelles", "cree_par", "created_by"),
    RenameColumn("passerelles", "cree_par_user", "created_by_user"),
    RenameColumn("passerelles", "cree_le", "created_at"),
    RenameColumn("passerelles", "expire_le", "expires_on"),
    RenameColumn("passerelles", "active_le", "activated_at"),
    RenameColumn("passerelles", "vu_le", "seen_on"),
    RenameColumn("passerelles", "revoque_le", "revoked_on"),
    RenameColumn("passerelles", "revoque_par", "revoked_by_user"),
    RenameColumn("passerelles", "historique", "history"),
    RenameColumn("passerelles", "depuis_msg", "since_message"),
    RenameColumn("passerelles", "appel_prec", "previous_call"),
    RenameColumn("passerelles", "lu_jusqu", "read_up_to"),
    RenameColumn("presets", "lieu", "place"),
    RenameColumn("repo_colors", "couleur", "color"),
    RenameColumn("sessions", "compte_id", "tool_account_id"),
    RenameColumn("sessions", "capacites", "capabilities"),
    RenameColumn("sessions", "modele", "model"),
    RenameColumn("sessions", "contexte_utilise", "context_used"),
    RenameColumn("sessions", "contexte_max", "context_max"),
    RenameColumn("sessions", "en_tour", "in_turn"),
    RenameColumn("sessions", "mesure_le", "measured_at"),
    RenameColumn("sessions", "livreur", "deliverer"),
    RenameColumn("sessions", "livreur_le", "deliverer_at"),
    RenameColumn("sessions", "mesure_du", "measured_for"),
    RenameColumn("sessions", "raisonnement", "reasoning"),
    RenameColumn("sessions", "activite_etat", "activity_state"),
    RenameColumn("sessions", "activite_detail", "activity_detail"),
    RenameColumn("sessions", "activite_depuis", "activity_since"),
    RenameColumn("sessions", "activite_le", "activity_at"),
    RenameColumn("sessions", "tokens_entree", "tokens_input"),
    RenameColumn("sessions", "tokens_sortie", "tokens_output"),
    RenameColumn("sessions", "tokens_cache_lu", "tokens_cache_read"),
    RenameColumn("sessions", "tokens_cache_ecrit", "tokens_cache_write"),
    RenameColumn("sessions", "tokens_requetes", "tokens_request_count"),
    RenameColumn("sessions", "tokens_le", "tokens_at"),
    RenameColumn("sessions", "mesure_etat", "metric_state"),
    RenameColumn("sessions", "mesure_raison", "metric_reason"),
    RenameColumn("sessions", "livraison_bloquee", "delivery_blocked"),
    RenameColumn("sessions", "livraison_bloquee_a", "delivery_blocked_at"),
    RenameColumn("thread_steps", "texte", "body"),
    RenameColumn("thread_steps", "statut", "status"),
    RenameColumn("thread_steps", "posee_a", "added_at"),
    RenameColumn("thread_steps", "posee_par", "added_by"),
    RenameColumn("thread_steps", "statut_a", "status_at"),
    RenameColumn("thread_steps", "maj_a", "updated_at"),
    RenameColumn("ui_factor_alerts", "origine", "origin"),
    RenameColumn("ui_factor_alerts", "navigateur", "browser"),
    RenameColumn("ui_factor_alerts", "vu_at", "seen_at"),
    RenameColumn("ui_login_limits", "cle", "key"),
    RenameColumn("ui_login_limits", "echecs", "failures"),
    RenameColumn("ui_login_limits", "verrous", "locks"),
    RenameColumn("ui_login_limits", "jusqu_a", "until"),
    RenameColumn("ui_logins", "origine", "origin"),
    RenameColumn("ui_logins", "navigateur", "browser"),
    RenameColumn("ui_logins", "ip_nouvelle", "new_ip"),
    RenameColumn("ui_logins", "vu_at", "seen_at"),
    RenameColumn("ui_logins", "methode", "method"),
    RenameColumn("ui_sessions", "code_court", "short_code"),
    RenameColumn("users", "affichage", "display"),
    RenameColumn("write_refusals", "geste", "operation"),
    *(RenameTable(old, names.table_name(old)) for old in ("accueils_servis", "passerelles")),
))

# Scoped quota limits: a subscription can carry account-wide limits (`scope = ''`)
# alongside model-family limits (`scope = 'fable'`, `'gemini'`, `'claude-gpt'`, ...).
QUOTA_SCOPE = Migration(106, 107, (
    AddColumnToUnique(
        "quotas", "scope",
        "TEXT NOT NULL DEFAULT '' CHECK (length(scope) <= 40)",
        ("tool_account_id", "window"),
        ("tool_account_id", "scope", "window"),
    ),
    AddColumn(
        "quota_history", "scope",
        "TEXT NOT NULL DEFAULT '' CHECK (length(scope) <= 40)",
    ),
))

# Per-repository Zero Data Retention (ZDR) choice in `inventory_choices`:
# default (no row) and `confirme` require ZDR; `exclu` allows non-ZDR providers.
REPOSITORY_ZDR = Migration(107, 108, (
    AddCheckValue("inventory_choices", "kind", "repository_zdr"),
))

# Repository directory: forge aliases, repositories, key aliases, immutable
# versioned sheets (showable + internal parts), and declared machine presences.
REPOSITORY_DIRECTORY = Migration(108, 109, (
    CreateTable("forge_aliases", rdb.FORGE_ALIASES_SQL, rdb.FORGE_ALIASES_INDEXES),
    CreateTable("repositories", rdb.REPOSITORIES_SQL, rdb.REPOSITORIES_INDEXES),
    CreateTable("repository_key_aliases", rdb.REPOSITORY_KEY_ALIASES_SQL, rdb.REPOSITORY_KEY_ALIASES_INDEXES),
    CreateTable("repository_sheet_versions", rdb.REPOSITORY_SHEET_VERSIONS_SQL, rdb.REPOSITORY_SHEET_VERSIONS_INDEXES),
    CreateTable("repository_presences", rdb.REPOSITORY_PRESENCES_SQL, rdb.REPOSITORY_PRESENCES_INDEXES),
))

# Repository session lifecycle & machine merging: primary remote and main git
# root on sessions, resolved repository link, at-most-once end-of-session
# prompt timestamp, and merged-into lineage on retired duplicate machines.
DIRECTORY_SESSION_LIFECYCLE = Migration(109, 110, (
    AddColumn("sessions", "repo_remote", "TEXT CHECK (repo_remote IS NULL OR length(repo_remote) <= 512)"),
    AddColumn("sessions", "repo_root", "TEXT CHECK (repo_root IS NULL OR length(repo_root) <= 1024)"),
    AddColumn("sessions", "repository_id", "INTEGER"),
    AddColumn("sessions", "end_prompt_at", "TEXT"),
    AddColumn("machines", "merged_into_machine_id", "INTEGER"),
))

# Per-account owner choices (such as manual-only exclusion from automatic arbitration),
# traced by timestamp and actor in the same style as `inventory_choices`.
TOOL_ACCOUNT_CHOICES = Migration(110, 111, (
    CreateTable("tool_account_choices", cap_schema.TOOL_ACCOUNT_CHOICES_SQL),
))

# Owner switch for the automatic hand-off to another tool when quota runs out,
# off unless the owner turns it on; independent from the context auto hand-off.
QUOTA_SWITCH_SETTING = Migration(111, 112, (
    AddColumn("users", "auto_switch_on_quota",
              "INTEGER NOT NULL DEFAULT 0 CHECK (auto_switch_on_quota IN (0, 1))"),
))

# Repository sheet disputes, human review alerts, and reversible repository merges.
REPOSITORY_DISPUTES_AND_MERGES = Migration(112, 113, (
    AddColumn("repositories", "mark_at", "TEXT"),
    AddColumn("repositories", "mark_by", "TEXT CHECK (mark_by IS NULL OR length(mark_by) <= 120)"),
    AddColumn("repositories", "merged_into_id", "INTEGER"),
    AddColumn("repositories", "merged_at", "TEXT"),
    AddColumn("repositories", "merged_by", "TEXT CHECK (merged_by IS NULL OR length(merged_by) <= 120)"),
    CreateTable("repository_alerts", rdb.REPOSITORY_ALERTS_SQL, rdb.REPOSITORY_ALERTS_INDEXES),
    CreateTable("repository_merges", rdb.REPOSITORY_MERGES_SQL, rdb.REPOSITORY_MERGES_INDEXES),
))

# Measured machine presence on repository_presences and collector-pushed machine drifts.
REPOSITORY_MEASURED_AND_DRIFTS = Migration(113, 114, (
    AddColumn(
        "repository_presences",
        "measured_json",
        "TEXT NOT NULL DEFAULT '{}' CHECK (length(measured_json) <= 16000)",
    ),
    AddColumn("repository_presences", "measured_at", "TEXT"),
    AddColumn(
        "repository_presences",
        "measured_by",
        "TEXT CHECK (measured_by IS NULL OR length(measured_by) <= 120)",
    ),
    CreateTable("repository_drifts", rdb.REPOSITORY_DRIFTS_SQL, rdb.REPOSITORY_DRIFTS_INDEXES),
))

# Per-thread sheet visibility controls and externally published services catalog.
REPOSITORY_SHARING_AND_SERVICES = Migration(114, 115, (
    CreateTable(
        "thread_sheet_visibility",
        rdb.THREAD_SHEET_VISIBILITY_SQL,
        rdb.THREAD_SHEET_VISIBILITY_INDEXES,
    ),
    CreateTable(
        "published_services",
        rdb.PUBLISHED_SERVICES_SQL,
        rdb.PUBLISHED_SERVICES_INDEXES,
    ),
))

# Repository mandates granted and revoked by the human owner in the interface.
REPOSITORY_MANDATES = Migration(115, 116, (
    CreateTable(
        "repository_mandates",
        rdb.REPOSITORY_MANDATES_SQL,
        rdb.REPOSITORY_MANDATES_INDEXES,
    ),
))

MIGRATIONS: tuple[Migration, ...] = (
    ENROLLMENT, DECKS, THREADS, CAPABILITIES, LAUNCH, REMAINING, QUOTA_SCOPE,
    REPOSITORY_ZDR, REPOSITORY_DIRECTORY, DIRECTORY_SESSION_LIFECYCLE,
    TOOL_ACCOUNT_CHOICES, QUOTA_SWITCH_SETTING, REPOSITORY_DISPUTES_AND_MERGES,
    REPOSITORY_MEASURED_AND_DRIFTS, REPOSITORY_SHARING_AND_SERVICES,
    REPOSITORY_MANDATES)

# The schema version this code expects, as a literal: the deployment tool reads
# it from a commit without running it.
LATEST = 116


def target(base: int, chain: Optional[tuple[Migration, ...]] = None) -> int:
    """The version once every migration after `base` is applied."""
    chain = MIGRATIONS if chain is None else chain
    version = base
    for step in chain:
        if step.from_version != version:
            raise MigrationError(
                f"migration {step.from_version} -> {step.to_version} does not follow {version}")
        version = step.to_version
    return version


def upward(current: int, chain: Optional[tuple[Migration, ...]] = None) -> list[Migration]:
    chain = MIGRATIONS if chain is None else chain
    return [m for m in chain if m.from_version >= current]


def downward(current: int, wanted: int,
             chain: Optional[tuple[Migration, ...]] = None) -> list[Migration]:
    """The migrations to undo, latest first, to go from `current` to `wanted`."""
    chain = MIGRATIONS if chain is None else chain
    undo = [m for m in reversed(chain) if wanted < m.to_version <= current]
    reached = undo[-1].from_version if undo else current
    if reached != wanted or (undo and undo[0].to_version != current):
        raise MigrationError(f"no reversible path from version {current} to {wanted}")
    return undo


def current_table_names(tables) -> list[str]:
    """The names tables of the historical chain bear once every migration ran."""
    out = []
    for table in tables:
        for step in (s for m in MIGRATIONS for s in m.steps if isinstance(s, RenameTable)):
            if step.old == table:
                table = step.new
        out.append(table)
    return out


async def upgrade(connection, current: int) -> None:
    """Applies what is missing on an open `aiosqlite` connection."""
    for step in upward(current):
        # aiosqlite runs a function on the thread that owns its sqlite3
        # connection; migrations are written for that connection, and this works
        # for an in-memory database too.
        await connection._execute(step.up, connection._conn)


def version_of(database: Path) -> int:
    uri = Path(database).resolve().as_uri() + "?mode=ro"
    with closing(sqlite3.connect(uri, uri=True)) as con:
        return con.execute("PRAGMA user_version").fetchone()[0]


def downgrade(database: Path, wanted: int) -> list[int]:
    """Undoes down to `wanted`, after a backup next to the database. Returns the
    versions reached. The service must be stopped."""
    current = version_of(database)
    undo = downward(current, wanted)
    if not undo:
        return []
    backup = Path(f"{database}.v{current}.backup")
    if backup.exists():
        raise MigrationError(f"a backup is already there: {backup}")
    reached = []
    with closing(sqlite3.connect(database)) as con:
        with closing(sqlite3.connect(backup)) as copy:
            backup.chmod(0o600)
            con.backup(copy)
        for step in undo:
            step.down(con)
            reached.append(step.from_version)
    return reached


def main(argv: list[str]) -> int:
    if len(argv) == 2 and argv[0] == "status":
        print(version_of(Path(argv[1])))
        return 0
    if len(argv) == 3 and argv[0] == "down":
        try:
            reached = downgrade(Path(argv[1]), int(argv[2]))
        except MigrationError as error:
            print(f"refused: {error}", file=sys.stderr)
            return 1
        print(f"database at version {reached[-1]}" if reached else "nothing to undo")
        return 0
    print("usage: ... status DATABASE | down DATABASE VERSION", file=sys.stderr)
    return 2


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
