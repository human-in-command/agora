package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/ports"
	"agora/server/internal/testpg"
)

// Subscribe returns only once the channel is really listened to, even to a
// second subscriber whose channel the first one is still opening.
func TestEventBusSubscribeWaitsForListen(t *testing.T) {
	_, dsn := testpg.NewDatabaseWithDSN(t)
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	// The connections of this bus open only once the gate does.
	dialing, gate := make(chan struct{}, 16), make(chan struct{})
	cfg.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		select {
		case dialing <- struct{}{}:
		default:
		}
		select {
		case <-gate:
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })

	type subscribed struct {
		sub ports.Subscription
		err error
	}
	first := make(chan subscribed, 1)
	go func() {
		sub, err := bus.Subscribe(ctx, "thread_1")
		first <- subscribed{sub, err}
	}()
	<-dialing // the first subscriber has registered the channel

	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if sub, err := bus.Subscribe(short, "thread_1"); !errors.Is(err, context.DeadlineExceeded) {
		if sub != nil {
			_ = sub.Close()
		}
		t.Errorf("second subscriber answered (%v) although nothing listens yet", err)
	}

	close(gate)
	got := <-first
	if got.err != nil {
		t.Fatalf("first subscriber: %v", got.err)
	}
	defer func() { _ = got.sub.Close() }()
	// The second one giving up must not have taken the channel away.
	if err := bus.Publish(ctx, "thread_1", ports.Event{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev, ok := <-got.sub.Events():
		if !ok || ev.Type != "ping" {
			t.Fatalf("received %+v (open: %v)", ev, ok)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the first subscriber hears nothing")
	}
}

// A subscription that closes while another opens on the same channel never
// leaves the second one deaf.
func TestEventBusCloseDoesNotDeafenNextSubscriber(t *testing.T) {
	pool := testpg.NewDatabase(t)
	ctx := context.Background()
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })

	sub, err := bus.Subscribe(ctx, "machine_1")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 200 {
		closed := make(chan struct{})
		go func(old ports.Subscription) {
			defer close(closed)
			_ = old.Close()
		}(sub)
		next, err := bus.Subscribe(ctx, "machine_1")
		if err != nil {
			t.Fatal(err)
		}
		<-closed
		want := fmt.Sprintf("round_%d", i)
		if err := bus.Publish(ctx, "machine_1", ports.Event{Type: want}); err != nil {
			t.Fatal(err)
		}
		select {
		case ev, ok := <-next.Events():
			if !ok || ev.Type != want {
				t.Fatalf("%s: received %+v (open: %v)", want, ev, ok)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the new subscriber hears nothing", want)
		}
		sub = next
	}
	_ = sub.Close()
}
