package main

import (
	"fmt"
	"slices"

	"agora/server/internal/domain"
)

// attachmentsTables lists the tables attachments through block_proposals.
func attachmentsTables() []tableSpec {
	return []tableSpec{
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
	}
}

// blockVersionsTables lists the tables block_versions through secrets.
func blockVersionsTables() []tableSpec {
	return []tableSpec{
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
	}
}

// secretPlaintextsTables lists the tables secret_plaintexts through secret_recipients.
func secretPlaintextsTables() []tableSpec {
	return []tableSpec{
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
				aad := []byte(fmt.Sprintf("odea:secret:thread:%d", threadID))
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
	}
}

// contentSpecs lists the content tables, in topological FK order.
func contentSpecs() []tableSpec {
	return slices.Concat(
		attachmentsTables(),
		blockVersionsTables(),
		secretPlaintextsTables(),
	)
}
