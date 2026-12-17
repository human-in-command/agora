package valkey_test

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	vk "github.com/valkey-io/valkey-go"

	"agora/server/internal/adapters/valkey"
	"agora/server/internal/ports"
)

func startTestValkey(t *testing.T) vk.Client {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping Valkey integration test in -short mode")
	}

	if addr := os.Getenv("ODEA_TEST_VALKEY_ADDR"); addr != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		client, err := valkey.NewClient(ctx, valkey.Config{Addresses: []string{addr}})
		if err != nil {
			t.Fatalf("connect ODEA_TEST_VALKEY_ADDR: %v", err)
		}
		t.Cleanup(waitForDelayedRefresh)
		t.Cleanup(client.Close)
		return client
	}

	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping valkey integration test: ODEA_TEST_VALKEY_ADDR not set and docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping valkey integration test: docker daemon unavailable: %v", err)
	}

	// Capture stdout and stderr separately: on cold CI runners, image-pull progress
	// lands on stderr while the container ID is the last stdout line.
	cmd := exec.Command("docker", "run", "--rm", "-d", "-P", "valkey/valkey:8-alpine")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Skipf("skipping valkey integration test: failed to start valkey container: %v (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	containerID := lastNonEmptyLine(stdout.String())
	if containerID == "" {
		t.Fatalf("docker run produced no container ID (stdout: %q, stderr: %q)", stdout.String(), stderr.String())
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", containerID).Run()
	})

	portOut, err := exec.Command("docker", "port", containerID, "6379/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port failed: %v (%s)", err, string(portOut))
	}
	hostPort := firstMappedAddr(string(portOut))
	if hostPort == "" {
		t.Fatalf("could not parse docker port output: %q", string(portOut))
	}

	deadline := time.Now().Add(20 * time.Second)
	var client vk.Client
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		c, err := valkey.NewClient(ctx, valkey.Config{Addresses: []string{hostPort}})
		cancel()
		if err == nil {
			client = c
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if client == nil {
		t.Fatalf("valkey container did not become ready at %s", hostPort)
	}
	// Registered before Close: t.Cleanup runs last-in-first-out, so the wait
	// runs after the client is closed.
	t.Cleanup(waitForDelayedRefresh)
	t.Cleanup(client.Close)
	return client
}

// delayedRefreshMax is the longest sleep the client schedules for its own
// topology refresh: clusterRefreshAutoMaxDelay returns one second below a
// hundred nodes (valkey-go v1.0.80, cluster.go), and clusterRefreshStartDelay
// draws at random below it.
const delayedRefreshMax = time.Second

// waitForDelayedRefresh waits for the client's scheduled topology refresh to
// end before the leak check samples the binary.
//
// Closing a connection runs the client's close hook, which calls lazyRefresh:
// DelayDo then sleeps in a goroutine of its own, and no public call joins it —
// Close does not wait for it either (singleflight.go, DelayDo). The client
// offers no way to ask whether that refresh is still pending, so wait out the
// longest delay it can schedule; nothing else outlives Close.
//
// goleak retries for about 0.4 s, so a draw above that window used to fail the
// package at random.
func waitForDelayedRefresh() {
	time.Sleep(delayedRefreshMax + 100*time.Millisecond)
}

func lastNonEmptyLine(out string) string {
	last := ""
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			last = line
		}
	}
	return last
}

func firstMappedAddr(portOutput string) string {
	for _, line := range strings.Split(portOutput, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		host, port, err := net.SplitHostPort(line)
		if err != nil {
			continue
		}
		if host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		return net.JoinHostPort(host, port)
	}
	return ""
}

