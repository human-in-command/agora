package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// Attachment upload, metadata and object access.

// UploadAttachmentInput carries parameters for uploading a binary attachment.
type UploadAttachmentInput struct {
	Name        string
	ContentType string
	// Data holds a fully buffered payload. Prefer Body for large uploads.
	Data []byte
	// Body streams the payload to the object store without buffering it in
	// memory. Size is the declared length, or -1 when unknown. Release, when set,
	// frees the underlying source (for example a spooled multipart part).
	Body               io.Reader
	Size               int64
	Release            func()
	SkipCarrierMessage bool
}

// Close frees the streaming source of the upload, if any.
func (in UploadAttachmentInput) Close() {
	if in.Release != nil {
		in.Release()
	}
}

// --- Attachments ---

// UploadAttachment stores binary content in ObjectStore outside any DB
// transaction, then persists metadata in PostgreSQL.
func (s *ContentService) UploadAttachment(ctx context.Context, actor domain.Actor, threadID int64, in UploadAttachmentInput) (domain.Attachment, error) {
	if s.objects == nil {
		return domain.Attachment{}, fmt.Errorf("object store is not configured")
	}
	thread, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.Attachment{}, err
	}
	tooLarge := func() error {
		return domain.NewRefusal(
			413,
			apiv3.CodeAttachmentTooLarge,
			"Attachment exceeds the 100 MiB size limit.",
			"Reduce the file size below 100 MiB and retry.",
		)
	}
	var (
		header   []byte
		body     io.Reader
		declared int64
	)
	if in.Body != nil {
		if in.Size > apiv3.AttachmentMaxBytes {
			return domain.Attachment{}, tooLarge()
		}
		peek := make([]byte, attachmentSniffBytes)
		n, rerr := io.ReadFull(in.Body, peek)
		if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
			return domain.Attachment{}, fmt.Errorf("read attachment header: %w", rerr)
		}
		header = peek[:n]
		declared = in.Size
		body = io.MultiReader(bytes.NewReader(header), in.Body)
	} else {
		header = in.Data
		declared = int64(len(in.Data))
		body = bytes.NewReader(in.Data)
	}
	if len(header) == 0 {
		return domain.Attachment{}, domain.InvalidInput(
			apiv3.CodeEmptyAttachment,
			"Attachment body cannot be empty.",
			"Provide non-empty file content.",
		)
	}
	if declared > apiv3.AttachmentMaxBytes {
		return domain.Attachment{}, domain.NewRefusal(
			413,
			apiv3.CodeAttachmentTooLarge,
			"Attachment exceeds the 100 MiB size limit.",
			"Reduce the file size below 100 MiB and retry.",
		)
	}
	name, ref := domain.ValidateAttachmentName(in.Name)
	if ref != nil {
		return domain.Attachment{}, ref
	}
	// Never trust client-supplied Content-Type: detect strictly from magic bytes / UTF-8 text.
	contentType := domain.DetectAttachmentContentType(header)

	keyRand, err := randomHex(16)
	if err != nil {
		return domain.Attachment{}, err
	}
	ext := strings.ToLower(path.Ext(name))
	if len(ext) > 12 {
		ext = ""
	}
	objectKey := fmt.Sprintf("threads/%d/%s%s", threadID, keyRand, ext)

	// Upload binary payload to S3/MinIO outside the database transaction.
	if in.Body != nil {
		// Never store more than the ceiling, even when the declared size lies.
		body = &ceilingReader{r: body, remaining: apiv3.AttachmentMaxBytes + 1}
	}
	meta, err := s.objects.Put(ctx, objectKey, contentType, declared, body)
	if err != nil {
		_ = s.objects.Delete(ctx, objectKey)
		return domain.Attachment{}, fmt.Errorf("store attachment object: %w", err)
	}
	if meta.SizeBytes > apiv3.AttachmentMaxBytes {
		_ = s.objects.Delete(ctx, objectKey)
		return domain.Attachment{}, tooLarge()
	}

	now := s.clock.Now().UTC()
	var att domain.Attachment
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var msgIDPtr *int64
		if !in.SkipCarrierMessage {
			carrierText := fmt.Sprintf("1 attachment: %s (%d B, %s)", name, meta.SizeBytes, contentType)
			msgID, err := s.repo.AppendThreadMessage(
				txCtx, thread, domain.MessageKindMessage, &agentID, sessionID, nil, nil, carrierText, nil, nil, now,
			)
			if err != nil {
				return err
			}
			msgIDPtr = &msgID
		}
		created, err := s.repo.CreateAttachment(txCtx, domain.Attachment{
			ThreadID:       threadID,
			MessageID:      msgIDPtr,
			Name:           name,
			ContentType:    contentType,
			SizeBytes:      meta.SizeBytes,
			SHA256:         meta.SHA256,
			ObjectKey:      meta.Key,
			CreatedBy:      agentID,
			CreatedSession: sessionID,
		}, now)
		if err != nil {
			return err
		}
		att = created
		return nil
	})
	if err != nil {
		// Best-effort cleanup of orphaned S3 object on DB failure.
		_ = s.objects.Delete(ctx, objectKey)
		return domain.Attachment{}, err
	}
	return att, nil
}

