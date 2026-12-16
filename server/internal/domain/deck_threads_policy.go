package domain

import (
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

// DetachDeckInput holds the pure authorization inputs for detaching a deck from
// a target thread.
type DetachDeckInput struct {
	Actor                Actor
	OriginThread         ThreadDeckPolicy
	TargetThread         ThreadDeckPolicy
	TargetIsOrigin       bool
	ActorInOriginScope   bool
	ActorInTargetScope   bool
	ActorInOrigin        bool
	ActorInTarget        bool
	ActorIsOriginCreator bool
}

// CanDetachDeck evaluates whether Actor may detach a deck from TargetThread.
//
// Rules:
//   - External guests can never detach documents.
//   - The origin thread can never be detached (archive the document instead).
//   - Human operators in scope may detach any attached thread.
//   - Any participant of TargetThread may detach the document from their own thread.
//   - On a free origin thread, any participant of OriginThread may revoke any attachment.
//   - On a closed origin thread, the origin creator may revoke any attachment.
//   - Participants of another unrelated attached thread cannot detach TargetThread.
func CanDetachDeck(in DetachDeckInput) *Refusal {
	if !in.Actor.IsAuthenticated() {
		return Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required to detach a document.",
			"Authenticate as a participating session or operator.",
		)
	}
	if in.Actor.Kind == ActorGateway {
		return Forbidden(
			apiv3.CodeAccessDenied,
			"External guests cannot detach documents.",
			"Ask an internal participant or the thread owner.",
		)
	}
	if in.Actor.Kind != ActorOperator && in.Actor.Kind != ActorSession {
		return Forbidden(
			apiv3.CodeSessionRequired,
			"A participating session or operator credential is required.",
			"Provide X-Agora-Session or sign in as an operator.",
		)
	}
	if !in.ActorInTargetScope && !in.ActorInOriginScope {
		return NotFound(
			apiv3.CodeNotFound,
			"Thread not found.",
			"Verify the thread ID.",
		)
	}
	if in.TargetIsOrigin || in.OriginThread.ID == in.TargetThread.ID {
		return Conflict(
			apiv3.CodeCannotDetachOrigin,
			"Cannot detach a document from its origin thread.",
			"Archive the document in its origin thread instead if you want to retire it.",
		)
	}
	if in.Actor.Kind == ActorOperator {
		if !in.ActorInOriginScope && !in.ActorInTargetScope {
			return NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		return nil
	}
	// Attached thread can always detach itself.
	if in.ActorInTarget {
		return nil
	}
	// Origin thread governs revocation of any attached thread.
	if in.OriginThread.IsClosed() {
		if in.ActorIsOriginCreator {
			return nil
		}
	} else if in.ActorInOrigin {
		return nil
	}
	return Forbidden(
		apiv3.CodeNotParticipant,
		"Only the human owner, the origin thread, or a participant of the attached thread can detach this document.",
		"Detach from the attached thread or ask a participant of the origin thread.",
	)
}

// EditAttachedDeckInput holds the pure authorization inputs for mutating a
// deck's content/structure through a given thread link.
type EditAttachedDeckInput struct {
	IsOrigin               bool
	AccessMode             string
	OriginThreadID         int64
	OriginHasActiveGateway bool
}

// CanEditAttachedDeck enforces read-only and guest-origin edit restrictions on
// attached threads. Callers still enforce CanEditDeck (same-account ownership)
// in addition to this check.
func CanEditAttachedDeck(in EditAttachedDeckInput) *Refusal {
	if in.IsOrigin {
		return nil
	}
	if in.AccessMode == DeckAccessModeRead {
		return Forbidden(
			apiv3.CodeDeckReadOnly,
			"This document is attached read-only to this thread.",
			fmt.Sprintf("Leave a remark instead, or edit the document from its origin thread #%d.", in.OriginThreadID),
		)
	}
	if in.OriginHasActiveGateway {
		return Forbidden(
			apiv3.CodeOriginHasGuest,
			"This document originates from a thread with an active guest gateway; attached threads can read and leave internal remarks only.",
			fmt.Sprintf("Leave an internal remark here, or edit the published text from origin thread #%d.", in.OriginThreadID),
		)
	}
	return nil
}

// CanArchiveDeckInThread enforces that archiving or restoring a document is
// reserved to its origin thread. Attached threads receive 409 Conflict pointing
// to detach instead.
func CanArchiveDeckInThread(isOrigin bool, originThreadID int64) *Refusal {
	if isOrigin {
		return nil
	}
	return Conflict(
		apiv3.CodeCannotArchiveAttached,
		"Cannot archive or restore a document from an attached thread; archiving is reserved to its origin thread.",
		fmt.Sprintf("Detach the document from this thread instead (`odea doc detach <thread> <doc>`), or archive it in origin thread #%d.", originThreadID),
	)
}

// IsDeckRemarkVisibleToGateway reports whether a remark may be shown to an
// external guest gateway on gatewayThreadID. Remarks authored in any other
// (internal) thread are strictly hidden from external guests.
func IsDeckRemarkVisibleToGateway(remarkThreadID, gatewayThreadID int64) bool {
	return gatewayThreadID > 0 && remarkThreadID == gatewayThreadID
}

// FilterDeckRemarksForGateway returns only remarks authored directly in
// gatewayThreadID, ensuring internal remarks from attached threads never leak
// to an external guest.
func FilterDeckRemarksForGateway(remarks []BlockRemark, gatewayThreadID int64) []BlockRemark {
	if len(remarks) == 0 || gatewayThreadID <= 0 {
		return nil
	}
	out := make([]BlockRemark, 0, len(remarks))
	for _, rm := range remarks {
		if IsDeckRemarkVisibleToGateway(rm.ThreadID, gatewayThreadID) {
			out = append(out, rm)
		}
	}
	return out
}

// IsThreadInSessionScope reports whether thread lies inside an agent session's
// tenant/owner/team scope. Threads outside scope must return 404 (not 403).
func IsThreadInSessionScope(actor Actor, thread ThreadSummary, hasTeamScope bool) bool {
	if actor.Kind != ActorSession {
		return false
	}
	switch thread.Scope {
	case ThreadScopePersonal:
		return thread.OwnerUserID != nil && actor.UserID > 0 && *thread.OwnerUserID == actor.UserID
	case ThreadScopeTeam:
		return thread.TeamID != nil && *thread.TeamID > 0 && hasTeamScope
	default:
		return false
	}
}

// ChangeDeckAccessModeInput holds the pure inputs for changing an existing
// attached thread's access_mode ("edit" <-> "read").
type ChangeDeckAccessModeInput struct {
	Actor                        Actor
	OriginThread                 ThreadDeckPolicy
	TargetIsOrigin               bool
	TargetThreadHasActiveGateway bool
	NewAccessMode                string
	DeckArchived                 bool
	ActorInOriginScope           bool
	ActorInOrigin                bool
	ActorIsOriginCreator         bool
	ActorCanEditDeck             bool
}

// CanChangeDeckAttachmentAccessMode enforces that changing the access mode of
// an existing attachment is reserved to actors who can edit from the origin
// thread (human operators in scope, or origin editors; on closed origins, only
// the origin creator or human owner). Switching an attachment to "edit" on a
// thread with an active guest gateway is strictly reserved to the human owner.
func CanChangeDeckAttachmentAccessMode(in ChangeDeckAccessModeInput) *Refusal {
	if !in.Actor.IsAuthenticated() {
		return Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required to change attachment access mode.",
			"Authenticate as a participating session or operator.",
		)
	}
	if in.Actor.Kind == ActorGateway {
		return Forbidden(
			apiv3.CodeAccessDenied,
			"External guests cannot change document attachment access modes.",
			"Ask the human owner or an origin editor.",
		)
	}
	if in.Actor.Kind != ActorOperator && in.Actor.Kind != ActorSession {
		return Forbidden(
			apiv3.CodeSessionRequired,
			"A participating session or operator credential is required.",
			"Provide X-Agora-Session or sign in as an operator.",
		)
	}
	if !in.ActorInOriginScope {
		return NotFound(
			apiv3.CodeNotFound,
			"Document not found.",
			"Verify the document ID.",
		)
	}
	if in.TargetIsOrigin {
		return Conflict(
			apiv3.CodeAlreadyOrigin,
			"Cannot change the access mode of the document's origin thread.",
			"Specify an attached thread ID instead.",
		)
	}
	if in.DeckArchived {
		return Conflict(
			apiv3.CodeDocumentArchived,
			"Cannot change attachment access mode on an archived document.",
			"Restore the document in its origin thread first.",
		)
	}
	if in.TargetThreadHasActiveGateway && in.NewAccessMode == DeckAccessModeEdit && in.Actor.Kind != ActorOperator {
		return Forbidden(
			apiv3.CodeGuestThreadHumanOnly,
			"Only the human owner can grant edit access on a thread with an active guest gateway.",
			"Ask the human owner to change this attachment's access mode.",
		)
	}
	if in.Actor.Kind == ActorOperator {
		return nil
	}
	if !in.ActorCanEditDeck || !in.ActorInOrigin {
		return Forbidden(
			apiv3.CodeAccessDenied,
			"Only an editor participating in the origin thread or the human owner can change an attachment's access mode.",
			fmt.Sprintf("Ask an editor in origin thread #%d or the human owner.", in.OriginThread.ID),
		)
	}
	if in.OriginThread.IsClosed() && !in.ActorIsOriginCreator {
		return Forbidden(
			apiv3.CodeClosedOriginAttachForbidden,
			"Only the creator of an invitation-only origin thread or the human owner can change attachment access modes.",
			"Ask the origin thread creator or the human owner.",
		)
	}
	return nil
}