func TestValkeyIntegration(t *testing.T) {
	client := startTestValkey(t)
	ctx := context.Background()

	t.Run("EventBus", func(t *testing.T) {
		bus := valkey.NewEventBus(client, valkey.WithReconnectBackoff(20*time.Millisecond, 100*time.Millisecond))
		defer func() {
			if err := bus.Close(); err != nil {
				t.Fatalf("bus close: %v", err)
			}
		}()

		subCtx, subCancel := context.WithCancel(ctx)
		defer subCancel()

		sub1, err := bus.Subscribe(subCtx, "thread_42", "session_9")
		if err != nil {
			t.Fatalf("subscribe sub1: %v", err)
		}
		defer func() { _ = sub1.Close() }()

		sub2, err := bus.Subscribe(ctx, "thread_42")
		if err != nil {
			t.Fatalf("subscribe sub2: %v", err)
		}
		defer func() { _ = sub2.Close() }()

		wantPayload := []byte(`{"message_id":777}`)
		wantTime := time.Date(2026, 12, 1, 14, 30, 0, 0, time.UTC)
		if err := bus.Publish(ctx, "thread_42", ports.Event{
			Type:       "message_created",
			Payload:    wantPayload,
			OccurredAt: wantTime,
		}); err != nil {
			t.Fatalf("publish: %v", err)
		}

		for idx, sub := range []ports.Subscription{sub1, sub2} {
			select {
			case ev, ok := <-sub.Events():
				if !ok {
					t.Fatalf("sub %d closed unexpectedly", idx)
				}
				if ev.Channel != "thread_42" || ev.Type != "message_created" || !bytes.Equal(ev.Payload, wantPayload) || !ev.OccurredAt.Equal(wantTime) {
					t.Fatalf("sub %d unexpected event: %+v", idx, ev)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("sub %d timed out waiting for event", idx)
			}
		}

		// Cancelling subCtx must close sub1 cleanly.
		subCancel()
		select {
		case _, ok := <-sub1.Events():
			if ok {
				t.Fatal("expected sub1 channel closed on context cancel")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for sub1 close")
		}

		// Force-kill pubsub clients in Valkey to verify automatic reconnect.
		_ = client.Do(ctx, client.B().Arbitrary("CLIENT", "KILL", "TYPE", "pubsub").Build()).Error()

		// Wake-ups sent meanwhile are lost: the subscription ends, so that its
		// holder reads durable state again.
		select {
		case _, ok := <-sub2.Events():
			if ok {
				t.Fatal("unexpected event while the connection was lost")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("subscription still open after its connection was lost")
		}
		sub3, err := bus.Subscribe(ctx, "thread_42")
		if err != nil {
			t.Fatalf("subscribe after the connection was lost: %v", err)
		}
		defer func() { _ = sub3.Close() }()

		deadline := time.Now().Add(5 * time.Second)
		reconnected := false
		for time.Now().Before(deadline) && !reconnected {
			_ = bus.Publish(ctx, "thread_42", ports.Event{
				Type:    "after_reconnect",
				Payload: []byte(`{"ok":true}`),
			})
			select {
			case ev := <-sub3.Events():
				if ev.Type == "after_reconnect" {
					reconnected = true
				}
			case <-time.After(100 * time.Millisecond):
			}
		}
		if !reconnected {
			t.Fatal("valkey eventbus did not reconnect after pubsub client kill")
		}
	})

	t.Run("EphemeralStore", func(t *testing.T) {
		clk := ports.NewFakeClock(time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC))
		store := valkey.NewEphemeralStore(client, valkey.WithKeyPrefix("agora:test:"), valkey.WithClock(clk))

		// Presence lifecycle.
		inTurn := true
		now := clk.Now()
		p1 := ports.SessionPresence{
			SessionID:      201,
			LastSeenAt:     now,
			LastPulseAt:    &now,
			PulseState:     "alive_busy",
			Presence:       "busy",
			PresenceNote:   "building adapters",
			PresenceAt:     &now,
			InTurn:         &inTurn,
			ActivityState:  "working",
			ActivityDetail: "valkey tests",
			ActivitySince:  &now,
			ActivityAt:     &now,
		}
		if err := store.UpsertPresence(ctx, p1, 2*time.Minute); err != nil {
			t.Fatalf("UpsertPresence p1: %v", err)
		}
		if err := store.UpsertPresence(ctx, ports.SessionPresence{SessionID: 202, LastSeenAt: now}, 2*time.Minute); err != nil {
			t.Fatalf("UpsertPresence p2: %v", err)
		}

		got, err := store.GetPresence(ctx, 201)
		if err != nil || got == nil {
			t.Fatalf("GetPresence 201: got=%v err=%v", got, err)
		}
		if got.PulseState != "alive_busy" || got.Presence != "busy" || got.PresenceNote != "building adapters" || got.InTurn == nil || !*got.InTurn {
			t.Fatalf("unexpected presence: %+v", got)
		}

		// Updating p1 with empty optional fields must clear stale hash fields.
		if err := store.UpsertPresence(ctx, ports.SessionPresence{SessionID: 201, LastSeenAt: now}, 2*time.Minute); err != nil {
			t.Fatalf("UpsertPresence p1 reset: %v", err)
		}
		got, err = store.GetPresence(ctx, 201)
		if err != nil || got == nil {
			t.Fatalf("GetPresence 201 after reset: got=%v err=%v", got, err)
		}
		if got.PresenceNote != "" || got.InTurn != nil {
			t.Fatalf("expected optional fields cleared, got %+v", got)
		}

		batch, err := store.GetPresences(ctx, []int64{201, 202, 999})
		if err != nil || len(batch) != 2 {
			t.Fatalf("GetPresences: len=%d err=%v", len(batch), err)
		}
		if err := store.DeletePresence(ctx, 201); err != nil {
			t.Fatalf("DeletePresence: %v", err)
		}
		if absent, err := store.GetPresence(ctx, 201); err != nil || absent != nil {
			t.Fatalf("expected nil after delete, got=%v err=%v", absent, err)
		}

		// RateLimitState CRUD.
		rl := ports.RateLimitState{
			Failures:  4,
			Locks:     1,
			Until:     now.Add(10 * time.Minute),
			UpdatedAt: now,
		}
		if err := store.SetRateLimit(ctx, "user:alice", rl, 15*time.Minute); err != nil {
			t.Fatalf("SetRateLimit: %v", err)
		}
		gotRL, err := store.GetRateLimit(ctx, "user:alice")
		if err != nil || gotRL == nil || gotRL.Failures != 4 || gotRL.Locks != 1 {
			t.Fatalf("GetRateLimit: got=%+v err=%v", gotRL, err)
		}
		if err := store.DeleteRateLimit(ctx, "user:alice"); err != nil {
			t.Fatalf("DeleteRateLimit: %v", err)
		}
		if gotRL, err := store.GetRateLimit(ctx, "user:alice"); err != nil || gotRL != nil {
			t.Fatalf("expected nil after delete, got=%+v err=%v", gotRL, err)
		}

		// Atomic Lua AllowRateLimit.
		for i := 1; i <= 3; i++ {
			allowed, remaining, resetAt, err := store.AllowRateLimit(ctx, "api:ip:1.2.3.4", 3, 10*time.Second)
			if err != nil {
				t.Fatalf("AllowRateLimit %d: %v", i, err)
			}
			if !allowed || remaining != 3-i || !resetAt.After(now) {
				t.Fatalf("AllowRateLimit %d: allowed=%v remaining=%d resetAt=%v", i, allowed, remaining, resetAt)
			}
		}
		allowed, remaining, _, err := store.AllowRateLimit(ctx, "api:ip:1.2.3.4", 3, 10*time.Second)
		if err != nil || allowed || remaining != 0 {
			t.Fatalf("AllowRateLimit 4th should be denied: allowed=%v remaining=%d err=%v", allowed, remaining, err)
		}

		// KV + GETDEL.
		if err := store.SetKV(ctx, "webauthn:xyz", []byte("one-time-token"), 5*time.Minute); err != nil {
			t.Fatalf("SetKV: %v", err)
		}
		v, ok, err := store.GetKV(ctx, "webauthn:xyz")
		if err != nil || !ok || string(v) != "one-time-token" {
			t.Fatalf("GetKV: v=%q ok=%v err=%v", v, ok, err)
		}
		v, ok, err = store.GetAndDeleteKV(ctx, "webauthn:xyz")
		if err != nil || !ok || string(v) != "one-time-token" {
			t.Fatalf("GetAndDeleteKV first: v=%q ok=%v err=%v", v, ok, err)
		}
		_, ok, err = store.GetAndDeleteKV(ctx, "webauthn:xyz")
		if err != nil || ok {
			t.Fatalf("GetAndDeleteKV second should miss: ok=%v err=%v", ok, err)
		}

		// Distributed lock (SET NX PX + Lua token-check release).
		lease1, acq1, err := store.TryLock(ctx, "handoff_sweep", 10*time.Second)
		if err != nil || !acq1 || lease1 == nil {
			t.Fatalf("TryLock 1: acq=%v err=%v", acq1, err)
		}
		_, acq2, err := store.TryLock(ctx, "handoff_sweep", 10*time.Second)
		if err != nil || acq2 {
			t.Fatalf("TryLock 2 should fail while held: acq=%v err=%v", acq2, err)
		}
		if err := lease1.Release(ctx); err != nil {
			t.Fatalf("lease1 Release: %v", err)
		}

		// Re-acquire as lease2, then verify stale lease1.Release() cannot unlock lease2.
		lease2, acq2, err := store.TryLock(ctx, "handoff_sweep", 10*time.Second)
		if err != nil || !acq2 || lease2 == nil {
			t.Fatalf("TryLock after release: acq=%v err=%v", acq2, err)
		}
		if err := lease1.Release(ctx); err != nil {
			t.Fatalf("stale lease1 Release: %v", err)
		}
		_, acq3, err := store.TryLock(ctx, "handoff_sweep", 10*time.Second)
		if err != nil || acq3 {
			t.Fatalf("stale lease1 release must not unlock lease2: acq=%v err=%v", acq3, err)
		}
		if err := lease2.Release(ctx); err != nil {
			t.Fatalf("lease2 Release: %v", err)
		}
	})
}
