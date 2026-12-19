package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

func bootCanonicalJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		t.Fatalf("marshal canonical: %v", err)
	}
	return string(out)
}

func bootWireBytes(t *testing.T, v any) string {
	t.Helper()
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusOK, v)
	return bootCanonicalJSON(t, rec.Body.Bytes())
}

func assertBootSameWire(t *testing.T, name string, before, after any) {
	t.Helper()
	if b, a := bootWireBytes(t, before), bootWireBytes(t, after); b != a {
		t.Errorf("%s: JSON changed\nbefore: %s\n after: %s", name, b, a)
	}
}

func TestUIBootResponsesWireUnchanged(t *testing.T) {
	t.Parallel()

	assertBootSameWire(t, "ui_session_unauthenticated",
		map[string]any{
			"authenticated":  false,
			"setup_required": true,
			"lang":           "en",
			"code_defined":   false,
			"login_required": false,
			"locked_for_s":   0,
			"passkeys":       false,
			"user":           nil,
		},
		uiSessionResponse{
			Authenticated: false,
			SetupRequired: true,
			Lang:          "en",
			CodeDefined:   false,
			LoginRequired: false,
			LockedForS:    0,
			Passkeys:      false,
			User:          nil,
		},
	)

	assertBootSameWire(t, "ui_session_authenticated",
		map[string]any{
			"authenticated":  true,
			"setup_required": false,
			"lang":           "fr",
			"code_defined":   true,
			"login_required": false,
			"locked_for_s":   0,
			"passkeys":       true,
			"user": map[string]any{
				"login":          "alice",
				"display_name":   "Alice",
				"email":          "alice@example.test",
				"platform_admin": true,
				"short_code":     false,
			},
		},
		uiSessionResponse{
			Authenticated: true,
			SetupRequired: false,
			Lang:          "fr",
			CodeDefined:   true,
			LoginRequired: false,
			LockedForS:    0,
			Passkeys:      true,
			User: &uiSessionUser{
				Login:         "alice",
				DisplayName:   "Alice",
				Email:         "alice@example.test",
				PlatformAdmin: true,
				ShortCode:     false,
			},
		},
	)

	assertBootSameWire(t, "ui_display",
		map[string]any{"display": "inline"},
		uiDisplayResponse{Display: "inline"},
	)

	assertBootSameWire(t, "ui_version",
		map[string]any{
			"version":     "dev",
			"stylesheets": []string{"/static/odea.css"},
			"modules":     []string{},
		},
		uiVersionResponse{
			Version:     "dev",
			Stylesheets: []string{"/static/odea.css"},
			Modules:     []string{},
		},
	)
}

func TestUIDocumentDetailWireUnchanged(t *testing.T) {
	t.Parallel()
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	handle := "agent@m1"
	machine := "m1"

	beforeOwn := map[string]any{
		"id":             int64(10),
		"thread_id":      int64(20),
		"thread_subject": "Subject",
		"deck_id":        nil,
		"title":          "Doc",
		"content":        "Body",
		"version":        1,
		"audience":       "human",
		"pinned":         false,
		"pinned_at":      nil,
		"pinned_by":      "",
		"author": map[string]any{
			"handle":     "agent@m1",
			"name":       "agent",
			"machine":    "m1",
			"agent_type": "claude",
		},
		"created_at":  created.UTC().Format(time.RFC3339Nano),
		"archived_at": nil,
		"archived_by": "",
		"secret_like": []any{},
	}
	afterOwn := uiDocumentDetailResponse{
		ID:            10,
		ThreadID:      20,
		ThreadSubject: "Subject",
		DeckID:        nil,
		Title:         "Doc",
		Content:       "Body",
		Version:       1,
		Audience:      "human",
		Pinned:        false,
		PinnedAt:      nil,
		PinnedBy:      "",
		Author: uiDocumentAuthor{
			Handle:    &handle,
			Name:      "agent",
			Machine:   &machine,
			AgentType: "claude",
		},
		CreatedAt:  created.UTC().Format(time.RFC3339Nano),
		ArchivedAt: nil,
		ArchivedBy: "",
		SecretLike: make([]json.RawMessage, 0),
	}
	assertBootSameWire(t, "ui_document_own_no_blocks", beforeOwn, afterOwn)

	// Foreign non-human author + empty blocks slice (must serialize as [], not omitted).
	beforeForeign := map[string]any{
		"id":             int64(10),
		"thread_id":      int64(20),
		"thread_subject": "Subject",
		"deck_id":        int64(30),
		"title":          "Doc",
		"content":        "Body",
		"version":        2,
		"audience":       "agent",
		"pinned":         true,
		"pinned_at":      created.UTC().Format(time.RFC3339Nano),
		"pinned_by":      "alice",
		"author": map[string]any{
			"handle":     nil,
			"name":       "agent",
			"machine":    nil,
			"agent_type": "claude",
			"external":   true,
			"externe":    true,
		},
		"created_at":  created.UTC().Format(time.RFC3339Nano),
		"archived_at": nil,
		"archived_by": "",
		"secret_like": []any{},
		"blocks":      []blockResponse{},
	}
	deckID := int64(30)
	pinnedAt := created.UTC().Format(time.RFC3339Nano)
	emptyBlocks := make([]blockResponse, 0)
	afterForeign := uiDocumentDetailResponse{
		ID:            10,
		ThreadID:      20,
		ThreadSubject: "Subject",
		DeckID:        &deckID,
		Title:         "Doc",
		Content:       "Body",
		Version:       2,
		Audience:      "agent",
		Pinned:        true,
		PinnedAt:      &pinnedAt,
		PinnedBy:      "alice",
		Author: uiDocumentAuthor{
			Handle:    nil,
			Name:      "agent",
			Machine:   nil,
			AgentType: "claude",
			External:  true,
			Externe:   true,
		},
		CreatedAt:  created.UTC().Format(time.RFC3339Nano),
		ArchivedAt: nil,
		ArchivedBy: "",
		SecretLike: make([]json.RawMessage, 0),
		Blocks:     &emptyBlocks,
	}
	assertBootSameWire(t, "ui_document_foreign_empty_blocks", beforeForeign, afterForeign)
}

