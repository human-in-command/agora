package httpapi

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	clearWriteDeadline(w)
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	in, err := extractAttachmentUpload(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	defer in.Close()
	att, err := rt.deps.Content.UploadAttachment(r.Context(), actor, threadID, in)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if att.MessageID != nil {
		rt.publishThreadMessageWakeup(r.Context(), threadID, *att.MessageID, domain.MessageKindMessage)
	}
	resp := attachmentUploadResponse{Attachment: attachmentToJSON(att)}
	if att.MessageID != nil {
		msg := attachmentUploadMessage{ID: *att.MessageID}
		if disp := strings.TrimSpace(r.URL.Query().Get("display")); disp != "" {
			msg.Display = disp
		}
		resp.Message = &msg
	}
	WriteJSON(w, http.StatusCreated, resp)
}

func extractAttachmentUpload(w http.ResponseWriter, r *http.Request) (app.UploadAttachmentInput, error) {
	rawCT := r.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(rawCT)
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))

	switch mediaType {
	case "multipart/form-data":
		return extractMultipartAttachment(w, r)
	case "application/json":
		return extractJSONAttachment(w, r)
	default:
		return extractRawAttachment(w, r, rawCT), nil
	}
}

func extractMultipartAttachment(w http.ResponseWriter, r *http.Request) (app.UploadAttachmentInput, error) {
	r.Body = http.MaxBytesReader(w, r.Body, apiv3.AttachmentMaxBytes+1<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return app.UploadAttachmentInput{}, domain.NewRefusal(
				http.StatusRequestEntityTooLarge,
				apiv3.CodeAttachmentTooLarge,
				"Attachment exceeds the 100 MiB size limit.",
				"Upload a smaller file.",
			)
		}
		return app.UploadAttachmentInput{}, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid multipart upload.", "Provide a valid multipart/form-data file part.").WithCause(err)
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		// Fall back to first available file part.
		if r.MultipartForm != nil {
			for _, list := range r.MultipartForm.File {
				if len(list) > 0 {
					hdr = list[0]
					file, err = hdr.Open()
					break
				}
			}
		}
	}
	if err != nil || file == nil {
		return app.UploadAttachmentInput{}, domain.InvalidInput(apiv3.CodeEmptyAttachment, "Missing file part in multipart upload.", "Include a 'file' form field.")
	}
	// The part is streamed to the object store (spooled to disk past 32 MiB by
	// the multipart parser), never read whole into memory.
	size := int64(-1)
	if hdr != nil {
		size = hdr.Size
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" && hdr != nil {
		name = hdr.Filename
	}
	partCT := ""
	if hdr != nil {
		partCT = hdr.Header.Get("Content-Type")
	}
	var formCarrier *bool
	if rawForm := strings.ToLower(strings.TrimSpace(r.FormValue("carrier"))); rawForm != "" {
		switch rawForm {
		case "false", "0", "no":
			v := false
			formCarrier = &v
		case "true", "1", "yes":
			v := true
			formCarrier = &v
		}
	}
	carrier := parseCarrierFlag(r, formCarrier)
	return app.UploadAttachmentInput{
		Name:               name,
		ContentType:        resolveAttachmentContentType(name, partCT, nil),
		Body:               file,
		Size:               size,
		Release:            func() { _ = file.Close() }, // read-only multipart body
		SkipCarrierMessage: !carrier,
	}, nil
}

func extractJSONAttachment(w http.ResponseWriter, r *http.Request) (app.UploadAttachmentInput, error) {
	var body struct {
		Name          string `json:"name"`
		ContentType   string `json:"content_type"`
		DataBase64    string `json:"data_base64"`
		ContentBase64 string `json:"content_base64"`
		Data          string `json:"data"`
		Carrier       *bool  `json:"carrier"`
	}
	if err := DecodeJSON(w, r, &body, apiv3.AttachmentMaxBytes+1<<20); err != nil {
		return app.UploadAttachmentInput{}, err
	}
	encoded := body.DataBase64
	if encoded == "" {
		encoded = body.ContentBase64
	}
	if encoded == "" {
		encoded = body.Data
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return app.UploadAttachmentInput{}, domain.InvalidInput(apiv3.CodeInvalidField, "Attachment data is not valid base64.", "Encode binary content with standard base64.")
	}
	name := body.Name
	if name == "" {
		name = r.URL.Query().Get("name")
	}
	carrier := parseCarrierFlag(r, body.Carrier)
	return app.UploadAttachmentInput{
		Name:               name,
		ContentType:        resolveAttachmentContentType(name, body.ContentType, raw),
		Data:               raw,
		SkipCarrierMessage: !carrier,
	}, nil
}

