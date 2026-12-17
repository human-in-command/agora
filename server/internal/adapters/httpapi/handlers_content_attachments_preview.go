package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"

	"agora/server/internal/domain"
)

func (rt *Router) handleAttachmentPreview(w http.ResponseWriter, r *http.Request) {
	clearWriteDeadline(w)
	actor, _ := ActorFromContext(r.Context())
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
	att, rc, err := rt.downloadAttachmentForRequest(r, actor, threadID, attID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	defer func() { _ = rc.Close() }()

	switch {
	case strings.HasPrefix(att.ContentType, "image/"):
		writeAttachmentImagePreview(w, att, rc)
	case att.ContentType == "application/zip":
		writeAttachmentZipPreview(r.Context(), w, att, rc)
	case att.ContentType == "application/pdf":
		writeAttachmentPDFPreview(r.Context(), w, att, rc)
	case strings.HasPrefix(att.ContentType, "video/"):
		if !writeAttachmentVideoPreview(r.Context(), w, att, rc) {
			writeAttachmentUnsupportedPreview(w, att)
		}
	default:
		writeAttachmentUnsupportedPreview(w, att)
	}
}

func writeAttachmentImagePreview(w http.ResponseWriter, att domain.Attachment, rc io.Reader) {
	headerBytes, _ := io.ReadAll(io.LimitReader(rc, 256*1024))
	width, height, animated, format, ok := probeImageHeader(att.ContentType, headerBytes)
	if !ok {
		WriteJSON(w, http.StatusOK, attachmentPreviewUnavailableKindResponse{
			ID:          att.ID,
			State:       "unavailable",
			Reason:      "decode_failed",
			Kind:        "image",
			ContentType: att.ContentType,
			Size:        att.SizeBytes,
			Name:        att.Name,
		})
		return
	}
	WriteJSON(w, http.StatusOK, attachmentPreviewImageResponse{
		ID:    att.ID,
		State: "ready",
		Image: attachmentPreviewSize{
			Width:    width,
			Height:   height,
			Animated: animated,
		},
		Kind:        "image",
		Format:      format,
		Width:       width,
		Height:      height,
		Animated:    animated,
		ContentType: att.ContentType,
		Size:        att.SizeBytes,
		Name:        att.Name,
	})
}

func writeAttachmentZipPreview(ctx context.Context, w http.ResponseWriter, att domain.Attachment, rc io.Reader) {
	if isOfficeArchiveName(att.Name) {
		WriteJSON(w, http.StatusOK, attachmentPreviewZipResponse{
			ID:    att.ID,
			State: "ready",
			Zip: attachmentPreviewZip{
				Office:    true,
				Entries:   0,
				List:      []attachmentPreviewZipEntry{},
				Truncated: false,
			},
			Kind:        "zip",
			Entries:     []attachmentPreviewZipEntry{},
			Count:       0,
			ContentType: att.ContentType,
			Size:        att.SizeBytes,
			Name:        att.Name,
		})
		return
	}
	if att.SizeBytes > maxZipPreviewArchiveBytes {
		WriteJSON(w, http.StatusOK, attachmentPreviewRefusalResponse{ID: att.ID, State: "unavailable", Reason: "too_large"})
		return
	}
	release, acqErr := acquireMediaDecode(ctx)
	if acqErr != nil {
		WriteJSON(w, http.StatusOK, attachmentPreviewRefusalResponse{ID: att.ID, State: "unavailable", Reason: "busy"})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(rc, maxZipPreviewArchiveBytes+1))
	release()
	if err != nil {
		WriteJSON(w, http.StatusOK, attachmentPreviewRefusalResponse{ID: att.ID, State: "unavailable", Reason: "read_failed"})
		return
	}
	if int64(len(raw)) > maxZipPreviewArchiveBytes {
		WriteJSON(w, http.StatusOK, attachmentPreviewRefusalResponse{ID: att.ID, State: "unavailable", Reason: "too_large"})
		return
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		WriteJSON(w, http.StatusOK, attachmentPreviewRefusalResponse{ID: att.ID, State: "unavailable", Reason: "invalid_zip"})
		return
	}
	if reason := zipPreviewRefusal(zr.File); reason != "" {
		WriteJSON(w, http.StatusOK, attachmentPreviewRefusalResponse{ID: att.ID, State: "unavailable", Reason: reason})
		return
	}
	const maxListed = 200
	entries := make([]attachmentPreviewZipEntry, 0, min(len(zr.File), maxListed))
	for i, f := range zr.File {
		if i >= maxListed {
			break
		}
		isDir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/")
		isEncrypted := (f.Flags & 0x1) != 0
		isSuspect := strings.HasPrefix(f.Name, "/") || strings.Contains(f.Name, "..")
		entries = append(entries, attachmentPreviewZipEntry{
			Name:           f.Name,
			Size:           f.UncompressedSize64,
			CompressedSize: f.CompressedSize64,
			IsDir:          isDir,
			Directory:      isDir,
			Encrypted:      isEncrypted,
			SuspectPath:    isSuspect,
		})
	}
	WriteJSON(w, http.StatusOK, attachmentPreviewZipResponse{
		ID:    att.ID,
		State: "ready",
		Zip: attachmentPreviewZip{
			Entries:   len(zr.File),
			List:      entries,
			Truncated: len(zr.File) > maxListed,
			Office:    false,
		},
		Kind:        "zip",
		Entries:     entries,
		Count:       len(zr.File),
		ContentType: att.ContentType,
		Size:        att.SizeBytes,
		Name:        att.Name,
	})
}

func writeAttachmentPDFPreview(ctx context.Context, w http.ResponseWriter, att domain.Attachment, rc io.Reader) {
	meta := probePDFMetadata(ctx, rc)
	if meta.Protected {
		WriteJSON(w, http.StatusOK, attachmentPreviewUnavailableKindResponse{
			ID:          att.ID,
			State:       "unavailable",
			Reason:      "pdf_protege",
			Kind:        "pdf",
			ContentType: att.ContentType,
			Size:        att.SizeBytes,
			Name:        att.Name,
		})
		return
	}
	var fmtPt *[2]int
	if meta.HasFormat {
		fmtPt = &[2]int{meta.FormatPt[0], meta.FormatPt[1]}
	}
	WriteJSON(w, http.StatusOK, attachmentPreviewPDFResponse{
		ID:    att.ID,
		State: "ready",
		PDF: attachmentPreviewPDF{
			Pages:    meta.Pages,
			FormatPt: fmtPt,
		},
		Kind:        "pdf",
		ContentType: att.ContentType,
		Size:        att.SizeBytes,
		Name:        att.Name,
	})
}

// writeAttachmentVideoPreview writes the video preview payload and reports whether
// it could probe the stream; the caller falls back to the unsupported payload.
func writeAttachmentVideoPreview(ctx context.Context, w http.ResponseWriter, att domain.Attachment, rc io.Reader) bool {
	vmeta, ok := probeVideoMetadata(ctx, rc)
	if !ok {
		return false
	}
	WriteJSON(w, http.StatusOK, attachmentPreviewVideoResponse{
		ID:          att.ID,
		State:       "ready",
		Video:       attachmentPreviewVideo(vmeta),
		Kind:        "video",
		ContentType: att.ContentType,
		Size:        att.SizeBytes,
		Name:        att.Name,
	})
	return true
}

func writeAttachmentUnsupportedPreview(w http.ResponseWriter, att domain.Attachment) {
	WriteJSON(w, http.StatusOK, attachmentPreviewFallbackResponse{
		ID:          att.ID,
		State:       "unavailable",
		Reason:      "unsupported_type",
		ContentType: att.ContentType,
		Size:        att.SizeBytes,
		Name:        att.Name,
	})
}

// zipPreviewRefusal reports why an archive must not be listed: too many entries
// or a declared uncompressed size beyond the preview ceiling (an archive bomb
// signature). The archive is never extracted; only its directory is read.
func zipPreviewRefusal(files []*zip.File) string {
	if len(files) > maxZipPreviewEntries {
		return "too_many_entries"
	}
	var total uint64
	for _, f := range files {
		if f.UncompressedSize64 > maxZipPreviewUncompressed-total {
			return "uncompressed_too_large"
		}
		total += f.UncompressedSize64
	}
	return ""
}
