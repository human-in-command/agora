package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"odea/server/internal/domain"
)

// The tests of this file prove that the typed secret responses and event
// payloads write the exact same bytes as the maps they replaced. Each "before"
// value is the map literal the handler built, copied as it was.

func assertSameMarshalBytes(t *testing.T, name string, before, after any) {
	t.Helper()
	b, err := json.Marshal(before)
	if err != nil {
		t.Fatalf("%s: marshal before: %v", name, err)
	}
	a, err := json.Marshal(after)
	if err != nil {
		t.Fatalf("%s: marshal after: %v", name, err)
	}
	if string(b) != string(a) {
		t.Errorf("%s: marshaled JSON changed\nbefore: %s\n after: %s", name, b, a)
	}
}

func TestSecretResponsesWireUnchanged(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 14, 30, 0, 123456, time.UTC)
	expires := now.Add(15 * time.Minute)
	note := "API token <prod> & key"
	emptyNote := ""

	assertSameWire(t, "entrust human secret",
		map[string]any{
			"id":          int64(11),
			"thread_id":   int64(42),
			"label":       "Deploy <token> & cert",
			"for_human":   true,
			"expires_at":  expires.UTC().Format(time.RFC3339Nano),
			"ttl_minutes": 15,
			"message_id":  int64(99),
		},
		entrustHumanSecretResponse{
			ID:         11,
			ThreadID:   42,
			Label:      "Deploy <token> & cert",
			ForHuman:   true,
			ExpiresAt:  expires.UTC().Format(time.RFC3339Nano),
			TTLMinutes: 15,
			MessageID:  99,
		},
	)

	for _, tc := range []struct {
		name string
		note *string
	}{
		{"agent secret with note", &note},
		{"agent secret with empty note", &emptyNote},
		{"agent secret with nil note", nil},
	} {
		assertSameWire(t, tc.name,
			map[string]any{
				"id":              int64(12),
				"message_id":      int64(100),
				"thread_id":       int64(42),
				"note":            tc.note,
				"recipient_count": 2,
				"expires_at":      expires.UTC().Format(time.RFC3339Nano),
				"key_id":          "k-2026",
			},
			entrustSecretResponse{
				ID:             12,
				MessageID:      100,
				ThreadID:       42,
				Note:           tc.note,
				RecipientCount: 2,
				ExpiresAt:      expires.UTC().Format(time.RFC3339Nano),
				KeyID:          "k-2026",
			},
		)
	}

	assertSameWire(t, "reveal human secret",
		map[string]any{
			"id":          int64(11),
			"thread_id":   int64(42),
			"label":       "Key <A> & B",
			"value":       "sec<ret>&val",
			"revealed_at": now.UTC().Format(time.RFC3339Nano),
			"consumed":    true,
		},
		revealHumanSecretResponse{
			ID:         11,
			ThreadID:   42,
			Label:      "Key <A> & B",
			Value:      "sec<ret>&val",
			RevealedAt: now.UTC().Format(time.RFC3339Nano),
			Consumed:   true,
		},
	)

	assertSameWire(t, "destroy human secret",
		map[string]any{
			"id":        int64(11),
			"thread_id": int64(42),
			"destroyed": true,
		},
		destroyHumanSecretResponse{
			ID:        11,
			ThreadID:  42,
			Destroyed: true,
		},
	)

	for _, tc := range []struct {
		name   string
		note   *string
		erased bool
	}{
		{"claim with note erased", &note, true},
		{"claim nil note kept", nil, false},
	} {
		assertSameWire(t, tc.name,
			map[string]any{
				"id":     int64(12),
				"secret": "val<1>&2",
				"note":   tc.note,
				"erased": tc.erased,
			},
			claimSecretResponse{
				ID:     12,
				Secret: "val<1>&2",
				Note:   tc.note,
				Erased: tc.erased,
			},
		)
	}
}