// extractRawAttachment streams a raw body upload, used by the contract suite: the
// body stays bounded by the size ceiling, and an oversized upload surfaces as a 413
// from the reader.
func extractRawAttachment(w http.ResponseWriter, r *http.Request, rawCT string) app.UploadAttachmentInput {
	limited := &maxBytesUploadReader{r: http.MaxBytesReader(w, r.Body, apiv3.AttachmentMaxBytes+1)}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		name = strings.TrimSpace(r.Header.Get("X-Filename"))
	}
	carrier := parseCarrierFlag(r, nil)
	return app.UploadAttachmentInput{
		Name:               name,
		ContentType:        resolveAttachmentContentType(name, rawCT, nil),
		Body:               limited,
		Size:               r.ContentLength,
		SkipCarrierMessage: !carrier,
	}
}

// maxBytesUploadReader converts the http.MaxBytesError of a streamed body into the
// attachment-too-large refusal.
type maxBytesUploadReader struct{ r io.Reader }

func (m *maxBytesUploadReader) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	var maxErr *http.MaxBytesError
	if err != nil && errors.As(err, &maxErr) {
		return n, domain.NewRefusal(
			http.StatusRequestEntityTooLarge,
			apiv3.CodeAttachmentTooLarge,
			"Attachment exceeds the 100 MiB size limit.",
			"Upload a smaller file.",
		)
	}
	return n, err
}

func parseCarrierFlag(r *http.Request, formOrBody *bool) bool {
	if formOrBody != nil {
		return *formOrBody
	}
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("carrier")))
	switch raw {
	case "false", "0", "no":
		return false
	case "true", "1", "yes":
		return true
	}
	return true
}

func resolveAttachmentContentType(name, rawCT string, data []byte) string {
	if len(data) > 0 {
		return domain.DetectAttachmentContentType(data)
	}
	mt, _, err := mime.ParseMediaType(rawCT)
	if err == nil {
		mt = strings.ToLower(strings.TrimSpace(mt))
	} else {
		mt = strings.ToLower(strings.TrimSpace(rawCT))
	}
	if mt != "" && mt != "application/octet-stream" {
		if _, ok := domain.AllowedAttachmentContentTypes[mt]; ok {
			return mt
		}
		if mt == "image/svg+xml" || mt == "text/html" || mt == "application/xhtml+xml" ||
			mt == "text/xml" || mt == "application/xml" ||
			mt == "text/javascript" || mt == "application/javascript" ||
			strings.HasPrefix(mt, "text/") ||
			strings.Contains(mt, "svg") || strings.Contains(mt, "html") || strings.Contains(mt, "script") {
			return "text/plain"
		}
		return "application/octet-stream"
	}
	if ext := strings.ToLower(path.Ext(strings.TrimSpace(name))); ext != "" {
		switch ext {
		case ".webp":
			return "image/webp"
		case ".png":
			return "image/png"
		case ".jpg", ".jpeg":
			return "image/jpeg"
		case ".gif":
			return "image/gif"
		case ".pdf":
			return "application/pdf"
		case ".zip":
			return "application/zip"
		}
	}
	return "application/octet-stream"
}

func (rt *Router) handleListAttachments(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeArchived := queryBool(r, "archived")
	limit := queryInt(r, "limit", apiv3.PageLimitDefault)
	list, err := rt.deps.Content.ListAttachments(r.Context(), actor, threadID, includeArchived, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("order")), "recent") {
		for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
			list[i], list[j] = list[j], list[i]
		}
	}
	attIDs := make([]int64, 0, len(list))
	for _, att := range list {
		attIDs = append(attIDs, att.ID)
	}
	decksByAtt, err := rt.loadAttachmentDecksBulk(r.Context(), attIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]attachmentResponse, 0, len(list))
	for _, att := range list {
		item := attachmentToJSON(att)
		if info, ok := decksByAtt[att.ID]; ok {
			item.DeckID = info.DeckID
			item.DocumentTitle = info.DocumentTitle
		}
		items = append(items, item)
	}
	WriteJSON(w, http.StatusOK, attachmentListResponse{
		Items:      items,
		Total:      len(items),
		HasMore:    false,
		NextCursor: nil,
	})
}

func clearWriteDeadline(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return
	}
}
