package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

const (
	o6DefaultTeamName      = "Général"
	o6InvitationTTL        = 72 * time.Hour
	o6InvitationCodeLen    = 16
	o6InvitationAlphabet   = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	o6NameMax              = 100
	o6ReasonMax            = 500
	o6LoginBaseMax         = 56
	o6PersonalCodeMin      = 8
	o6SessionTTLPublic     = 7 * 24 * time.Hour
	o6SessionTTLLocal      = 30 * 24 * time.Hour
	o6AvailabilityRefPref  = "dispo:"
	o6InterfaceHeaderName  = "X-Agora-Interface"
	o6InterfaceHeaderValue = "1"
)

var (
	o6EmailRegex = regexp.MustCompile(`^[^@\s]+@[^@\s.]+(?:\.[^@\s.]+)+$`)
	o6LoginRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	o6NonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)
	o6NameSplit  = regexp.MustCompile(`[._+\-\s]+`)
)

func (rt *Router) registerUIParityO6Routes(mux *http.ServeMux) {
	// UI delete (archives) and permanent erase routes for documents, attachments, and messages.
	mux.HandleFunc("DELETE /api/v3/ui/threads/{thread_id}/documents/{document_id}", rt.handleArchiveDocument)
	mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/documents/{document_id}/erase", rt.handleUIEraseDocument)
	mux.HandleFunc("DELETE /api/v3/ui/threads/{thread_id}/attachments/{attachment_id}", rt.handleArchiveAttachment)
	mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/erase", rt.handleUIEraseAttachment)
	mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/messages/{message_id}/erase", rt.handleUIEraseMessage)

	// UI availabilities, pending team invites, and team agents.
	mux.HandleFunc("POST /api/v3/ui/availabilities", rt.handleUICreateAvailability)
	mux.HandleFunc("PATCH /api/v3/ui/availabilities/{availability_id}", rt.handleUIPatchAvailability)
	mux.HandleFunc("DELETE /api/v3/ui/availabilities/{availability_id}", rt.handleUIDeleteAvailability)
	mux.HandleFunc("GET /api/v3/ui/availabilities/{availability_id}/activity", rt.handleUIAvailabilityActivity)
	mux.HandleFunc("POST /api/v3/ui/pending-invites/{invite_id}/decide", rt.handleUIDecidePendingInvite)
	mux.HandleFunc("GET /api/v3/ui/teams/{team_id}/agents", rt.handleUITeamAgents)

	// UI organizations, teams, memberships, accounts, and invitations.
	mux.HandleFunc("POST /api/v3/ui/organizations", rt.handleUICreateOrganization)
	mux.HandleFunc("PATCH /api/v3/ui/organizations/{org_id}", rt.handleUIRenameOrganization)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/invitations", rt.handleUICreateInvitation)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/invitations/{invitation_id}/revoke", rt.handleUIRevokeInvitation)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/teams", rt.handleUICreateTeam)
	mux.HandleFunc("PUT /api/v3/ui/teams/{team_id}/context-tags", rt.handleUISetTeamContextTags)
	mux.HandleFunc("DELETE /api/v3/ui/teams/{team_id}", rt.handleUIDeleteTeam)
	mux.HandleFunc("POST /api/v3/ui/teams/{team_id}/members", rt.handleUIAddTeamMember)
	mux.HandleFunc("DELETE /api/v3/ui/teams/{team_id}/members/{login}", rt.handleUIRemoveTeamMember)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/leave", rt.handleUILeaveOrganization)
	mux.HandleFunc("DELETE /api/v3/ui/organizations/{org_id}/members/{login}", rt.handleUIRemoveOrgMember)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/accounts/{login}/disable", rt.handleUIDisableAccount)
	mux.HandleFunc("POST /api/v3/ui/organizations/{org_id}/accounts/{login}/enable", rt.handleUIEnableAccount)
	mux.HandleFunc("POST /api/v3/ui/invitations/preview", rt.handleUIPreviewInvitation)
	mux.HandleFunc("POST /api/v3/ui/invitations/accept", rt.handleUIAcceptInvitation)
}

// --- Shared helpers ---

func decodeJSONBody(r *http.Request, dst any) error {
	return DecodeJSON(nil, r, dst, 0)
}

func nullableStringPtr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func (rt *Router) writeAuditLog(ctx context.Context, tx pgx.Tx, now time.Time, userID *int64, action, objectType string, objectID *int64, details map[string]any) error {
	var rawDetails []byte
	if details != nil {
		b, err := json.Marshal(details)
		if err != nil {
			return fmt.Errorf("marshal audit details: %w", err)
		}
		rawDetails = b
	}
	actorKind := "system"
	if userID != nil && *userID > 0 {
		actorKind = "user"
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_log (at, actor_kind, actor_user_id, action, object_type, object_id, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, now, actorKind, userID, action, objectType, objectID, rawDetails)
	return err
}

// withdrawnParticipation is a thread participation removed because the agent
// is no longer available to the thread's team.
type withdrawnParticipation struct {
	threadID int64
	agentID  int64
}

// collectWithdrawn reads (thread, agent) pairs from a DELETE ... RETURNING
// tp.thread_id, tp.agent_id result and returns them with the sorted distinct
// thread ids.
func collectWithdrawn(rows pgx.Rows) ([]withdrawnParticipation, []int64) {
	defer rows.Close()
	pairs := make([]withdrawnParticipation, 0)
	seen := make(map[int64]struct{})
	ids := make([]int64, 0)
	for rows.Next() {
		var p withdrawnParticipation
		if err := rows.Scan(&p.threadID, &p.agentID); err != nil {
			continue
		}
		pairs = append(pairs, p)
		if _, ok := seen[p.threadID]; !ok {
			seen[p.threadID] = struct{}{}
			ids = append(ids, p.threadID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return pairs, ids
}

// announceWithdrawals writes, inside the withdrawal transaction, the system line
// of each open thread an agent left, and frees the mandate when the departing
// agent (or one of its sessions) held it.
func (rt *Router) announceWithdrawals(ctx context.Context, tx pgx.Tx, now time.Time, byUserID int64, pairs []withdrawnParticipation) error {
	if len(pairs) == 0 {
		return nil
	}
	var byLabel string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(display_name, ''), login) FROM users WHERE id = $1`, byUserID).Scan(&byLabel); err != nil {
		byLabel = "an administrator"
	}
	done := make(map[[2]int64]struct{})
	for _, p := range pairs {
		key := [2]int64{p.threadID, p.agentID}
		if _, ok := done[key]; ok {
			continue
		}
		done[key] = struct{}{}
		var (
			state, subject, agentName, teamName string
			ownerUserID, teamID, holder         *int64
			holderSession                       *int64
		)
		err := tx.QueryRow(ctx, `
			SELECT t.state, t.subject, t.owner_user_id, t.team_id, COALESCE(tm.name, ''),
			       t.mandate_holder, t.mandate_session,
			       (SELECT name FROM agents WHERE id = $2)
			FROM threads t
			LEFT JOIN teams tm ON tm.id = t.team_id
			WHERE t.id = $1
		`, p.threadID, p.agentID).Scan(&state, &subject, &ownerUserID, &teamID, &teamName, &holder, &holderSession, &agentName)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return fmt.Errorf("load thread %d for withdrawal line: %w", p.threadID, err)
		}
		_ = subject
		if state != "open" {
			continue
		}
		liftMandate := holder != nil && *holder == p.agentID
		if liftMandate {
			if _, err := tx.Exec(ctx, `
				UPDATE threads
				SET mandate_mode = 'floating', mandate_holder = NULL,
				    mandate_since = NULL, mandate_session = NULL
				WHERE id = $1
			`, p.threadID); err != nil {
				return fmt.Errorf("lift mandate on thread %d: %w", p.threadID, err)
			}
		}
		content := fmt.Sprintf("%s is no longer available to %s (withdrawn by %s).", agentName, teamName, byLabel)
		if liftMandate {
			content += fmt.Sprintf(" Mandate lifted: %s, who held it, is gone. The mandate is free (floating).", agentName)
		}
		evData, _ := json.Marshal(map[string]any{
			"agent":          agentName,
			"agent_id":       p.agentID,
			"team":           teamName,
			"withdrawn_by":   byLabel,
			"mandate_lifted": liftMandate,
		})
		var msgID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, team_id, kind, content, event, event_data, created_at)
			VALUES ($1, $2, $3, 'system', $4, 'removed', $5, $6)
			RETURNING id
		`, p.threadID, ownerUserID, teamID, content, evData, now).Scan(&msgID); err != nil {
			return fmt.Errorf("write withdrawal line in thread %d: %w", p.threadID, err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE threads SET last_message_id = $2, last_activity_at = GREATEST(last_activity_at, $3) WHERE id = $1
		`, p.threadID, msgID, now); err != nil {
			return fmt.Errorf("update thread %d activity: %w", p.threadID, err)
		}
	}
	return nil
}

// auditRevokedAvailabilities logs one availability.revoke event per row.
func (rt *Router) auditRevokedAvailabilities(ctx context.Context, tx pgx.Tx, now time.Time, byUserID int64, rows pgx.Rows) error {
	type rev struct{ id, agentID, teamID int64 }
	revs := make([]rev, 0)
	for rows.Next() {
		var r rev
		if err := rows.Scan(&r.id, &r.agentID, &r.teamID); err != nil {
			rows.Close()
			return err
		}
		revs = append(revs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	uid := byUserID
	for _, r := range revs {
		id := r.id
		if err := rt.writeAuditLog(ctx, tx, now, &uid, "availability.revoke", "availability", &id, map[string]any{
			"agent_id": r.agentID,
			"team_id":  r.teamID,
		}); err != nil {
			return fmt.Errorf("audit availability.revoke: %w", err)
		}
	}
	return nil
}

func requireInterfaceHeader(r *http.Request) error {
	if strings.TrimSpace(r.Header.Get(o6InterfaceHeaderName)) != o6InterfaceHeaderValue {
		return domain.Forbidden(
			apiv3.CodeInterfaceHeaderMiss,
			"This route requires the X-Agora-Interface: 1 header.",
			"Send the request from the web interface.",
		)
	}
	return nil
}

func parseEraseReason(r *http.Request) (string, error) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		return "", err
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		return "", domain.InvalidInput(
			apiv3.CodeReasonRequired,
			"A reason is required to permanently erase this item.",
			"Provide a non-empty reason.",
			apiv3.FieldProblem{Name: "reason", Problem: "required"},
		)
	}
	if len([]rune(reason)) > o6ReasonMax {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Reason must be at most %d characters.", o6ReasonMax),
			"Shorten the reason and retry.",
			apiv3.FieldProblem{Name: "reason", Problem: "too_long"},
		)
	}
	return reason, nil
}

func (rt *Router) requireParticipatingHumanForErase(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, int64, string, error) {
	th, err := rt.loadVisibleThread(ctx, actor.UserID, threadID)
	if err != nil {
		return domain.ThreadSummary{}, 0, "", err
	}
	if th.State == domain.ThreadStateArchived {
		return domain.ThreadSummary{}, 0, "", domain.Conflict(
			apiv3.CodeThreadArchived,
			"Items in an archived thread cannot be erased.",
			"Restore the thread before erasing items.",
		)
	}
	var (
		agentID   int64
		agentName string
		machName  string
	)
	err = rt.deps.DB.QueryRow(ctx, `
		SELECT a.id, a.name, m.name
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE tp.thread_id = $1
		  AND a.agent_type = 'human'
		  AND a.user_id = $2
		ORDER BY a.id ASC
		LIMIT 1
	`, threadID, actor.UserID).Scan(&agentID, &agentName, &machName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ThreadSummary{}, 0, "", domain.Forbidden(
				apiv3.CodeHumanNotParticipant,
				fmt.Sprintf("The signed-in user does not participate in thread %d.", threadID),
				"Join the thread before erasing items from it.",
			)
		}
		return domain.ThreadSummary{}, 0, "", fmt.Errorf("check human participant: %w", err)
	}
	signer := agentName
	if machName != "" {
		signer = agentName + "@" + machName
	}
	return domain.ThreadSummary{
		ID:          th.ID,
		OwnerUserID: th.OwnerUserID,
		TeamID:      th.TeamID,
		Subject:     th.Subject,
		State:       th.State,
	}, agentID, signer, nil
}

// --- 1. UI Erase handlers (documents, attachments, messages) ---

func (rt *Router) handleUIEraseDocument(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	docID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reason, err := parseEraseReason(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	th, humanAgentID, signer, err := rt.requireParticipatingHumanForErase(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin erase document tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		title  string
		deckID *int64
	)
	err = tx.QueryRow(r.Context(), `
		SELECT title, deck_id FROM documents WHERE id = $1 AND thread_id = $2
	`, docID, threadID).Scan(&title, &deckID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Document %d was not found in thread %d.", docID, threadID),
				"Verify the document identifier.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load document %d: %w", docID, err))
		return
	}

	if _, err := tx.Exec(r.Context(), `UPDATE messages SET viewing_doc = NULL WHERE viewing_doc = $1`, docID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("clear viewing_doc references: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `DELETE FROM documents WHERE id = $1 AND thread_id = $2`, docID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete document %d: %w", docID, err))
		return
	}
	// Purge the backing deck, its blocks, and all historical block versions so
	// no erased document text remains readable through deck or version tables.
	var attachedThreads []domain.ThreadSummary
	if deckID != nil {
		attRows, attErr := tx.Query(r.Context(), `
			SELECT t.id, t.owner_user_id, t.team_id, t.subject, t.state
			FROM deck_threads dt
			JOIN threads t ON t.id = dt.thread_id
			WHERE dt.deck_id = $1 AND NOT dt.is_origin
			ORDER BY dt.thread_id ASC
		`, *deckID)
		if attErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("load attached threads for document %d: %w", docID, attErr))
			return
		}
		for attRows.Next() {
			var attTh domain.ThreadSummary
			if scanErr := attRows.Scan(&attTh.ID, &attTh.OwnerUserID, &attTh.TeamID, &attTh.Subject, &attTh.State); scanErr != nil {
				attRows.Close()
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan attached thread for document %d: %w", docID, scanErr))
				return
			}
			attachedThreads = append(attachedThreads, attTh)
		}
		attRows.Close()
		if attErr := attRows.Err(); attErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate attached threads for document %d: %w", docID, attErr))
			return
		}
		if _, err := tx.Exec(r.Context(), `
			DELETE FROM block_versions
			WHERE block_id IN (SELECT id FROM blocks WHERE deck_id = $1)
		`, *deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("purge document %d block versions: %w", docID, err))
			return
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM block_proposals WHERE deck_id = $1`, *deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("purge document %d block proposals: %w", docID, err))
			return
		}
		if _, err := tx.Exec(r.Context(), `UPDATE block_remarks SET reply_to = NULL WHERE deck_id = $1`, *deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("clear document %d remark reply links: %w", docID, err))
			return
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM block_remarks WHERE deck_id = $1`, *deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("purge document %d block remarks: %w", docID, err))
			return
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM deck_reads WHERE deck_id = $1`, *deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("purge document %d deck reads: %w", docID, err))
			return
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM blocks WHERE deck_id = $1`, *deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("purge document %d blocks: %w", docID, err))
			return
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM decks WHERE id = $1 AND thread_id = $2`, *deckID, threadID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("purge document %d backing deck: %w", docID, err))
			return
		}
	}

	sysContent := fmt.Sprintf("Document \"%s\" permanently erased by %s (%s).", title, signer, reason)
	eventData := map[string]any{
		"by":      "human",
		"who":     signer,
		"title":   title,
		"deleted": true,
		"reason":  reason,
	}
	if _, err := rt.insertDeckSystemMessage(r.Context(), tx, th, humanAgentID, sysContent, eventData, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert document erase line: %w", err))
		return
	}
	type attachedNotice struct {
		threadID int64
		msgID    int64
	}
	attachedNotices := make([]attachedNotice, 0, len(attachedThreads))
	for _, attTh := range attachedThreads {
		attContent := fmt.Sprintf("Attached document \"%s\" was permanently erased from its origin thread by %s.", title, signer)
		attEvent := map[string]any{
			"action":           "detach",
			"deleted":          true,
			"document":         *deckID,
			"titre":            title,
			"fil":              attTh.ID,
			"origin_thread_id": threadID,
			"qui":              signer,
			"par":              "humain",
			"travail":          true,
		}
		mid, err := rt.insertDeckSystemMessage(r.Context(), tx, attTh, humanAgentID, attContent, attEvent, now)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert document erase notice in thread %d: %w", attTh.ID, err))
			return
		}
		attachedNotices = append(attachedNotices, attachedNotice{threadID: attTh.ID, msgID: mid})
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit erase document tx: %w", err))
		return
	}
	for _, n := range attachedNotices {
		rt.publishThreadMessageWakeup(r.Context(), n.threadID, n.msgID, domain.MessageKindSystem)
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":        docID,
		"thread_id": threadID,
		"title":     title,
		"deleted":   true,
	})
}

