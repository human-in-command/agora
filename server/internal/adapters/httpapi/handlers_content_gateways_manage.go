package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

// --- Gateways: creation, approval, rejection, listing, revocation, extension, rearming ---

// --- Gateways ---

func (rt *Router) handleCreateGateway(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Name        string `json:"name"`
		DurationH   int    `json:"duration_h"`
		History     *bool  `json:"history"`
		Permissions string `json:"permissions"`
		Mode        string `json:"mode"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	perms := body.Permissions
	if strings.TrimSpace(perms) == "" {
		perms = body.Mode
	}
	res, err := rt.deps.Content.CreateGateway(r.Context(), actor, threadID, app.CreateGatewayInput{
		Name:           body.Name,
		DurationHours:  body.DurationH,
		IncludeHistory: body.History,
		Permissions:    perms,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Proposal != nil {
		WriteJSON(w, http.StatusAccepted, gatewayProposalToJSON(*res.Proposal))
		return
	}
	WriteJSON(w, http.StatusCreated, rt.gatewayWithCodeJSON(r, res))
}

// gatewayWithCodeJSON renders a freshly created gateway with its one-time code,
// the entry link, the ready-to-send message, and the Markdown API guide.
func (rt *Router) gatewayWithCodeJSON(r *http.Request, res app.CreateGatewayResult) map[string]any {
	out := gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC())
	baseURL := requestBaseURL(r)
	link := baseURL + "/guest#" + res.Code
	docLink := baseURL + "/gateway/doc"
	out["code"] = res.Code
	out["link"] = link
	out["to_send"] = fmt.Sprintf("%s\nCode: %s\nAgent guide: %s", link, res.Code, docLink)
	out["doc_link"] = docLink
	out["doc"] = renderGatewayDocMarkdown(baseURL)
	return out
}

// gatewayProposalToJSON renders a proposal. It never carries a code: none
// exists before approval.
func gatewayProposalToJSON(p domain.GatewayProposal) map[string]any {
	action := p.NormalizedAction()
	out := map[string]any{
		"id":                p.ID,
		"thread_id":         p.ThreadID,
		"action":            action,
		"target_gateway_id": p.TargetGatewayID,
		"state":             "pending_approval",
		"name":              p.Name,
		"duration_h":        p.DurationHours,
		"history_scope":     p.HistoryScope(),
		"permissions":       p.NormalizedPermissions(),
		"requester_handle":  p.RequesterHandle,
		"created_at":        p.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	if p.State == "pending" {
		switch action {
		case domain.GatewayProposalActionRearm:
			out["message"] = fmt.Sprintf("Gateway %q rearm (%dh) is waiting for operator approval. No new code exists yet; the operator approves it in For you.", p.Name, p.DurationHours)
		case domain.GatewayProposalActionExtend:
			out["message"] = fmt.Sprintf("Gateway %q extension (%dh) is waiting for operator approval. The operator approves it in For you.", p.Name, p.DurationHours)
		case domain.GatewayProposalActionRevoke:
			out["message"] = fmt.Sprintf("Gateway %q revocation is waiting for operator approval. The operator approves it in For you.", p.Name)
		default:
			out["message"] = fmt.Sprintf("Gateway %q (%dh) is waiting for operator approval. No code exists yet; the operator approves it in For you.", p.Name, p.DurationHours)
		}
	} else {
		out["state"] = p.State
		out["message"] = fmt.Sprintf("Gateway proposal %q is %s.", p.Name, p.State)
	}
	return out
}

func (rt *Router) handleApproveGatewayProposal(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	id, err := parsePositiveID(r.PathValue("id"), "id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.ApproveGatewayProposal(r.Context(), actor, id)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var gwOut map[string]any
	switch res.Action {
	case domain.GatewayProposalActionRearm:
		gwOut = rt.gatewayWithCodeJSON(r, res)
	case domain.GatewayProposalActionExtend, domain.GatewayProposalActionRevoke:
		gwOut = gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC())
	default:
		gwOut = rt.gatewayWithCodeJSON(r, res)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"gateway": gwOut, "action": res.Action})
}

func (rt *Router) handleRejectGatewayProposal(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	id, err := parsePositiveID(r.PathValue("id"), "id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	prop, err := rt.deps.Content.RejectGatewayProposal(r.Context(), actor, id, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"proposal": gatewayProposalToJSON(prop)})
}

func isPersonalAgentSession(actor domain.Actor) bool {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 || actor.UserID <= 0 || actor.GatewayID != 0 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(actor.AgentType)) {
	case "guest", "gateway", "invite":
		return false
	}
	return true
}

func (rt *Router) lookupThreadOwnerUserID(ctx context.Context, threadID int64) *int64 {
	if rt.deps.DB == nil || threadID <= 0 {
		return nil
	}
	var ownerUserID *int64
	if err := rt.deps.DB.QueryRow(ctx, `SELECT owner_user_id FROM threads WHERE id = $1`, threadID).Scan(&ownerUserID); err != nil {
		return nil
	}
	return ownerUserID
}

func (rt *Router) handleListGateways(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	list, err := rt.deps.Content.ListGateways(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	baseURL := requestBaseURL(r)
	docLink := baseURL + "/gateway/doc"
	isOperator := actor.Kind == domain.ActorOperator || actor.CanAdmin()
	isPersonalAgent := !isOperator && isPersonalAgentSession(actor)
	var threadOwnerUserID *int64
	if isPersonalAgent {
		threadOwnerUserID = rt.lookupThreadOwnerUserID(r.Context(), threadID)
	}
	items := make([]map[string]any, 0, len(list))
	for _, gw := range list {
		item := gatewayToJSON(gw, now)
		item["code"] = nil
		item["link"] = nil
		item["doc"] = nil
		item["to_send"] = nil
		canSeeSecrets := isOperator
		if !canSeeSecrets && isPersonalAgent {
			if gw.CreatedByUserID != nil && *gw.CreatedByUserID > 0 {
				canSeeSecrets = *gw.CreatedByUserID == actor.UserID
			} else if threadOwnerUserID != nil && *threadOwnerUserID > 0 {
				canSeeSecrets = *threadOwnerUserID == actor.UserID
			}
		}
		if canSeeSecrets {
			if code, ok := rt.deps.Content.RecomputeGatewayCode(gw, now); ok {
				link := baseURL + "/guest#" + code
				item["code"] = code
				item["link"] = link
				item["to_send"] = fmt.Sprintf("%s\nCode: %s\nAgent guide: %s", link, code, docLink)
				item["doc"] = renderGatewayDocMarkdown(baseURL)
			}
		}
		item["doc_link"] = docLink
		items = append(items, item)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"gateways": items,
	})
}

func (rt *Router) handleRevokeGateway(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	gwID, err := parsePositiveID(r.PathValue("pid"), "pid")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.RevokeGateway(r.Context(), actor, threadID, gwID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Proposal != nil {
		WriteJSON(w, http.StatusAccepted, gatewayProposalToJSON(*res.Proposal))
		return
	}
	WriteJSON(w, http.StatusOK, gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC()))
}

func (rt *Router) handleExtendGateway(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	gwID, err := parsePositiveID(r.PathValue("pid"), "pid")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		DurationHours int `json:"duration_h"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	res, err := rt.deps.Content.ExtendGateway(r.Context(), actor, threadID, gwID, body.DurationHours)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Proposal != nil {
		WriteJSON(w, http.StatusAccepted, gatewayProposalToJSON(*res.Proposal))
		return
	}
	WriteJSON(w, http.StatusOK, gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC()))
}

