package postgres_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
)

// TestResolveThreadAgentIDsByRefsIsThreadScoped checks that legacy handles and
// bare names resolve only to agents in the thread's own scope (participant,
// message author or causer), never to a homonym of another thread or owner.
func TestResolveThreadAgentIDsByRefsIsThreadScoped(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	seedUser := func(login string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (login, display_name, email, created_at)
			VALUES ($1, $1, $1 || '@example.test', $2) RETURNING id
		`, login, now).Scan(&id); err != nil {
			t.Fatalf("seed user %s: %v", login, err)
		}
		return id
	}
	machines := map[string]int64{}
	seedAgent := func(owner int64, machine, name string) int64 {
		var aID int64
		mID, ok := machines[machine]
		if !ok {
			if err := pool.QueryRow(ctx, `
				INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
				VALUES ($1, $2, 'machine', FALSE, FALSE, $3) RETURNING id
			`, owner, machine, now).Scan(&mID); err != nil {
				t.Fatalf("seed machine %s: %v", machine, err)
			}
			machines[machine] = mID
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
			VALUES ($1, 'gemini', $2, 'agora', $3, $3) RETURNING id
		`, mID, name, now).Scan(&aID); err != nil {
			t.Fatalf("seed agent %s@%s: %v", name, machine, err)
		}
		return aID
	}
	seedThread := func(owner, creator int64, subject string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, owner_user_id, created_by, state, scope, created_at, last_activity_at)
			VALUES ($1, $2, $3, 'open', 'personal', $4, $4) RETURNING id
		`, subject, owner, creator, now).Scan(&id); err != nil {
			t.Fatalf("seed thread %s: %v", subject, err)
		}
		return id
	}

	ownerA := seedUser("ownera")
	ownerB := seedUser("ownerb")

	inThread := seedAgent(ownerA, "boxa", "worker")       // authors a message in the thread
	causer := seedAgent(ownerA, "boxa", "causer")         // only causes a system message
	participant := seedAgent(ownerA, "boxa", "listener")  // only a participant
	otherOwner := seedAgent(ownerB, "boxb", "worker")     // homonym, other owner, not in thread
	otherThread := seedAgent(ownerA, "boxa2", "stranger") // only in another thread

	thread := seedThread(ownerA, inThread, "scoped")
	elsewhere := seedThread(ownerA, otherThread, "elsewhere")

	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'hello', $4)
	`, thread, ownerA, inThread, now); err != nil {
		t.Fatalf("seed authored message: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, caused_by_agent, content, event, created_at)
		VALUES ($1, $2, 'system', $3, 'event', 'goal', $4)
	`, thread, ownerA, causer, now); err != nil {
		t.Fatalf("seed caused message: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, role, reads_from)
		VALUES ($1, $2, 'member', 0)
	`, thread, participant); err != nil {
		t.Fatalf("seed participant: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'elsewhere', $4)
	`, elsewhere, ownerA, otherThread, now); err != nil {
		t.Fatalf("seed other-thread message: %v", err)
	}

	repo := postgres.NewMessagingRepo(pool)
	resolve := func(handles, bare []string) []int64 {
		ids := repo.ResolveThreadAgentIDsByRefs(ctx, thread, handles, bare)
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		return ids
	}
	equal := func(got, want []int64) bool {
		if len(got) != len(want) {
			return false
		}
		sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	// A bare name shared with another owner's agent resolves only the in-thread one.
	if got := resolve(nil, []string{"worker"}); !equal(got, []int64{inThread}) {
		t.Fatalf("bare homonym: got %v, want [%d] (other owner %d must not resolve)", got, inThread, otherOwner)
	}
	// Full handles of in-scope agents resolve through author, causer and participant paths.
	got := resolve([]string{"worker@boxa", "causer@boxa", "listener@boxa"}, nil)
	if !equal(got, []int64{inThread, causer, participant}) {
		t.Fatalf("handles: got %v, want [%d %d %d]", got, inThread, causer, participant)
	}
	// An agent that only appears in another thread never resolves here.
	if got := resolve([]string{"stranger@boxa2"}, []string{"stranger"}); len(got) != 0 {
		t.Fatalf("other-thread agent resolved: %v", got)
	}
	// The homonym's handle on the other owner's machine never resolves either.
	if got := resolve([]string{"worker@boxb"}, nil); len(got) != 0 {
		t.Fatalf("other-owner homonym resolved: %v", got)
	}
}
