package valkey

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
	valid := []string{"a", "thread_42", "session_100", strings.Repeat("z", 63)}
	for _, ch := range valid {
		if err := validateChannelName(ch); err != nil {
			t.Errorf("expected channel %q to be valid, got %v", ch, err)
		}
	}
	invalid := []string{"", "Thread_1", "chan:thread_1", "a-b", strings.Repeat("z", 64)}
	for _, ch := range invalid {
		if err := validateChannelName(ch); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("expected ErrInvalidInput for %q, got %v", ch, err)
		}
	}
}

func TestEncodeDecodeEventEnvelope(t *testing.T) {
	ts := time.Date(2026, 12, 1, 14, 20, 0, 0, time.UTC)
	env := eventEnvelope{
		Type:       "inbox_wakeup",
		Payload:    []byte(`{"session_id":7}`),
		OccurredAt: ts,
	}
	raw, err := encodeEventEnvelope(env)
	if err != nil {
		t.Fatalf("encode failed: %v", err)
	}
	ev, err := decodeEventEnvelope("session_7", raw)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if ev.Channel != "session_7" || ev.Type != env.Type || !bytes.Equal(ev.Payload, env.Payload) || !ev.OccurredAt.Equal(ts) {
		t.Fatalf("round-trip mismatch: got %+v", ev)
	}

	huge := eventEnvelope{
		Type:       "too_big",
		Payload:    bytes.Repeat([]byte("a"), 7000),
		OccurredAt: ts,
	}
	if _, err := encodeEventEnvelope(huge); !errors.Is(err, domain.ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}
}

func TestNewClientValidation(t *testing.T) {
	if _, err := NewClient(context.Background(), Config{}); err == nil {
		t.Fatal("expected error for empty addresses")
	}
}

func TestEventBusNilClientValidation(t *testing.T) {
	bus := NewEventBus(nil)
	defer func() { _ = bus.Close() }()

	if err := bus.Publish(context.Background(), "thread_1", ports.Event{Type: "ping"}); err == nil {
		t.Fatal("expected error on Publish with nil client")
	}
	if _, err := bus.Subscribe(context.Background(), "thread_1"); err == nil {
		t.Fatal("expected error on Subscribe with nil client")
	}
}
