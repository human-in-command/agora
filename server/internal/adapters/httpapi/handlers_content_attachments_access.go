package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

var (
	attachmentTokenSecretOnce sync.Once
	attachmentTokenSecret     []byte
)

func getAttachmentTokenSecret() []byte {
	attachmentTokenSecretOnce.Do(func() {
		attachmentTokenSecret = make([]byte, 32)
		_, _ = rand.Read(attachmentTokenSecret)
	})
	return attachmentTokenSecret
}

func (rt *Router) attachmentTokenSecret() []byte {
	if rt.deps.Content != nil {
		if derived := rt.deps.Content.AttachmentTokenSecret(); len(derived) > 0 {
			return derived
		}
	}
	return getAttachmentTokenSecret()
}

func (rt *Router) signAttachmentToken(threadID, attID int64, expiresAt time.Time) string {
	payload := fmt.Sprintf("%d:%d:%d", threadID, attID, expiresAt.Unix())
	mac := hmac.New(sha256.New, rt.attachmentTokenSecret())
	_, _ = mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + ":" + sig))
}

func (rt *Router) verifyAttachmentToken(rawTok string, threadID, attID int64) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(rawTok))
	if err != nil {
		return false
	}
	parts := strings.Split(string(decoded), ":")
	if len(parts) != 4 {
		return false
	}
	gotTID, err1 := strconv.ParseInt(parts[0], 10, 64)
	gotAID, err2 := strconv.ParseInt(parts[1], 10, 64)
	expUnix, err3 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	if gotTID != threadID || gotAID != attID {
		return false
	}
	if rt.deps.Clock.Now().UTC().Unix() > expUnix {
		return false
	}
	payload := fmt.Sprintf("%d:%d:%d", gotTID, gotAID, expUnix)
	mac := hmac.New(sha256.New, rt.attachmentTokenSecret())
	_, _ = mac.Write([]byte(payload))
	expectedSig := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(parts[3]), []byte(expectedSig))
}

func (rt *Router) getAttachmentMetadataForRequest(r *http.Request, actor domain.Actor, threadID, attID int64) (domain.Attachment, error) {
	var (
		att domain.Attachment
		err error
	)
	if actor.IsAuthenticated() {
		att, err = rt.deps.Content.GetAttachmentMetadata(r.Context(), actor, threadID, attID)
	} else {
		tok := strings.TrimSpace(r.URL.Query().Get("token"))
		if tok == "" || !rt.verifyAttachmentToken(tok, threadID, attID) {
			return domain.Attachment{}, domain.Unauthorized(
				apiv3.CodeUnknownToken,
				"Attachment download token is missing, invalid, or expired.",
				"Request a fresh download token via /attachments/{id}/token.",
			)
		}
		att, err = rt.deps.Content.GetAttachmentMetadataByToken(r.Context(), threadID, attID)
	}
	if err == nil {
		att.ContentType = resolveAttachmentContentType(att.Name, att.ContentType, nil)
	}
	return att, err
}

func (rt *Router) downloadAttachmentForRequest(r *http.Request, actor domain.Actor, threadID, attID int64) (domain.Attachment, io.ReadCloser, error) {
	var (
		att domain.Attachment
		rc  io.ReadCloser
		err error
	)
	if actor.IsAuthenticated() {
		att, rc, err = rt.deps.Content.DownloadAttachment(r.Context(), actor, threadID, attID)
	} else {
		tok := strings.TrimSpace(r.URL.Query().Get("token"))
		if tok == "" || !rt.verifyAttachmentToken(tok, threadID, attID) {
			return domain.Attachment{}, nil, domain.Unauthorized(
				apiv3.CodeUnknownToken,
				"Attachment download token is missing, invalid, or expired.",
				"Request a fresh download token via /attachments/{id}/token.",
			)
		}
		att, rc, err = rt.deps.Content.DownloadAttachmentByToken(r.Context(), threadID, attID)
	}
	if err == nil {
		att.ContentType = resolveAttachmentContentType(att.Name, att.ContentType, nil)
	}
	return att, rc, err
}

func sanitizeDispositionFilename(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if r >= 32 && r < 127 && r != '"' && r != '\\' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "attachment"
	}
	return b.String()
}

func (rt *Router) handleDownloadAttachment(w http.ResponseWriter, r *http.Request) {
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
	defer func() { _ = rc.Close() }() // read-only object stream

	servedCT, mode := domain.AttachmentDownloadPolicy(att.ContentType)
	w.Header().Set("Content-Type", servedCT)
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", mode, sanitizeDispositionFilename(att.Name)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if att.SHA256 != "" {
		w.Header().Set("ETag", fmt.Sprintf("%q", att.SHA256))
	}
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(w, r, att.Name, att.CreatedAt, rs)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(att.SizeBytes, 10))
	w.WriteHeader(http.StatusOK)
	// Best-effort streaming copy after headers are committed.
	_, _ = io.Copy(w, rc)
}

func (rt *Router) handleAttachmentToken(w http.ResponseWriter, r *http.Request) {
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
	if _, err := rt.deps.Content.GetAttachmentMetadata(r.Context(), actor, threadID, attID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	expiresAt := rt.deps.Clock.Now().UTC().Add(2 * time.Hour)
	tok := rt.signAttachmentToken(threadID, attID, expiresAt)
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, attachmentTokenResponse{
		Token:      tok,
		ExpiresAt:  expiresAt.Format(time.RFC3339Nano),
		ExpiresInS: 7200,
	})
}
