package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/server/internal/ports"
)

const gatewayWireBaseURL = "https://odea.example"

// expandGatewayDoc swaps the placeholder for the rendered guide, so the test
// pins the object shape and not the Markdown text.
func expandGatewayDoc(t *testing.T, want string) string {
	t.Helper()
	doc, err := json.Marshal(renderGatewayDocMarkdown(gatewayWireBaseURL))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(want, `"@@DOC@@"`, string(doc), 1)
}

// TestGatewayJSONWireShape pins the gateway object on the wire: plain, with its
// one-time entry link, and as a list item that hides the code. The expected
// strings were produced by the map-based encoder before the gateway became a
// typed struct.
func TestGatewayJSONWireShape(t *testing.T) {
	plain := map[string]string{
		"active_read_only":   "{\"activated_at\":\"2026-12-01T11:00:00Z\",\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"agent-a@m1\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"history_scope\":\"all\",\"id\":6,\"listening\":false,\"name\":\"Reader\",\"permissions\":\"read_only\",\"read_up_to\":42,\"revoked_by\":null,\"revoked_on\":null,\"seen_on\":\"2026-12-01T12:00:00Z\",\"state\":\"active\",\"thread_id\":20}",
		"expired_write_only": "{\"activated_at\":null,\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"louis\",\"expires_on\":\"2026-12-01T11:00:00Z\",\"history_scope\":\"since_creation\",\"id\":8,\"listening\":false,\"name\":\"Late\",\"permissions\":\"write_only\",\"read_up_to\":null,\"revoked_by\":null,\"revoked_on\":null,\"seen_on\":null,\"state\":\"expired\",\"thread_id\":22}",
		"fresh":              "{\"activated_at\":null,\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"louis\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"history_scope\":\"since_creation\",\"id\":5,\"listening\":false,\"name\":\"Guest\",\"permissions\":\"read_write\",\"read_up_to\":null,\"revoked_by\":null,\"revoked_on\":null,\"seen_on\":null,\"state\":\"to_activate\",\"thread_id\":20}",
		"revoked":            "{\"activated_at\":\"2026-12-01T11:00:00Z\",\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"louis\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"history_scope\":\"since_creation\",\"id\":7,\"listening\":false,\"name\":\"Gone\",\"permissions\":\"read_ask\",\"read_up_to\":null,\"revoked_by\":\"louis\",\"revoked_on\":\"2026-12-01T13:00:00Z\",\"seen_on\":null,\"state\":\"revoked\",\"thread_id\":21}",
	}
	withCode := map[string]string{
		"active_read_only":   "{\"activated_at\":\"2026-12-01T11:00:00Z\",\"code\":\"CODE\",\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"agent-a@m1\",\"doc\":\"@@DOC@@\",\"doc_link\":\"https://odea.example/gateway/doc\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"history_scope\":\"all\",\"id\":6,\"link\":\"https://odea.example/guest#CODE\",\"listening\":false,\"name\":\"Reader\",\"permissions\":\"read_only\",\"read_up_to\":42,\"revoked_by\":null,\"revoked_on\":null,\"seen_on\":\"2026-12-01T12:00:00Z\",\"state\":\"active\",\"thread_id\":20,\"to_send\":\"https://odea.example/guest#CODE\\nCode: CODE\\nAgent guide: https://odea.example/gateway/doc\"}",
		"expired_write_only": "{\"activated_at\":null,\"code\":\"CODE\",\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"louis\",\"doc\":\"@@DOC@@\",\"doc_link\":\"https://odea.example/gateway/doc\",\"expires_on\":\"2026-12-01T11:00:00Z\",\"history_scope\":\"since_creation\",\"id\":8,\"link\":\"https://odea.example/guest#CODE\",\"listening\":false,\"name\":\"Late\",\"permissions\":\"write_only\",\"read_up_to\":null,\"revoked_by\":null,\"revoked_on\":null,\"seen_on\":null,\"state\":\"expired\",\"thread_id\":22,\"to_send\":\"https://odea.example/guest#CODE\\nCode: CODE\\nAgent guide: https://odea.example/gateway/doc\"}",
		"fresh":              "{\"activated_at\":null,\"code\":\"CODE\",\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"louis\",\"doc\":\"@@DOC@@\",\"doc_link\":\"https://odea.example/gateway/doc\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"history_scope\":\"since_creation\",\"id\":5,\"link\":\"https://odea.example/guest#CODE\",\"listening\":false,\"name\":\"Guest\",\"permissions\":\"read_write\",\"read_up_to\":null,\"revoked_by\":null,\"revoked_on\":null,\"seen_on\":null,\"state\":\"to_activate\",\"thread_id\":20,\"to_send\":\"https://odea.example/guest#CODE\\nCode: CODE\\nAgent guide: https://odea.example/gateway/doc\"}",
		"revoked":            "{\"activated_at\":\"2026-12-01T11:00:00Z\",\"code\":\"CODE\",\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"louis\",\"doc\":\"@@DOC@@\",\"doc_link\":\"https://odea.example/gateway/doc\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"history_scope\":\"since_creation\",\"id\":7,\"link\":\"https://odea.example/guest#CODE\",\"listening\":false,\"name\":\"Gone\",\"permissions\":\"read_ask\",\"read_up_to\":null,\"revoked_by\":\"louis\",\"revoked_on\":\"2026-12-01T13:00:00Z\",\"seen_on\":null,\"state\":\"revoked\",\"thread_id\":21,\"to_send\":\"https://odea.example/guest#CODE\\nCode: CODE\\nAgent guide: https://odea.example/gateway/doc\"}",
	}
	hidden := map[string]string{
		"active_read_only":   "{\"activated_at\":\"2026-12-01T11:00:00Z\",\"code\":null,\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"agent-a@m1\",\"doc\":null,\"doc_link\":\"https://odea.example/gateway/doc\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"history_scope\":\"all\",\"id\":6,\"link\":null,\"listening\":false,\"name\":\"Reader\",\"permissions\":\"read_only\",\"read_up_to\":42,\"revoked_by\":null,\"revoked_on\":null,\"seen_on\":\"2026-12-01T12:00:00Z\",\"state\":\"active\",\"thread_id\":20,\"to_send\":null}",
		"expired_write_only": "{\"activated_at\":null,\"code\":null,\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"louis\",\"doc\":null,\"doc_link\":\"https://odea.example/gateway/doc\",\"expires_on\":\"2026-12-01T11:00:00Z\",\"history_scope\":\"since_creation\",\"id\":8,\"link\":null,\"listening\":false,\"name\":\"Late\",\"permissions\":\"write_only\",\"read_up_to\":null,\"revoked_by\":null,\"revoked_on\":null,\"seen_on\":null,\"state\":\"expired\",\"thread_id\":22,\"to_send\":null}",
		"fresh":              "{\"activated_at\":null,\"code\":null,\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"louis\",\"doc\":null,\"doc_link\":\"https://odea.example/gateway/doc\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"history_scope\":\"since_creation\",\"id\":5,\"link\":null,\"listening\":false,\"name\":\"Guest\",\"permissions\":\"read_write\",\"read_up_to\":null,\"revoked_by\":null,\"revoked_on\":null,\"seen_on\":null,\"state\":\"to_activate\",\"thread_id\":20,\"to_send\":null}",
		"revoked":            "{\"activated_at\":\"2026-12-01T11:00:00Z\",\"code\":null,\"created_at\":\"2026-12-01T10:00:00Z\",\"created_by\":\"louis\",\"doc\":null,\"doc_link\":\"https://odea.example/gateway/doc\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"history_scope\":\"since_creation\",\"id\":7,\"link\":null,\"listening\":false,\"name\":\"Gone\",\"permissions\":\"read_ask\",\"read_up_to\":null,\"revoked_by\":\"louis\",\"revoked_on\":\"2026-12-01T13:00:00Z\",\"seen_on\":null,\"state\":\"revoked\",\"thread_id\":21,\"to_send\":null}",
	}
	check := func(kind, name, got, want string) {
		if got != want {
			t.Errorf("%s %s: gateway JSON changed\n got: %s\nwant: %s", kind, name, got, want)
		}
	}
	for name, gw := range gatewayFixtures() {
		base := gatewayToJSON(gw, gatewayFixtureNow())
		raw, err := json.Marshal(base)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		check("plain", name, string(raw), plain[name])
		raw, _ = json.Marshal(base.withEntryLink("CODE", gatewayWireBaseURL))
		check("with code", name, string(raw), expandGatewayDoc(t, withCode[name]))
		raw, _ = json.Marshal(base.withHiddenEntryLink(gatewayWireBaseURL))
		check("hidden", name, string(raw), hidden[name])
	}
}