func TestSSEResponsesWireUnchanged(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	assertBootSameWire(t, "sse_connected",
		map[string]any{
			"user_id":     int64(42),
			"channels":    []string{"user_42", "team_7"},
			"server_time": now.UTC().Format(time.RFC3339Nano),
		},
		sseConnectedPayload{
			UserID:     42,
			Channels:   []string{"user_42", "team_7"},
			ServerTime: now.UTC().Format(time.RFC3339Nano),
		},
	)

	// Without payload (empty or invalid JSON) -> payload key absent.
	gotNoPayload, err := marshalSSEChange("user_42", "thread.created", nil, now)
	if err != nil {
		t.Fatalf("marshalSSEChange no payload: %v", err)
	}
	wantNoPayload, _ := json.Marshal(map[string]any{
		"channel":     "user_42",
		"type":        "thread.created",
		"occurred_at": now.UTC().Format(time.RFC3339Nano),
	})
	if bootCanonicalJSON(t, gotNoPayload) != bootCanonicalJSON(t, wantNoPayload) {
		t.Errorf("sse change no payload:\n got: %s\nwant: %s", gotNoPayload, wantNoPayload)
	}

	// With valid JSON payload -> payload key present.
	raw := []byte(`{"thread_id":5}`)
	gotWithPayload, err := marshalSSEChange("user_42", "message.created", raw, now)
	if err != nil {
		t.Fatalf("marshalSSEChange with payload: %v", err)
	}
	wantWithPayload, _ := json.Marshal(map[string]any{
		"channel":     "user_42",
		"type":        "message.created",
		"occurred_at": now.UTC().Format(time.RFC3339Nano),
		"payload":     json.RawMessage(raw),
	})
	if bootCanonicalJSON(t, gotWithPayload) != bootCanonicalJSON(t, wantWithPayload) {
		t.Errorf("sse change with payload:\n got: %s\nwant: %s", gotWithPayload, wantWithPayload)
	}
}

func TestUIForgeAliasesWireUnchanged(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	assertBootSameWire(t, "forge_aliases_empty",
		map[string]any{"items": []map[string]any{}},
		uiForgeAliasesResponse{Items: make([]uiForgeAliasItem, 0)},
	)
	assertBootSameWire(t, "forge_alias_item",
		map[string]any{
			"id":             int64(3),
			"alias_host":     "git.example.test",
			"canonical_host": "github.com",
			"created_at":     now.UTC().Format(time.RFC3339Nano),
			"created_by":     "alice",
		},
		uiForgeAliasItem{
			ID:            3,
			AliasHost:     "git.example.test",
			CanonicalHost: "github.com",
			CreatedAt:     now.UTC().Format(time.RFC3339Nano),
			CreatedBy:     "alice",
		},
	)
	assertBootSameWire(t, "forge_alias_delete",
		map[string]any{"ok": true, "id": int64(3), "removed": int64(3)},
		uiForgeAliasDeleteResponse{OK: true, ID: 3, Removed: 3},
	)
}

func TestDecisionSpeakerWithDetailParity(t *testing.T) {
	t.Parallel()
	base := domain.NewRefusal(http.StatusUnprocessableEntity, apiv3.CodeHumanRequired, "why", "what")
	withMap := base.WithDetails(map[string]any{"thread_id": int64(9), "humans": []string{"alice@agora"}})
	withChain := base.WithDetail("thread_id", int64(9)).WithDetail("humans", []string{"alice@agora"})
	if !reflect.DeepEqual(withMap.Details, withChain.Details) {
		t.Fatalf("details mismatch: map=%v chain=%v", withMap.Details, withChain.Details)
	}
}
