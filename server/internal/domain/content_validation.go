package domain

import (
	"bytes"
	"encoding/json"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Document, section and attachment validation, with content-type detection.

// DeckChoice defines one verdict option on a review deck.
type DeckChoice struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Resume bool   `json:"resume,omitempty"`
}

// UnmarshalJSON accepts canonical English objects ({key, label, resume}),
// legacy migrated objects ({cle, libelle, reprise}), and bare label strings
// (`"Yes"`).
func (c *DeckChoice) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var label string
		if err := json.Unmarshal(data, &label); err != nil {
			return err
		}
		c.Label = strings.TrimSpace(label)
		c.Key = normalizeLegacyChoiceKey(slugifyChoiceKey(c.Label))
		c.Resume = false
		return nil
	}
	var raw struct {
		Key     string `json:"key"`
		Label   string `json:"label"`
		Resume  *bool  `json:"resume"`
		Cle     string `json:"cle"`
		Libelle string `json:"libelle"`
		Reprise *bool  `json:"reprise"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.Label = raw.Label
	if c.Label == "" {
		c.Label = raw.Libelle
	}
	c.Key = normalizeLegacyChoiceKey(raw.Key)
	if c.Key == "" {
		c.Key = normalizeLegacyChoiceKey(raw.Cle)
	}
	if c.Key == "" && c.Label != "" {
		c.Key = normalizeLegacyChoiceKey(slugifyChoiceKey(c.Label))
	}
	if raw.Resume != nil {
		c.Resume = *raw.Resume
	} else if raw.Reprise != nil {
		c.Resume = *raw.Reprise
	}
	return nil
}

func slugifyChoiceKey(label string) string {
	var b strings.Builder
	prevSep := false
	for _, r := range strings.ToLower(strings.TrimSpace(label)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevSep = false
		} else if !prevSep && b.Len() > 0 {
			b.WriteByte('_')
			prevSep = true
		}
	}
	return strings.Trim(b.String(), "_")
}

// NormalizeDeckChoiceKey maps legacy French verdict keys to canonical English keys.
func NormalizeDeckChoiceKey(key string) string {
	return normalizeLegacyChoiceKey(strings.TrimSpace(key))
}

func normalizeLegacyChoiceKey(key string) string {
	switch key {
	case "retenu":
		return "kept"
	case "a_refaire":
		return "to_redo"
	case "ecarte":
		return "discarded"
	case "a_voir":
		return "to_review"
	default:
		return key
	}
}

// DefaultDeckChoices returns the canonical verdict options for a review deck.
func DefaultDeckChoices() []DeckChoice {
	return []DeckChoice{
		{Key: "kept", Label: "Garder", Resume: false},
		{Key: "to_redo", Label: "Reprendre", Resume: true},
		{Key: "discarded", Label: "Écarter", Resume: false},
	}
}

// BlockAttachment carries the hydrated attachment metadata attached to a deck block.
type BlockAttachment struct {
	ID          int64
	Name        string
	ContentType string
	SizeBytes   int64
	Deleted     bool
}

// SplitSectionContent splits a section block's content into its heading title
// (first line) and optional description (remaining lines).
func SplitSectionContent(content string) (string, *string) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return "", nil
	}
	title, rest, found := strings.Cut(trimmed, "\n")
	title = strings.TrimSpace(title)
	if !found {
		return title, nil
	}
	desc := strings.TrimSpace(rest)
	if desc == "" {
		return title, nil
	}
	return title, &desc
}

// ValidateDocumentTitle collapses whitespace and enforces title bounds.
func ValidateDocumentTitle(raw string) (string, *Refusal) {
	title := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if len(title) < DocumentTitleMinLen || len(title) > DocumentTitleMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Title must be between 1 and 200 characters.",
			"Provide a concise non-empty title up to 200 characters.",
			apiv3.FieldProblem{Name: "title", Problem: "must be between 1 and 200 characters"},
		)
	}
	return title, nil
}

// ValidateDocumentContent enforces Markdown document content bounds.
func ValidateDocumentContent(raw string) (string, *Refusal) {
	if strings.TrimSpace(raw) == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Document content cannot be empty.",
			"Provide non-empty Markdown content.",
			apiv3.FieldProblem{Name: "content", Problem: "must not be empty"},
		)
	}
	if len(raw) > DocumentContentMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Document content exceeds the 100,000-character limit.",
			"Split the document into smaller parts or trim the content.",
			apiv3.FieldProblem{Name: "content", Problem: "exceeds 100000 characters"},
		)
	}
	return raw, nil
}

const sectionTooLongMessage = "A section is a short chapter heading (optional intro up to 400 characters, no tables). Create the section heading alone, then add full content or tables as a separate text block."

func sectionContainsMarkdownTable(content string) bool {
	lines := strings.Split(content, "\n")
	for i := 0; i+1 < len(lines); i++ {
		if reSectionTableRow.MatchString(lines[i]) &&
			reSectionTableSep.MatchString(lines[i+1]) &&
			strings.Contains(lines[i+1], "-") {
			return true
		}
	}
	return false
}

// ValidateSectionContent enforces that a section block stays a short chapter
// heading with an optional brief intro and no Markdown tables.
func ValidateSectionContent(raw string) (string, *Refusal) {
	normalized := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	trimmed := strings.TrimSpace(normalized)
	if trimmed == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Section content cannot be empty.",
			"Provide a non-empty section heading.",
			apiv3.FieldProblem{Name: "content", Problem: "must not be empty"},
		)
	}
	title, desc := SplitSectionContent(trimmed)
	if strings.TrimSpace(strings.TrimLeft(title, "#")) == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Section heading cannot be empty.",
			"Provide a non-empty section heading on the first line.",
			apiv3.FieldProblem{Name: "content", Problem: "missing section heading"},
		)
	}
	tooLong := utf8.RuneCountInString(trimmed) > SectionContentMaxLen ||
		(desc != nil && utf8.RuneCountInString(*desc) > SectionDescriptionMaxLen) ||
		sectionContainsMarkdownTable(trimmed)
	if tooLong {
		return "", InvalidInput(
			apiv3.CodeSectionTooLong,
			sectionTooLongMessage,
			sectionTooLongMessage,
			apiv3.FieldProblem{Name: "content", Problem: "section exceeds length or contains a table"},
		)
	}
	return raw, nil
}

// ValidateAttachmentName sanitizes a filename and enforces length bounds.
func ValidateAttachmentName(raw string) (string, *Refusal) {
	name := strings.TrimSpace(raw)
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	if name == "." || name == "/" || name == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Attachment filename is required.",
			"Provide a valid filename via ?name= or multipart form metadata.",
			apiv3.FieldProblem{Name: "name", Problem: "must be between 1 and 120 characters"},
		)
	}
	if len(name) > AttachmentNameMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Attachment filename exceeds 120 characters.",
			"Shorten the filename to at most 120 characters.",
			apiv3.FieldProblem{Name: "name", Problem: "must be at most 120 characters"},
		)
	}
	return name, nil
}

// NormalizeAttachmentContentType strips parameters and normalizes unknown MIME
// types to application/octet-stream so schema constraints always hold.
func NormalizeAttachmentContentType(raw string) string {
	ct := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	if _, ok := AllowedAttachmentContentTypes[ct]; ok {
		return ct
	}
	return "application/octet-stream"
}

const attachmentMagicHeaderBytes = 48

var (
	mp4FtypBrands = map[string]struct{}{
		"isom": {}, "iso2": {}, "iso4": {}, "iso5": {}, "iso6": {},
		"mp41": {}, "mp42": {}, "avc1": {}, "avc3": {}, "M4V ": {},
		"dash": {}, "MSNV": {}, "qt  ": {},
	}
	m4aFtypBrands = map[string]struct{}{
		"M4A ": {}, "M4B ": {},
	}
)

func isWebMHeader(b []byte) bool {
	if !bytes.HasPrefix(b, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		return false
	}
	limit := len(b) - 5
	for i := 4; i < limit; i++ {
		if b[i] != 0x42 || b[i+1] != 0x82 {
			continue
		}
		sizeByte := b[i+2]
		if sizeByte < 0x80 {
			return false
		}
		n := int(sizeByte & 0x7f)
		end := i + 3 + n
		if end > len(b) {
			return false
		}
		return string(b[i+3:end]) == "webm"
	}
	return false
}

func looksLikeUTF8Text(b []byte, truncated bool) bool {
	if len(b) == 0 {
		return false
	}
	sample := b
	if truncated {
		// Drop up to 3 trailing bytes if slicing at the header cap split a multi-byte UTF-8 rune.
		for trim := 0; trim < 3 && len(sample) > 0 && !utf8.Valid(sample); trim++ {
			sample = sample[:len(sample)-1]
		}
	}
	if len(sample) == 0 || !utf8.Valid(sample) {
		return false
	}
	for _, r := range string(sample) {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}

// DetectAttachmentContentType determines an attachment's canonical MIME type
// strictly from its leading magic bytes (or valid UTF-8 text), never from
// client-supplied Content-Type headers or filename extensions.
// Unrecognized binary payloads fall back to application/octet-stream.
func DetectAttachmentContentType(data []byte) string {
	truncated := len(data) > attachmentMagicHeaderBytes
	b := data
	if truncated {
		b = data[:attachmentMagicHeaderBytes]
	}
	if len(b) == 0 {
		return "application/octet-stream"
	}
	if bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		return "image/png"
	}
	if bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}) {
		return "image/jpeg"
	}
	if bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a")) {
		return "image/gif"
	}
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return "image/webp"
	}
	if bytes.HasPrefix(b, []byte("%PDF-")) {
		return "application/pdf"
	}
	if bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(b, []byte("PK\x05\x06")) {
		return "application/zip"
	}
	if ct := detectAudioVideoContentType(b); ct != "" {
		return ct
	}
	if looksLikeUTF8Text(b, truncated) {
		return "text/plain"
	}
	return "application/octet-stream"
}

// detectAudioVideoContentType matches the audio and video magic headers (mp4
// brands, WebM, Ogg, FLAC, WAV, MPEG audio); "" when none matches.
func detectAudioVideoContentType(b []byte) string {
	if len(b) >= 12 && string(b[4:8]) == "ftyp" {
		if _, ok := mp4FtypBrands[string(b[8:12])]; ok {
			return "video/mp4"
		}
		if _, ok := m4aFtypBrands[string(b[8:12])]; ok {
			return "audio/mp4"
		}
	}
	if isWebMHeader(b) {
		return "video/webm"
	}
	if bytes.HasPrefix(b, []byte("OggS")) {
		return "audio/ogg"
	}
	if bytes.HasPrefix(b, []byte("fLaC")) {
		return "audio/flac"
	}
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE" {
		return "audio/wav"
	}
	if bytes.HasPrefix(b, []byte("ID3")) {
		return "audio/mpeg"
	}
	if len(b) >= 2 && b[0] == 0xff && (b[1]&0xe0) == 0xe0 &&
		((b[1]&0x06) == 0x02 || (b[1]&0x06) == 0x04) &&
		(b[1]&0x18) != 0x08 {
		return "audio/mpeg"
	}
	return ""
}

// AttachmentDownloadPolicy returns the safe Content-Type header value and
// Content-Disposition mode ("inline" or "attachment") for serving a stored
// attachment. Active or legacy unsafe MIME types (such as image/svg+xml or
// text/html) are neutralized and never served as executable inline content.
func AttachmentDownloadPolicy(storedCT string) (servedCT string, disposition string) {
	ct := strings.ToLower(strings.TrimSpace(storedCT))
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	switch ct {
	case "image/png", "image/jpeg", "image/gif", "image/webp",
		"video/mp4", "video/webm",
		"audio/mpeg", "audio/wav", "audio/mp4", "audio/ogg", "audio/flac":
		return ct, "inline"
	case "text/plain":
		return "text/plain; charset=utf-8", "inline"
	case "application/pdf", "application/zip", "application/octet-stream":
		return ct, "attachment"
	}
	if ct == "image/svg+xml" || ct == "text/html" || ct == "application/xhtml+xml" ||
		ct == "text/xml" || ct == "application/xml" ||
		ct == "text/javascript" || ct == "application/javascript" ||
		strings.HasPrefix(ct, "text/") ||
		strings.Contains(ct, "svg") || strings.Contains(ct, "html") || strings.Contains(ct, "script") {
		return "text/plain; charset=utf-8", "attachment"
	}
	return "application/octet-stream", "attachment"
}