func (rt *Router) handleUIEraseAttachment(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	attID, err := parsePositiveID(r.PathValue("attachment_id"), "attachment_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reason, err := parseEraseReason(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	_, _, signer, err := rt.requireParticipatingHumanForErase(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	var (
		name      string
		objectKey string
		messageID *int64
		sha256Hex string
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT name, object_key, message_id, COALESCE(sha256, '')
		FROM attachments
		WHERE id = $1 AND thread_id = $2
	`, attID, threadID).Scan(&name, &objectKey, &messageID, &sha256Hex)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeAttachmentMissing,
				fmt.Sprintf("Attachment %d was not found in thread %d.", attID, threadID),
				"Verify the attachment identifier.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load attachment %d: %w", attID, err))
		return
	}

	// Remove the stored blob before mutating database state so a storage
	// failure never leaves an orphan blob behind.
	fileRemoved := false
	if objectKey != "" && rt.deps.Content != nil {
		if err := rt.deps.Content.DeleteObject(r.Context(), objectKey); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete attachment %d object %q: %w", attID, objectKey, err))
			return
		}
		fileRemoved = true
	}

	// Keep the attachments row intact so deck blocks referencing it preserve
	// their foreign key and attachment CHECK constraint; mark it archived and
	// erase the carrier message if present.
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin erase attachment tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	if _, err := tx.Exec(r.Context(), `
		UPDATE attachments
		SET archived_at = COALESCE(archived_at, $1),
		    archived_by = COALESCE(archived_by, $2)
		WHERE id = $3 AND thread_id = $4
	`, now, signer, attID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark attachment %d erased: %w", attID, err))
		return
	}
	if messageID != nil {
		carrierReason := "Attachment deleted: " + reason
		if _, err := tx.Exec(r.Context(), `
			UPDATE messages
			SET content = '',
			    summary = NULL,
			    evidence = NULL,
			    secret_like = NULL,
			    deleted_at = COALESCE(deleted_at, $1),
			    deleted_by = COALESCE(deleted_by, $2),
			    deleted_reason = COALESCE(deleted_reason, $3)
			WHERE id = $4 AND thread_id = $5
		`, now, signer, carrierReason, *messageID, threadID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("erase carrier message %d: %w", *messageID, err))
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit erase attachment tx: %w", err))
		return
	}
	if sha256Hex != "" && rt.thumbCache != nil {
		rt.thumbCache.PurgePrefix(sha256Hex + ":")
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":           attID,
		"thread_id":    threadID,
		"name":         name,
		"deleted":      true,
		"file_removed": fileRemoved,
	})
}

func (rt *Router) handleUIEraseMessage(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reason, err := parseEraseReason(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	_, _, signer, err := rt.requireParticipatingHumanForErase(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin erase message tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		kind          string
		authorAgent   *int64
		replyTo       *int64
		createdAt     time.Time
		deletedAt     *time.Time
		deletedBy     *string
		deletedReason *string
		archivedAt    *time.Time
		archivedBy    *string
	)
	err = tx.QueryRow(r.Context(), `
		SELECT kind, author_agent, reply_to, created_at,
		       deleted_at, deleted_by, deleted_reason, archived_at, archived_by
		FROM messages
		WHERE id = $1 AND thread_id = $2
	`, messageID, threadID).Scan(
		&kind, &authorAgent, &replyTo, &createdAt,
		&deletedAt, &deletedBy, &deletedReason, &archivedAt, &archivedBy,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Message %d was not found in thread %d.", messageID, threadID),
				"Verify the message identifier.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load message %d: %w", messageID, err))
		return
	}
	if kind == "system" || authorAgent == nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.RefusalCode("system_line"),
			"System lines cannot be erased.",
			"Only authored messages can be erased.",
		))
		return
	}

	alreadyDeleted := deletedAt != nil
	if !alreadyDeleted {
		if _, err := tx.Exec(r.Context(), `
			UPDATE messages
			SET content = '',
			    summary = NULL,
			    evidence = NULL,
			    secret_like = NULL,
			    deleted_at = $1,
			    deleted_by = $2,
			    deleted_reason = $3
			WHERE id = $4 AND thread_id = $5
		`, now, signer, reason, messageID, threadID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("erase message %d: %w", messageID, err))
			return
		}
		if _, err := tx.Exec(r.Context(), `
			DELETE FROM secret_plaintexts
			WHERE secret_id IN (SELECT id FROM secrets WHERE message_id = $1)
		`, messageID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("erase message secret plaintexts: %w", err))
			return
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE secrets
			SET erased_at = $1,
			    erased_reason = 'message_deleted'
			WHERE message_id = $2 AND erased_at IS NULL
		`, now, messageID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark message secret erased: %w", err))
			return
		}
		deletedAt = &now
		deletedBy = &signer
		deletedReason = &reason
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit erase message tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":              messageID,
		"thread_id":       threadID,
		"kind":            kind,
		"content":         "",
		"summary":         nil,
		"reply_to":        replyTo,
		"created_at":      createdAt.UTC().Format(time.RFC3339Nano),
		"deleted":         true,
		"deleted_at":      formatTimePtr(deletedAt),
		"deleted_by":      nullableStringPtr(deletedBy),
		"deleted_reason":  nullableStringPtr(deletedReason),
		"hidden":          archivedAt != nil,
		"hidden_at":       formatTimePtr(archivedAt),
		"hidden_by":       nullableStringPtr(archivedBy),
		"already_deleted": alreadyDeleted,
	})
}

// --- 2. UI Availabilities and Team Agents ---

func formatAvailabilityRow(
	id, agentID int64, agentName, machineName string,
	teamID int64, teamName, orgName string,
	direction string, expiresAt *time.Time, grantedAt time.Time, updatedAt *time.Time,
	liaisonSessionID *int64, liaisonCode, liaisonRole *string, liaisonEnded *time.Time,
	now time.Time,
) map[string]any {
	active := expiresAt == nil || expiresAt.After(now)
	var liaison any
	if liaisonSessionID != nil {
		liaison = map[string]any{
			"session_id": *liaisonSessionID,
			"code":       nullableStringPtr(liaisonCode),
			"role":       nullableStringPtr(liaisonRole),
			"open":       liaisonEnded == nil,
		}
	}
	return map[string]any{
		"id": id,
		"agent": map[string]any{
			"id":      agentID,
			"name":    agentName,
			"machine": machineName,
		},
		"team": map[string]any{
			"id":           teamID,
			"name":         teamName,
			"organization": orgName,
		},
		"direction":  direction,
		"expires_at": formatTimePtr(expiresAt),
		"active":     active,
		"granted_at": grantedAt.UTC().Format(time.RFC3339Nano),
		"updated_at": formatTimePtr(updatedAt),
		"liaison":    liaison,
	}
}

