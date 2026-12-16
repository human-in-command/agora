package httpapi

import (
	"testing"
	"time"

	"agora/server/internal/domain"
)

func TestDeliveryItemToJSON_ReplyAndAnsweredRequest(t *testing.T) {
	base := domain.DeliveryItem{
		Kind:          "message",
		Cursor:        "101.0",
		MessageID:     101,
		ThreadID:      7,
		ThreadSubject: "Review",
		MessageKind:   domain.MessageKindMessage,
		Content:       "Go ahead.",
		CreatedAt:     time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
		AuthorHandle:  "owner@agora",
		AuthorName:    "owner",
		AuthorType:    "human",
	}

	t.Run("plain free message omits reply_to and answered_request", func(t *testing.T) {
		payload := deliveryItemToJSON(base)
		msg := payload.Message
		if msg == nil {
			t.Fatalf("message payload missing: %#v", payload)
		}
		if msg.ReplyTo != nil {
			t.Errorf("unexpected reply_to in plain message: %#v", msg.ReplyTo)
		}
		if msg.AnsweredRequest != nil {
			t.Errorf("unexpected answered_request in plain message: %#v", msg.AnsweredRequest)
		}
	})

	t.Run("explicit reply emits reply_to only", func(t *testing.T) {
		it := base
		it.ReplyTo = 100
		payload := deliveryItemToJSON(it)
		msg := payload.Message
		if msg == nil || msg.ReplyTo == nil || *msg.ReplyTo != int64(100) {
			t.Errorf("reply_to = %#v, want int64(100)", msg)
		}
		if msg == nil || msg.AnsweredRequest != nil {
			t.Errorf("unexpected answered_request in plain reply: %#v", msg)
		}
	})

	t.Run("answered card reply emits reply_to and answered_request", func(t *testing.T) {
		it := base
		it.ReplyTo = 100
		it.AnsweredRequest = true
		payload := deliveryItemToJSON(it)
		msg := payload.Message
		if msg == nil || msg.ReplyTo == nil || *msg.ReplyTo != int64(100) {
			t.Errorf("reply_to = %#v, want int64(100)", msg)
		}
		if msg == nil || msg.AnsweredRequest == nil || *msg.AnsweredRequest != true {
			t.Errorf("answered_request = %#v, want true", msg)
		}
	})
}
