package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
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