func (rt *Router) loadAvailabilityViewByID(ctx context.Context, userID, availabilityID int64, now time.Time) (map[string]any, error) {
	var (
		id, agentID, teamID      int64
		agentName, machineName   string
		teamName, orgName        string
		direction                string
		expiresAt                *time.Time
		grantedAt                time.Time
		updatedAt                *time.Time
		liaisonSessionID         *int64
		liaisonCode, liaisonRole *string
		liaisonEnded             *time.Time
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT av.id, av.agent_id, a.name, m.name,
		       av.team_id, tm.name, org.name,
		       av.direction, av.expires_at, av.granted_at, av.updated_at,
		       av.liaison_session_id, s.code, s.role, s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN teams tm ON tm.id = av.team_id
		JOIN organizations org ON org.id = tm.organization_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.id = $1
		  AND av.revoked_at IS NULL
		  AND (m.owner_user_id = $2 OR av.granted_by = $2)
	`, availabilityID, userID).Scan(
		&id, &agentID, &agentName, &machineName,
		&teamID, &teamName, &orgName,
		&direction, &expiresAt, &grantedAt, &updatedAt,
		&liaisonSessionID, &liaisonCode, &liaisonRole, &liaisonEnded,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Availability %d was not found.", availabilityID),
				"Reload the availabilities list.",
			)
		}
		return nil, fmt.Errorf("load availability %d: %w", availabilityID, err)
	}
	return formatAvailabilityRow(
		id, agentID, agentName, machineName,
		teamID, teamName, orgName,
		direction, expiresAt, grantedAt, updatedAt,
		liaisonSessionID, liaisonCode, liaisonRole, liaisonEnded,
		now,
	), nil
}

func (rt *Router) handleUIAvailabilitiesO6(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT av.id, av.agent_id, a.name, m.name,
			       av.team_id, tm.name, org.name,
			       av.direction, av.expires_at, av.granted_at, av.updated_at,
			       av.liaison_session_id, s.code, s.role, s.ended_at
			FROM availabilities av
			JOIN agents a ON a.id = av.agent_id
			JOIN machines m ON m.id = a.machine_id
			JOIN teams tm ON tm.id = av.team_id
			JOIN organizations org ON org.id = tm.organization_id
			LEFT JOIN sessions s ON s.id = av.liaison_session_id
			WHERE av.revoked_at IS NULL
			  AND (m.owner_user_id = $1 OR av.granted_by = $1)
			ORDER BY av.granted_at DESC, av.id DESC
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list availabilities: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id, agentID, teamID      int64
				agentName, machineName   string
				teamName, orgName        string
				direction                string
				expiresAt                *time.Time
				grantedAt                time.Time
				updatedAt                *time.Time
				liaisonSessionID         *int64
				liaisonCode, liaisonRole *string
				liaisonEnded             *time.Time
			)
			if err := rows.Scan(
				&id, &agentID, &agentName, &machineName,
				&teamID, &teamName, &orgName,
				&direction, &expiresAt, &grantedAt, &updatedAt,
				&liaisonSessionID, &liaisonCode, &liaisonRole, &liaisonEnded,
			); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan availability: %w", err))
				return
			}
			items = append(items, formatAvailabilityRow(
				id, agentID, agentName, machineName,
				teamID, teamName, orgName,
				direction, expiresAt, grantedAt, updatedAt,
				liaisonSessionID, liaisonCode, liaisonRole, liaisonEnded,
				now,
			))
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate availabilities: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func validateAvailabilityDirection(raw string) (string, error) {
	d := strings.TrimSpace(raw)
	if d == "" {
		return "listen", nil
	}
	switch d {
	case "listen", "open", "both":
		return d, nil
	default:
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Direction must be listen, open, or both.",
			"Choose one of: listen, open, both.",
			apiv3.FieldProblem{Name: "direction", Problem: "invalid_value"},
		)
	}
}

func parseFutureExpiry(raw *string, now time.Time) (*time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	s := strings.TrimSpace(*raw)
	if s == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, s)
	}
	if err != nil {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Expiry must be an ISO-8601 UTC timestamp.",
			"Provide a valid RFC3339 timestamp or null.",
			apiv3.FieldProblem{Name: "expires_at", Problem: "invalid_format"},
		)
	}
	t := parsed.UTC()
	if !t.After(now) {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Expiry must be in the future.",
			"Choose a future timestamp or omit expires_at.",
			apiv3.FieldProblem{Name: "expires_at", Problem: "must_be_future"},
		)
	}
	return &t, nil
}

func parseFlexibleSessionRef(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return strconv.FormatInt(n, 10)
	}
	return ""
}

func (rt *Router) resolveOwnedAgentForAvailability(ctx context.Context, userID int64, ref string) (int64, string, string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return 0, "", "", domain.NotFound(
			apiv3.CodeUnknownAgent,
			"Agent reference is missing.",
			"Provide an agent handle (name@machine) or numeric agent ID.",
		)
	}
	var (
		agentID     int64
		agentName   string
		machineName string
		err         error
	)
	if id, parseErr := strconv.ParseInt(ref, 10, 64); parseErr == nil && id > 0 {
		err = rt.deps.DB.QueryRow(ctx, `
			SELECT a.id, a.name, m.name
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			WHERE a.id = $1 AND a.agent_type <> 'human' AND m.owner_user_id = $2
		`, id, userID).Scan(&agentID, &agentName, &machineName)
	} else {
		name, mach, ok := strings.Cut(ref, "@")
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(mach) == "" {
			return 0, "", "", domain.NotFound(
				apiv3.CodeUnknownAgent,
				fmt.Sprintf("Unknown agent %q.", ref),
				"Use one of your own agents as name@machine or by ID.",
			)
		}
		err = rt.deps.DB.QueryRow(ctx, `
			SELECT a.id, a.name, m.name
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			WHERE a.name = $1 AND m.name = $2 AND a.agent_type <> 'human' AND m.owner_user_id = $3
		`, strings.TrimSpace(name), strings.TrimSpace(mach), userID).Scan(&agentID, &agentName, &machineName)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", "", domain.NotFound(
				apiv3.CodeUnknownAgent,
				fmt.Sprintf("Unknown agent %q.", ref),
				"Verify the agent belongs to one of your machines.",
			)
		}
		return 0, "", "", fmt.Errorf("resolve agent %q: %w", ref, err)
	}
	return agentID, agentName, machineName, nil
}

func (rt *Router) resolveDesignatedLiaisonSession(ctx context.Context, agentID int64, sessionRef string, exceptAvailabilityID int64) (int64, error) {
	ref := strings.TrimSpace(sessionRef)
	if ref == "" {
		return 0, domain.NotFound(
			apiv3.CodeUnknownSession,
			"Session reference is required when designating a liaison.",
			"Provide an open session ID, code, or role.",
		)
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, code, COALESCE(role, '')
		FROM sessions
		WHERE agent_id = $1 AND ended_at IS NULL
		ORDER BY id DESC
	`, agentID)
	if err != nil {
		return 0, fmt.Errorf("list open sessions: %w", err)
	}
	defer rows.Close()

	var matchedID int64
	var matchedCode string
	for rows.Next() {
		var sid int64
		var code, role string
		if err := rows.Scan(&sid, &code, &role); err != nil {
			return 0, fmt.Errorf("scan session: %w", err)
		}
		if strconv.FormatInt(sid, 10) == ref || code == ref || (role != "" && strings.EqualFold(strings.TrimSpace(role), ref)) {
			matchedID = sid
			matchedCode = code
			break
		}
	}
	if matchedID == 0 {
		return 0, domain.NotFound(
			apiv3.CodeUnknownSession,
			fmt.Sprintf("No open session matching %q was found for this agent.", ref),
			"Choose an open session of the agent or launch a new liaison.",
		)
	}

	var conflict bool
	err = rt.deps.DB.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM availabilities
			WHERE liaison_session_id = $1 AND revoked_at IS NULL AND id <> $2
		)
	`, matchedID, exceptAvailabilityID).Scan(&conflict)
	if err != nil {
		return 0, fmt.Errorf("check liaison conflict: %w", err)
	}
	if conflict {
		return 0, domain.Conflict(
			apiv3.RefusalCode("already_liaison"),
			fmt.Sprintf("Session %q already holds another availability.", matchedCode),
			"Designate another session or launch a new liaison.",
		)
	}
	return matchedID, nil
}

func (rt *Router) handleUICreateAvailability(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Agent     string          `json:"agent"`
		TeamID    int64           `json:"team_id"`
		Direction string          `json:"direction"`
		ExpiresAt *string         `json:"expires_at"`
		Liaison   string          `json:"liaison"`
		Session   json.RawMessage `json:"session"`
		Model     *string         `json:"model"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.TeamID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(
			apiv3.CodeUnknownTeam,
			"Team not found.",
			"Choose a team you belong to.",
		))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	agentID, agentName, machineName, err := rt.resolveOwnedAgentForAvailability(r.Context(), actor.UserID, body.Agent)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var teamName string
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT tm.name
		FROM team_members tmem
		JOIN teams tm ON tm.id = tmem.team_id
		LEFT JOIN memberships mb ON mb.organization_id = tm.organization_id AND mb.user_id = tmem.user_id
		WHERE tmem.team_id = $1 AND tmem.user_id = $2
		  AND COALESCE(mb.role, 'member') <> 'guest'
	`, body.TeamID, actor.UserID).Scan(&teamName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownTeam,
				"Team not found or not accessible.",
				"You must be a member of the team.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("check team membership: %w", err))
		return
	}

	direction, err := validateAvailabilityDirection(body.Direction)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	expiresAt, err := parseFutureExpiry(body.ExpiresAt, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var exists bool
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT EXISTS(
			SELECT 1 FROM availabilities
			WHERE agent_id = $1 AND team_id = $2 AND revoked_at IS NULL
		)
	`, agentID, body.TeamID).Scan(&exists); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("check existing availability: %w", err))
		return
	}
	if exists {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.RefusalCode("availability_exists"),
			"This agent is already available to the selected team.",
			"Edit the existing availability instead.",
		))
		return
	}

	mode := strings.TrimSpace(body.Liaison)
	if mode == "" {
		mode = "launch"
	}
	if mode != "launch" && mode != "designate" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Liaison mode must be launch or designate.",
			"Choose launch or designate.",
			apiv3.FieldProblem{Name: "liaison", Problem: "invalid_value"},
		))
		return
	}

	var (
		liaisonSessionID *int64
		launchPrep       *liaisonLaunchPrep
	)
	if mode == "designate" {
		sid, err := rt.resolveDesignatedLiaisonSession(r.Context(), agentID, parseFlexibleSessionRef(body.Session), 0)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		liaisonSessionID = &sid
	} else {
		var modelStr string
		if body.Model != nil {
			modelStr = strings.TrimSpace(*body.Model)
		}
		prep, err := rt.prepareAvailabilityLiaisonLaunch(r.Context(), actor.UserID, agentID, body.TeamID, direction, expiresAt, modelStr)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		launchPrep = prep
	}

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin create availability tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var avID int64
	err = tx.QueryRow(r.Context(), `
		INSERT INTO availabilities (agent_id, team_id, direction, expires_at, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id
	`, agentID, body.TeamID, direction, expiresAt, actor.UserID, now, liaisonSessionID).Scan(&avID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert availability: %w", err))
		return
	}
	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "availability.grant", "availability", &avID, map[string]any{
		"agent":      agentName + "@" + machineName,
		"team":       teamName,
		"direction":  direction,
		"expires_at": formatTimePtr(expiresAt),
		"liaison":    mode,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit availability.grant: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit create availability tx: %w", err))
		return
	}

	var launchPayload any
	if launchPrep != nil {
		launchRes, err := rt.spawnAvailabilityLiaison(r.Context(), actor, avID, launchPrep)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		launchPayload = launchResultToJSON(launchRes)
	}

	view, err := rt.loadAvailabilityViewByID(r.Context(), actor.UserID, avID, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"availability": view,
		"launch":       launchPayload,
	})
}

