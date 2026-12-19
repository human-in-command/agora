package httpapi

import (
	"time"

	"odea/server/internal/domain"
)

// Wire shapes for secret entrustment, human secret management, secret claim,
// and secret/wakeup EventBus notifications. Fields follow the sorted JSON
// names, the order the former map encoder used.

// entrustHumanSecretResponse is returned when entrusting a secret for a human.
// All fields are always present.
type entrustHumanSecretResponse struct {
	ExpiresAt  string `json:"expires_at"`
	ForHuman   bool   `json:"for_human"`
	ID         int64  `json:"id"`
	Label      string `json:"label"`
	MessageID  int64  `json:"message_id"`
	ThreadID   int64  `json:"thread_id"`
	TTLMinutes int    `json:"ttl_minutes"`
}

// entrustSecretResponse is returned when entrusting a secret for agent sessions.
// note is null when no note was provided.
type entrustSecretResponse struct {
	ExpiresAt      string  `json:"expires_at"`
	ID             int64   `json:"id"`
	KeyID          string  `json:"key_id"`
	MessageID      int64   `json:"message_id"`
	Note           *string `json:"note"`
	RecipientCount int     `json:"recipient_count"`
	ThreadID       int64   `json:"thread_id"`
}

// humanSecretListItem is one entry in GET /api/v3/ui/threads/{thread_id}/secrets.
// author_role, consumed_at and destroyed_at are null when unset.
type humanSecretListItem struct {
	AuthorHandle string                  `json:"author_handle"`
	AuthorRole   *string                 `json:"author_role"`
	ConsumedAt   *string                 `json:"consumed_at"`
	CreatedAt    string                  `json:"created_at"`
	DestroyedAt  *string                 `json:"destroyed_at"`
	ExpiresAt    string                  `json:"expires_at"`
	ID           int64                   `json:"id"`
	Label        string                  `json:"label"`
	Status       domain.HumanSecretState `json:"status"`
	ThreadID     int64                   `json:"thread_id"`
}

// humanSecretListResponse is the response of GET /api/v3/ui/threads/{thread_id}/secrets.
// items is always [], never null.
type humanSecretListResponse struct {
	Items []humanSecretListItem `json:"items"`
}

func humanSecretListItemFromMeta(s domain.HumanSecretMeta) humanSecretListItem {
	return humanSecretListItem{
		ID:           s.ID,
		ThreadID:     s.ThreadID,
		Label:        s.Label,
		AuthorHandle: s.AuthorHandle,
		AuthorRole:   s.AuthorRole,
		CreatedAt:    s.CreatedAt.UTC().Format(time.RFC3339Nano),
		ExpiresAt:    s.ExpiresAt.UTC().Format(time.RFC3339Nano),
		Status:       domain.HumanSecretState(s.Status),
		ConsumedAt:   nullableTimeStr(s.ConsumedAt),
		DestroyedAt:  nullableTimeStr(s.DestroyedAt),
	}
}

// revealHumanSecretResponse is returned on one-time reveal of a human secret.
// All fields are always present.
type revealHumanSecretResponse struct {
	Consumed   bool   `json:"consumed"`
	ID         int64  `json:"id"`
	Label      string `json:"label"`
	RevealedAt string `json:"revealed_at"`
	ThreadID   int64  `json:"thread_id"`
	Value      string `json:"value"`
}

// destroyHumanSecretResponse is returned when destroying a human secret.
// All fields are always present.
type destroyHumanSecretResponse struct {
	Destroyed bool  `json:"destroyed"`
	ID        int64 `json:"id"`
	ThreadID  int64 `json:"thread_id"`
}

// claimSecretResponse is returned when an agent session claims a secret.
// note is null when the secret has no note.
type claimSecretResponse struct {
	Erased bool    `json:"erased"`
	ID     int64   `json:"id"`
	Note   *string `json:"note"`
	Secret string  `json:"secret"`
}

// secretEntrustedEvent is published on secret.entrusted for a human secret.
// All fields are always present.
type secretEntrustedEvent struct {
	AuthorHandle string `json:"author_handle"`
	ExpiresAt    string `json:"expires_at"`
	Label        string `json:"label"`
	MessageID    int64  `json:"message_id"`
	SecretID     int64  `json:"secret_id"`
	ThreadID     int64  `json:"thread_id"`
	TTLMinutes   int    `json:"ttl_minutes"`
}

// secretMessageCreatedEvent is published on message.created for a human secret.
// All fields are always present.
type secretMessageCreatedEvent struct {
	MessageID int64 `json:"message_id"`
	ThreadID  int64 `json:"thread_id"`
}

// secretConsumedEvent is published on secret.consumed when revealed.
// All fields are always present.
type secretConsumedEvent struct {
	ConsumedAt string `json:"consumed_at"`
	SecretID   int64  `json:"secret_id"`
	ThreadID   int64  `json:"thread_id"`
}

// secretDestroyedEvent is published on secret.destroyed when destroyed.
// All fields are always present.
type secretDestroyedEvent struct {
	DestroyedAt string `json:"destroyed_at"`
	SecretID    int64  `json:"secret_id"`
	ThreadID    int64  `json:"thread_id"`
}

// threadMessageWakeupEvent is published on message_created wakeup channels.
// message_id is absent when no message ID is associated (messageID <= 0).
type threadMessageWakeupEvent struct {
	Kind      domain.MessageKind `json:"kind"`
	MessageID int64              `json:"message_id,omitempty"`
	ThreadID  int64              `json:"thread_id"`
}
