package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestGuestViewJSONWireShape pins the guest view on the wire: the plain view, the
// view enriched with message metadata, the activation view carrying the token,
// and a view with no message. The expected strings were produced by the
// map-based encoder before the guest view became a typed struct.
func TestGuestViewJSONWireShape(t *testing.T) {
	enriched := guestViewToJSON(guestViewFixture())
	applyGuestMessageMeta(&enriched, guestMetaFixture())
	activated := enriched
	token, header := "tok", "X-Agora-Passerelle"
	activated.Token, activated.Header = &token, &header
	noToken := guestViewToJSON(guestViewFixture())
	emptyToken := ""
	noToken.Token, noToken.Header = &emptyToken, &header

	cases := map[string]any{
		"view":                  guestViewToJSON(guestViewFixture()),
		"empty":                 guestViewToJSON(guestEmptyViewFixture()),
		"enriched":              enriched,
		"activated":             activated,
		"activated_empty_token": noToken,
	}
	want := map[string]string{
		"activated":             "{\"allowed\":[\"read\",\"wait\"],\"closed\":false,\"documents\":[{\"at\":\"2026-12-01T10:00:00Z\",\"author\":\"agent-a\",\"id\":10,\"title\":\"Plan\"}],\"documents_total\":1,\"expires_on\":\"2026-12-03T10:00:00Z\",\"gateway\":6,\"header\":\"X-Agora-Passerelle\",\"help\":\"Guest gateway: this thread only. Use X-Agora-Passerelle header.\",\"history_scope\":\"all\",\"last\":5,\"messages\":[{\"access\":null,\"answer_to\":9,\"at\":\"2026-12-01T10:00:00Z\",\"attachment\":null,\"author\":\"Louis\",\"author_handle\":\"louis@pc\",\"content\":\"Bonjour\",\"document\":null,\"id\":1,\"kind\":\"human\",\"type\":\"message\"},{\"access\":{\"by\":\"louis\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"in\":null,\"step\":\"entry\",\"up_to\":null},\"answer_to\":null,\"at\":\"2026-12-01T10:01:00Z\",\"attachment\":null,\"author\":\"Odea\",\"author_handle\":\"\",\"content\":\"Joined\",\"document\":null,\"id\":2,\"kind\":\"system\",\"type\":\"system\"},{\"access\":{\"by\":\"visiteur\",\"expires_on\":\"2026-12-04T10:00:00Z\",\"in\":null,\"step\":\"closing\",\"up_to\":null},\"answer_to\":null,\"at\":\"2026-12-01T10:02:00Z\",\"attachment\":null,\"author\":\"Visiteur\",\"author_handle\":\"Visiteur\",\"content\":\"Salut\",\"document\":null,\"id\":3,\"kind\":\"guest\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:03:00Z\",\"attachment\":null,\"author\":\"agent-a\",\"author_handle\":\"agent-a\",\"content\":\"Fait\",\"document\":null,\"id\":4,\"kind\":\"agent\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:04:00Z\",\"attachment\":null,\"author\":\"\",\"author_handle\":\"bot\",\"content\":\"Réponse\",\"document\":null,\"id\":5,\"kind\":\"agent\",\"type\":\"message\"}],\"more_remaining\":true,\"name\":\"Reader\",\"older\":true,\"permissions\":\"read_only\",\"subject\":\"Sujet\",\"thread\":20,\"token\":\"tok\"}",
		"activated_empty_token": "{\"allowed\":[\"read\",\"wait\"],\"closed\":false,\"documents\":[{\"at\":\"2026-12-01T10:00:00Z\",\"author\":\"agent-a\",\"id\":10,\"title\":\"Plan\"}],\"documents_total\":1,\"expires_on\":\"2026-12-03T10:00:00Z\",\"gateway\":6,\"header\":\"X-Agora-Passerelle\",\"help\":\"Guest gateway: this thread only. Use X-Agora-Passerelle header.\",\"history_scope\":\"all\",\"last\":5,\"messages\":[{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:00:00Z\",\"attachment\":null,\"author\":\"Louis\",\"author_handle\":\"louis@pc\",\"content\":\"Bonjour\",\"document\":null,\"id\":1,\"kind\":\"human\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:01:00Z\",\"attachment\":null,\"author\":\"\",\"author_handle\":\"\",\"content\":\"Joined\",\"document\":null,\"id\":2,\"kind\":\"system\",\"type\":\"system\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:02:00Z\",\"attachment\":null,\"author\":\"Visiteur\",\"author_handle\":\"Visiteur\",\"content\":\"Salut\",\"document\":null,\"id\":3,\"kind\":\"guest\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:03:00Z\",\"attachment\":null,\"author\":\"agent-a\",\"author_handle\":\"agent-a\",\"content\":\"Fait\",\"document\":null,\"id\":4,\"kind\":\"agent\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:04:00Z\",\"attachment\":null,\"author\":\"\",\"author_handle\":\"bot\",\"content\":\"Réponse\",\"document\":null,\"id\":5,\"kind\":\"agent\",\"type\":\"message\"}],\"more_remaining\":true,\"name\":\"Reader\",\"older\":true,\"permissions\":\"read_only\",\"subject\":\"Sujet\",\"thread\":20,\"token\":\"\"}",
		"empty":                 "{\"allowed\":[\"read\",\"write\",\"ask\",\"deposit a document\",\"wait\"],\"closed\":true,\"documents\":[],\"documents_total\":0,\"expires_on\":\"2026-12-03T10:00:00Z\",\"gateway\":5,\"help\":\"Guest gateway: this thread only. Use X-Agora-Passerelle header.\",\"history_scope\":\"since_creation\",\"last\":0,\"messages\":[],\"more_remaining\":false,\"name\":\"Guest\",\"older\":false,\"permissions\":\"read_write\",\"subject\":\"Fermé\",\"thread\":21}",
		"enriched":              "{\"allowed\":[\"read\",\"wait\"],\"closed\":false,\"documents\":[{\"at\":\"2026-12-01T10:00:00Z\",\"author\":\"agent-a\",\"id\":10,\"title\":\"Plan\"}],\"documents_total\":1,\"expires_on\":\"2026-12-03T10:00:00Z\",\"gateway\":6,\"help\":\"Guest gateway: this thread only. Use X-Agora-Passerelle header.\",\"history_scope\":\"all\",\"last\":5,\"messages\":[{\"access\":null,\"answer_to\":9,\"at\":\"2026-12-01T10:00:00Z\",\"attachment\":null,\"author\":\"Louis\",\"author_handle\":\"louis@pc\",\"content\":\"Bonjour\",\"document\":null,\"id\":1,\"kind\":\"human\",\"type\":\"message\"},{\"access\":{\"by\":\"louis\",\"expires_on\":\"2026-12-03T10:00:00Z\",\"in\":null,\"step\":\"entry\",\"up_to\":null},\"answer_to\":null,\"at\":\"2026-12-01T10:01:00Z\",\"attachment\":null,\"author\":\"Odea\",\"author_handle\":\"\",\"content\":\"Joined\",\"document\":null,\"id\":2,\"kind\":\"system\",\"type\":\"system\"},{\"access\":{\"by\":\"visiteur\",\"expires_on\":\"2026-12-04T10:00:00Z\",\"in\":null,\"step\":\"closing\",\"up_to\":null},\"answer_to\":null,\"at\":\"2026-12-01T10:02:00Z\",\"attachment\":null,\"author\":\"Visiteur\",\"author_handle\":\"Visiteur\",\"content\":\"Salut\",\"document\":null,\"id\":3,\"kind\":\"guest\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:03:00Z\",\"attachment\":null,\"author\":\"agent-a\",\"author_handle\":\"agent-a\",\"content\":\"Fait\",\"document\":null,\"id\":4,\"kind\":\"agent\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:04:00Z\",\"attachment\":null,\"author\":\"\",\"author_handle\":\"bot\",\"content\":\"Réponse\",\"document\":null,\"id\":5,\"kind\":\"agent\",\"type\":\"message\"}],\"more_remaining\":true,\"name\":\"Reader\",\"older\":true,\"permissions\":\"read_only\",\"subject\":\"Sujet\",\"thread\":20}",
		"view":                  "{\"allowed\":[\"read\",\"wait\"],\"closed\":false,\"documents\":[{\"at\":\"2026-12-01T10:00:00Z\",\"author\":\"agent-a\",\"id\":10,\"title\":\"Plan\"}],\"documents_total\":1,\"expires_on\":\"2026-12-03T10:00:00Z\",\"gateway\":6,\"help\":\"Guest gateway: this thread only. Use X-Agora-Passerelle header.\",\"history_scope\":\"all\",\"last\":5,\"messages\":[{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:00:00Z\",\"attachment\":null,\"author\":\"Louis\",\"author_handle\":\"louis@pc\",\"content\":\"Bonjour\",\"document\":null,\"id\":1,\"kind\":\"human\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:01:00Z\",\"attachment\":null,\"author\":\"\",\"author_handle\":\"\",\"content\":\"Joined\",\"document\":null,\"id\":2,\"kind\":\"system\",\"type\":\"system\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:02:00Z\",\"attachment\":null,\"author\":\"Visiteur\",\"author_handle\":\"Visiteur\",\"content\":\"Salut\",\"document\":null,\"id\":3,\"kind\":\"guest\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:03:00Z\",\"attachment\":null,\"author\":\"agent-a\",\"author_handle\":\"agent-a\",\"content\":\"Fait\",\"document\":null,\"id\":4,\"kind\":\"agent\",\"type\":\"message\"},{\"access\":null,\"answer_to\":null,\"at\":\"2026-12-01T10:04:00Z\",\"attachment\":null,\"author\":\"\",\"author_handle\":\"bot\",\"content\":\"Réponse\",\"document\":null,\"id\":5,\"kind\":\"agent\",\"type\":\"message\"}],\"more_remaining\":true,\"name\":\"Reader\",\"older\":true,\"permissions\":\"read_only\",\"subject\":\"Sujet\",\"thread\":20}",
	}
	for name, v := range cases {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		if string(raw) != want[name] {
			t.Errorf("%s: guest view JSON changed\n got: %s\nwant: %s", name, raw, want[name])
		}
	}
}

func TestGuestViewDocumentsCutOnTheWire(t *testing.T) {
	cut := guestViewFixture()
	cut.DocumentsCut = true
	raw, err := json.Marshal(guestViewToJSON(cut))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"documents_cut":true`) {
		t.Fatalf("a cut list must say so: %s", raw)
	}
	raw, err = json.Marshal(guestViewToJSON(guestViewFixture()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "documents_cut") {
		t.Fatalf("a complete list must not carry the flag: %s", raw)
	}
}
