package postgres

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestValidateChannelName(t *testing.T) {
	valid := []string{"a", "thread_42", "session_100", "machine_1", "user_9", "team_3", strings.Repeat("a", 63)}
	for _, ch := range valid {
		if err := validateChannelName(ch); err != nil {
			t.Errorf("expected channel %q to be valid, got %v", ch, err)
		}
	}

	invalid := []string{"", "Thread_1", "thread-1", "thread:1", "a; DROP TABLE users;", strings.Repeat("a", 64)}
	for _, ch := range invalid {
		err := validateChannelName(ch)
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("expected ErrInvalidInput for channel %q, got %v", ch, err)
		}
	}
}

func TestEncodeDecodeEventEnvelope(t *testing.T) {
	ts := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	env := eventEnvelope{
		Type:       "message_created",
		Payload:    []byte(`{"thread_id":42,"message_id":99}`),
		OccurredAt: ts,
	}
	raw, err := encodeEventEnvelope(env)
	if err != nil {
		t.Fatalf("encode failed: %v", err)
	}
	ev, err := decodeEventEnvelope("thread_42", raw)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if ev.Channel != "thread_42" || ev.Type != env.Type || !bytes.Equal(ev.Payload, env.Payload) || !ev.OccurredAt.Equal(ts) {
		t.Fatalf("round-trip mismatch: got %+v", ev)
	}

	// Oversized payload must fail with ErrPayloadTooLarge.
	huge := eventEnvelope{
		Type:       "too_big",
		Payload:    bytes.Repeat([]byte("x"), 7000), // base64 expands > 9000 bytes
		OccurredAt: ts,
	}
	if _, err := encodeEventEnvelope(huge); !errors.Is(err, domain.ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}
}

func TestBackoffDelayBounds(t *testing.T) {
	initial := 10 * time.Millisecond
	maxDelay := 100 * time.Millisecond
	for attempt := 0; attempt < 10; attempt++ {
		d := backoffDelay(attempt, initial, maxDelay)
		if d < initial || d > maxDelay {
			t.Fatalf("attempt %d: delay %v outside [%v, %v]", attempt, d, initial, maxDelay)
		}
	}
}

func TestTxManagerValidation(t *testing.T) {
	var nilMgr *TxManager
	if err := nilMgr.WithinTx(context.Background(), func(context.Context) error { return nil }); err == nil {
		t.Fatal("expected error for nil TxManager")
	}

	mgr := NewTxManager(nil)
	if err := mgr.WithinTx(context.Background(), func(context.Context) error { return nil }); err == nil {
		t.Fatal("expected error for nil pool")
	}

	if tx, ok := TxFromContext(context.Background()); ok || tx != nil {
		t.Fatalf("expected no tx in empty context, got %v, %v", tx, ok)
	}
	if q := QuerierFromContext(context.Background(), nil); q != nil {
		t.Fatalf("expected nil querier when pool is nil, got %v", q)
	}
}

func TestEventBusValidation(t *testing.T) {
	bus := NewEventBus(nil)
	defer func() { _ = bus.Close() }()

	if err := bus.Publish(context.Background(), "thread_1", ports.Event{Type: "ping"}); err == nil {
		t.Fatal("expected error when publishing with nil pool")
	}
	if _, err := bus.Subscribe(context.Background(), "thread_1"); err == nil {
		t.Fatal("expected error when subscribing with nil pool")
	}
}
