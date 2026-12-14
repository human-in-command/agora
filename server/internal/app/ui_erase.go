package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const maxEraseReasonRunes = 500

// EraseDocumentOutput summarizes the result of permanently erasing a document.
type EraseDocumentOutput struct {
	ID              int64
	ThreadID        int64
	Title           string
	AttachedNotices []ports.ErasedAttachedNotice
}

// PreparedAttachmentErase carries verified attachment metadata before deleting its stored blob.
type PreparedAttachmentErase struct {
	ThreadID     int64
	AttachmentID int64
	Name         string
	ObjectKey    string
	MessageID    *int64
	SHA256Hex    string
	Signer       string
	Reason       string
}

// ValidateEraseReason trims and validates the mandatory reason for permanent erasure.
func (s *UIService) ValidateEraseReason(raw string) (string, error) {
	reason := strings.TrimSpace(raw)
	if reason == "" {
		return "", domain.InvalidInput(
			apiv3.CodeReasonRequired,
			"A reason is required to permanently erase this item.",
			"Provide a non-empty reason.",
			apiv3.FieldProblem{Name: "reason", Problem: "required"},
		)
	}
	if len([]rune(reason)) > maxEraseReasonRunes {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Reason must be at most %d characters.", maxEraseReasonRunes),
			"Shorten the reason and retry.",
			apiv3.FieldProblem{Name: "reason", Problem: "too_long"},
		)
	}
	return reason, nil
}

// VerifyParticipatingHumanForErase ensures the UI operator is a human participant in an unarchived thread.
func (s *UIService) VerifyParticipatingHumanForErase(ctx context.Context, actor domain.Actor, th domain.ThreadSummary) (int64, string, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return 0, "", err
	}
	if th.State == domain.ThreadStateArchived {
		return 0, "", domain.Conflict(
			apiv3.CodeThreadArchived,
			"Items in an archived thread cannot be erased.",
			"Restore the thread before erasing items.",
		)
	}
	agentID, signer, err := s.repo.FindParticipatingHumanForErase(ctx, th.ID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return 0, "", domain.Forbidden(
				apiv3.CodeHumanNotParticipant,
				fmt.Sprintf("The signed-in user does not participate in thread %d.", th.ID),
				"Join the thread before erasing items from it.",
			)
		}
		return 0, "", err
	}
	return agentID, signer, nil
}

// EraseDocument permanently erases a document and its backing deck from a thread.
func (s *UIService) EraseDocument(ctx context.Context, actor domain.Actor, th domain.ThreadSummary, docID int64, rawReason string) (EraseDocumentOutput, error) {
	reason, err := s.ValidateEraseReason(rawReason)
	if err != nil {
		return EraseDocumentOutput{}, err
	}
	humanAgentID, signer, err := s.VerifyParticipatingHumanForErase(ctx, actor, th)
	if err != nil {
		return EraseDocumentOutput{}, err
	}
	res, err := s.repo.EraseDocumentTx(ctx, ports.EraseDocumentParams{
		Thread:       th,
		DocID:        docID,
		HumanAgentID: humanAgentID,
		Signer:       signer,
		Reason:       reason,
		Now:          s.clock.Now().UTC(),
	})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return EraseDocumentOutput{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Document %d was not found in thread %d.", docID, th.ID),
				"Verify the document identifier.",
			)
		}
		return EraseDocumentOutput{}, err
	}
	return EraseDocumentOutput{
		ID:              docID,
		ThreadID:        th.ID,
		Title:           res.Title,
		AttachedNotices: res.AttachedNotices,
	}, nil
}

// PrepareAttachmentErase validates the request and loads attachment metadata before blob deletion.
func (s *UIService) PrepareAttachmentErase(ctx context.Context, actor domain.Actor, th domain.ThreadSummary, attachmentID int64, rawReason string) (PreparedAttachmentErase, error) {
	reason, err := s.ValidateEraseReason(rawReason)
	if err != nil {
		return PreparedAttachmentErase{}, err
	}
	_, signer, err := s.VerifyParticipatingHumanForErase(ctx, actor, th)
	if err != nil {
		return PreparedAttachmentErase{}, err
	}
	row, err := s.repo.LoadAttachmentForErase(ctx, th.ID, attachmentID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return PreparedAttachmentErase{}, domain.NotFound(
				apiv3.CodeAttachmentMissing,
				fmt.Sprintf("Attachment %d was not found in thread %d.", attachmentID, th.ID),
				"Verify the attachment identifier.",
			)
		}
		return PreparedAttachmentErase{}, err
	}
	return PreparedAttachmentErase{
		ThreadID:     th.ID,
		AttachmentID: attachmentID,
		Name:         row.Name,
		ObjectKey:    row.ObjectKey,
		MessageID:    row.MessageID,
		SHA256Hex:    row.SHA256Hex,
		Signer:       signer,
		Reason:       reason,
	}, nil
}

// CompleteAttachmentErase marks the attachment archived and erases its carrier message in PostgreSQL.
func (s *UIService) CompleteAttachmentErase(ctx context.Context, prep PreparedAttachmentErase) error {
	return s.repo.MarkAttachmentErasedTx(ctx, ports.MarkAttachmentErasedParams{
		ThreadID:     prep.ThreadID,
		AttachmentID: prep.AttachmentID,
		MessageID:    prep.MessageID,
		Signer:       prep.Signer,
		Reason:       prep.Reason,
		Now:          s.clock.Now().UTC(),
	})
}

// EraseMessage permanently erases an authored message and any associated secret plaintexts.
func (s *UIService) EraseMessage(ctx context.Context, actor domain.Actor, th domain.ThreadSummary, messageID int64, rawReason string) (ports.EraseMessageResult, error) {
	reason, err := s.ValidateEraseReason(rawReason)
	if err != nil {
		return ports.EraseMessageResult{}, err
	}
	_, signer, err := s.VerifyParticipatingHumanForErase(ctx, actor, th)
	if err != nil {
		return ports.EraseMessageResult{}, err
	}
	res, err := s.repo.EraseMessageTx(ctx, ports.EraseMessageParams{
		ThreadID:  th.ID,
		MessageID: messageID,
		Signer:    signer,
		Reason:    reason,
		Now:       s.clock.Now().UTC(),
	})
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			return ports.EraseMessageResult{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Message %d was not found in thread %d.", messageID, th.ID),
				"Verify the message identifier.",
			)
		case errors.Is(err, domain.ErrConflict):
			return ports.EraseMessageResult{}, domain.Conflict(
				apiv3.RefusalCode("system_line"),
				"System lines cannot be erased.",
				"Only authored messages can be erased.",
			)
		default:
			return ports.EraseMessageResult{}, err
		}
	}
	return res, nil
}
