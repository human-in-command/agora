package httpapi

import (
	"encoding/json"
	"strings"
	"time"

	"odea/server/internal/app"
)

func sanitizeGuestJSONHandle(authorKind, handle, author string) string {
	switch authorKind {
	case "system", "systeme":
		return ""
	case "human":
		return handle
	case "guest":
		if strings.Contains(handle, "@") || strings.Contains(handle, "#") {
			if author != "" {
				return author
			}
		}
		return handle
	default:
		if idx := strings.IndexByte(handle, '#'); idx >= 0 {
			handle = handle[:idx]
		}
		if idx := strings.IndexByte(handle, '@'); idx >= 0 {
			handle = handle[:idx]
		}
		return strings.TrimSpace(handle)
	}
}

// guestAccessResponse is the access step carried by a guest message that records
// a gateway event. in and up_to are always null.
type guestAccessResponse struct {
	By        string          `json:"by"`
	ExpiresOn json.RawMessage `json:"expires_on"`
	In        any             `json:"in"`
	Step      string          `json:"step"`
	UpTo      any             `json:"up_to"`
}

// guestMessageResponse is one message of the guest view. attachment, document
// and answer_to are null unless the message metadata fills them.
type guestMessageResponse struct {
	Access       *guestAccessResponse `json:"access"`
	AnswerTo     *int64               `json:"answer_to"`
	At           string               `json:"at"`
	Attachment   any                  `json:"attachment"`
	Author       string               `json:"author"`
	AuthorHandle string               `json:"author_handle"`
	Content      string               `json:"content"`
	Document     any                  `json:"document"`
	ID           int64                `json:"id"`
	Kind         string               `json:"kind"`
	Type         string               `json:"type"`
}

type guestDocumentResponse struct {
	At     string `json:"at"`
	Author string `json:"author"`
	ID     int64  `json:"id"`
	Title  string `json:"title"`
}

// guestViewResponse is the guest view wire shape. Fields follow the sorted JSON
// names, the order the former map encoder used. token and header appear only on
// the activation answer.
type guestViewResponse struct {
	Allowed        []string                `json:"allowed"`
	Closed         bool                    `json:"closed"`
	Documents      []guestDocumentResponse `json:"documents"`
	DocumentsTotal int                     `json:"documents_total"`
	DocumentsCut   bool                    `json:"documents_cut,omitempty"`
	ExpiresOn      string                  `json:"expires_on"`
	Gateway        int64                   `json:"gateway"`
	Header         *string                 `json:"header,omitempty"`
	Help           string                  `json:"help"`
	HistoryScope   string                  `json:"history_scope"`
	Last           int64                   `json:"last"`
	Messages       []guestMessageResponse  `json:"messages"`
	MoreRemaining  bool                    `json:"more_remaining"`
	Name           string                  `json:"name"`
	Older          bool                    `json:"older"`
	Permissions    string                  `json:"permissions"`
	Subject        string                  `json:"subject"`
	Thread         int64                   `json:"thread"`
	Token          *string                 `json:"token,omitempty"`
}

func guestViewToJSON(v app.GuestView) guestViewResponse {
	msgs := make([]guestMessageResponse, 0, len(v.Messages))
	for _, m := range v.Messages {
		authorKind := m.AuthorKind
		if authorKind == "" {
			authorKind = m.Kind
		}
		msgs = append(msgs, guestMessageResponse{
			ID:           m.ID,
			Kind:         authorKind,
			Type:         m.Kind,
			Author:       m.Author,
			AuthorHandle: sanitizeGuestJSONHandle(authorKind, m.AuthorHandle, m.Author),
			Content:      m.Content,
			At:           m.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	docs := make([]guestDocumentResponse, 0, len(v.Documents))
	for _, d := range v.Documents {
		docs = append(docs, guestDocumentResponse{
			ID:     d.ID,
			Title:  d.Title,
			Author: d.Author.Name,
			At:     d.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	return guestViewResponse{
		Gateway:        v.Gateway.ID,
		Thread:         v.Thread.ID,
		Subject:        v.Thread.Subject,
		Name:           v.Gateway.Name,
		Closed:         v.Thread.State != "open",
		ExpiresOn:      v.Gateway.ExpiresAt.UTC().Format(time.RFC3339Nano),
		Permissions:    v.Gateway.NormalizedPermissions(),
		Allowed:        v.Gateway.AllowedActions(),
		HistoryScope:   v.Gateway.HistoryScope(),
		Older:          v.Gateway.SinceMessageID != nil,
		Help:           "Guest gateway: this thread only. Use X-Odea-Passerelle header.",
		Messages:       msgs,
		Documents:      docs,
		DocumentsTotal: len(docs),
		DocumentsCut:   v.DocumentsCut,
		Last:           v.LastID,
		MoreRemaining:  v.MoreRemaining,
	}
}
