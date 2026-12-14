package domain

import (
	"fmt"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Access modes stored in deck_threads.access_mode.
const (
	DeckAccessModeEdit = "edit"
	DeckAccessModeRead = "read"
)

// DeckThreadLink describes one thread attachment of a review deck / document.
type DeckThreadLink struct {
	DeckID            int64
	ThreadID          int64
	ThreadSubject     string
	ThreadState       string
	IsOrigin          bool
	AccessMode        string
	PinnedAt          *time.Time
	PinnedBy          string
	AttachedAt        time.Time
	AttachedByAgent   *int64
	AttachedBySession *int64
}

// ThreadDeckPolicy is the pure snapshot of thread properties required to
// evaluate multi-thread document attachment, detachment, and edit policies.
type ThreadDeckPolicy struct {
	ID                  int64
	State               string
	Scope               string
	Access              string
	TeamVisibility      string
	OwnerUserID         *int64
	TeamID              *int64
	CreatedBy           int64
	HasActiveGateway    bool
	HasHumanParticipant bool
}

// IsClosed reports whether the thread restricts attachment governance to its
// creator or human owner (invitation-only personal thread, or participants-only
// team thread).
func (p ThreadDeckPolicy) IsClosed() bool {
	if p.Scope == ThreadScopeTeam {
		return strings.EqualFold(strings.TrimSpace(p.TeamVisibility), "participants")
	}
	return strings.EqualFold(strings.TrimSpace(p.Access), ThreadAccessInvitation)
}

// AttachedDocSummary is a compact descriptor of a document attached during
// thread creation or session spawn, used in spawn instructions.
type AttachedDocSummary struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	AccessMode string `json:"access_mode"`
}

// NormalizeDeckAccessMode validates and normalizes an attachment access mode.
// Empty defaults to "edit".
func NormalizeDeckAccessMode(raw string) (string, *Refusal) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", DeckAccessModeEdit:
		return DeckAccessModeEdit, nil
	case DeckAccessModeRead, "readonly", "read_only":
		return DeckAccessModeRead, nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported attachment access mode.",
			"Use 'edit' or 'read'.",
			apiv3.FieldProblem{Name: "access_mode", Problem: "must be edit or read"},
		)
	}
}

// NormalizeAttachAudience validates an optional audience override passed when
// attaching a document to a thread. Empty means keep the current audience;
// "human" promotes an agents-only document atomically during attach.
func NormalizeAttachAudience(raw string) (string, *Refusal) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case "human":
		return "human", nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported audience override on attach.",
			"Omit 'audience' or pass 'human' (--for human) to promote an agents-only document.",
			apiv3.FieldProblem{Name: "audience", Problem: "must be human"},
		)
	}
}

// EffectiveDeckAccessMode returns the effective access mode of a deck within a
// thread. The origin thread is always editable (subject to CanEditDeck). An
// attached thread is read-only when explicitly attached with access_mode="read"
// OR while the origin thread has an active external guest gateway.
func EffectiveDeckAccessMode(isOrigin bool, accessMode string, originHasActiveGateway bool) string {
	if isOrigin {
		return DeckAccessModeEdit
	}
	if accessMode == DeckAccessModeRead || originHasActiveGateway {
		return DeckAccessModeRead
	}
	return DeckAccessModeEdit
}

// AttachDeckInput holds the pure authorization inputs for attaching a deck to a
// target thread.
type AttachDeckInput struct {
	Actor                      Actor
	OriginThread               ThreadDeckPolicy
	TargetThread               ThreadDeckPolicy
	DeckArchived               bool
	DeckAudience               string
	ConfirmAgentsInHumanThread bool
	PromoteAudience            string
	ActorInOriginScope         bool
	ActorInTargetScope         bool
	ActorInOrigin              bool
	ActorInAnyAttached         bool
	ActorInTarget              bool
	ActorIsOriginCreator       bool
}

