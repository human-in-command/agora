package valkey

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	vk "github.com/valkey-io/valkey-go"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const (
	maxChannelLen       = 63
	maxPayloadBytes     = 7900
	defaultSubBufSize   = 64
	defaultInitialDelay = 50 * time.Millisecond
	defaultMaxDelay     = 5 * time.Second
)

type eventEnvelope struct {
	Type       string    `json:"type"`
	Payload    []byte    `json:"payload,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
}

// EventBusOption customizes a Valkey EventBus.
type EventBusOption func(*EventBus)

// WithChannelPrefix overrides the Pub/Sub channel prefix (default "chan:").
func WithChannelPrefix(prefix string) EventBusOption {
	return func(b *EventBus) {
		if prefix != "" {
			b.channelPrefix = prefix
		}
	}
}

// WithEventBusBufferSize sets the per-subscription channel buffer capacity.
func WithEventBusBufferSize(size int) EventBusOption {
	return func(b *EventBus) {
		if size > 0 {
			b.bufSize = size
		}
	}
}

// WithReconnectBackoff sets the initial and maximum exponential backoff delays
// used when reconnecting the dedicated Pub/Sub connection.
func WithReconnectBackoff(initial, maxDelay time.Duration) EventBusOption {
	return func(b *EventBus) {
		if initial > 0 {
			b.initialBackoff = initial
		}
		if maxDelay > 0 {
			b.maxBackoff = maxDelay
		}
	}
}

// EventBus implements ports.EventBus for the Cluster profile using Valkey
// Pub/Sub on `<channelPrefix><channel>` (default `chan:*`). Subscriptions are
// multiplexed over a single dedicated Valkey connection with automatic
// exponential-backoff reconnection and zero orphan goroutines.
type EventBus struct {
	client         vk.Client
	channelPrefix  string
	bufSize        int
	initialBackoff time.Duration
	maxBackoff     time.Duration

	rootCtx    context.Context
	rootCancel context.CancelFunc

	mu         sync.RWMutex
	closed     bool
	started    bool
	subsByChan map[string]map[*subscription]struct{}
	allSubs    map[*subscription]struct{}

	// syncCh asks the listener goroutine to bring the connection in line
	// with subsByChan and to answer once it is.
	syncCh chan chan error
	wg     sync.WaitGroup
}

// Compile-time check that *EventBus implements ports.EventBus.
var _ ports.EventBus = (*EventBus)(nil)

// NewEventBus creates a Valkey Pub/Sub EventBus backed by client.
// Call Close when shutting down to stop the listener loop and release the
// dedicated Pub/Sub connection.
func NewEventBus(client vk.Client, opts ...EventBusOption) *EventBus {
	rootCtx, rootCancel := context.WithCancel(context.Background())
	b := &EventBus{
		client:         client,
		channelPrefix:  DefaultChannelPrefix,
		bufSize:        defaultSubBufSize,
		initialBackoff: defaultInitialDelay,
		maxBackoff:     defaultMaxDelay,
		rootCtx:        rootCtx,
		rootCancel:     rootCancel,
		subsByChan:     make(map[string]map[*subscription]struct{}),
		allSubs:        make(map[*subscription]struct{}),
		syncCh:         make(chan chan error, 64),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	return b
}

// Publish broadcasts event on channel using Valkey PUBLISH.
func (b *EventBus) Publish(ctx context.Context, channel string, event ports.Event) error {
	if b == nil || b.client == nil {
		return fmt.Errorf("valkey eventbus: nil client")
	}
	if err := validateChannelName(channel); err != nil {
		return err
	}

	occurredAt := event.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}
	encoded, err := encodeEventEnvelope(eventEnvelope{
		Type:       event.Type,
		Payload:    event.Payload,
		OccurredAt: occurredAt.UTC(),
	})
	if err != nil {
		return err
	}

	vkChannel := b.channelPrefix + channel
	if err := b.client.Do(ctx, b.client.B().Publish().Channel(vkChannel).Message(string(encoded)).Build()).Error(); err != nil {
		return fmt.Errorf("valkey eventbus: publish %q: %w", channel, err)
	}
	return nil
}

// Subscribe registers a subscription for one or more channels and waits until
// Valkey confirms SUBSCRIBE for all of them.
func (b *EventBus) Subscribe(ctx context.Context, channels ...string) (ports.Subscription, error) {
	if b == nil || b.client == nil {
		return nil, fmt.Errorf("valkey eventbus: nil client")
	}
	if len(channels) == 0 {
		return nil, fmt.Errorf("valkey eventbus: at least one channel is required: %w", domain.ErrInvalidInput)
	}

	unique := make([]string, 0, len(channels))
	seen := make(map[string]struct{}, len(channels))
	for _, ch := range channels {
		if err := validateChannelName(ch); err != nil {
			return nil, err
		}
		if _, ok := seen[ch]; !ok {
			seen[ch] = struct{}{}
			unique = append(unique, ch)
		}
	}

	sub := &subscription{
		bus:      b,
		channels: unique,
		ch:       make(chan ports.Event, b.bufSize),
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, fmt.Errorf("valkey eventbus: closed")
	}
	if !b.started {
		b.started = true
		b.wg.Add(1)
		go b.runLoop()
	}

	for _, ch := range unique {
		set := b.subsByChan[ch]
		if set == nil {
			set = make(map[*subscription]struct{})
			b.subsByChan[ch] = set
		}
		set[sub] = struct{}{}
	}
	b.allSubs[sub] = struct{}{}
	b.mu.Unlock()

	// Wait even when the channel already has a subscriber: its own SUBSCRIBE may
	// still be on its way.
	if err := b.sync(ctx); err != nil {
		_ = sub.Close() // clean up registration on failed subscribe
		return nil, err
	}

	stop := context.AfterFunc(ctx, func() {
		_ = sub.Close()
	})
	b.mu.Lock()
	if sub.closed { // connection lost since the sync
		stop()
	} else {
		sub.stopCtx = stop
	}
	b.mu.Unlock()
	return sub, nil
}

// Close stops the dedicated Pub/Sub listener loop and closes all active
// subscriptions. Close is idempotent.
func (b *EventBus) Close() error {
	if b == nil {
		return nil
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		b.wg.Wait()
		return nil
	}
	b.closed = true
	b.closeAllLocked()
	b.mu.Unlock()

	b.rootCancel()
	b.wg.Wait()
	return nil
}

// sync waits until the dedicated connection listens to every subscribed channel.
func (b *EventBus) sync(ctx context.Context) error {
	done := make(chan error, 1)
	select {
	case b.syncCh <- done:
	case <-ctx.Done():
		return ctx.Err()
	case <-b.rootCtx.Done():
		return fmt.Errorf("valkey eventbus: closed")
	}

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-b.rootCtx.Done():
		return fmt.Errorf("valkey eventbus: closed")
	}
}

// channelDiff compares the channels the connection listens to with the
// subscribed ones.
func (b *EventBus) channelDiff(listening map[string]struct{}) (missing, extra []string) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.subsByChan {
		if _, ok := listening[ch]; !ok {
			missing = append(missing, ch)
		}
	}
	for ch := range listening {
		if _, ok := b.subsByChan[ch]; !ok {
			extra = append(extra, ch)
		}
	}
	return missing, extra
}

// closeAllLocked closes every subscription. Caller must hold b.mu.
func (b *EventBus) closeAllLocked() {
	for s := range b.allSubs {
		s.closeLocked()
	}
	b.subsByChan = make(map[string]map[*subscription]struct{})
	b.allSubs = make(map[*subscription]struct{})
}

// connectionLost closes every subscription: events published until the
// connection is back are lost, so each waiter must read durable state again.
func (b *EventBus) connectionLost() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeAllLocked()
}

func (b *EventBus) dispatch(vkChannel string, payload []byte) {
	ch := strings.TrimPrefix(vkChannel, b.channelPrefix)
	ev, err := decodeEventEnvelope(ch, payload)
	if err != nil {
		return
	}

	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	subs := b.subsByChan[ch]
	for s := range subs {
		if s.closed {
			continue
		}
		select {
		case s.ch <- ev:
		default:
			// At-most-once semantics: drop for slow consumers.
		}
	}
}

func (b *EventBus) runLoop() {
	defer b.wg.Done()

	attempt := 0
	for {
		if b.rootCtx.Err() != nil {
			b.failPendingSyncs(fmt.Errorf("valkey eventbus: closed"))
			return
		}

		dc, cancel := b.client.Dedicate()
		subAckCh := make(chan string, 64)

		errCh := dc.SetPubSubHooks(vk.PubSubHooks{
			OnMessage: func(m vk.PubSubMessage) {
				b.dispatch(m.Channel, []byte(m.Message))
			},
			OnSubscription: func(s vk.PubSubSubscription) {
				if s.Kind == "subscribe" {
					select {
					case subAckCh <- s.Channel:
					default:
					}
				}
			},
		})

		// Subscribe the channels already waiting before serving.
		listening := make(map[string]struct{})
		if err := b.syncChannels(dc, listening, subAckCh, errCh); err != nil {
			dc.SetPubSubHooks(vk.PubSubHooks{})
			cancel()
			if b.rootCtx.Err() != nil {
				b.failPendingSyncs(fmt.Errorf("valkey eventbus: closed"))
				return
			}
			delay := backoffDelay(attempt, b.initialBackoff, b.maxBackoff)
			attempt++
			if !sleepContext(b.rootCtx, delay) {
				b.failPendingSyncs(fmt.Errorf("valkey eventbus: closed"))
				return
			}
			continue
		}

		attempt = 0
		disconnected := b.serveDedicated(dc, listening, subAckCh, errCh)

		dc.SetPubSubHooks(vk.PubSubHooks{})
		cancel()

		if !disconnected || b.rootCtx.Err() != nil {
			b.failPendingSyncs(fmt.Errorf("valkey eventbus: closed"))
			return
		}
		b.connectionLost()

		delay := backoffDelay(attempt, b.initialBackoff, b.maxBackoff)
		attempt++
		if !sleepContext(b.rootCtx, delay) {
			b.failPendingSyncs(fmt.Errorf("valkey eventbus: closed"))
			return
		}
	}
}

func (b *EventBus) serveDedicated(dc vk.DedicatedClient, listening map[string]struct{}, subAckCh <-chan string, errCh <-chan error) (disconnected bool) {
	for {
		select {
		case <-b.rootCtx.Done():
			return false
		case <-errCh:
			return true
		case done := <-b.syncCh:
			err := b.syncChannels(dc, listening, subAckCh, errCh)
			done <- err
			if err != nil {
				return true
			}
		}
	}
}

// syncChannels is the only place that issues SUBSCRIBE and UNSUBSCRIBE, always
// from the listener goroutine and from the subscriptions as they are now: the
// two can never be applied in the wrong order.
func (b *EventBus) syncChannels(dc vk.DedicatedClient, listening map[string]struct{}, subAckCh <-chan string, errCh <-chan error) error {
	missing, extra := b.channelDiff(listening)
	if len(missing) > 0 {
		if err := b.execSubscribe(dc, missing, subAckCh, errCh); err != nil {
			return err
		}
		for _, ch := range missing {
			listening[ch] = struct{}{}
		}
	}
	if len(extra) > 0 {
		if err := dc.Do(b.rootCtx, dc.B().Unsubscribe().Channel(b.prefixChannels(extra)...).Build()).Error(); err != nil {
			return fmt.Errorf("valkey eventbus: unsubscribe: %w", err)
		}
		for _, ch := range extra {
			delete(listening, ch)
		}
	}
	return nil
}

func (b *EventBus) execSubscribe(dc vk.DedicatedClient, channels []string, subAckCh <-chan string, errCh <-chan error) error {
	vkChans := b.prefixChannels(channels)
	pending := make(map[string]struct{}, len(vkChans))
	for _, c := range vkChans {
		pending[c] = struct{}{}
	}
	if err := dc.Do(b.rootCtx, dc.B().Subscribe().Channel(vkChans...).Build()).Error(); err != nil {
		return fmt.Errorf("valkey eventbus: subscribe: %w", err)
	}
	// Wait for Valkey to acknowledge all subscribed channels so callers can
	// publish immediately after Subscribe returns.
	waitTimer := time.NewTimer(5 * time.Second)
	defer waitTimer.Stop()
	for len(pending) > 0 {
		select {
		case acked := <-subAckCh:
			delete(pending, acked)
		case err := <-errCh:
			if err != nil {
				return fmt.Errorf("valkey eventbus: pubsub disconnected during subscribe: %w", err)
			}
			return fmt.Errorf("valkey eventbus: pubsub closed during subscribe")
		case <-b.rootCtx.Done():
			return fmt.Errorf("valkey eventbus: closed")
		case <-waitTimer.C:
			return fmt.Errorf("valkey eventbus: timed out waiting for subscribe confirmation")
		}
	}
	return nil
}

func (b *EventBus) prefixChannels(channels []string) []string {
	out := make([]string, len(channels))
	for i, ch := range channels {
		out[i] = b.channelPrefix + ch
	}
	return out
}

func (b *EventBus) failPendingSyncs(err error) {
	for {
		select {
		case done := <-b.syncCh:
			done <- err
		default:
			return
		}
	}
}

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
		default:
		}
	}
	return nil
}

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
		return fmt.Errorf("valkey eventbus: invalid channel length %d: %w", len(channel), domain.ErrInvalidInput)
	}
	for i := 0; i < len(channel); i++ {
		c := channel[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLower && !isDigit && c != '_' {
			return fmt.Errorf("valkey eventbus: invalid character %q in channel %q: %w", c, channel, domain.ErrInvalidInput)
		}
	}
	return nil
}

func encodeEventEnvelope(env eventEnvelope) ([]byte, error) {
	raw, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("valkey eventbus: marshal event: %w", err)
	}
	if len(raw) > maxPayloadBytes {
		return nil, fmt.Errorf("valkey eventbus: encoded payload %d bytes exceeds limit %d: %w", len(raw), maxPayloadBytes, domain.ErrPayloadTooLarge)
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
