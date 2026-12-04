package postgres_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/ports"
)

func startTestPostgres(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()

	if dsn := os.Getenv("AGORA_TEST_POSTGRES_DSN"); dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		pool, err := postgres.NewPool(ctx, dsn)
		if err != nil {
			t.Fatalf("connect AGORA_TEST_POSTGRES_DSN: %v", err)
		}
		t.Cleanup(pool.Close)
		return pool, dsn
	}

	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping postgres integration test: AGORA_TEST_POSTGRES_DSN not set and docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping postgres integration test: docker daemon unavailable: %v", err)
	}

	const password = "agora_test_password"
	cmd := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "POSTGRES_USER=agora",
		"-e", "POSTGRES_PASSWORD="+password,
		"-e", "POSTGRES_DB=agora_test",
		"postgres:17-alpine",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("skipping postgres integration test: failed to start postgres container: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	containerID := strings.TrimSpace(string(out))
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", containerID).Run()
	})

	portOut, err := exec.Command("docker", "port", containerID, "5432/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port failed: %v (%s)", err, string(portOut))
	}
	hostPort := firstMappedAddr(string(portOut))
	if hostPort == "" {
		t.Fatalf("could not parse docker port output: %q", string(portOut))
	}
	dsn := fmt.Sprintf("postgres://agora:%s@%s/agora_test?sslmode=disable", password, hostPort)

	deadline := time.Now().Add(30 * time.Second)
	var pool *pgxpool.Pool
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		p, err := postgres.NewPool(ctx, dsn)
		cancel()
		if err == nil {
			pool = p
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if pool == nil {
		t.Fatalf("postgres container did not become ready at %s", hostPort)
	}
	t.Cleanup(pool.Close)
	return pool, dsn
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

func TestPostgresIntegration(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	// 1. Migrate + idempotency check.
	t.Run("Migrate", func(t *testing.T) {
		if err := postgres.Migrate(ctx, pool); err != nil {
			t.Fatalf("first Migrate failed: %v", err)
		}
		if err := postgres.Migrate(ctx, pool); err != nil {
			t.Fatalf("second Migrate (idempotency) failed: %v", err)
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil {
			t.Fatalf("query schema_migrations: %v", err)
		}
		if count < 2 {
			t.Fatalf("expected at least 2 migrations applied, got %d", count)
		}
	})

	// 2. TxManager tests.
	t.Run("TxManager", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `CREATE TEMP TABLE IF NOT EXISTS tx_probe (id INT PRIMARY KEY)`); err != nil {
			// Use a real table instead of TEMP so pooled connections all see it.
			t.Fatalf("unexpected error: %v", err)
		}
		if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS tx_probe_items (id INT PRIMARY KEY, label TEXT NOT NULL)`); err != nil {
			t.Fatalf("create probe table: %v", err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), `DROP TABLE IF EXISTS tx_probe_items`)
		})

		txm := postgres.NewTxManager(pool)

		// Commit path.
		err := txm.WithinTx(ctx, func(txCtx context.Context) error {
			q := postgres.QuerierFromContext(txCtx, pool)
			_, err := q.Exec(txCtx, `INSERT INTO tx_probe_items (id, label) VALUES (1, 'committed')`)
			return err
		})
		if err != nil {
			t.Fatalf("WithinTx commit failed: %v", err)
		}

		// Rollback on error.
		sentinel := errors.New("boom")
		err = txm.WithinTx(ctx, func(txCtx context.Context) error {
			q := postgres.QuerierFromContext(txCtx, pool)
			if _, err := q.Exec(txCtx, `INSERT INTO tx_probe_items (id, label) VALUES (2, 'rolled_back')`); err != nil {
				return err
			}
			return sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected sentinel error, got %v", err)
		}

		// Nested savepoint: inner error rolls back only inner work.
		err = txm.WithinTx(ctx, func(outerCtx context.Context) error {
			q := postgres.QuerierFromContext(outerCtx, pool)
			if _, err := q.Exec(outerCtx, `INSERT INTO tx_probe_items (id, label) VALUES (3, 'outer_ok')`); err != nil {
				return err
			}
			innerErr := txm.WithinTx(outerCtx, func(innerCtx context.Context) error {
				iq := postgres.QuerierFromContext(innerCtx, pool)
				if _, err := iq.Exec(innerCtx, `INSERT INTO tx_probe_items (id, label) VALUES (4, 'inner_rolled_back')`); err != nil {
					return err
				}
				return sentinel
			})
			if !errors.Is(innerErr, sentinel) {
				return fmt.Errorf("expected inner sentinel, got %v", innerErr)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("nested savepoint tx failed: %v", err)
		}

		// Panic rollback + re-panic.
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Fatal("expected panic to propagate")
				}
			}()
			_ = txm.WithinTx(ctx, func(txCtx context.Context) error {
				q := postgres.QuerierFromContext(txCtx, pool)
				_, _ = q.Exec(txCtx, `INSERT INTO tx_probe_items (id, label) VALUES (5, 'panicked')`)
				panic("simulated panic")
			})
		}()

		// Read-only transaction rejects writes and rejects nested read-write.
		err = txm.WithinTxOptions(ctx, ports.TxOptions{ReadOnly: true}, func(roCtx context.Context) error {
			if err := txm.WithinTx(roCtx, func(context.Context) error { return nil }); err == nil {
				t.Fatal("expected error starting read-write inside read-only tx")
			}
			q := postgres.QuerierFromContext(roCtx, pool)
			_, writeErr := q.Exec(roCtx, `INSERT INTO tx_probe_items (id, label) VALUES (6, 'ro_fail')`)
			if writeErr == nil {
				t.Fatal("expected write to fail inside read-only tx")
			}
			return writeErr
		})
		if err == nil {
			t.Fatal("expected read-only tx with write attempt to return error")
		}

		// Verify only IDs 1 and 3 persisted.
		rows, err := pool.Query(ctx, `SELECT id FROM tx_probe_items ORDER BY id`)
		if err != nil {
			t.Fatalf("query persisted items: %v", err)
		}
		defer rows.Close()
		var ids []int
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				t.Fatalf("scan id: %v", err)
			}
			ids = append(ids, id)
		}
		if len(ids) != 2 || ids[0] != 1 || ids[1] != 3 {
			t.Fatalf("expected persisted IDs [1 3], got %v", ids)
		}
	})

	// 3. EventBus tests (LISTEN/NOTIFY + reconnect).
	t.Run("EventBus", func(t *testing.T) {
		bus := postgres.NewEventBus(pool, postgres.WithReconnectBackoff(20*time.Millisecond, 100*time.Millisecond))
		defer func() {
			if err := bus.Close(); err != nil {
				t.Fatalf("bus close: %v", err)
			}
		}()

		subCtx, subCancel := context.WithCancel(ctx)
		defer subCancel()

		sub1, err := bus.Subscribe(subCtx, "thread_42", "session_7")
		if err != nil {
			t.Fatalf("subscribe sub1: %v", err)
		}
		defer func() { _ = sub1.Close() }()

		sub2, err := bus.Subscribe(ctx, "thread_42")
		if err != nil {
			t.Fatalf("subscribe sub2: %v", err)
		}
		defer func() { _ = sub2.Close() }()

		wantPayload := []byte(`{"message_id":101}`)
		wantTime := time.Date(2026, 12, 1, 14, 15, 0, 0, time.UTC)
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
					t.Fatalf("sub %d channel closed unexpectedly", idx)
				}
				if ev.Channel != "thread_42" || ev.Type != "message_created" || !bytes.Equal(ev.Payload, wantPayload) || !ev.OccurredAt.Equal(wantTime) {
					t.Fatalf("sub %d received unexpected event: %+v", idx, ev)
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
				t.Fatal("expected sub1 Events channel to close after context cancellation")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for sub1 to close on context cancel")
		}

		// Force-terminate the dedicated LISTEN backend to verify automatic reconnect.
		_, err = pool.Exec(ctx, `
			SELECT pg_terminate_backend(pid)
			FROM pg_stat_activity
			WHERE datname = current_database()
			  AND pid <> pg_backend_pid()
			  AND query LIKE 'LISTEN %' OR state = 'idle'
		`)
		if err != nil {
			t.Fatalf("terminate listener backend: %v", err)
		}

		// Retry publish until reconnected listener delivers it (bounded timeout).
		deadline := time.Now().Add(5 * time.Second)
		reconnected := false
		for time.Now().Before(deadline) && !reconnected {
			_ = bus.Publish(ctx, "thread_42", ports.Event{
				Type:    "after_reconnect",
				Payload: []byte(`{"ok":true}`),
			})
			select {
			case ev := <-sub2.Events():
				if ev.Type == "after_reconnect" {
					reconnected = true
				}
			case <-time.After(100 * time.Millisecond):
			}
		}
		if !reconnected {
			t.Fatal("eventbus did not reconnect and resume delivery after backend termination")
		}
	})

	// 4. EphemeralStore tests (UNLOGGED tables + FakeClock TTL + SweepExpired).
	t.Run("EphemeralStore", func(t *testing.T) {
		clk := ports.NewFakeClock(time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC))
		store := postgres.NewEphemeralStore(pool, clk)

		// Presence lifecycle.
		inTurn := true
		pulseAt := clk.Now()
		p1 := ports.SessionPresence{
			SessionID:      101,
			LastSeenAt:     clk.Now(),
			LastPulseAt:    &pulseAt,
			PulseState:     "alive_busy",
			Presence:       "busy",
			PresenceNote:   "running tests",
			PresenceAt:     &pulseAt,
			InTurn:         &inTurn,
			ActivityState:  "working",
			ActivityDetail: "unit tests",
			ActivitySince:  &pulseAt,
			ActivityAt:     &pulseAt,
		}
		if err := store.UpsertPresence(ctx, p1, 2*time.Minute); err != nil {
			t.Fatalf("UpsertPresence p1: %v", err)
		}
		if err := store.UpsertPresence(ctx, ports.SessionPresence{SessionID: 102, LastSeenAt: clk.Now()}, 5*time.Minute); err != nil {
			t.Fatalf("UpsertPresence p2: %v", err)
		}

		got, err := store.GetPresence(ctx, 101)
		if err != nil || got == nil {
			t.Fatalf("GetPresence 101: got %v, err %v", got, err)
		}
		if got.PulseState != "alive_busy" || got.Presence != "busy" || got.PresenceNote != "running tests" || got.InTurn == nil || !*got.InTurn {
			t.Fatalf("unexpected presence fields: %+v", got)
		}

		batch, err := store.GetPresences(ctx, []int64{101, 102, 999})
		if err != nil {
			t.Fatalf("GetPresences: %v", err)
		}
		if len(batch) != 2 {
			t.Fatalf("expected 2 presences, got %d", len(batch))
		}

		// Advance clock past p1 TTL (2m) but before p2 TTL (5m).
		clk.Advance(3 * time.Minute)
		expired, err := store.GetPresence(ctx, 101)
		if err != nil || expired != nil {
			t.Fatalf("expected p1 to expire, got %+v, err %v", expired, err)
		}
		stillAlive, err := store.GetPresence(ctx, 102)
		if err != nil || stillAlive == nil {
			t.Fatalf("expected p2 still alive, got %+v, err %v", stillAlive, err)
		}
		if err := store.DeletePresence(ctx, 102); err != nil {
			t.Fatalf("DeletePresence: %v", err)
		}

		// Rate limits.
		rl := ports.RateLimitState{
			Failures:  3,
			Locks:     1,
			Until:     clk.Now().Add(10 * time.Minute),
			UpdatedAt: clk.Now(),
		}
		if err := store.SetRateLimit(ctx, "login:ip:127.0.0.1", rl, 15*time.Minute); err != nil {
			t.Fatalf("SetRateLimit: %v", err)
		}
		gotRL, err := store.GetRateLimit(ctx, "login:ip:127.0.0.1")
		if err != nil || gotRL == nil || gotRL.Failures != 3 || gotRL.Locks != 1 {
			t.Fatalf("GetRateLimit: got %+v, err %v", gotRL, err)
		}
		if err := store.DeleteRateLimit(ctx, "login:ip:127.0.0.1"); err != nil {
			t.Fatalf("DeleteRateLimit: %v", err)
		}
		if gotRL, err := store.GetRateLimit(ctx, "login:ip:127.0.0.1"); err != nil || gotRL != nil {
			t.Fatalf("expected nil after delete, got %+v, err %v", gotRL, err)
		}

		// KV + atomic GetAndDeleteKV.
		if err := store.SetKV(ctx, "webauthn:c1", []byte("challenge-bytes"), 5*time.Minute); err != nil {
			t.Fatalf("SetKV: %v", err)
		}
		val, ok, err := store.GetKV(ctx, "webauthn:c1")
		if err != nil || !ok || string(val) != "challenge-bytes" {
			t.Fatalf("GetKV: val=%q ok=%v err=%v", val, ok, err)
		}
		val, ok, err = store.GetAndDeleteKV(ctx, "webauthn:c1")
		if err != nil || !ok || string(val) != "challenge-bytes" {
			t.Fatalf("GetAndDeleteKV first: val=%q ok=%v err=%v", val, ok, err)
		}
		_, ok, err = store.GetAndDeleteKV(ctx, "webauthn:c1")
		if err != nil || ok {
			t.Fatalf("GetAndDeleteKV second should miss: ok=%v err=%v", ok, err)
		}

		// Distributed lock: mutual exclusion, expired takeover, token-checked release.
		lease1, acquired, err := store.TryLock(ctx, "wakeup_scheduler", 30*time.Second)
		if err != nil || !acquired || lease1 == nil {
			t.Fatalf("TryLock 1 failed: acquired=%v err=%v", acquired, err)
		}
		_, acquired2, err := store.TryLock(ctx, "wakeup_scheduler", 30*time.Second)
		if err != nil || acquired2 {
			t.Fatalf("TryLock 2 should fail while held: acquired=%v err=%v", acquired2, err)
		}

		// Expire lease1 and take over with lease2.
		clk.Advance(31 * time.Second)
		lease2, acquired2, err := store.TryLock(ctx, "wakeup_scheduler", 30*time.Second)
		if err != nil || !acquired2 || lease2 == nil {
			t.Fatalf("TryLock takeover after expiry failed: acquired=%v err=%v", acquired2, err)
		}

		// Releasing stale lease1 MUST NOT release lease2.
		if err := lease1.Release(ctx); err != nil {
			t.Fatalf("stale lease1 Release: %v", err)
		}
		_, acquired3, err := store.TryLock(ctx, "wakeup_scheduler", 30*time.Second)
		if err != nil || acquired3 {
			t.Fatalf("stale lease1 release must not unlock lease2: acquired=%v err=%v", acquired3, err)
		}

		// Releasing lease2 unlocks it.
		if err := lease2.Release(ctx); err != nil {
			t.Fatalf("lease2 Release: %v", err)
		}
		lease3, acquired3, err := store.TryLock(ctx, "wakeup_scheduler", 30*time.Second)
		if err != nil || !acquired3 {
			t.Fatalf("TryLock after release failed: acquired=%v err=%v", acquired3, err)
		}
		_ = lease3.Release(ctx)

		// SweepExpired should remove at least expired p1.
		swept, err := store.SweepExpired(ctx)
		if err != nil {
			t.Fatalf("SweepExpired: %v", err)
		}
		if swept < 1 {
			t.Fatalf("expected SweepExpired to remove >= 1 expired row, got %d", swept)
		}
	})
}