// ListAttachments returns metadata for attachments in threadID.
func (s *ContentService) ListAttachments(ctx context.Context, actor domain.Actor, threadID int64, includeArchived bool, limit int) ([]domain.Attachment, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	return s.repo.ListAttachments(ctx, threadID, includeArchived, clampLimit(limit))
}

// GetAttachmentMetadata verifies thread readability and returns attachment
// metadata without opening the underlying object stream.
func (s *ContentService) GetAttachmentMetadata(ctx context.Context, actor domain.Actor, threadID, attID int64) (domain.Attachment, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Attachment{}, err
	}
	att, err := s.repo.GetAttachment(ctx, threadID, attID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Attachment{}, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment not found.", "Verify the attachment ID.")
		}
		return domain.Attachment{}, err
	}
	return att, nil
}

// GetAttachmentMetadataByToken returns attachment metadata after the HTTP
// layer has verified a short-lived HMAC token bound to (threadID, attID).
func (s *ContentService) GetAttachmentMetadataByToken(ctx context.Context, threadID, attID int64) (domain.Attachment, error) {
	att, err := s.repo.GetAttachment(ctx, threadID, attID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Attachment{}, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment not found.", "Verify the attachment ID.")
		}
		return domain.Attachment{}, err
	}
	return att, nil
}

// OpenAttachmentObject opens the object stream for a previously resolved attachment.
func (s *ContentService) OpenAttachmentObject(ctx context.Context, att domain.Attachment) (io.ReadCloser, error) {
	if s.objects == nil {
		return nil, fmt.Errorf("object store is not configured")
	}
	rc, _, err := s.objects.Get(ctx, att.ObjectKey)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment object is missing from storage.", "Re-upload the attachment.")
		}
		return nil, fmt.Errorf("read attachment object: %w", err)
	}
	return rc, nil
}

// DownloadAttachment returns the attachment metadata and an open stream from ObjectStore.
func (s *ContentService) DownloadAttachment(ctx context.Context, actor domain.Actor, threadID, attID int64) (domain.Attachment, io.ReadCloser, error) {
	if s.objects == nil {
		return domain.Attachment{}, nil, fmt.Errorf("object store is not configured")
	}
	att, err := s.GetAttachmentMetadata(ctx, actor, threadID, attID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	rc, err := s.OpenAttachmentObject(ctx, att)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return att, rc, nil
}

// DownloadAttachmentByToken streams an attachment after the HTTP layer has
// verified a short-lived HMAC token bound to (threadID, attID).
func (s *ContentService) DownloadAttachmentByToken(ctx context.Context, threadID, attID int64) (domain.Attachment, io.ReadCloser, error) {
	if s.objects == nil {
		return domain.Attachment{}, nil, fmt.Errorf("object store is not configured")
	}
	att, err := s.GetAttachmentMetadataByToken(ctx, threadID, attID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	rc, err := s.OpenAttachmentObject(ctx, att)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return att, rc, nil
}