// textOf is the string of an optional text, "" when absent or null.
func textOf(o optionalText) string {
	if o.text == nil {
		return ""
	}
	return *o.text
}

// publicGatewayRouter is a router that only knows its public address and clock.
func publicGatewayRouter(publicURL string) *Router {
	return &Router{deps: Dependencies{PublicURL: publicURL, Clock: ports.NewFakeClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))}}
}

// forgedRequest is a request whose Host and forwarded protocol an attacker or a
// stray proxy chose.
func forgedRequest() *http.Request {
	req := httptest.NewRequest(http.MethodPost, "http://forged.example.net:9/api/v3/ui/threads/1/gateways", nil)
	req.Host = "forged.example.net:9"
	req.Header.Set("X-Forwarded-Proto", "http")
	req.Header.Set("X-Forwarded-Host", "forged.example.net")
	return req
}

func TestGatewayCreationLinksUsePublicURL(t *testing.T) {
	gw := domain.GatewayRecord{ID: 5, ThreadID: 20, Name: "Guest"}
	res := app.CreateGatewayResult{Gateway: gw, Code: "abc123"}

	got := publicGatewayRouter("https://odea.example.com").gatewayWithCodeJSON(forgedRequest(), res)
	link := "https://odea.example.com/guest#abc123"
	if textOf(got.Link) != link || textOf(got.DocLink) != "https://odea.example.com/gateway/doc" {
		t.Fatalf("link = %q, doc link = %q, want the public address", textOf(got.Link), textOf(got.DocLink))
	}
	if !strings.Contains(textOf(got.ToSend), link) || !strings.Contains(textOf(got.Doc), "https://odea.example.com/api/v3/gateway/activate") {
		t.Fatalf("message to send and guide must carry the public address, got %q", textOf(got.ToSend))
	}
	if strings.Contains(textOf(got.ToSend), "forged.example.net") || strings.Contains(textOf(got.Doc), "forged.example.net") {
		t.Fatal("a forged Host or X-Forwarded-* header must not reach the link, the message or the guide")
	}

	plain := publicGatewayRouter("").gatewayWithCodeJSON(forgedRequest(), res)
	if textOf(plain.Link) != "http://forged.example.net:9/guest#abc123" {
		t.Fatalf("without a public address the request address is kept, got %q", textOf(plain.Link))
	}
}