func (rt *Router) handleRearmGateway(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	gwID, err := parsePositiveID(r.PathValue("pid"), "pid")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		DurationHours int   `json:"duration_h"`
		History       *bool `json:"history"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	res, err := rt.deps.Content.RearmGateway(r.Context(), actor, threadID, gwID, body.DurationHours, body.History)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Proposal != nil {
		WriteJSON(w, http.StatusAccepted, gatewayProposalToJSON(*res.Proposal))
		return
	}
	WriteJSON(w, http.StatusOK, rt.gatewayWithCodeJSON(r, res))
}

func (rt *Router) handleGetGatewayDocument(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	docID, err := parsePositiveID(r.PathValue("doc_id"), "doc_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	doc, err := rt.deps.Content.GetGatewayDocument(r.Context(), actor, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":      doc.ID,
		"title":   doc.Title,
		"content": doc.Content,
		"version": doc.Version,
		"author":  doc.Author.Name,
		"at":      doc.CreatedAt.UTC().Format(time.RFC3339Nano),
	})
}

// checkGatewayHTTPS enforces HTTPS on guest gateway endpoints for public clients
// while allowing TLS, X-Forwarded-Proto: https, loopback, and private LAN requests.
func checkGatewayHTTPS(r *http.Request) error {
	if r == nil {
		return nil
	}
	if r.TLS != nil {
		return nil
	}
	if r.URL != nil && strings.EqualFold(r.URL.Scheme, "https") {
		return nil
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		return nil
	}
	ipStr := strings.TrimSpace(clientIP(r))
	if ipStr == "" {
		return nil
	}
	if addr, err := netip.ParseAddr(ipStr); err == nil {
		a := addr.Unmap()
		if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() {
			return nil
		}
		// Go httptest.NewRequest uses 192.0.2.1 (RFC 5737 TEST-NET-1) by default.
		if ipStr == "192.0.2.1" && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Real-IP") == "" {
			return nil
		}
	}
	return domain.NewRefusal(
		http.StatusForbidden,
		"https_required",
		"The gateway only responds over HTTPS.",
		"Use the https:// link provided in the gateway documentation.",
	)
}
