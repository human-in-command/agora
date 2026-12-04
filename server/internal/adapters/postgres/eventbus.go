package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const (
	maxChannelLen       = 63
	maxNotifyBytes      = 7900
	defaultSubBufSize   = 64
	defaultInitialDelay = 50 * time.Millisecond
	defaultMaxDelay     = 5 * time.Second
)

// eventEnvelope is the compact JSON payload transmitted over PostgreSQL NOTIFY.
type eventEnvelope struct {
	Type       string    `json:"type"`
	Payload    []byte    `json:"payload,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
}

// EventBusOption customizes a PostgreSQL EventBus.
type EventBusOption func(*EventBus)

// WithEventBusBufferSize sets the per-subscription channel buffer capacity.
func WithEventBusBufferSize(size int) EventBusOption {
	return func(b *EventBus) {
		if size > 0 {
			b.bufSize = size
		}
	}
}

// WithReconnectBackoff sets the initial and maximum exponential backoff delays
// used when reconnecting the dedicated LISTEN connection.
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

type listenOp int

const (
	opListen listenOp = iota
	opUnlisten
)

type listenCmd struct {
	op       listenOp
	channels []string
	ctx      context.Context
	done     chan error
}

// EventBus implements ports.EventBus for the Solo profile using PostgreSQL
// LISTEN/NOTIFY. Publishing uses the connection pool; subscribing uses a single
// dedicated connection outside the pool with automatic exponential-backoff
// reconnection and reference-counted channel multiplexing.
type EventBus struct {
	pool           *pgxpool.Pool
	connConfig     *pgx.ConnConfig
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

	cmdCh chan listenCmd

	wakeMu     sync.Mutex
	waitCancel context.CancelFunc

	wg sync.WaitGroup
}

// Compile-time check that *EventBus implements ports.EventBus.
var _ ports.EventBus = (*EventBus)(nil)

// NewEventBus creates a PostgreSQL LISTEN/NOTIFY EventBus backed by pool.
// Call Close when shutting down to release the dedicated listener connection
// and stop background goroutines.
func NewEventBus(pool *pgxpool.Pool, opts ...EventBusOption) *EventBus {
	rootCtx, rootCancel := context.WithCancel(context.Background())
	var connCfg *pgx.ConnConfig
	if pool != nil && pool.Config() != nil && pool.Config().ConnConfig != nil {
		connCfg = pool.Config().ConnConfig.Copy()
	}
	b := &EventBus{
		pool:           pool,
		connConfig:     connCfg,
		bufSize:        defaultSubBufSize,
		initialBackoff: defaultInitialDelay,
		maxBackoff:     defaultMaxDelay,
		rootCtx:        rootCtx,
		rootCancel:     rootCancel,
		subsByChan:     make(map[string]map[*subscription]struct{}),
		allSubs:        make(map[*subscription]struct{}),
		cmdCh:          make(chan listenCmd, 64),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	return b
}

// Publish broadcasts event on channel using PostgreSQL pg_notify.
func (b *EventBus) Publish(ctx context.Context, channel string, event ports.Event) error {
	if b == nil || b.pool == nil {
		return fmt.Errorf("postgres eventbus: nil pool")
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

	if _, err := b.pool.Exec(ctx, `SELECT pg_notify($1, $2)`, channel, string(encoded)); err != nil {
		return fmt.Errorf("postgres eventbus: notify %q: %w", channel, err)
	}
	return nil
}

// Subscribe registers a subscription for one or more channels and waits until
// the dedicated listener connection has issued LISTEN for any newly tracked
// channels (or until ctx is cancelled).
func (b *EventBus) Subscribe(ctx context.Context, channels ...string) (ports.Subscription, error) {
	if b == nil || b.pool == nil || b.connConfig == nil {
		return nil, fmt.Errorf("postgres eventbus: nil pool or connection config")
	}
	if len(channels) == 0 {
		return nil, fmt.Errorf("postgres eventbus: at least one channel is required: %w", domain.ErrInvalidInput)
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
		return nil, fmt.Errorf("postgres eventbus: closed")
	}
	if !b.started {
		b.started = true
		b.wg.Add(1)
		go b.runLoop()
	}

	var toListen []string
	for _, ch := range unique {
		set := b.subsByChan[ch]
		if set == nil {
			set = make(map[*subscription]struct{})
			b.subsByChan[ch] = set
			toListen = append(toListen, ch)
		}
		set[sub] = struct{}{}
	}
	b.allSubs[sub] = struct{}{}
	b.mu.Unlock()

	if len(toListen) > 0 {
		if err := b.sendCmd(ctx, opListen, toListen); err != nil {
			_ = sub.Close() // clean up registration on failed subscribe
			return nil, err
		}
	} else {
		// Even if already listening, ensure the dedicated connection is active
		// by sending a no-op barrier only if needed, or checking ctx.
		if err := ctx.Err(); err != nil {
			_ = sub.Close()
			return nil, err
		}
	}

	sub.stopCtx = context.AfterFunc(ctx, func() {
		_ = sub.Close()
	})
	return sub, nil
}

// Close stops the dedicated listener loop, closes the dedicated connection,
// and closes all active subscriptions. Close is idempotent.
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
	b.wakeWaiter()
	b.wg.Wait()
	return nil
}

func (b *EventBus) sendCmd(ctx context.Context, op listenOp, channels []string) error {
	cmd := listenCmd{
		op:       op,
		channels: channels,
		ctx:      ctx,
		done:     make(chan error, 1),
	}

	select {
	case b.cmdCh <- cmd:
		b.wakeWaiter()
	case <-ctx.Done():
		return ctx.Err()
	case <-b.rootCtx.Done():
		return fmt.Errorf("postgres eventbus: closed")
	}

	select {
	case err := <-cmd.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-b.rootCtx.Done():
		return fmt.Errorf("postgres eventbus: closed")
	}
}

func (b *EventBus) wakeWaiter() {
	b.wakeMu.Lock()
	cancel := b.waitCancel
	b.wakeMu.Unlock()
	if cancel != nil {
		cancel()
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

func (b *EventBus) dispatch(channel string, ev ports.Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	subs := b.subsByChan[channel]
	for s := range subs {
		if s.closed {
			continue
		}
		select {
		case s.ch <- ev:
		default:
			// At-most-once semantics: drop for slow consumers rather than
			// stalling the shared listener loop.
		}
	}
}

func (b *EventBus) runLoop() {
	defer b.wg.Done()

	attempt := 0
	for {
		if b.rootCtx.Err() != nil {
			b.failPendingCmds(fmt.Errorf("postgres eventbus: closed"))
			return
		}

		conn, err := pgx.ConnectConfig(b.rootCtx, b.connConfig.Copy())
		if err != nil {
			if b.rootCtx.Err() != nil {
				b.failPendingCmds(fmt.Errorf("postgres eventbus: closed"))
				return
			}
			delay := backoffDelay(attempt, b.initialBackoff, b.maxBackoff)
			attempt++
			if !sleepContext(b.rootCtx, delay) {
				b.failPendingCmds(fmt.Errorf("postgres eventbus: closed"))
				return
			}
			continue
		}

		attempt = 0
		if err := b.listenAll(conn); err != nil {
			b.closeConn(conn)
			if b.rootCtx.Err() != nil {
				b.failPendingCmds(fmt.Errorf("postgres eventbus: closed"))
				return
			}
			delay := backoffDelay(attempt, b.initialBackoff, b.maxBackoff)
			attempt++
			if !sleepContext(b.rootCtx, delay) {
				b.failPendingCmds(fmt.Errorf("postgres eventbus: closed"))
				return
			}
			continue
		}

		b.serveConn(conn)
		b.closeConn(conn)
	}
}

func (b *EventBus) listenAll(conn *pgx.Conn) error {
	channels := b.activeChannels()
	for _, ch := range channels {
		if _, err := conn.Exec(b.rootCtx, "LISTEN "+ch); err != nil {
			return fmt.Errorf("postgres eventbus: listen %s: %w", ch, err)
		}
	}
	return nil
}

func (b *EventBus) serveConn(conn *pgx.Conn) {
	for {
		if err := b.drainCommands(conn); err != nil {
			return
		}
		if b.rootCtx.Err() != nil {
			return
		}

		waitCtx, waitCancel := context.WithCancel(b.rootCtx)
		b.wakeMu.Lock()
		b.waitCancel = waitCancel
		hasPending := len(b.cmdCh) > 0
		b.wakeMu.Unlock()

		if hasPending {
			b.clearWaitCancel()
			waitCancel()
			continue
		}

		notif, err := conn.WaitForNotification(waitCtx)
		b.clearWaitCancel()
		waitCancel()

		if err != nil {
			if b.rootCtx.Err() != nil {
				return
			}
			// If waitCtx was cancelled intentionally by wakeWaiter and the
			// connection is still open, loop around to process control commands.
			if waitCtx.Err() != nil && !conn.IsClosed() {
				continue
			}
			return
		}

		if notif != nil {
			ev, decErr := decodeEventEnvelope(notif.Channel, []byte(notif.Payload))
			if decErr == nil {
				b.dispatch(notif.Channel, ev)
			}
		}
	}
}

func (b *EventBus) clearWaitCancel() {
	b.wakeMu.Lock()
	b.waitCancel = nil
	b.wakeMu.Unlock()
}

func (b *EventBus) drainCommands(conn *pgx.Conn) error {
	for {
		select {
		case cmd := <-b.cmdCh:
			if cmd.ctx != nil && cmd.ctx.Err() != nil {
				cmd.done <- cmd.ctx.Err()
				continue
			}
			var execErr error
			for _, ch := range cmd.channels {
				var stmt string
				switch cmd.op {
				case opListen:
					stmt = "LISTEN " + ch
				case opUnlisten:
					stmt = "UNLISTEN " + ch
				}
				if _, err := conn.Exec(b.rootCtx, stmt); err != nil {
					execErr = fmt.Errorf("postgres eventbus: %s: %w", stmt, err)
					break
				}
			}
			cmd.done <- execErr
			if execErr != nil {
				return execErr
			}
		default:
			return nil
		}
	}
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

func (b *EventBus) closeConn(conn *pgx.Conn) {
	if conn == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = conn.Close(closeCtx) // best-effort close of dedicated listener connection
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

	var toUnlisten []string
	for _, ch := range s.channels {
		if set, ok := b.subsByChan[ch]; ok {
			delete(set, s)
			if len(set) == 0 {
				delete(b.subsByChan, ch)
				toUnlisten = append(toUnlisten, ch)
			}
		}
	}
	busClosed := b.closed
	b.mu.Unlock()

	if len(toUnlisten) > 0 && !busClosed {
		// Best-effort non-blocking enqueue for UNLISTEN so Close never blocks
		// indefinitely if the listener is currently reconnecting.
		cmd := listenCmd{
			op:       opUnlisten,
			channels: toUnlisten,
			done:     make(chan error, 1),
		}
		select {
		case b.cmdCh <- cmd:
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