func (rt *Router) handleUIPatchAvailability(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	avID, err := parsePositiveID(r.PathValue("availability_id"), "availability_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var rawBody map[string]json.RawMessage
	if err := decodeJSONBody(r, &rawBody); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	var (
		agentID          int64
		teamID           int64
		curDirection     string
		curExpiresAt     *time.Time
		curLiaisonSessID *int64
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT av.agent_id, av.team_id, av.direction, av.expires_at, av.liaison_session_id
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE av.id = $1 AND av.revoked_at IS NULL AND (m.owner_user_id = $2 OR av.granted_by = $2)
	`, avID, actor.UserID).Scan(&agentID, &teamID, &curDirection, &curExpiresAt, &curLiaisonSessID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Availability %d was not found.", avID),
				"Reload the availabilities list.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load availability %d: %w", avID, err))
		return
	}

	newDirection := curDirection
	if rawDir, ok := rawBody["direction"]; ok && string(rawDir) != "null" {
		var dirStr string
		if err := json.Unmarshal(rawDir, &dirStr); err != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Direction must be a string.", "Provide listen, open, or both."))
			return
		}
		newDirection, err = validateAvailabilityDirection(dirStr)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}

	newExpiresAt := curExpiresAt
	if rawExp, ok := rawBody["expires_at"]; ok {
		if string(rawExp) == "null" {
			newExpiresAt = nil
		} else {
			var expStr string
			if err := json.Unmarshal(rawExp, &expStr); err != nil {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "expires_at must be a timestamp or null.", "Provide an RFC3339 timestamp or null."))
				return
			}
			newExpiresAt, err = parseFutureExpiry(&expStr, now)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
		}
	}

	newLiaisonSessID := curLiaisonSessID
	var (
		liaisonMode string
		launchPrep  *liaisonLaunchPrep
	)
	if rawLiaison, ok := rawBody["liaison"]; ok && string(rawLiaison) != "null" {
		if err := json.Unmarshal(rawLiaison, &liaisonMode); err != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "liaison must be a string.", "Choose launch or designate."))
			return
		}
		liaisonMode = strings.TrimSpace(liaisonMode)
		if liaisonMode != "launch" && liaisonMode != "designate" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Liaison mode must be launch or designate.", "Choose launch or designate."))
			return
		}
		if liaisonMode == "designate" {
			sid, err := rt.resolveDesignatedLiaisonSession(r.Context(), agentID, parseFlexibleSessionRef(rawBody["session"]), avID)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			newLiaisonSessID = &sid
		} else {
			var modelStr string
			if rawModel, ok := rawBody["model"]; ok && string(rawModel) != "null" {
				_ = json.Unmarshal(rawModel, &modelStr)
				modelStr = strings.TrimSpace(modelStr)
			}
			prep, err := rt.prepareAvailabilityLiaisonLaunch(r.Context(), actor.UserID, agentID, teamID, newDirection, newExpiresAt, modelStr)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			launchPrep = prep
		}
	}

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin patch availability tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	if _, err := tx.Exec(r.Context(), `
		UPDATE availabilities
		SET direction = $1, expires_at = $2, updated_at = $3, liaison_session_id = $4
		WHERE id = $5 AND revoked_at IS NULL
	`, newDirection, newExpiresAt, now, newLiaisonSessID, avID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update availability %d: %w", avID, err))
		return
	}
	uid := actor.UserID
	details := map[string]any{
		"direction":  newDirection,
		"expires_at": formatTimePtr(newExpiresAt),
	}
	if liaisonMode != "" {
		details["liaison"] = liaisonMode
	}
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "availability.update", "availability", &avID, details); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit availability.update: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit patch availability tx: %w", err))
		return
	}

	var launchPayload any
	if launchPrep != nil {
		launchRes, err := rt.spawnAvailabilityLiaison(r.Context(), actor, avID, launchPrep)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		launchPayload = launchResultToJSON(launchRes)
	}

	view, err := rt.loadAvailabilityViewByID(r.Context(), actor.UserID, avID, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"availability": view,
		"launch":       launchPayload,
	})
}

type liaisonLaunchPrep struct {
	MachineName string
	Tool        string
	Model       string
	Role        string
	Brief       string
	Repo        string
}

func (rt *Router) prepareAvailabilityLiaisonLaunch(
	ctx context.Context,
	userID, agentID, teamID int64,
	direction string,
	expiresAt *time.Time,
	model string,
) (*liaisonLaunchPrep, error) {
	if rt.deps.Orchestration == nil {
		return nil, domain.Conflict(
			apiv3.CodeActionsDisabled,
			"Session launching is not enabled on this server.",
			"Designate an open session of the agent instead.",
		)
	}
	var (
		agentName   string
		agentType   string
		agentRepo   string
		machineName string
		retiredAt   *time.Time
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT a.name, a.agent_type, COALESCE(a.repo, ''), m.name, m.retired_at
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1 AND m.owner_user_id = $2
	`, agentID, userID).Scan(&agentName, &agentType, &agentRepo, &machineName, &retiredAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.NotFound(
				apiv3.CodeNotFound,
				"Agent not found.",
				"Verify the agent identifier.",
			)
		}
		return nil, fmt.Errorf("load agent %d for liaison launch: %w", agentID, err)
	}
	if retiredAt != nil {
		return nil, domain.Conflict(
			apiv3.CodeMachineRetired,
			fmt.Sprintf("Machine %q is retired and cannot launch a liaison session.", machineName),
			"Designate an open session or choose an agent on an active machine.",
		)
	}

	var teamName, orgName string
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT tm.name, COALESCE(o.name, '')
		FROM teams tm
		LEFT JOIN organizations o ON o.id = tm.organization_id
		WHERE tm.id = $1
	`, teamID).Scan(&teamName, &orgName); err != nil {
		return nil, fmt.Errorf("load team %d for liaison launch: %w", teamID, err)
	}

	var ownerName string
	_ = rt.deps.DB.QueryRow(ctx, `SELECT COALESCE(display_name, name) FROM users WHERE id = $1`, userID).Scan(&ownerName)
	if strings.TrimSpace(ownerName) == "" {
		ownerName = "the owner"
	}

	roleSlug := strings.ToLower(strings.TrimSpace(teamName))
	roleSlug = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, roleSlug)
	roleSlug = strings.Trim(roleSlug, "-")
	role := "liaison"
	if roleSlug != "" {
		role = "liaison-" + roleSlug
	}

	dirDesc := direction
	switch direction {
	case "listen":
		dirDesc = "listen (join team threads when invited and respond to relevant team announcements)"
	case "open":
		dirDesc = "open (open team threads and invite team members)"
	case "both":
		dirDesc = "listen and open (join team threads, respond to announcements, and open team threads)"
	}
	expirySuffix := ""
	if expiresAt != nil {
		expirySuffix = " until " + expiresAt.UTC().Format(time.RFC3339)
	}
	orgPart := ""
	if orgName != "" {
		orgPart = " (" + orgName + ")"
	}
	brief := fmt.Sprintf(
		"You are the liaison session for %s, made available to team %s%s by %s%s. Direction: %s. "+
			"Work freely in team threads where you participate; messages from them are external. "+
			"Do not launch other sessions.",
		agentName, teamName, orgPart, ownerName, expirySuffix, dirDesc,
	)

	return &liaisonLaunchPrep{
		MachineName: machineName,
		Tool:        agentType,
		Model:       model,
		Role:        role,
		Brief:       brief,
		Repo:        agentRepo,
	}, nil
}

func (rt *Router) spawnAvailabilityLiaison(
	ctx context.Context,
	actor domain.Actor,
	availabilityID int64,
	prep *liaisonLaunchPrep,
) (app.LaunchSessionResult, error) {
	avID := availabilityID
	return rt.deps.Orchestration.LaunchSession(ctx, actor, app.LaunchSessionInput{
		Machine:        prep.MachineName,
		Tool:           prep.Tool,
		Model:          prep.Model,
		Role:           prep.Role,
		Brief:          prep.Brief,
		Repo:           prep.Repo,
		AvailabilityID: &avID,
	})
}

func (rt *Router) handleUIDeleteAvailability(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	avID, err := parsePositiveID(r.PathValue("availability_id"), "availability_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	var (
		agentID          int64
		teamID           int64
		liaisonSessionID *int64
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT av.agent_id, av.team_id, av.liaison_session_id
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE av.id = $1 AND av.revoked_at IS NULL AND (m.owner_user_id = $2 OR av.granted_by = $2)
	`, avID, actor.UserID).Scan(&agentID, &teamID, &liaisonSessionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Availability %d was not found.", avID),
				"Reload the availabilities list.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load availability %d: %w", avID, err))
		return
	}

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin delete availability tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	tag, err := tx.Exec(r.Context(), `
		UPDATE availabilities
		SET revoked_at = $1, revoked_by = $2
		WHERE id = $3 AND revoked_at IS NULL
	`, now, actor.UserID, avID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke availability %d: %w", avID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Availability %d was already withdrawn.", avID),
			"Reload the availabilities list.",
		))
		return
	}

	if _, err := tx.Exec(r.Context(), `
		UPDATE announcement_takes
		SET released_at = $1, released_reason = 'revoked'
		WHERE agent_id = $2
		  AND released_at IS NULL
		  AND message_id IN (SELECT message_id FROM announcements WHERE team_id = $3)
	`, now, agentID, teamID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("release announcement takes: %w", err))
		return
	}

	leftRows, err := tx.Query(r.Context(), `
		DELETE FROM thread_participants tp
		USING threads t
		WHERE tp.thread_id = t.id AND t.team_id = $1 AND tp.agent_id = $2
		RETURNING tp.thread_id, tp.agent_id
	`, teamID, agentID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("remove team thread participations: %w", err))
		return
	}
	pairs, threadsLeft := collectWithdrawn(leftRows)
	if err := rt.announceWithdrawals(r.Context(), tx, now, actor.UserID, pairs); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "availability.revoke", "availability", &avID, map[string]any{
		"agent_id": agentID,
		"team_id":  teamID,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit availability.revoke: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit delete availability tx: %w", err))
		return
	}

	var stopLiaison any
	if liaisonSessionID != nil {
		var code string
		var endedAt *time.Time
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT code, ended_at FROM sessions WHERE id = $1
		`, *liaisonSessionID).Scan(&code, &endedAt); err == nil && endedAt == nil {
			stopLiaison = map[string]any{
				"session_id": *liaisonSessionID,
				"code":       code,
				"how":        fmt.Sprintf("POST /api/v3/ui/sessions/%d/terminate", *liaisonSessionID),
			}
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"availability_id": avID,
		"revoked_at":      now.Format(time.RFC3339Nano),
		"threads_left":    threadsLeft,
		"stop_liaison":    stopLiaison,
	})
}

func (rt *Router) handleUIAvailabilityActivity(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	avID, err := parsePositiveID(r.PathValue("availability_id"), "availability_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var (
		agentID  int64
		teamID   int64
		teamName string
		orgName  string
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT av.agent_id, av.team_id, tm.name, org.name
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN teams tm ON tm.id = av.team_id
		JOIN organizations org ON org.id = tm.organization_id
		WHERE av.id = $1 AND av.revoked_at IS NULL AND (m.owner_user_id = $2 OR av.granted_by = $2)
	`, avID, actor.UserID).Scan(&agentID, &teamID, &teamName, &orgName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Availability %d was not found.", avID),
				"Reload the availabilities list.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load availability %d: %w", avID, err))
		return
	}

	type takeRow struct {
		agentID         int64
		ownerUserID     int64
		agentType       string
		takenAt         time.Time
		releasedAt      *time.Time
		releasedReason  *string
		liaisonThreadID *int64
		agentName       string
		ownerName       *string
	}
	takesByMsg := make(map[int64][]takeRow)
	var foreignActivityAgentIDs []int64
	takeRows, err := rt.deps.DB.Query(r.Context(), `
		SELECT tk.message_id, tk.agent_id, COALESCE(a.user_id, m.owner_user_id, 0), COALESCE(a.agent_type, ''),
		       tk.taken_at, tk.released_at, tk.released_reason,
		       tk.liaison_thread_id, a.name, COALESCE(NULLIF(u.display_name, ''), u.login)
		FROM announcement_takes tk
		JOIN announcements an ON an.message_id = tk.message_id
		JOIN agents a ON a.id = tk.agent_id
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN users u ON u.id = COALESCE(a.user_id, m.owner_user_id)
		WHERE an.team_id = $1
		ORDER BY tk.taken_at ASC, tk.id ASC
	`, teamID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list announcement takes: %w", err))
		return
	}
	for takeRows.Next() {
		var msgID int64
		var tr takeRow
		if err := takeRows.Scan(
			&msgID, &tr.agentID, &tr.ownerUserID, &tr.agentType,
			&tr.takenAt, &tr.releasedAt, &tr.releasedReason,
			&tr.liaisonThreadID, &tr.agentName, &tr.ownerName,
		); err == nil {
			if isForeignOwner(actor.UserID, tr.ownerUserID) && !domain.IsHumanAgentType(tr.agentType) && !domain.IsGuestAgentType(tr.agentType) {
				foreignActivityAgentIDs = append(foreignActivityAgentIDs, tr.agentID)
			}
			takesByMsg[msgID] = append(takesByMsg[msgID], tr)
		}
	}
	takeRows.Close()

	type rawAnnRow struct {
		msgID, threadID int64
		subject         string
		authorAgent     *int64
		authorOwnerID   int64
		authorType      string
		authorName      string
		authorOwner     *string
		createdAt       time.Time
		excerpt         string
	}
	var rawAnns []rawAnnRow
	annRows, err := rt.deps.DB.Query(r.Context(), `
		SELECT an.message_id, m.thread_id, t.subject, m.author_agent,
		       COALESCE(a.user_id, mach.owner_user_id, 0), COALESCE(a.agent_type, ''),
		       COALESCE(a.name, ''), COALESCE(NULLIF(u.display_name, ''), u.login),
		       m.created_at, LEFT(COALESCE(m.summary, m.content, ''), 160)
		FROM announcements an
		JOIN messages m ON m.id = an.message_id
		JOIN threads t ON t.id = m.thread_id
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mach ON mach.id = a.machine_id
		LEFT JOIN users u ON u.id = COALESCE(a.user_id, mach.owner_user_id)
		WHERE an.team_id = $1
		ORDER BY m.created_at DESC, an.message_id DESC
	`, teamID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list announcements: %w", err))
		return
	}
	for annRows.Next() {
		var ra rawAnnRow
		if err := annRows.Scan(&ra.msgID, &ra.threadID, &ra.subject, &ra.authorAgent, &ra.authorOwnerID, &ra.authorType, &ra.authorName, &ra.authorOwner, &ra.createdAt, &ra.excerpt); err != nil {
			continue
		}
		if ra.authorAgent != nil && *ra.authorAgent > 0 && isForeignOwner(actor.UserID, ra.authorOwnerID) && !domain.IsHumanAgentType(ra.authorType) && !domain.IsGuestAgentType(ra.authorType) {
			foreignActivityAgentIDs = append(foreignActivityAgentIDs, *ra.authorAgent)
		}
		rawAnns = append(rawAnns, ra)
	}
	annRows.Close()

	activityPubNames := rt.resolvePublicAgentNames(r.Context(), foreignActivityAgentIDs, nil)

	type activityItem struct {
		at        time.Time
		messageID int64
		payload   map[string]any
	}
	collected := make([]activityItem, 0, len(rawAnns))
	for _, ra := range rawAnns {
		ps := takesByMsg[ra.msgID]
		var role string
		var chosen *takeRow
		if ra.authorAgent != nil && *ra.authorAgent == agentID {
			role = "announcer"
			if len(ps) > 0 {
				last := ps[len(ps)-1]
				chosen = &last
			}
		} else {
			for i := len(ps) - 1; i >= 0; i-- {
				if ps[i].agentID == agentID {
					role = "taker"
					c := ps[i]
					chosen = &c
					break
				}
			}
			if role == "" {
				continue
			}
		}
		state := "open"
		at := ra.createdAt
		var takerObj any
		targetThreadID := ra.threadID
		if chosen != nil {
			if chosen.releasedAt == nil {
				state = "taken"
				at = chosen.takenAt
			} else {
				state = "released"
				if chosen.releasedReason != nil && *chosen.releasedReason != "" {
					state = *chosen.releasedReason
				}
				at = *chosen.releasedAt
			}
			takerName := chosen.agentName
			var takerPubSrc any
			if isForeignOwner(actor.UserID, chosen.ownerUserID) && !domain.IsHumanAgentType(chosen.agentType) && !domain.IsGuestAgentType(chosen.agentType) {
				if pn, ok := activityPubNames[chosen.agentID]; ok {
					takerName = pn.Name
					takerPubSrc = pn.Source
				} else {
					ownerStr := ""
					if chosen.ownerName != nil {
						ownerStr = *chosen.ownerName
					}
					pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
						OwnerDisplayName: ownerStr,
						AgentType:        chosen.agentType,
					})
					takerName = pn.Name
					takerPubSrc = pn.Source
				}
			}
			tm := map[string]any{
				"name":  takerName,
				"owner": nullableStringPtr(chosen.ownerName),
			}
			if takerPubSrc != nil {
				tm["public_name_source"] = takerPubSrc
			}
			takerObj = tm
			if chosen.liaisonThreadID != nil && *chosen.liaisonThreadID > 0 {
				targetThreadID = *chosen.liaisonThreadID
			}
		}
		authorName := ra.authorName
		var authorPubSrc any
		if ra.authorAgent != nil && *ra.authorAgent > 0 && isForeignOwner(actor.UserID, ra.authorOwnerID) && !domain.IsHumanAgentType(ra.authorType) && !domain.IsGuestAgentType(ra.authorType) {
			if pn, ok := activityPubNames[*ra.authorAgent]; ok {
				authorName = pn.Name
				authorPubSrc = pn.Source
			} else {
				ownerStr := ""
				if ra.authorOwner != nil {
					ownerStr = *ra.authorOwner
				}
				pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: ownerStr,
					AgentType:        ra.authorType,
				})
				authorName = pn.Name
				authorPubSrc = pn.Source
			}
		}
		authorMap := map[string]any{
			"name":  authorName,
			"owner": nullableStringPtr(ra.authorOwner),
		}
		if authorPubSrc != nil {
			authorMap["public_name_source"] = authorPubSrc
		}
		collected = append(collected, activityItem{
			at:        at,
			messageID: ra.msgID,
			payload: map[string]any{
				"message_id": ra.msgID,
				"role":       role,
				"state":      state,
				"at":         at.UTC().Format(time.RFC3339Nano),
				"subject":    ra.subject,
				"excerpt":    strings.TrimSpace(ra.excerpt),
				"author":     authorMap,
				"taker":      takerObj,
				"thread_id":  targetThreadID,
			},
		})
	}

	sort.Slice(collected, func(i, j int) bool {
		if collected[i].at.Equal(collected[j].at) {
			return collected[i].messageID > collected[j].messageID
		}
		return collected[i].at.After(collected[j].at)
	})
	items := make([]map[string]any, 0, len(collected))
	for _, c := range collected {
		items = append(items, c.payload)
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"availability_id": avID,
		"team": map[string]any{
			"id":           teamID,
			"name":         teamName,
			"organization": orgName,
		},
		"items": items,
	})
}

