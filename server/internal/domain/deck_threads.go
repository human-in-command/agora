package domain

import (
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

func CanAttachDeck(in AttachDeckInput) *Refusal {
	if ref := attachDeckActorRefusal(in); ref != nil {
		return ref
	}
	if ref := attachDeckScopeRefusal(in); ref != nil {
		return ref
	}
	if ref := attachDeckStateRefusal(in); ref != nil {
		return ref
	}
	if ref := attachDeckScopeCompatibilityRefusal(in); ref != nil {
		return ref
	}
	if ref := attachDeckParticipationRefusal(in); ref != nil {
		return ref
	}
	if ref := attachDeckAudienceRefusal(in); ref != nil {
		return ref
	}
	return nil
}

func attachDeckActorRefusal(in AttachDeckInput) *Refusal {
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
	return nil
}

func attachDeckScopeRefusal(in AttachDeckInput) *Refusal {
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
	return nil
}

func attachDeckStateRefusal(in AttachDeckInput) *Refusal {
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
	return nil
}

func attachDeckScopeCompatibilityRefusal(in AttachDeckInput) *Refusal {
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
	return nil
}

func attachDeckParticipationRefusal(in AttachDeckInput) *Refusal {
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
	return nil
}

func attachDeckAudienceRefusal(in AttachDeckInput) *Refusal {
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