func TestGatewayListItemLinksUsePublicURL(t *testing.T) {
	gw := domain.GatewayRecord{ID: 5, ThreadID: 20, Name: "Guest"}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	base := publicGatewayRouter("https://odea.example.com").entryBaseURL(forgedRequest())

	shown := gatewayListItem(gw, now, base, "abc123", true)
	if textOf(shown.Link) != "https://odea.example.com/guest#abc123" || textOf(shown.DocLink) != "https://odea.example.com/gateway/doc" {
		t.Fatalf("listed link = %q, doc link = %q, want the public address", textOf(shown.Link), textOf(shown.DocLink))
	}
	hidden := gatewayListItem(gw, now, base, "", false)
	if hidden.Link.text != nil || hidden.Code.text != nil || textOf(hidden.DocLink) != "https://odea.example.com/gateway/doc" {
		t.Fatalf("a reader without the secrets keeps only the guide location on the public address, got %+v", hidden)
	}
}

func TestGatewayManageResponsesWireUnchanged(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	targetID := int64(44)

	formerProposal := func(p domain.GatewayProposal) map[string]any {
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
				out["message"] = "Gateway \"" + p.Name + "\" rearm (24h) is waiting for operator approval. No new code exists yet; the operator approves it in For you."
			case domain.GatewayProposalActionExtend:
				out["message"] = "Gateway \"" + p.Name + "\" extension (24h) is waiting for operator approval. The operator approves it in For you."
			case domain.GatewayProposalActionRevoke:
				out["message"] = "Gateway \"" + p.Name + "\" revocation is waiting for operator approval. The operator approves it in For you."
			default:
				out["message"] = "Gateway \"" + p.Name + "\" (24h) is waiting for operator approval. No code exists yet; the operator approves it in For you."
			}
		} else {
			out["state"] = p.State
			out["message"] = "Gateway proposal \"" + p.Name + "\" is " + p.State + "."
		}
		return out
	}

	proposals := map[string]domain.GatewayProposal{
		"pending_create": {
			ID: 1, ThreadID: 20, Action: domain.GatewayProposalActionCreate, TargetGatewayID: nil,
			Name: "Guest <1> & co", DurationHours: 24, IncludeHistory: true,
			Permissions: domain.GatewayPermissionReadOnly, RequesterHandle: "agent@box",
			State: "pending", CreatedAt: now,
		},
		"pending_rearm": {
			ID: 2, ThreadID: 20, Action: domain.GatewayProposalActionRearm, TargetGatewayID: &targetID,
			Name: "Guest", DurationHours: 24, IncludeHistory: false,
			Permissions: domain.GatewayPermissionWriteOnly, RequesterHandle: "agent@box",
			State: "pending", CreatedAt: now,
		},
		"pending_extend": {
			ID: 3, ThreadID: 20, Action: domain.GatewayProposalActionExtend, TargetGatewayID: &targetID,
			Name: "Guest", DurationHours: 24, IncludeHistory: true,
			Permissions: domain.GatewayPermissionReadAsk, RequesterHandle: "agent@box",
			State: "pending", CreatedAt: now,
		},
		"pending_revoke": {
			ID: 4, ThreadID: 20, Action: domain.GatewayProposalActionRevoke, TargetGatewayID: &targetID,
			Name: "Guest", DurationHours: 24, IncludeHistory: true,
			Permissions: domain.GatewayPermissionReadWrite, RequesterHandle: "agent@box",
			State: "pending", CreatedAt: now,
		},
		"rejected": {
			ID: 5, ThreadID: 20, Action: "", TargetGatewayID: nil,
			Name: "Guest <X>", DurationHours: 12, IncludeHistory: false,
			Permissions: "", RequesterHandle: "agent@box",
			State: "rejected", CreatedAt: now,
		},
	}

	for name, p := range proposals {
		assertSameWire(t, name, formerProposal(p), gatewayProposalToJSON(p))
	}

	gwOut := gatewayToJSON(domain.GatewayRecord{
		ID: 6, ThreadID: 20, Name: "Reader", CreatedBy: "louis",
		CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour), Permissions: domain.GatewayPermissionReadOnly,
	}, now)
	assertSameWire(t, "approve proposal",
		map[string]any{"gateway": gwOut, "action": domain.GatewayProposalActionExtend},
		approveGatewayProposalResponse{Gateway: gwOut, Action: domain.GatewayProposalActionExtend},
	)

	rej := proposals["rejected"]
	assertSameWire(t, "reject proposal",
		map[string]any{"proposal": formerProposal(rej)},
		rejectGatewayProposalResponse{Proposal: gatewayProposalToJSON(rej)},
	)

	assertSameWire(t, "gateway document",
		map[string]any{
			"id":      int64(9),
			"title":   "Plan <v1> & notes",
			"content": "Body <tag> & text",
			"version": 3,
			"author":  "agent@box",
			"at":      now.UTC().Format(time.RFC3339Nano),
		},
		gatewayDocumentResponse{
			ID:      9,
			Title:   "Plan <v1> & notes",
			Content: "Body <tag> & text",
			Version: 3,
			Author:  "agent@box",
			At:      now.UTC().Format(time.RFC3339Nano),
		},
	)
}
