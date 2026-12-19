package httpapi

import (
	"encoding/json"
	"fmt"
	"time"

	"odea/server/internal/domain"
)

// optionalText is a string field that is either absent from the JSON, null, or
// a string. The zero value is absent.
type optionalText struct {
	set  bool
	text *string
}

func textValue(s string) optionalText { return optionalText{set: true, text: &s} }

func textNull() optionalText { return optionalText{set: true} }

func (o optionalText) IsZero() bool { return !o.set }

// WebContractType declares the TypeScript shape MarshalJSON writes, for the
// generated screen types (odea-webcontract).
func (optionalText) WebContractType() string { return "string | null" }

func (o optionalText) MarshalJSON() ([]byte, error) {
	if o.text == nil {
		return []byte("null"), nil
	}
	return json.Marshal(*o.text)
}

// gatewayResponse is the gateway wire shape. Fields follow the sorted JSON names,
// the order the former map encoder used. code, doc, doc_link, link and to_send
// are absent until the entry link is set, and then hold either the value or null.
type gatewayResponse struct {
	ActivatedAt  *string      `json:"activated_at"`
	Code         optionalText `json:"code,omitzero"`
	CreatedAt    string       `json:"created_at"`
	CreatedBy    string       `json:"created_by"`
	Doc          optionalText `json:"doc,omitzero"`
	DocLink      optionalText `json:"doc_link,omitzero"`
	ExpiresOn    string       `json:"expires_on"`
	HistoryScope string       `json:"history_scope"`
	ID           int64        `json:"id"`
	Link         optionalText `json:"link,omitzero"`
	Listening    bool         `json:"listening"`
	Name         string       `json:"name"`
	Permissions  string       `json:"permissions"`
	ReadUpTo     *int64       `json:"read_up_to"`
	RevokedBy    *string      `json:"revoked_by"`
	RevokedOn    *string      `json:"revoked_on"`
	SeenOn       *string      `json:"seen_on"`
	State        string       `json:"state"`
	ThreadID     int64        `json:"thread_id"`
	ToSend       optionalText `json:"to_send,omitzero"`
}

func gatewayToJSON(gw domain.GatewayRecord, now time.Time) gatewayResponse {
	return gatewayResponse{
		ID:           gw.ID,
		ThreadID:     gw.ThreadID,
		Name:         gw.Name,
		State:        gw.State(now),
		Listening:    isGuestListening(gw.ID),
		HistoryScope: gw.HistoryScope(),
		Permissions:  gw.NormalizedPermissions(),
		ReadUpTo:     gw.ReadUpTo,
		CreatedBy:    gw.CreatedBy,
		CreatedAt:    gw.CreatedAt.UTC().Format(time.RFC3339Nano),
		ExpiresOn:    gw.ExpiresAt.UTC().Format(time.RFC3339Nano),
		ActivatedAt:  timeTextOrNil(gw.ActivatedAt),
		SeenOn:       timeTextOrNil(gw.LastSeenAt),
		RevokedOn:    timeTextOrNil(gw.RevokedAt),
		RevokedBy:    textOrNil(gw.RevokedByUser),
	}
}

// withEntryLink adds the one-time code, the entry link, the ready-to-send
// message, and the Markdown API guide.
func (g gatewayResponse) withEntryLink(code, baseURL string) gatewayResponse {
	link := baseURL + "/guest#" + code
	docLink := baseURL + "/gateway/doc"
	g.Code = textValue(code)
	g.Link = textValue(link)
	g.ToSend = textValue(fmt.Sprintf("%s\nCode: %s\nAgent guide: %s", link, code, docLink))
	g.DocLink = textValue(docLink)
	g.Doc = textValue(renderGatewayDocMarkdown(baseURL))
	return g
}

// withHiddenEntryLink marks the code, the link and the guide as null, for a
// reader who may not see the secrets, and keeps the guide location.
func (g gatewayResponse) withHiddenEntryLink(baseURL string) gatewayResponse {
	g.Code = textNull()
	g.Link = textNull()
	g.Doc = textNull()
	g.ToSend = textNull()
	g.DocLink = textValue(baseURL + "/gateway/doc")
	return g
}

// gatewayListItem renders one gateway of the list: with its entry link when the
// reader may see the code and it can be recomputed, else with the secrets hidden.
func gatewayListItem(gw domain.GatewayRecord, now time.Time, baseURL, code string, hasCode bool) gatewayResponse {
	item := gatewayToJSON(gw, now)
	if hasCode {
		return item.withEntryLink(code, baseURL)
	}
	return item.withHiddenEntryLink(baseURL)
}

// gatewayListResponse is the answer of the gateway list.
type gatewayListResponse struct {
	Gateways []gatewayResponse `json:"gateways"`
}

// gatewayProposalResponse is the wire shape of a guest gateway proposal.
// target_gateway_id is null for a create proposal; all other fields are always
// present.
type gatewayProposalResponse struct {
	Action          domain.GatewayProposalAction    `json:"action"`
	CreatedAt       string                          `json:"created_at"`
	DurationH       int                             `json:"duration_h"`
	HistoryScope    domain.GatewayHistoryScope      `json:"history_scope"`
	ID              int64                           `json:"id"`
	Message         string                          `json:"message"`
	Name            string                          `json:"name"`
	Permissions     domain.GatewayPermission        `json:"permissions"`
	RequesterHandle string                          `json:"requester_handle"`
	State           domain.GatewayProposalWireState `json:"state"`
	TargetGatewayID *int64                          `json:"target_gateway_id"`
	ThreadID        int64                           `json:"thread_id"`
}

// approveGatewayProposalResponse is returned when approving a gateway proposal.
// Both fields are always present.
type approveGatewayProposalResponse struct {
	Action  domain.GatewayProposalAction `json:"action"`
	Gateway gatewayResponse              `json:"gateway"`
}

// rejectGatewayProposalResponse is returned when rejecting a gateway proposal.
// proposal is always present.
type rejectGatewayProposalResponse struct {
	Proposal gatewayProposalResponse `json:"proposal"`
}

// gatewayDocumentResponse is returned by GET /api/v3/gateway/documents/{doc_id}.
// All fields are always present.
type gatewayDocumentResponse struct {
	At      string `json:"at"`
	Author  string `json:"author"`
	Content string `json:"content"`
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Version int    `json:"version"`
}