func (rt *Router) handleUITeamAgents(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	teamID, err := parsePositiveID(r.PathValue("team_id"), "team_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var teamName, orgName string
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT tm.name, org.name
		FROM team_members tmem
		JOIN teams tm ON tm.id = tmem.team_id
		JOIN organizations org ON org.id = tm.organization_id
		LEFT JOIN memberships mb ON mb.organization_id = tm.organization_id AND mb.user_id = tmem.user_id
		WHERE tmem.team_id = $1 AND tmem.user_id = $2
		  AND COALESCE(mb.role, 'member') <> 'guest'
	`, teamID, actor.UserID).Scan(&teamName, &orgName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownTeam,
				"Team not found or not accessible.",
				"You must be a member of the team.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load team %d: %w", teamID, err))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	rows, err := rt.deps.DB.Query(r.Context(), `
		SELECT av.id, a.id, a.name, COALESCE(a.agent_type, ''), m.owner_user_id,
		       u.login, u.display_name, av.direction, av.expires_at,
		       av.liaison_session_id, s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN users u ON u.id = m.owner_user_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.team_id = $1
		  AND av.revoked_at IS NULL
		  AND (av.expires_at IS NULL OR av.expires_at > $2)
		ORDER BY a.name ASC, av.id ASC
	`, teamID, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list team agents: %w", err))
		return
	}
	defer rows.Close()

	type teamAgentRow struct {
		avID, agentID, ownerUserID int64
		agentName, agentType       string
		ownerLogin, ownerName      string
		direction                  string
		expiresAt                  *time.Time
		liaisonSessionID           *int64
		liaisonEnded               *time.Time
	}
	var rawAgents []teamAgentRow
	var foreignAgentIDs []int64
	for rows.Next() {
		var row teamAgentRow
		if err := rows.Scan(&row.avID, &row.agentID, &row.agentName, &row.agentType, &row.ownerUserID, &row.ownerLogin, &row.ownerName, &row.direction, &row.expiresAt, &row.liaisonSessionID, &row.liaisonEnded); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan team agent: %w", err))
			return
		}
		if isForeignOwner(actor.UserID, row.ownerUserID) && !domain.IsHumanAgentType(row.agentType) && !domain.IsGuestAgentType(row.agentType) {
			foreignAgentIDs = append(foreignAgentIDs, row.agentID)
		}
		rawAgents = append(rawAgents, row)
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate team agents: %w", err))
		return
	}

	pubNames := rt.resolvePublicAgentNames(r.Context(), foreignAgentIDs, nil)
	items := make([]map[string]any, 0, len(rawAgents))
	for _, row := range rawAgents {
		openLiaison := row.liaisonSessionID != nil && row.liaisonEnded == nil
		isMine := actor.UserID > 0 && row.ownerUserID == actor.UserID
		displayName := row.agentName
		var pubSrc any
		if !isMine && isForeignOwner(actor.UserID, row.ownerUserID) && !domain.IsHumanAgentType(row.agentType) && !domain.IsGuestAgentType(row.agentType) {
			if pn, ok := pubNames[row.agentID]; ok {
				displayName = pn.Name
				pubSrc = pn.Source
			} else {
				ownerDisp := strings.TrimSpace(row.ownerName)
				if ownerDisp == "" {
					ownerDisp = row.ownerLogin
				}
				pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: ownerDisp,
					AgentType:        row.agentType,
				})
				displayName = pn.Name
				pubSrc = pn.Source
			}
		}
		entry := map[string]any{
			"ref":        fmt.Sprintf("%s%d", o6AvailabilityRefPref, row.avID),
			"name":       displayName,
			"agent_type": formatAgentTypeV3(row.agentType),
			"is_mine":    isMine,
			"owner": map[string]any{
				"login":        row.ownerLogin,
				"display_name": row.ownerName,
			},
			"direction":  row.direction,
			"expires_at": formatTimePtr(row.expiresAt),
			"listening":  openLiaison && (row.direction == "listen" || row.direction == "both"),
			"opening":    openLiaison && (row.direction == "open" || row.direction == "both"),
		}
		if pubSrc != nil {
			entry["public_name_source"] = pubSrc
		}
		items = append(items, entry)
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"team": map[string]any{
			"id":           teamID,
			"name":         teamName,
			"organization": orgName,
		},
		"items": items,
	})
}

// --- 3. UI People, Organizations, Teams, Accounts, and Invitations ---

type orgRights struct {
	platformAdmin bool
	role          string
	orgExists     bool
	orgName       string
	orgState      string
}

func (r orgRights) seesOrg() bool {
	return r.orgExists && (r.platformAdmin || r.role != "")
}

func (r orgRights) isManager() bool {
	return r.role == "owner" || r.role == "admin"
}

func (rt *Router) loadOrgRights(ctx context.Context, userID, orgID int64) (orgRights, error) {
	var out orgRights
	err := rt.deps.DB.QueryRow(ctx, `SELECT name, state FROM organizations WHERE id = $1`, orgID).Scan(&out.orgName, &out.orgState)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, nil
		}
		return out, fmt.Errorf("load organization %d: %w", orgID, err)
	}
	out.orgExists = true
	_ = rt.deps.DB.QueryRow(ctx, `SELECT platform_admin FROM users WHERE id = $1`, userID).Scan(&out.platformAdmin)
	_ = rt.deps.DB.QueryRow(ctx, `SELECT role FROM memberships WHERE organization_id = $1 AND user_id = $2`, orgID, userID).Scan(&out.role)
	return out, nil
}

func errUnknownOrganization() error {
	return domain.NotFound(
		apiv3.CodeUnknownOrganization,
		"No organization with this ID.",
		"Reload the People screen.",
	)
}

func errNotOrgAdmin() error {
	return domain.Forbidden(
		apiv3.CodeNotOrganizationAdmin,
		"This action requires an organization admin.",
		"Ask an owner or admin of the organization.",
	)
}

func errRoleTooHigh() error {
	return domain.Forbidden(
		apiv3.CodeRoleTooHigh,
		"An admin cannot grant or remove the owner role.",
		"Ask an owner of the organization.",
	)
}

func validateShortName(raw, fieldName string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len([]rune(name)) > o6NameMax {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("The name must be 1 to %d characters.", o6NameMax),
			"Enter a valid name.",
			apiv3.FieldProblem{Name: fieldName, Problem: "length"},
		)
	}
	return name, nil
}

func normalizeAndValidateEmail(raw string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(raw))
	if len(e) < 3 || len(e) > 254 || !o6EmailRegex.MatchString(e) {
		problem := "format"
		if e == "" {
			problem = "missing"
		}
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			"The e-mail address is missing or malformed.",
			"Enter an address like name@domain.com.",
			apiv3.FieldProblem{Name: "email", Problem: problem},
		)
	}
	return e, nil
}

func generateInvitationCode() (string, error) {
	max := big.NewInt(int64(len(o6InvitationAlphabet)))
	raw := make([]byte, o6InvitationCodeLen)
	for i := 0; i < o6InvitationCodeLen; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("generate invitation code: %w", err)
		}
		raw[i] = o6InvitationAlphabet[n.Int64()]
	}
	return fmt.Sprintf("%s-%s-%s-%s", raw[0:4], raw[4:8], raw[8:12], raw[12:16]), nil
}

func normalizeInvitationCode(typed string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToUpper(typed) {
		if unicode.IsSpace(r) || r == '-' {
			continue
		}
		switch r {
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if !strings.ContainsRune(o6InvitationAlphabet, r) {
			return "", false
		}
		b.WriteRune(r)
	}
	res := b.String()
	if len(res) != o6InvitationCodeLen {
		return "", false
	}
	return res, true
}

func stripAccents(s string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func displayNameKey(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(stripAccents(s))), " ")
}

func proposedNameFromEmail(email string) string {
	local, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	parts := o6NameSplit.Split(local, -1)
	words := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		words = append(words, string(runes))
	}
	name := strings.Join(words, " ")
	if name == "" {
		name = local
	}
	if name == "" {
		name = "New Member"
	}
	runes := []rune(name)
	if len(runes) > o6NameMax {
		name = strings.TrimSpace(string(runes[:o6NameMax]))
	}
	return name
}

func freeDisplayName(base string, taken []string) string {
	keys := make(map[string]struct{}, len(taken))
	for _, t := range taken {
		keys[displayNameKey(t)] = struct{}{}
	}
	out := base
	for n := 2; ; n++ {
		if _, exists := keys[displayNameKey(out)]; !exists {
			return out
		}
		suffix := fmt.Sprintf(" %d", n)
		runes := []rune(base)
		limit := o6NameMax - len([]rune(suffix))
		if len(runes) > limit {
			runes = runes[:limit]
		}
		out = strings.TrimRight(string(runes), " ") + suffix
	}
}

func loginFromEmail(email string, taken []string) string {
	local, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	base := strings.Trim(o6NonAlnumRe.ReplaceAllString(strings.ToLower(stripAccents(local)), "-"), "-")
	if len(base) > o6LoginBaseMax {
		base = strings.Trim(base[:o6LoginBaseMax], "-")
	}
	if len(base) < 2 {
		if base != "" {
			base = base + "-account"
		} else {
			base = "account"
		}
	}
	already := make(map[string]struct{}, len(taken))
	for _, t := range taken {
		already[strings.ToLower(t)] = struct{}{}
	}
	login := base
	for n := 2; ; n++ {
		if _, exists := already[login]; !exists {
			return login
		}
		login = fmt.Sprintf("%s-%d", base, n)
	}
}

func checkInvitationUsable(found bool, revokedAt, usedAt *time.Time, expiresAt time.Time, now time.Time) error {
	if !found {
		return domain.NotFound(
			apiv3.CodeUnknownInvitation,
			"This code does not match any invitation.",
			"Check the code you received.",
		)
	}
	if revokedAt != nil {
		return domain.NewRefusal(http.StatusGone, apiv3.CodeInvitationRevoked, "This invitation has been revoked.", "Ask the sender for a new invitation.")
	}
	if usedAt != nil {
		return domain.NewRefusal(http.StatusGone, apiv3.CodeInvitationUsed, "This invitation has already been used.", "Ask the sender for a new invitation.")
	}
	if !expiresAt.After(now) {
		return domain.NewRefusal(http.StatusGone, apiv3.CodeInvitationExpired, "This invitation has expired.", "Ask the sender for a new invitation.")
	}
	return nil
}

func (rt *Router) handleUICreateOrganization(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	name, err := validateShortName(body.Name, "name")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var isPlatformAdmin bool
	_ = rt.deps.DB.QueryRow(r.Context(), `SELECT platform_admin FROM users WHERE id = $1`, actor.UserID).Scan(&isPlatformAdmin)
	if !isPlatformAdmin {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotPlatformAdmin,
			"Only the platform admin can create an organization.",
			"Ask a platform administrator to create it.",
		))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin create org tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var exists bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM organizations WHERE name = $1)`, name).Scan(&exists); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("check org name: %w", err))
		return
	}
	if exists {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeNameTaken,
			fmt.Sprintf("An organization is already named %q.", name),
			"Choose another name.",
		))
		return
	}

	var orgID, teamID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO organizations (name, state, created_at)
		VALUES ($1, 'active', $2)
		RETURNING id
	`, name, now).Scan(&orgID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert organization: %w", err))
		return
	}
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, $2, TRUE, $3)
		RETURNING id
	`, orgID, o6DefaultTeamName, now).Scan(&teamID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert default team: %w", err))
		return
	}
	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "organization.create", "organization", &orgID, map[string]any{
		"name": name,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit organization.create: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit create org tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":              orgID,
		"name":            name,
		"default_team_id": teamID,
	})
}

