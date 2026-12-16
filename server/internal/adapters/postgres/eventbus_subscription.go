package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type subscription struct {
	bus      *EventBus
	channels []string
	ch       chan ports.Event
	closed   bool
	stopCtx  func() bool
}

func (s *subscription) Events() <-chan ports.Event {
	return s.ch
}

func (s *subscription) Close() error {
	if s == nil || s.bus == nil {
		return nil
	}

	b := s.bus
	b.mu.Lock()
	if s.closed {
		b.mu.Unlock()
		return nil
	}
	s.closeLocked()
	delete(b.allSubs, s)

	for _, ch := range s.channels {
		if set, ok := b.subsByChan[ch]; ok {
			delete(set, s)
			if len(set) == 0 {
				delete(b.subsByChan, ch)
			}
		}
	}
	busClosed := b.closed
	b.mu.Unlock()

	if !busClosed {
		// Never block: a dropped request is made up for by the next one, which
		// reads the subscribed channels afresh.
		select {
		case b.syncCh <- make(chan error, 1):
			b.wakeWaiter()
		default:
		}
	}
	return nil
}

// closeLocked marks the subscription closed and closes its event channel.
// Caller must hold s.bus.mu.Lock().
func (s *subscription) closeLocked() {
	if s.closed {
		return
	}
	s.closed = true
	if s.stopCtx != nil {
		s.stopCtx()
		s.stopCtx = nil
	}
	close(s.ch)
}

func validateChannelName(channel string) error {
	if len(channel) == 0 || len(channel) > maxChannelLen {
		return fmt.Errorf("postgres eventbus: invalid channel length %d: %w", len(channel), domain.ErrInvalidInput)
	}
	for i := 0; i < len(channel); i++ {
		c := channel[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLower && !isDigit && c != '_' {
			return fmt.Errorf("postgres eventbus: invalid character %q in channel %q: %w", c, channel, domain.ErrInvalidInput)
		}
	}
	return nil
}

func encodeEventEnvelope(env eventEnvelope) ([]byte, error) {
	raw, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("postgres eventbus: marshal event: %w", err)
	}
	if len(raw) > maxNotifyBytes {
		return nil, fmt.Errorf("postgres eventbus: encoded payload %d bytes exceeds limit %d: %w", len(raw), maxNotifyBytes, domain.ErrPayloadTooLarge)
	}
	return raw, nil
}

func decodeEventEnvelope(channel string, raw []byte) (ports.Event, error) {
	var env eventEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return ports.Event{}, err
	}
	return ports.Event{
		Channel:    channel,
		Type:       env.Type,
		Payload:    env.Payload,
		OccurredAt: env.OccurredAt,
	}, nil
}

func backoffDelay(attempt int, initial, maxDelay time.Duration) time.Duration {
	if initial <= 0 {
		initial = defaultInitialDelay
	}
	if maxDelay < initial {
		maxDelay = initial
	}
	d := initial
	for i := 0; i < attempt && d < maxDelay; i++ {
		d *= 2
		if d > maxDelay {
			d = maxDelay
			break
		}
	}
	// Add up to 25% jitter to avoid thundering herds on reconnect.
	jitter := time.Duration(rand.Int64N(int64(d/4) + 1))
	if d+jitter > maxDelay {
		return maxDelay
	}
	return d + jitter
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
