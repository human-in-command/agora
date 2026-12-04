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

type pubsubOp int

const (
	opSubscribe pubsubOp = iota
	opUnsubscribe
)

type pubsubCmd struct {
	op       pubsubOp
	channels []string
	ctx      context.Context
	done     chan error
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

	cmdCh chan pubsubCmd
	wg    sync.WaitGroup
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
		cmdCh:          make(chan pubsubCmd, 64),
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
// Valkey confirms SUBSCRIBE for any newly tracked channels.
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

	var toSub []string
	for _, ch := range unique {
		set := b.subsByChan[ch]
		if set == nil {
			set = make(map[*subscription]struct{})
			b.subsByChan[ch] = set
			toSub = append(toSub, ch)
		}
		set[sub] = struct{}{}
	}
	b.allSubs[sub] = struct{}{}
	b.mu.Unlock()

	if len(toSub) > 0 {
		if err := b.sendCmd(ctx, opSubscribe, toSub); err != nil {
			_ = sub.Close()
			return nil, err
		}
	} else if err := ctx.Err(); err != nil {
		_ = sub.Close()
		return nil, err
	}

	sub.stopCtx = context.AfterFunc(ctx, func() {
		_ = sub.Close()
	})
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
	subs := make([]*subscription, 0, len(b.allSubs))
	for s := range b.allSubs {
		subs = append(subs, s)
	}
	b.subsByChan = make(map[string]map[*subscription]struct{})
	b.allSubs = make(map[*subscription]struct{})
	for _, s := range subs {
		s.closeLocked()
	}
	b.mu.Unlock()

	b.rootCancel()
	b.wg.Wait()
	return nil
}

func (b *EventBus) sendCmd(ctx context.Context, op pubsubOp, channels []string) error {
	cmd := pubsubCmd{
		op:       op,
		channels: channels,
		ctx:      ctx,
		done:     make(chan error, 1),
	}

	select {
	case b.cmdCh <- cmd:
	case <-ctx.Done():
		return ctx.Err()
	case <-b.rootCtx.Done():
		return fmt.Errorf("valkey eventbus: closed")
	}

	select {
	case err := <-cmd.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-b.rootCtx.Done():
		return fmt.Errorf("valkey eventbus: closed")
	}
}

func (b *EventBus) activeChannels() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, 0, len(b.subsByChan))
	for ch := range b.subsByChan {
		out = append(out, ch)
	}
	return out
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
			b.failPendingCmds(fmt.Errorf("valkey eventbus: closed"))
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

		// Re-subscribe any currently active channels (e.g., after reconnect).
		active := b.activeChannels()
		if len(active) > 0 {
			if err := b.execSubscribe(dc, active, subAckCh, errCh); err != nil {
				dc.SetPubSubHooks(vk.PubSubHooks{})
				cancel()
				if b.rootCtx.Err() != nil {
					b.failPendingCmds(fmt.Errorf("valkey eventbus: closed"))
					return
				}
				delay := backoffDelay(attempt, b.initialBackoff, b.maxBackoff)
				attempt++
				if !sleepContext(b.rootCtx, delay) {
					b.failPendingCmds(fmt.Errorf("valkey eventbus: closed"))
					return
				}
				continue
			}
		}

		attempt = 0
		disconnected := b.serveDedicated(dc, subAckCh, errCh)

		dc.SetPubSubHooks(vk.PubSubHooks{})
		cancel()

		if !disconnected || b.rootCtx.Err() != nil {
			b.failPendingCmds(fmt.Errorf("valkey eventbus: closed"))
			return
		}

		delay := backoffDelay(attempt, b.initialBackoff, b.maxBackoff)
		attempt++
		if !sleepContext(b.rootCtx, delay) {
			b.failPendingCmds(fmt.Errorf("valkey eventbus: closed"))
			return
		}
	}
}

func (b *EventBus) serveDedicated(dc vk.DedicatedClient, subAckCh <-chan string, errCh <-chan error) (disconnected bool) {
	for {
		select {
		case <-b.rootCtx.Done():
			return false
		case <-errCh:
			return true
		case cmd := <-b.cmdCh:
			if cmd.ctx != nil && cmd.ctx.Err() != nil {
				cmd.done <- cmd.ctx.Err()
				continue
			}
			var err error
			switch cmd.op {
			case opSubscribe:
				err = b.execSubscribe(dc, cmd.channels, subAckCh, errCh)
			case opUnsubscribe:
				vkChans := b.prefixChannels(cmd.channels)
				err = dc.Do(b.rootCtx, dc.B().Unsubscribe().Channel(vkChans...).Build()).Error()
			}
			cmd.done <- err
			if err != nil {
				return true
			}
		}
	}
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

func (b *EventBus) failPendingCmds(err error) {
	for {
		select {
		case cmd := <-b.cmdCh:
			cmd.done <- err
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

	var toUnsub []string
	for _, ch := range s.channels {
		if set, ok := b.subsByChan[ch]; ok {
			delete(set, s)
			if len(set) == 0 {
				delete(b.subsByChan, ch)
				toUnsub = append(toUnsub, ch)
			}
		}
	}
	busClosed := b.closed
	b.mu.Unlock()

	if len(toUnsub) > 0 && !busClosed {
		cmd := pubsubCmd{
			op:       opUnsubscribe,
			channels: toUnsub,
			done:     make(chan error, 1),
		}
		select {
		case b.cmdCh <- cmd:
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