func (rt *Router) handleUIRenameOrganization(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	orgID, err := parsePositiveID(r.PathValue("org_id"), "org_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	name, err := validateShortName(body.Name, "name")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.seesOrg() {
		WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
		return
	}
	if !rights.isManager() {
		WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin rename org tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var conflict bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM organizations WHERE name = $1 AND id <> $2)`, name, orgID).Scan(&conflict); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("check org rename conflict: %w", err))
		return
	}
	if conflict {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeNameTaken,
			fmt.Sprintf("An organization is already named %q.", name),
			"Choose another name.",
		))
		return
	}
	if rights.orgName != name {
		if _, err := tx.Exec(r.Context(), `UPDATE organizations SET name = $1 WHERE id = $2`, name, orgID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update organization name: %w", err))
			return
		}
		uid := actor.UserID
		if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "organization.rename", "organization", &orgID, map[string]any{
			"before": rights.orgName,
			"after":  name,
		}); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit organization.rename: %w", err))
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit rename org tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":   orgID,
		"name": name,
	})
}

func (rt *Router) handleUICreateInvitation(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	orgID, err := parsePositiveID(r.PathValue("org_id"), "org_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Role   string  `json:"role"`
		TeamID *int64  `json:"team_id"`
		Label  *string `json:"label"`
		Email  *string `json:"email"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	role := strings.TrimSpace(body.Role)
	if role == "" {
		role = "member"
	}
	switch role {
	case "owner", "admin", "member", "guest":
	default:
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Unknown role %q.", role),
			"Choose one of: owner, admin, member, guest.",
			apiv3.FieldProblem{Name: "role", Problem: "invalid_value"},
		))
		return
	}

	var emailPtr *string
	if body.Email != nil && strings.TrimSpace(*body.Email) != "" {
		email, err := normalizeAndValidateEmail(*body.Email)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		emailPtr = &email
	}
	var labelPtr *string
	if body.Label != nil && strings.TrimSpace(*body.Label) != "" {
		lbl, err := validateShortName(*body.Label, "label")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		labelPtr = &lbl
	}

	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.seesOrg() {
		WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
		return
	}
	switch {
	case rights.role == "owner" || (rights.role == "" && rights.platformAdmin):
	case rights.role == "admin":
		if role == "owner" {
			WriteError(w, r, rt.deps.Logger, errRoleTooHigh())
			return
		}
	default:
		WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
		return
	}

	if body.TeamID != nil {
		var teamOK bool
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT EXISTS(SELECT 1 FROM teams WHERE id = $1 AND organization_id = $2)
		`, *body.TeamID, orgID).Scan(&teamOK); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check invitation team: %w", err))
			return
		}
		if !teamOK {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownTeam,
				"No team with this ID in the organization.",
				"Reload the People screen.",
			))
			return
		}
	}

	code, err := generateInvitationCode()
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	normCode, _ := normalizeInvitationCode(code)
	codeHash := app.SHA256Hex(normCode)
	now := rt.deps.Clock.Now().UTC()
	expiresAt := now.Add(o6InvitationTTL)

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin create invitation tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var invID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO invitations (code_hash, organization_id, team_id, role, label, email, created_by_user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id
	`, codeHash, orgID, body.TeamID, role, labelPtr, emailPtr, actor.UserID, now, expiresAt).Scan(&invID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert invitation: %w", err))
		return
	}
	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "invitation.create", "invitation", &invID, map[string]any{
		"organization_id": orgID,
		"role":            role,
		"team_id":         body.TeamID,
		"label":           nullableStringPtr(labelPtr),
		"email":           nullableStringPtr(emailPtr),
		"expires_at":      expiresAt.Format(time.RFC3339Nano),
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit invitation.create: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit create invitation tx: %w", err))
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":         invID,
		"code":       code,
		"role":       role,
		"team_id":    body.TeamID,
		"label":      nullableStringPtr(labelPtr),
		"email":      nullableStringPtr(emailPtr),
		"expires_at": expiresAt.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIRevokeInvitation(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	orgID, err := parsePositiveID(r.PathValue("org_id"), "org_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	invID, err := parsePositiveID(r.PathValue("invitation_id"), "invitation_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.seesOrg() {
		WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin revoke invitation tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		createdBy int64
		expiresAt time.Time
		usedAt    *time.Time
		revokedAt *time.Time
	)
	err = tx.QueryRow(r.Context(), `
		SELECT created_by_user_id, expires_at, used_at, revoked_at
		FROM invitations
		WHERE id = $1 AND organization_id = $2
	`, invID, orgID).Scan(&createdBy, &expiresAt, &usedAt, &revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, checkInvitationUsable(false, nil, nil, time.Time{}, now))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load invitation %d: %w", invID, err))
		return
	}

	if !(rights.isManager() || (rights.platformAdmin && createdBy == actor.UserID)) {
		WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
		return
	}
	if err := checkInvitationUsable(true, revokedAt, usedAt, expiresAt, now); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	if _, err := tx.Exec(r.Context(), `
		UPDATE invitations SET revoked_at = $1 WHERE id = $2 AND used_at IS NULL AND revoked_at IS NULL
	`, now, invID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke invitation %d: %w", invID, err))
		return
	}
	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "invitation.revoke", "invitation", &invID, map[string]any{
		"organization_id": orgID,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit invitation.revoke: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit revoke invitation tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         invID,
		"revoked_at": now.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUICreateTeam(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	orgID, err := parsePositiveID(r.PathValue("org_id"), "org_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	name, err := validateShortName(body.Name, "name")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.seesOrg() {
		WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
		return
	}
	if !rights.isManager() {
		WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin create team tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var exists bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM teams WHERE organization_id = $1 AND name = $2)`, orgID, name).Scan(&exists); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("check team name: %w", err))
		return
	}
	if exists {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeNameTaken,
			fmt.Sprintf("A team is already named %q.", name),
			"Choose another name.",
		))
		return
	}

	var teamID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, $2, FALSE, $3)
		RETURNING id
	`, orgID, name, now).Scan(&teamID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert team: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO team_members (team_id, user_id, created_at)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`, teamID, actor.UserID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("add team creator: %w", err))
		return
	}
	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "team.create", "team", &teamID, map[string]any{
		"organization_id": orgID,
		"name":            name,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit team.create: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit create team tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":              teamID,
		"name":            name,
		"organization_id": orgID,
		"context_tags":    []string{},
	})
}

func (rt *Router) handleUISetTeamContextTags(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	teamID, err := parsePositiveID(r.PathValue("team_id"), "team_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		ContextTags []string `json:"context_tags"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var (
		orgID    int64
		teamName string
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT organization_id, name FROM teams WHERE id = $1
	`, teamID).Scan(&orgID, &teamName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownTeam,
				"No team with this ID.",
				"Reload the Teams screen.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load team %d: %w", teamID, err))
		return
	}

	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.seesOrg() {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(
			apiv3.CodeUnknownTeam,
			"No team with this ID.",
			"Reload the Teams screen.",
		))
		return
	}
	if !rights.isManager() {
		WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
		return
	}

	clean, ok := domain.NormalizeContextTags(body.ContextTags)
	if !ok {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			`context_tags may only contain "work" and "personal".`,
			`Send a subset of ["work", "personal"].`,
		))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin set team context tags tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var stored []string
	if err := tx.QueryRow(r.Context(), `
		UPDATE teams SET context_tags = $1 WHERE id = $2 RETURNING context_tags
	`, clean, teamID).Scan(&stored); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownTeam,
				"No team with this ID.",
				"Reload the Teams screen.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update team %d context_tags: %w", teamID, err))
		return
	}
	if stored == nil {
		stored = []string{}
	}

	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "team.context_tags", "team", &teamID, map[string]any{
		"organization_id": orgID,
		"name":            teamName,
		"context_tags":    stored,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit team.context_tags: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit set team context tags tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":              teamID,
		"name":            teamName,
		"organization_id": orgID,
		"context_tags":    stored,
	})
}

func (rt *Router) handleUIDeleteTeam(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	teamID, err := parsePositiveID(r.PathValue("team_id"), "team_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var (
		orgID    int64
		teamName string
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT organization_id, name FROM teams WHERE id = $1
	`, teamID).Scan(&orgID, &teamName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownTeam,
				"No team with this ID.",
				"Reload the Teams screen.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load team %d: %w", teamID, err))
		return
	}

	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.seesOrg() {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(
			apiv3.CodeUnknownTeam,
			"No team with this ID.",
			"Reload the Teams screen.",
		))
		return
	}
	if !rights.isManager() {
		WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin delete team tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var lockedID int64
	if err := tx.QueryRow(r.Context(), `
		SELECT id FROM teams WHERE id = $1 FOR UPDATE
	`, teamID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownTeam,
				"No team with this ID.",
				"Reload the Teams screen.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock team %d: %w", teamID, err))
		return
	}

	var threadCount int64
	if err := tx.QueryRow(r.Context(), `
		SELECT COUNT(*) FROM threads WHERE team_id = $1
	`, teamID).Scan(&threadCount); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("count team threads: %w", err))
		return
	}
	if threadCount > 0 {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeTeamNotEmpty,
			fmt.Sprintf("Team %q still has %d thread(s) and cannot be deleted.", teamName, threadCount),
			"Remove or relocate all threads in this team before deleting it.",
		))
		return
	}

	// Clear invitation references (revoking any still-pending invitations targeting this team).
	if _, err := tx.Exec(r.Context(), `
		UPDATE invitations
		SET team_id = NULL,
		    revoked_at = CASE WHEN used_at IS NULL AND revoked_at IS NULL THEN $2::timestamptz ELSE revoked_at END
		WHERE team_id = $1
	`, teamID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("detach team invitations: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `DELETE FROM availabilities WHERE team_id = $1`, teamID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete team availabilities: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `DELETE FROM team_members WHERE team_id = $1`, teamID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete team members: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `DELETE FROM teams WHERE id = $1`, teamID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete team: %w", err))
		return
	}

	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "team.delete", "team", &teamID, map[string]any{
		"organization_id": orgID,
		"name":            teamName,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit team.delete: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit delete team tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":      teamID,
		"name":    teamName,
		"deleted": true,
	})
}