// FilterDeckRemarksByReadableThreads returns only remarks authored in threads
// contained in readableThreadIDs.
func FilterDeckRemarksByReadableThreads(remarks []BlockRemark, readableThreadIDs map[int64]bool) []BlockRemark {
	if len(remarks) == 0 || len(readableThreadIDs) == 0 {
		return nil
	}
	out := make([]BlockRemark, 0, len(remarks))
	for _, rm := range remarks {
		if readableThreadIDs[rm.ThreadID] {
			out = append(out, rm)
		}
	}
	return out
}

// FilterBlockProposalsByReadableThreads returns only proposals authored in
// threads contained in readableThreadIDs.
func FilterBlockProposalsByReadableThreads(proposals []BlockProposal, readableThreadIDs map[int64]bool) []BlockProposal {
	if len(proposals) == 0 || len(readableThreadIDs) == 0 {
		return nil
	}
	out := make([]BlockProposal, 0, len(proposals))
	for _, p := range proposals {
		if readableThreadIDs[p.ThreadID] {
			out = append(out, p)
		}
	}
	return out
}

// AppendAttachedDocsToInstruction appends a concise summary of pre-attached
// documents to a spawn instruction so the spawned session knows immediately
// which documents are available in its thread.
func AppendAttachedDocsToInstruction(instruction string, threadID int64, docs []AttachedDocSummary) string {
	if len(docs) == 0 || threadID <= 0 {
		return instruction
	}
	lines := make([]string, 0, len(docs)+1)
	lines = append(lines, fmt.Sprintf("Attached documents in thread %d:", threadID))
	for _, d := range docs {
		mode := ""
		if d.AccessMode == DeckAccessModeRead {
			mode = " (read-only)"
		}
		title := strings.TrimSpace(d.Title)
		if title != "" {
			lines = append(lines, fmt.Sprintf("- #%d %q%s — `odea doc %d %d`", d.ID, title, mode, threadID, d.ID))
		} else {
			lines = append(lines, fmt.Sprintf("- #%d%s — `odea doc %d %d`", d.ID, mode, threadID, d.ID))
		}
	}
	block := strings.Join(lines, "\n")
	if strings.TrimSpace(instruction) == "" {
		return block
	}
	return instruction + "\n\n" + block
}
