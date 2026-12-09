package ports

import (
	"context"
	"time"
)

// Event represents a single real-time notification broadcast on a channel.
// Payload must stay compact (< 7 KB) so PostgreSQL NOTIFY (8 KB limit) and
// Valkey Pub/Sub share identical semantics; carry IDs and small deltas, never
// full document bodies.
type Event struct {
	Channel    string
	Type       string
	Payload    []byte
	OccurredAt time.Time
}

// Subscription delivers events for one or more channels until Close is called
// or the parent context is cancelled. Events is also closed when the bus loses
// its connection, since events may have been missed: the caller reads durable
// state again and subscribes anew.
type Subscription interface {
	Events() <-chan Event
	Close() error
}

// EventBus broadcasts and receives ephemeral real-time events.
// Delivery is at-most-once; durable state always lives in PostgreSQL and
// clients catch up via monotonic message/breadcrumb cursors after reconnect.
type EventBus interface {
	Publish(ctx context.Context, channel string, event Event) error
	Subscribe(ctx context.Context, channels ...string) (Subscription, error)
}