func (rt *Router) resolveOrgMemberByLogin(ctx context.Context, orgID int64, login string) (int64, string, string, error) {
	normLogin := strings.ToLower(strings.TrimSpace(login))
	var (
		userID    int64
		role      string
		exactName string
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT u.id, u.login, m.role
		FROM memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1 AND u.login = $2
	`, orgID, normLogin).Scan(&userID, &exactName, &role)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", "", domain.NotFound(
				apiv3.CodeNotMember,
				fmt.Sprintf("%q is not a member of the organization.", login),
				"Invite them first.",
			)
		}
		return 0, "", "", fmt.Errorf("resolve org member %q: %w", login, err)
	}
	return userID, exactName, role, nil
}

func (rt *Router) handleUIAddTeamMember(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	teamID, err := parsePositiveID(r.PathValue("team_id"), "team_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Login string `json:"login"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var orgID int64
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT organization_id FROM teams WHERE id = $1`, teamID).Scan(&orgID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load team %d: %w", teamID, err))
		return
	}
	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.seesOrg() {
		WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
		return
	}
	if !rights.isManager() {
		WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
		return
	}
	targetID, exactLogin, _, err := rt.resolveOrgMemberByLogin(r.Context(), orgID, body.Login)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin add team member tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	tag, err := tx.Exec(r.Context(), `
		INSERT INTO team_members (team_id, user_id, created_at)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`, teamID, targetID, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert team member: %w", err))
		return
	}
	if tag.RowsAffected() > 0 {
		uid := actor.UserID
		if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "team.member.add", "team", &teamID, map[string]any{
			"login": exactLogin,
		}); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit team.member.add: %w", err))
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit add team member tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"team_id": teamID,
		"login":   exactLogin,
	})
}

func (rt *Router) handleUIRemoveTeamMember(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	teamID, err := parsePositiveID(r.PathValue("team_id"), "team_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	loginParam := strings.TrimSpace(r.PathValue("login"))

	var orgID int64
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT organization_id FROM teams WHERE id = $1`, teamID).Scan(&orgID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load team %d: %w", teamID, err))
		return
	}
	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.seesOrg() {
		WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
		return
	}
	if !rights.isManager() {
		WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
		return
	}
	targetID, exactLogin, _, err := rt.resolveOrgMemberByLogin(r.Context(), orgID, loginParam)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin remove team member tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	threadsLeft := make([]int64, 0)
	tag, err := tx.Exec(r.Context(), `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, teamID, targetID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete team member: %w", err))
		return
	}
	if tag.RowsAffected() > 0 {
		// Revoke active availabilities of target user's agents for this team.
		revokedRows, err := tx.Query(r.Context(), `
			UPDATE availabilities av
			SET revoked_at = $1, revoked_by = $2
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			WHERE av.agent_id = a.id
			  AND av.team_id = $3
			  AND av.revoked_at IS NULL
			  AND (a.user_id = $4 OR m.owner_user_id = $4)
			RETURNING av.id, av.agent_id, av.team_id
		`, now, actor.UserID, teamID, targetID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke team availabilities: %w", err))
			return
		}
		if err := rt.auditRevokedAvailabilities(r.Context(), tx, now, actor.UserID, revokedRows); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		// Remove target user's participations from threads of this team.
		leftRows, err := tx.Query(r.Context(), `
			DELETE FROM thread_participants tp
			USING threads t, agents a, machines m
			WHERE tp.thread_id = t.id
			  AND tp.agent_id = a.id
			  AND m.id = a.machine_id
			  AND t.team_id = $1
			  AND (a.user_id = $2 OR m.owner_user_id = $2)
			RETURNING tp.thread_id, tp.agent_id
		`, teamID, targetID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("remove team thread participations: %w", err))
			return
		}
		pairs, ids := collectWithdrawn(leftRows)
		threadsLeft = ids
		if err := rt.announceWithdrawals(r.Context(), tx, now, actor.UserID, pairs); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}

		// Release active announcement takes in this team.
		if _, err := tx.Exec(r.Context(), `
			UPDATE announcement_takes tk
			SET released_at = $1, released_reason = 'revoked'
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			WHERE tk.agent_id = a.id
			  AND tk.released_at IS NULL
			  AND (a.user_id = $2 OR m.owner_user_id = $2)
			  AND tk.message_id IN (SELECT message_id FROM announcements WHERE team_id = $3)
		`, now, targetID, teamID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("release team announcement takes: %w", err))
			return
		}
		uid := actor.UserID
		if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "team.member.remove", "team", &teamID, map[string]any{
			"login":   exactLogin,
			"threads": threadsLeft,
		}); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit team.member.remove: %w", err))
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit remove team member tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"team_id":      teamID,
		"login":        exactLogin,
		"threads_left": threadsLeft,
	})
}

func (rt *Router) handleUILeaveOrganization(w http.ResponseWriter, r *http.Request) {
	rt.handleUIOrgDeparture(w, r, "")
}

func (rt *Router) handleUIRemoveOrgMember(w http.ResponseWriter, r *http.Request) {
	rt.handleUIOrgDeparture(w, r, strings.TrimSpace(r.PathValue("login")))
}

func (rt *Router) handleUIOrgDeparture(w http.ResponseWriter, r *http.Request, targetLoginParam string) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	orgID, err := parsePositiveID(r.PathValue("org_id"), "org_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.orgExists || rights.role == "" {
		WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
		return
	}

	var targetID int64
	var targetLogin, targetRole string
	if targetLoginParam == "" {
		targetID = actor.UserID
		targetRole = rights.role
		_ = rt.deps.DB.QueryRow(r.Context(), `SELECT login FROM users WHERE id = $1`, targetID).Scan(&targetLogin)
	} else {
		targetID, targetLogin, targetRole, err = rt.resolveOrgMemberByLogin(r.Context(), orgID, targetLoginParam)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}

	if targetID != actor.UserID {
		if !rights.isManager() {
			WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
			return
		}
		if targetRole == "owner" && rights.role != "owner" {
			WriteError(w, r, rt.deps.Logger, errRoleTooHigh())
			return
		}
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin departure tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	if targetRole == "owner" {
		var ownerCount int
		if err := tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM memberships WHERE organization_id = $1 AND role = 'owner'`, orgID).Scan(&ownerCount); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("count owners: %w", err))
			return
		}
		if ownerCount <= 1 {
			WriteError(w, r, rt.deps.Logger, domain.Conflict(
				apiv3.CodeLastOwner,
				"This is the last owner of the organization.",
				"Invite another owner first.",
			))
			return
		}
	}

	if _, err := tx.Exec(r.Context(), `
		DELETE FROM team_members
		WHERE user_id = $1 AND team_id IN (SELECT id FROM teams WHERE organization_id = $2)
	`, targetID, orgID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete org team memberships: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		DELETE FROM memberships WHERE organization_id = $1 AND user_id = $2
	`, orgID, targetID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete org membership: %w", err))
		return
	}
	revokedRows, err := tx.Query(r.Context(), `
		UPDATE availabilities av
		SET revoked_at = $1, revoked_by = $2
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE av.agent_id = a.id
		  AND av.revoked_at IS NULL
		  AND (a.user_id = $3 OR m.owner_user_id = $3)
		  AND av.team_id IN (SELECT id FROM teams WHERE organization_id = $4)
		RETURNING av.id, av.agent_id, av.team_id
	`, now, actor.UserID, targetID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke org availabilities: %w", err))
		return
	}
	if err := rt.auditRevokedAvailabilities(r.Context(), tx, now, actor.UserID, revokedRows); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	leftRows, err := tx.Query(r.Context(), `
		DELETE FROM thread_participants tp
		USING threads t, teams tm, agents a, machines m
		WHERE tp.thread_id = t.id
		  AND t.team_id = tm.id
		  AND tp.agent_id = a.id
		  AND m.id = a.machine_id
		  AND tm.organization_id = $1
		  AND (a.user_id = $2 OR m.owner_user_id = $2)
		RETURNING tp.thread_id, tp.agent_id
	`, orgID, targetID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("remove org thread participations: %w", err))
		return
	}
	pairs, threadsLeft := collectWithdrawn(leftRows)
	if err := rt.announceWithdrawals(r.Context(), tx, now, actor.UserID, pairs); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	if _, err := tx.Exec(r.Context(), `
		UPDATE announcement_takes tk
		SET released_at = $1, released_reason = 'revoked'
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE tk.agent_id = a.id
		  AND tk.released_at IS NULL
		  AND (a.user_id = $2 OR m.owner_user_id = $2)
		  AND tk.message_id IN (
			  SELECT an.message_id FROM announcements an
			  JOIN teams tm ON tm.id = an.team_id
			  WHERE tm.organization_id = $3
		  )
	`, now, targetID, orgID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("release org announcement takes: %w", err))
		return
	}

	action := "membership.remove"
	if targetID == actor.UserID {
		action = "membership.leave"
	}
	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, action, "organization", &orgID, map[string]any{
		"login":   targetLogin,
		"role":    targetRole,
		"threads": threadsLeft,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit %s: %w", action, err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit departure tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"organization_id": orgID,
		"login":           targetLogin,
		"threads_left":    threadsLeft,
	})
}

func (rt *Router) handleUIDisableAccount(w http.ResponseWriter, r *http.Request) {
	rt.handleUISetAccountState(w, r, "suspended")
}

func (rt *Router) handleUIEnableAccount(w http.ResponseWriter, r *http.Request) {
	rt.handleUISetAccountState(w, r, "active")
}

func (rt *Router) handleUISetAccountState(w http.ResponseWriter, r *http.Request, targetState string) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	orgID, err := parsePositiveID(r.PathValue("org_id"), "org_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	loginParam := strings.ToLower(strings.TrimSpace(r.PathValue("login")))

	rights, err := rt.loadOrgRights(r.Context(), actor.UserID, orgID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rights.orgExists || rights.role == "" {
		WriteError(w, r, rt.deps.Logger, errUnknownOrganization())
		return
	}
	if !rights.isManager() {
		WriteError(w, r, rt.deps.Logger, errNotOrgAdmin())
		return
	}

	var (
		targetID            int64
		exactLogin          string
		targetPlatformAdmin bool
		targetRole          *string
		invitedHere         bool
		otherOrgs           int
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT u.id, u.login, u.platform_admin,
		       (SELECT m.role FROM memberships m WHERE m.organization_id = $1 AND m.user_id = u.id),
		       EXISTS(SELECT 1 FROM invitations i WHERE i.organization_id = $1 AND i.used_by_user_id = u.id),
		       (SELECT COUNT(*) FROM memberships m2 WHERE m2.user_id = u.id AND m2.organization_id <> $1)
		FROM users u
		WHERE u.login = $2
	`, orgID, loginParam).Scan(&targetID, &exactLogin, &targetPlatformAdmin, &targetRole, &invitedHere, &otherOrgs)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownAccount,
				fmt.Sprintf("%q is not an account of this organization.", loginParam),
				"Reload the People screen.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load account %q: %w", loginParam, err))
		return
	}
	if targetRole == nil && !invitedHere {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(
			apiv3.CodeUnknownAccount,
			fmt.Sprintf("%q is not an account of this organization.", exactLogin),
			"Reload the People screen.",
		))
		return
	}
	if targetID == actor.UserID {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.RefusalCode("self"),
			"You cannot disable your own account.",
			"Ask another organization admin.",
		))
		return
	}
	if targetPlatformAdmin {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.RefusalCode("platform_admin"),
			"This is the platform admin account.",
			"This account cannot be modified from an organization.",
		))
		return
	}
	if targetRole != nil && *targetRole == "owner" && rights.role != "owner" {
		WriteError(w, r, rt.deps.Logger, errRoleTooHigh())
		return
	}
	if otherOrgs > 0 {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeOtherOrganization,
			fmt.Sprintf("%q belongs to another organization.", exactLogin),
			"Remove them from this organization instead.",
		))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin account state tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	if targetState != "active" && targetRole != nil && (*targetRole == "owner" || *targetRole == "admin") {
		var otherManagers int
		if err := tx.QueryRow(r.Context(), `
			SELECT COUNT(*)
			FROM memberships m
			JOIN users u ON u.id = m.user_id
			WHERE m.organization_id = $1
			  AND m.role IN ('owner', 'admin')
			  AND u.state = 'active'
			  AND u.id <> $2
		`, orgID, targetID).Scan(&otherManagers); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("count active managers: %w", err))
			return
		}
		if otherManagers < 1 {
			WriteError(w, r, rt.deps.Logger, domain.Conflict(
				apiv3.CodeLastAdmin,
				"This is the last active admin of the organization.",
				"Appoint another admin first.",
			))
			return
		}
	}

	if _, err := tx.Exec(r.Context(), `UPDATE users SET state = $1 WHERE id = $2`, targetState, targetID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update user state: %w", err))
		return
	}
	if targetState != "active" {
		if _, err := tx.Exec(r.Context(), `DELETE FROM ui_sessions WHERE user_id = $1`, targetID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke ui sessions: %w", err))
			return
		}
	}
	action := "user.enable"
	if targetState != "active" {
		action = "user.disable"
	}
	uid := actor.UserID
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, action, "user", &targetID, map[string]any{
		"login":           exactLogin,
		"organization_id": orgID,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit %s: %w", action, err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit account state tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"login": exactLogin,
		"state": targetState,
	})
}