func TestHumanSecretListWireUnchanged(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 14, 30, 0, 0, time.UTC)
	expires := now.Add(15 * time.Minute)
	consumed := now.Add(2 * time.Minute)
	destroyed := now.Add(3 * time.Minute)
	role := "Dev <Lead> & Ops"

	metas := []domain.HumanSecretMeta{
		{
			ID: 1, ThreadID: 42, Label: "First <A> & B", AuthorHandle: "agent@box",
			AuthorRole: &role, CreatedAt: now, ExpiresAt: expires,
			Status: domain.HumanSecretStateConsumed, ConsumedAt: &consumed, DestroyedAt: nil,
		},
		{
			ID: 2, ThreadID: 42, Label: "Second", AuthorHandle: "agent@box",
			AuthorRole: nil, CreatedAt: now, ExpiresAt: expires,
			Status: domain.HumanSecretStateDestroyed, ConsumedAt: nil, DestroyedAt: &destroyed,
		},
		{
			ID: 3, ThreadID: 42, Label: "Third", AuthorHandle: "agent@box",
			AuthorRole: nil, CreatedAt: now, ExpiresAt: expires,
			Status: domain.HumanSecretStateAvailable, ConsumedAt: nil, DestroyedAt: nil,
		},
	}

	formerList := func(list []domain.HumanSecretMeta) map[string]any {
		items := make([]map[string]any, 0, len(list))
		for _, s := range list {
			var consumedAt any
			if s.ConsumedAt != nil {
				consumedAt = s.ConsumedAt.UTC().Format(time.RFC3339Nano)
			}
			var destroyedAt any
			if s.DestroyedAt != nil {
				destroyedAt = s.DestroyedAt.UTC().Format(time.RFC3339Nano)
			}
			items = append(items, map[string]any{
				"id":            s.ID,
				"thread_id":     s.ThreadID,
				"label":         s.Label,
				"author_handle": s.AuthorHandle,
				"author_role":   s.AuthorRole,
				"created_at":    s.CreatedAt.UTC().Format(time.RFC3339Nano),
				"expires_at":    s.ExpiresAt.UTC().Format(time.RFC3339Nano),
				"status":        s.Status,
				"consumed_at":   consumedAt,
				"destroyed_at":  destroyedAt,
			})
		}
		return map[string]any{"items": items}
	}

	afterItems := make([]humanSecretListItem, 0, len(metas))
	for _, m := range metas {
		afterItems = append(afterItems, humanSecretListItemFromMeta(m))
	}
	assertSameWire(t, "populated list", formerList(metas), humanSecretListResponse{Items: afterItems})
	assertSameWire(t, "empty list", formerList(nil), humanSecretListResponse{Items: make([]humanSecretListItem, 0)})
}

func TestSecretEventsWireUnchanged(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 14, 30, 0, 5, time.UTC)

	assertSameMarshalBytes(t, "secret.entrusted",
		map[string]any{
			"secret_id":     int64(11),
			"thread_id":     int64(42),
			"label":         "Token <prod> & staging",
			"author_handle": "claude@box",
			"expires_at":    now.UTC().Format(time.RFC3339Nano),
			"ttl_minutes":   15,
			"message_id":    int64(99),
		},
		secretEntrustedEvent{
			SecretID:     11,
			ThreadID:     42,
			Label:        "Token <prod> & staging",
			AuthorHandle: "claude@box",
			ExpiresAt:    now.UTC().Format(time.RFC3339Nano),
			TTLMinutes:   15,
			MessageID:    99,
		},
	)

	assertSameMarshalBytes(t, "message.created",
		map[string]any{"thread_id": int64(42), "message_id": int64(99)},
		secretMessageCreatedEvent{ThreadID: 42, MessageID: 99},
	)

	assertSameMarshalBytes(t, "secret.consumed",
		map[string]any{
			"secret_id":   int64(11),
			"thread_id":   int64(42),
			"consumed_at": now.UTC().Format(time.RFC3339Nano),
		},
		secretConsumedEvent{
			SecretID:   11,
			ThreadID:   42,
			ConsumedAt: now.UTC().Format(time.RFC3339Nano),
		},
	)

	assertSameMarshalBytes(t, "secret.destroyed",
		map[string]any{
			"secret_id":    int64(11),
			"thread_id":    int64(42),
			"destroyed_at": now.UTC().Format(time.RFC3339Nano),
		},
		secretDestroyedEvent{
			SecretID:    11,
			ThreadID:    42,
			DestroyedAt: now.UTC().Format(time.RFC3339Nano),
		},
	)

	for _, messageID := range []int64{0, 105} {
		before := map[string]any{"thread_id": int64(42), "kind": domain.MessageKindSystem}
		if messageID > 0 {
			before["message_id"] = messageID
		}
		after := threadMessageWakeupEvent{
			ThreadID:  42,
			Kind:      domain.MessageKindSystem,
			MessageID: messageID,
		}
		assertSameMarshalBytes(t, "wakeup", before, after)
	}
}
