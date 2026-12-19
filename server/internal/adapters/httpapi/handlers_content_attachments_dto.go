package httpapi

import (
	"time"

	"agora/server/internal/domain"
)

// attachmentResponse is the wire shape of one attachment, shared by the upload,
// list and deck-block reads. DeckID and DocumentTitle are only set by the list
// endpoint, which joins the deck that carries the attachment.
type attachmentResponse struct {
	ID            int64                 `json:"id"`
	ThreadID      int64                 `json:"thread_id"`
	MessageID     *int64                `json:"message_id"`
	Name          string                `json:"name"`
	Type          string                `json:"type"`
	ContentType   string                `json:"content_type"`
	Size          int64                 `json:"size"`
	SHA256        string                `json:"sha256"`
	Author        actorIdentityResponse `json:"author"`
	CreatedAt     string                `json:"created_at"`
	ArchivedAt    *string               `json:"archived_at"`
	ArchivedBy    *string               `json:"archived_by"`
	DeckID        int64                 `json:"deck_id,omitempty"`
	DocumentTitle string                `json:"document_title,omitempty"`
}

type attachmentUploadResponse struct {
	Attachment attachmentResponse       `json:"attachment"`
	Message    *attachmentUploadMessage `json:"message,omitempty"`
}

type attachmentUploadMessage struct {
	ID      int64  `json:"id"`
	Display string `json:"display,omitempty"`
}

type attachmentListResponse struct {
	Items      []attachmentResponse `json:"items"`
	Total      int                  `json:"total"`
	HasMore    bool                 `json:"has_more"`
	NextCursor *string              `json:"next_cursor"`
}

type attachmentTokenResponse struct {
	Token      string `json:"token"`
	ExpiresAt  string `json:"expires_at"`
	ExpiresInS int    `json:"expires_in_s"`
}

// Preview responses are discriminated by state and kind: each variant only
// carries the keys its reader needs, exactly as the former untyped maps did.
type attachmentPreviewImageResponse struct {
	ID          int64                 `json:"id"`
	State       string                `json:"state"`
	Image       attachmentPreviewSize `json:"image"`
	Kind        string                `json:"kind"`
	Format      string                `json:"format"`
	Width       int                   `json:"width"`
	Height      int                   `json:"height"`
	Animated    bool                  `json:"animated"`
	ContentType string                `json:"content_type"`
	Size        int64                 `json:"size"`
	Name        string                `json:"name"`
}

type attachmentPreviewSize struct {
	Width    int  `json:"width"`
	Height   int  `json:"height"`
	Animated bool `json:"animated"`
}

type attachmentPreviewZipResponse struct {
	ID          int64                       `json:"id"`
	State       string                      `json:"state"`
	Zip         attachmentPreviewZip        `json:"zip"`
	Kind        string                      `json:"kind"`
	Entries     []attachmentPreviewZipEntry `json:"entries"`
	Count       int                         `json:"count"`
	ContentType string                      `json:"content_type"`
	Size        int64                       `json:"size"`
	Name        string                      `json:"name"`
}

type attachmentPreviewZip struct {
	Entries   int                         `json:"entries"`
	List      []attachmentPreviewZipEntry `json:"list"`
	Truncated bool                        `json:"truncated"`
	Office    bool                        `json:"office"`
}

type attachmentPreviewZipEntry struct {
	Name           string `json:"name"`
	Size           uint64 `json:"size"`
	CompressedSize uint64 `json:"compressed_size"`
	IsDir          bool   `json:"is_dir"`
	Directory      bool   `json:"directory"`
	Encrypted      bool   `json:"encrypted"`
	SuspectPath    bool   `json:"suspect_path"`
}

type attachmentPreviewPDFResponse struct {
	ID          int64                `json:"id"`
	State       string               `json:"state"`
	PDF         attachmentPreviewPDF `json:"pdf"`
	Kind        string               `json:"kind"`
	ContentType string               `json:"content_type"`
	Size        int64                `json:"size"`
	Name        string               `json:"name"`
}

type attachmentPreviewPDF struct {
	Pages    int     `json:"pages"`
	FormatPt *[2]int `json:"format_pt"`
}

type attachmentPreviewVideoResponse struct {
	ID          int64                  `json:"id"`
	State       string                 `json:"state"`
	Video       attachmentPreviewVideo `json:"video"`
	Kind        string                 `json:"kind"`
	ContentType string                 `json:"content_type"`
	Size        int64                  `json:"size"`
	Name        string                 `json:"name"`
}

type attachmentPreviewVideo struct {
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	DurationS float64 `json:"duration_s"`
}

// attachmentPreviewUnavailableKindResponse covers a typed payload the server
// refuses to preview (undecodable image, protected PDF).
type attachmentPreviewUnavailableKindResponse struct {
	ID          int64  `json:"id"`
	State       string `json:"state"`
	Reason      string `json:"reason"`
	Kind        string `json:"kind"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Name        string `json:"name"`
}

// attachmentPreviewFallbackResponse is the last resort for a content type the
// preview endpoint does not handle.
type attachmentPreviewFallbackResponse struct {
	ID          int64  `json:"id"`
	State       string `json:"state"`
	Reason      string `json:"reason"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Name        string `json:"name"`
}

// attachmentPreviewRefusalResponse is the short form: nothing but the reason.
type attachmentPreviewRefusalResponse struct {
	ID     int64  `json:"id"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

func attachmentToJSON(a domain.Attachment) attachmentResponse {
	ct := resolveAttachmentContentType(a.Name, a.ContentType, nil)
	return attachmentResponse{
		ID:          a.ID,
		ThreadID:    a.ThreadID,
		MessageID:   a.MessageID,
		Name:        a.Name,
		Type:        ct,
		ContentType: ct,
		Size:        a.SizeBytes,
		SHA256:      a.SHA256,
		Author:      actorIdentityToJSON(a.Author),
		CreatedAt:   a.CreatedAt.UTC().Format(time.RFC3339Nano),
		ArchivedAt:  optionalTimeString(a.ArchivedAt),
		ArchivedBy:  optionalString(a.ArchivedBy),
	}
}

func optionalTimeString(t *time.Time) *string {
	if t == nil {
		return nil
	}
	out := t.UTC().Format(time.RFC3339Nano)
	return &out
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