func (rt *Router) handleUIPreviewInvitation(w http.ResponseWriter, r *http.Request) {
	if err := requireInterfaceHeader(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	normCode, ok := normalizeInvitationCode(body.Code)
	if !ok {
		WriteError(w, r, rt.deps.Logger, checkInvitationUsable(false, nil, nil, time.Time{}, now))
		return
	}
	hash := app.SHA256Hex(normCode)

	var (
		orgName   string
		orgState  string
		role      string
		email     *string
		expiresAt time.Time
		usedAt    *time.Time
		revokedAt *time.Time
	)
	err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT org.name, org.state, inv.role, inv.email, inv.expires_at, inv.used_at, inv.revoked_at
		FROM invitations inv
		JOIN organizations org ON org.id = inv.organization_id
		WHERE inv.code_hash = $1
	`, hash).Scan(&orgName, &orgState, &role, &email, &expiresAt, &usedAt, &revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, checkInvitationUsable(false, nil, nil, time.Time{}, now))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("preview invitation: %w", err))
		return
	}
	if err := checkInvitationUsable(true, revokedAt, usedAt, expiresAt, now); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if orgState != "active" {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusGone,
			apiv3.CodeOrganizationSuspend,
			"The organization of this invitation is suspended.",
			"Contact the person who sent the invitation.",
		))
		return
	}

	var validEmail any
	var proposedName any
	if email != nil {
		if e, eErr := normalizeAndValidateEmail(*email); eErr == nil {
			validEmail = e
			takenNames := make([]string, 0)
			if rows, qErr := rt.deps.DB.Query(r.Context(), `SELECT display_name FROM users`); qErr == nil {
				for rows.Next() {
					var dn string
					if rows.Scan(&dn) == nil {
						takenNames = append(takenNames, dn)
					}
				}
				rows.Close()
			}
			proposedName = freeDisplayName(proposedNameFromEmail(e), takenNames)
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"organization": orgName,
		"role":         role,
		"email":        validEmail,
		"display_name": proposedName,
	})
}

func (rt *Router) handleUIAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	if err := requireInterfaceHeader(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Code          string  `json:"code"`
		AsCurrentUser bool    `json:"as_current_user"`
		Login         *string `json:"login"`
		DisplayName   *string `json:"display_name"`
		Email         *string `json:"email"`
		PersonalCode  *string `json:"personal_code"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	normCode, ok := normalizeInvitationCode(body.Code)
	if !ok {
		WriteError(w, r, rt.deps.Logger, checkInvitationUsable(false, nil, nil, time.Time{}, now))
		return
	}
	codeHash := app.SHA256Hex(normCode)

	var currentUserID int64
	if body.AsCurrentUser {
		actor, _ := ActorFromContext(r.Context())
		if !actor.IsAuthenticated() && rt.deps.Auth != nil {
			if resolved, rErr := rt.deps.Auth.ResolveActor(r.Context(), extractCredentials(r)); rErr == nil {
				actor = resolved
			}
		}
		if !actor.IsAuthenticated() || actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
			WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
				apiv3.CodeInterfaceLocked,
				"No open session: joining with your account requires being signed in.",
				"Sign in, or create a new account with the invitation.",
			))
			return
		}
		currentUserID = actor.UserID
	}

	var (
		requestedLogin string
		requestedName  string
		codeFactorHash []byte
	)
	if !body.AsCurrentUser {
		if body.Login != nil && strings.TrimSpace(*body.Login) != "" {
			requestedLogin = strings.ToLower(strings.TrimSpace(*body.Login))
			if !o6LoginRegex.MatchString(requestedLogin) {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"The login must be 2 to 63 characters: lowercase letters, digits, and hyphens.",
					"Choose another login.",
					apiv3.FieldProblem{Name: "login", Problem: "format"},
				))
				return
			}
		}
		if body.DisplayName != nil && strings.TrimSpace(*body.DisplayName) != "" {
			dn, err := validateShortName(*body.DisplayName, "display_name")
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			requestedName = dn
		}
		// Verify invitation read-only before running scrypt.
		var (
			preOrgState  string
			preExpiresAt time.Time
			preUsedAt    *time.Time
			preRevokedAt *time.Time
		)
		err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT org.state, inv.expires_at, inv.used_at, inv.revoked_at
			FROM invitations inv
			JOIN organizations org ON org.id = inv.organization_id
			WHERE inv.code_hash = $1
		`, codeHash).Scan(&preOrgState, &preExpiresAt, &preUsedAt, &preRevokedAt)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				WriteError(w, r, rt.deps.Logger, checkInvitationUsable(false, nil, nil, time.Time{}, now))
				return
			}
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check invitation: %w", err))
			return
		}
		if err := checkInvitationUsable(true, preRevokedAt, preUsedAt, preExpiresAt, now); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		if preOrgState != "active" {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusGone,
				apiv3.CodeOrganizationSuspend,
				"The organization of this invitation is suspended.",
				"Contact the person who sent the invitation.",
			))
			return
		}
		if body.PersonalCode == nil || len([]rune(strings.TrimSpace(*body.PersonalCode))) < o6PersonalCodeMin {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"The personal code must be at least 8 characters.",
				"Choose a personal code of at least 8 characters.",
				apiv3.FieldProblem{Name: "personal_code", Problem: "format"},
			))
			return
		}
		var hashErr error
		codeFactorHash, hashErr = app.HashPersonalCode(*body.PersonalCode)
		if hashErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("hash personal code: %w", hashErr))
			return
		}
	}

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin accept invitation tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		invID     int64
		orgID     int64
		orgName   string
		orgState  string
		teamID    *int64
		role      string
		invEmail  *string
		expiresAt time.Time
		usedAt    *time.Time
		revokedAt *time.Time
	)
	err = tx.QueryRow(r.Context(), `
		SELECT inv.id, inv.organization_id, org.name, org.state, inv.team_id, inv.role,
		       inv.email, inv.expires_at, inv.used_at, inv.revoked_at
		FROM invitations inv
		JOIN organizations org ON org.id = inv.organization_id
		WHERE inv.code_hash = $1
		FOR UPDATE OF inv
	`, codeHash).Scan(&invID, &orgID, &orgName, &orgState, &teamID, &role, &invEmail, &expiresAt, &usedAt, &revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, checkInvitationUsable(false, nil, nil, time.Time{}, now))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock invitation: %w", err))
		return
	}
	if err := checkInvitationUsable(true, revokedAt, usedAt, expiresAt, now); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if orgState != "active" {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusGone,
			apiv3.CodeOrganizationSuspend,
			"The organization of this invitation is suspended.",
			"Contact the person who sent the invitation.",
		))
		return
	}

	var (
		uid       int64
		userLogin string
		userName  string
		userEmail string
		isNewUser = !body.AsCurrentUser
	)

	if isNewUser {
		var resolvedEmail string
		if invEmail != nil && strings.TrimSpace(*invEmail) != "" {
			email, err := normalizeAndValidateEmail(*invEmail)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, domain.Conflict(
					apiv3.RefusalCode("invitation_without_address"),
					"This invitation carries an invalid e-mail address.",
					"Ask for a new invitation sent to your e-mail address.",
				))
				return
			}
			resolvedEmail = email
		} else if body.Email != nil && strings.TrimSpace(*body.Email) != "" {
			email, err := normalizeAndValidateEmail(*body.Email)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			resolvedEmail = email
		}

		if resolvedEmail != "" {
			var emailTaken bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE lower(email) = lower($1))`, resolvedEmail).Scan(&emailTaken); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("check email taken: %w", err))
				return
			}
			if emailTaken {
				WriteError(w, r, rt.deps.Logger, domain.Conflict(
					apiv3.CodeAddressTaken,
					fmt.Sprintf("Address %s already belongs to another account.", resolvedEmail),
					"Sign in with your existing account to join the organization.",
				))
				return
			}
		}

		allLogins := make([]string, 0)
		allNames := make([]string, 0)
		allEmails := make(map[string]struct{})
		uRows, err := tx.Query(r.Context(), `SELECT login, display_name, email FROM users`)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("load existing users: %w", err))
			return
		}
		for uRows.Next() {
			var lg, dn, em string
			if uRows.Scan(&lg, &dn, &em) == nil {
				allLogins = append(allLogins, lg)
				allNames = append(allNames, dn)
				allEmails[strings.ToLower(em)] = struct{}{}
			}
		}
		uRows.Close()

		if requestedLogin != "" {
			for _, lg := range allLogins {
				if strings.EqualFold(lg, requestedLogin) {
					WriteError(w, r, rt.deps.Logger, domain.Conflict(
						apiv3.CodeIdentifierTaken,
						fmt.Sprintf("Login %q is already taken.", requestedLogin),
						"Choose another login.",
					))
					return
				}
			}
			userLogin = requestedLogin
		} else if resolvedEmail != "" {
			userLogin = loginFromEmail(resolvedEmail, allLogins)
		} else if requestedName != "" {
			userLogin = loginFromEmail(requestedName+"@local", allLogins)
		} else {
			userLogin = loginFromEmail("member@local", allLogins)
		}

		if requestedName != "" {
			reqKey := displayNameKey(requestedName)
			for _, dn := range allNames {
				if displayNameKey(dn) == reqKey {
					WriteError(w, r, rt.deps.Logger, domain.Conflict(
						apiv3.CodeDisplayNameTaken,
						fmt.Sprintf("The display name %q is already taken.", requestedName),
						"Choose another display name.",
					))
					return
				}
			}
			userName = requestedName
		} else if resolvedEmail != "" {
			userName = freeDisplayName(proposedNameFromEmail(resolvedEmail), allNames)
		} else if requestedLogin != "" {
			userName = freeDisplayName(requestedLogin, allNames)
		} else {
			userName = freeDisplayName("Member", allNames)
		}

		if resolvedEmail != "" {
			userEmail = resolvedEmail
		} else {
			candidate := userLogin + "@agora.local"
			for n := 2; ; n++ {
				if _, exists := allEmails[candidate]; !exists {
					userEmail = candidate
					break
				}
				candidate = fmt.Sprintf("%s-%d@agora.local", userLogin, n)
			}
		}

		if err := tx.QueryRow(r.Context(), `
			INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
			VALUES ($1, $2, $3, FALSE, 'active', $4)
			RETURNING id
		`, userLogin, userName, userEmail, now).Scan(&uid); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert user: %w", err))
			return
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO auth_factors (user_id, kind, data, created_at)
			VALUES ($1, 'code', $2::jsonb, $3)
		`, uid, string(codeFactorHash), now); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert code auth factor: %w", err))
			return
		}
		// Ensure the new user's interface machine and human agent exist with user_id linked
		// so display_name resolves consistently on messages and thread participants.
		var ifaceMachID int64
		if err := tx.QueryRow(r.Context(), `
			INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
			VALUES ($1, 'agora', 'application', FALSE, TRUE, $2)
			ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = TRUE
			RETURNING id
		`, uid, now).Scan(&ifaceMachID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("ensure invited user interface machine: %w", err))
			return
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
			VALUES ($1, 'human', $2, '', $3, $4, $4)
			ON CONFLICT (machine_id, name) DO UPDATE
			SET last_seen_at = EXCLUDED.last_seen_at,
			    user_id = COALESCE(agents.user_id, EXCLUDED.user_id)
		`, ifaceMachID, userLogin, uid, now); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("ensure invited user human agent: %w", err))
			return
		}
	} else {
		uid = currentUserID
		var alreadyMember bool
		if err := tx.QueryRow(r.Context(), `
			SELECT EXISTS(SELECT 1 FROM memberships WHERE organization_id = $1 AND user_id = $2)
		`, orgID, uid).Scan(&alreadyMember); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check existing membership: %w", err))
			return
		}
		if alreadyMember {
			WriteError(w, r, rt.deps.Logger, domain.Conflict(
				apiv3.CodeAlreadyMember,
				fmt.Sprintf("You are already a member of %q.", orgName),
				"Nothing to do: the invitation remains available.",
			))
			return
		}
		if err := tx.QueryRow(r.Context(), `SELECT login, display_name, email FROM users WHERE id = $1`, uid).Scan(&userLogin, &userName, &userEmail); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("load current user: %w", err))
			return
		}
	}

	if _, err := tx.Exec(r.Context(), `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, $3, $4)
	`, orgID, uid, role, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert membership: %w", err))
		return
	}

	// Add only to the invitation's explicitly targeted team (never silently to any default team).
	if teamID != nil && *teamID > 0 {
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO team_members (team_id, user_id, created_at)
			VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING
		`, *teamID, uid, now); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("add to invitation team: %w", err))
			return
		}
	}

	tag, err := tx.Exec(r.Context(), `
		UPDATE invitations
		SET used_at = $1, used_by_user_id = $2
		WHERE id = $3 AND used_at IS NULL AND revoked_at IS NULL
	`, now, uid, invID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark invitation used: %w", err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, checkInvitationUsable(true, nil, &now, expiresAt, now))
		return
	}

	if isNewUser {
		if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "user.create", "user", &uid, map[string]any{
			"login": userLogin,
			"via":   "invitation",
		}); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit user.create: %w", err))
			return
		}
	}
	if err := rt.writeAuditLog(r.Context(), tx, now, &uid, "invitation.accept", "invitation", &invID, map[string]any{
		"organization_id": orgID,
		"role":            role,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit invitation.accept: %w", err))
		return
	}

	var (
		rawSessionToken string
		sessionExpires  time.Time
		sessionTTLS     int
	)
	if isNewUser {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("generate session token: %w", err))
			return
		}
		rawSessionToken = hex.EncodeToString(buf)
		ttl := o6SessionTTLLocal
		origin := "lan"
		if isHTTPSRequest(r) {
			ttl = o6SessionTTLPublic
			origin = "public"
		}
		sessionExpires = now.Add(ttl)
		sessionTTLS = int(ttl.Seconds())
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, app.SHA256Hex(rawSessionToken), uid, now, sessionExpires); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert ui session: %w", err))
			return
		}
		clientIP := clientIP(r)
		if clientIP == "" {
			clientIP = "127.0.0.1"
		}
		if len(clientIP) > 64 {
			clientIP = clientIP[:64]
		}
		ua := strings.TrimSpace(r.UserAgent())
		if len(ua) > 200 {
			ua = ua[:200]
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO ui_logins (at, ok, user_id, ip, origin, browser, new_ip, method)
			VALUES ($1, TRUE, $2, $3, $4, $5, FALSE, 'code')
		`, now, uid, clientIP, origin, ua); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert ui login record: %w", err))
			return
		}
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit accept invitation tx: %w", err))
		return
	}

	resp := map[string]any{
		"user": map[string]any{
			"id":           uid,
			"login":        userLogin,
			"display_name": userName,
			"email":        userEmail,
		},
		"new_user": isNewUser,
		"organization": map[string]any{
			"id":   orgID,
			"name": orgName,
			"role": role,
		},
	}
	if isNewUser {
		setInterfaceCookie(w, r, rawSessionToken, sessionExpires)
		resp["authenticated"] = true
		resp["expires_in_s"] = sessionTTLS
	}

	WriteJSON(w, http.StatusOK, resp)
}

func (rt *Router) handleUIDecidePendingInvite(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only the human owner of the agent can decide a pending invitation.",
			"Sign in to the web interface as the agent owner to approve or refuse.",
		))
		return
	}
	inviteID, err := parsePositiveID(r.PathValue("invite_id"), "invite_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Action    string `json:"action"`
		Direction string `json:"direction"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.DecidePendingInvite(r.Context(), actor, app.DecidePendingInviteInput{
		InviteID:  inviteID,
		Action:    strings.TrimSpace(body.Action),
		Direction: strings.TrimSpace(body.Direction),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := map[string]any{
		"ok":        true,
		"invite_id": res.Invite.ID,
		"thread_id": res.Invite.ThreadID,
		"state":     res.Invite.State,
		"action":    res.Action,
		"direction": res.Direction,
	}
	if res.Participant != nil {
		resp["participant"] = participantToJSON(*res.Participant)
	}
	WriteJSON(w, http.StatusOK, resp)
}
