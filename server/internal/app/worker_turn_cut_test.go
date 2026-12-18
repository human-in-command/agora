package app

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"agora/server/internal/domain"
)

// A turn cut by a usage limit is unfinished work: the session moves to the next
// subscription with nothing waiting for it, unless a stated reset lifts within ten
// minutes; then it waits, and is woken once.
func TestTurnCutSessionMovesOrWaits(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cutAt := now.Add(-2 * time.Minute)

	run := func(t *testing.T, mutate func(*failoverStubWorkerRepo)) (*failoverStubWorkerRepo, *WorkerService) {
		t.Helper()
		repo, eph := failoverScenario(now)
		sess := &repo.creditSess[1][0]
		sess.WaitingSince, sess.WaitingThreadIDs = nil, nil // nothing waits: only the cut speaks
		sess.TurnCutAt = &cutAt
		sess.WorkThreadIDs = []int64{42}
		// The source account shows no measured limit: the turn cut alone says it.
		repo.quotas[1] = repo.quotas[1][1:]
		mutate(repo)
		svc := NewWorkerService(failoverStubTx{}, repo, nil, eph, &failoverStubClock{now: now}, logger, DefaultWorkerConfig())
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		return repo, svc
	}
	stated := func(repo *failoverStubWorkerRepo, resets time.Time, reliability string) {
		full := 100.0
		repo.quotas[1] = append(repo.quotas[1], domain.QuotaWindow{ToolAccountID: 1, WindowName: "5h", Utilization: &full,
			ResetsAt: &resets, MeasuredAt: now, Source: domain.QuotaSourceOutOfCredit, Reliability: reliability})
	}

	t.Run("no reset known: moved at once, nothing waiting", func(t *testing.T) {
		repo, _ := run(t, func(*failoverStubWorkerRepo) {})
		if len(repo.actions) != 1 || len(repo.handoffs) != 1 {
			t.Fatalf("want one switch, got %d actions", len(repo.actions))
		}
	})
	t.Run("Odea's default reset is no statement: moved", func(t *testing.T) {
		repo, _ := run(t, func(r *failoverStubWorkerRepo) { stated(r, now.Add(5*time.Minute), domain.QuotaReliabilityObserved) })
		if len(repo.actions) != 1 {
			t.Fatalf("a default reset must not make it wait, got %d actions", len(repo.actions))
		}
	})
	t.Run("stated reset within ten minutes: waits", func(t *testing.T) {
		repo, _ := run(t, func(r *failoverStubWorkerRepo) {
			stated(r, now.Add(5*time.Minute), domain.QuotaReliabilityOfficial)
		})
		if len(repo.actions) != 0 || repo.creditSess[1][0].TurnWaitUntil == nil || repo.sysMsgs == 0 {
			t.Fatalf("want a wait line and no switch: actions=%d wait=%v lines=%d", len(repo.actions), repo.creditSess[1][0].TurnWaitUntil, repo.sysMsgs)
		}
	})
	t.Run("stated reset in forty minutes: moved", func(t *testing.T) {
		repo, _ := run(t, func(r *failoverStubWorkerRepo) {
			stated(r, now.Add(40*time.Minute), domain.QuotaReliabilityOfficial)
		})
		if len(repo.actions) != 1 {
			t.Fatalf("want a switch, got %d actions", len(repo.actions))
		}
	})
	t.Run("wait is over and the limit is gone: woken once", func(t *testing.T) {
		until := now.Add(-time.Minute)
		repo, svc := run(t, func(r *failoverStubWorkerRepo) { r.creditSess[1][0].TurnWaitUntil = &until })
		if len(repo.actions) != 0 || repo.cutCleared != 1 || repo.sysMsgs != 1 {
			t.Fatalf("want one wake line and the cut cleared: actions=%d cleared=%d lines=%d", len(repo.actions), repo.cutCleared, repo.sysMsgs)
		}
		if _, err := svc.RunCreditFailoverTick(ctx); err != nil {
			t.Fatal(err)
		}
		if repo.sysMsgs != 1 {
			t.Fatalf("the wake-up must be said once, got %d lines", repo.sysMsgs)
		}
	})
	t.Run("last turn ended normally: untouched", func(t *testing.T) {
		repo, _ := run(t, func(r *failoverStubWorkerRepo) { r.creditSess[1][0].TurnCutAt = nil })
		if len(repo.actions) != 0 || repo.sysMsgs != 0 {
			t.Fatalf("a session that is not cut must not move: actions=%d lines=%d", len(repo.actions), repo.sysMsgs)
		}
	})
	t.Run("never worked: left to the launch chain", func(t *testing.T) {
		repo, _ := run(t, func(r *failoverStubWorkerRepo) { r.creditSess[1][0].NeverWorked = true })
		if len(repo.actions) != 0 {
			t.Fatalf("got %d actions", len(repo.actions))
		}
	})
	t.Run("the lineage left the only target: no way back, told once", func(t *testing.T) {
		repo, _ := run(t, func(r *failoverStubWorkerRepo) {
			r.creditSess[1][0].CreditSwitchedLineage = true
			r.left = []domain.LeftAccount{{AccountID: 2, LeftAt: now.Add(-time.Hour)}, {AccountID: 3, LeftAt: now.Add(-2 * time.Hour)}}
		})
		if len(repo.actions) != 0 {
			t.Fatalf("an account left within a day is no target, got %d actions", len(repo.actions))
		}
	})
	t.Run("an account left two days ago serves again", func(t *testing.T) {
		repo, _ := run(t, func(r *failoverStubWorkerRepo) {
			r.creditSess[1][0].CreditSwitchedLineage = true
			r.left = []domain.LeftAccount{{AccountID: 2, LeftAt: now.Add(-48 * time.Hour)}}
		})
		if len(repo.actions) != 1 {
			t.Fatalf("got %d actions, want a switch", len(repo.actions))
		}
	})
}