// CanAttachDeck evaluates whether Actor may attach a deck (governed by
// OriginThread) to TargetThread.
//
// Rules (origin thread governs):
//   - External guests can never attach documents.
//   - Out-of-scope origin or target threads return 404 (no existence leak).
//   - Personal and team scopes never cross; personal stays within one owner,
//     team stays within one team.
//   - Attaching into a thread with an active guest gateway is reserved to the
//     human operator alone.
//   - On a free origin thread, any internal participant of the origin thread or
//     of an already-attached thread (or the human owner) may attach.
//   - On a closed origin thread (invitation / participants-only), only the
//     origin thread's creator or the human owner may attach (no re-sharing).
func CanAttachDeck(in AttachDeckInput) *Refusal {
	if !in.Actor.IsAuthenticated() {
		return Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required to attach a document.",
			"Authenticate as a participating session or operator.",
		)
	}
	if in.Actor.Kind == ActorGateway {
		return Forbidden(
			apiv3.CodeAccessDenied,
			"External guests cannot attach documents to other threads.",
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

	// Scope sealing: out-of-scope resources always return 404.
	if !in.ActorInTargetScope {
		return NotFound(
			apiv3.CodeNotFound,
			"Thread not found.",
			"Verify the target thread ID.",
		)
	}
	if !in.ActorInOriginScope {
		return NotFound(
			apiv3.CodeNotFound,
			"Document not found.",
			"Verify the document ID.",
		)
	}

	if in.DeckArchived {
		return Conflict(
			apiv3.CodeDocumentArchived,
			"Cannot attach an archived document.",
			"Restore the document in its origin thread first.",
		)
	}
	if in.TargetThread.State == ThreadStateArchived {
		return Conflict(
			apiv3.CodeThreadArchived,
			"Cannot attach a document to an archived thread.",
			"Choose an open thread instead.",
		)
	}
	if in.TargetThread.State == ThreadStateClosed {
		return Conflict(
			apiv3.CodeThreadClosed,
			"Cannot attach a document to a closed thread.",
			"Reopen the target thread first.",
		)
	}
	if in.OriginThread.ID == in.TargetThread.ID {
		return Conflict(
			apiv3.CodeAlreadyOrigin,
			"This document already originates in this thread.",
			"Choose a different target thread to attach the document to.",
		)
	}

	// Scope compatibility between origin and target threads.
	if in.OriginThread.Scope != in.TargetThread.Scope {
		return Forbidden(
			apiv3.CodeOutOfScope,
			"Cannot share a document across personal and team scopes.",
			"Attach personal documents to personal threads of the same owner, and team documents within the same team.",
		)
	}
	if in.OriginThread.Scope == ThreadScopePersonal {
		if in.OriginThread.OwnerUserID == nil || in.TargetThread.OwnerUserID == nil ||
			*in.OriginThread.OwnerUserID != *in.TargetThread.OwnerUserID {
			return NotFound(
				apiv3.CodeNotFound,
				"Document not found.",
				"Verify the document ID.",
			)
		}
	} else if in.OriginThread.Scope == ThreadScopeTeam {
		if in.OriginThread.TeamID == nil || in.TargetThread.TeamID == nil ||
			*in.OriginThread.TeamID != *in.TargetThread.TeamID {
			return NotFound(
				apiv3.CodeNotFound,
				"Document not found.",
				"Verify the document ID.",
			)
		}
	}

	// One-way valve: attaching into a thread with an active external guest is
	// strictly reserved to the human operator.
	if in.TargetThread.HasActiveGateway && in.Actor.Kind != ActorOperator {
		return Forbidden(
			apiv3.CodeGuestThreadHumanOnly,
			"Only the human owner can attach a document to a thread with an active guest gateway.",
			"Ask the human owner to attach this document.",
		)
	}

	// Operators in scope govern both threads directly; session actors must
	// satisfy target and origin participation rules.
	if in.Actor.Kind != ActorOperator {
		// Session actors must participate in the target thread.
		if !in.ActorInTarget {
			return Forbidden(
				apiv3.CodeNotParticipant,
				"You do not participate in the target thread.",
				"Join or be invited to the target thread before attaching a document to it.",
			)
		}

		// Origin thread governs access (closed vs free).
		if in.OriginThread.IsClosed() {
			if !in.ActorIsOriginCreator {
				return Forbidden(
					apiv3.CodeClosedOriginAttachForbidden,
					"Only the creator of an invitation-only origin thread or the human owner can attach its documents.",
					"Ask the origin thread creator or the human owner to attach this document.",
				)
			}
		} else if !in.ActorInOrigin && !in.ActorInAnyAttached {
			// Free origin thread: any participant of the origin thread or of an already
			// attached thread may attach (visible to and revocable by the origin).
			return Forbidden(
				apiv3.CodeNotParticipant,
				"You must participate in the document's origin thread or an attached thread to share it.",
				"Ask a participant of the origin thread to attach this document.",
			)
		}
	}

	// Pre-flight guardrail: attaching an agents-only document into a thread with
	// a human participant requires explicit intent (promote to human or confirm
	// keeping it as an agents-only note).
	if strings.EqualFold(strings.TrimSpace(in.DeckAudience), "agents") &&
		in.TargetThread.HasHumanParticipant &&
		!in.ConfirmAgentsInHumanThread &&
		!strings.EqualFold(strings.TrimSpace(in.PromoteAudience), "human") {
		return PreFlightRequired(
			apiv3.CodeAgentsDocInHumanThread,
			"This document has audience 'agents' and will stay hidden from the human's 'For me' view when attached to a thread with a human participant.",
			"Pass audience='human' (--for human) to promote the document for the human, or confirm=true (--confirm) to keep it as an agents-only note.",
		)
	}
	return nil
}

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
