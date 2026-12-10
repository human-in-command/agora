package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type turnFailureSessions struct {
	ports.SessionRepository
	sess *domain.SessionDetail
}

func (r *turnFailureSessions) FindActiveSessionByKey(_ context.Context, machineID int64, key string) (domain.SessionDetail, error) {
	if r.sess == nil || r.sess.MachineID != machineID || r.sess.SessionKey != key {
		return domain.SessionDetail{}, domain.ErrNotFound
	}
	return *r.sess, nil
}

type turnFailureRepo struct {
	*spawnCatalogTestOrchRepo
	spawn      domain.Action
	wakeThread int64
	written    bool
}

func (r *turnFailureRepo) SessionHasWritten(context.Context, int64) (bool, error) {
	return r.written, nil
}

func (r *turnFailureRepo) FindSpawnActionForSession(context.Context, int64, int64, string) (domain.Action, error) {
	if r.spawn.ID == 0 {
		return domain.Action{}, domain.ErrNotFound
	}
	return r.spawn, nil
}

func (r *turnFailureRepo) FindUnattachedSpawnActionBySessionKey(ctx context.Context, _ int64, _ string) (domain.Action, error) {
	return r.FindSpawnActionForSession(ctx, 0, 0, "")
}

func (r *turnFailureRepo) FailSpawnAction(context.Context, int64, []byte, time.Time) (bool, error) {
	if r.spawn.State == domain.ActionStateFailed {
		return false, nil
	}
	r.spawn.State = domain.ActionStateFailed
	return true, nil
}

func (r *turnFailureRepo) ThreadForWakeFailure(context.Context, int64) (int64, error) {
	tid := r.wakeThread
	r.wakeThread = 0
	return tid, nil
}

func TestReportTurnFailure(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	newEnv := func(declared bool) (*OrchestrationService, *turnFailureRepo) {
		svc, base, _ := newSpawnCatalogTestEnv(nil, map[int64]domain.Thread{101: {ID: 101}, 202: {ID: 202}}, nil)
		origin := int64(101)
		repo := &turnFailureRepo{spawnCatalogTestOrchRepo: base, wakeThread: 202, spawn: domain.Action{
			ID: 7, Type: domain.ActionTypeSessionSpawn, State: domain.ActionStateDone, OriginThreadID: &origin,
			Parameters: []byte(`{"machine":"workstation","tool":"cursor-agent","role":"Builder","thread_id":101}`),
		}}
		sessions := &turnFailureSessions{}
		if declared {
			sessions.sess = &domain.SessionDetail{
				Session:   domain.Session{ID: 5, Code: "abcde", SessionKey: "key", Adapter: "cursor-agent"},
				AgentName: "builder", MachineID: 10, MachineName: "workstation",
			}
		}
		svc.repo, svc.sessions = repo, sessions
		return svc, repo
	}

	for name, declared := range map[string]bool{"declared session": true, "session that never declared itself": false} {
		t.Run("a failed first turn fails the spawn, "+name, func(t *testing.T) {
			svc, repo := newEnv(declared)
			in := TurnFailureInput{SessionKey: "key", Cause: "Authentication required.\n", SignIn: true, FirstTurn: true}
			res, err := svc.ReportTurnFailure(ctx, conn, in)
			if err != nil || !res.Said {
				t.Fatalf("res=%+v err=%v", res, err)
			}
			if repo.spawn.State != domain.ActionStateFailed {
				t.Fatalf("the spawn must count as failed, got %q", repo.spawn.State)
			}
			if len(repo.sysMsgs) != 1 || repo.sysMsgs[0].threadID != 101 || repo.sysMsgs[0].event != "launch_failed" {
				t.Fatalf("unexpected lines: %+v", repo.sysMsgs)
			}
			m := repo.sysMsgs[0]
			if !strings.HasSuffix(m.content, ": Authentication required. Sign in to cursor-agent on workstation again.") ||
				strings.Contains(m.content, "\n") {
				t.Fatalf("unexpected line: %q", m.content)
			}
			if m.eventData["reason"] != "Authentication required" || m.eventData["sign_in"] != true {
				t.Fatalf("unexpected event data: %v", m.eventData)
			}
			if res, err := svc.ReportTurnFailure(ctx, conn, in); err != nil || res.Said || len(repo.sysMsgs) != 1 {
				t.Fatalf("the same failure must be said once: res=%+v err=%v lines=%d", res, err, len(repo.sysMsgs))
			}
		})
	}

	t.Run("a wake-up that fails is said once and fails no spawn", func(t *testing.T) {
		svc, repo := newEnv(true)
		in := TurnFailureInput{SessionKey: "key", Cause: "exit status 1"}
		for range 2 {
			if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
				t.Fatal(err)
			}
		}
		if len(repo.sysMsgs) != 1 || repo.sysMsgs[0].threadID != 202 || repo.sysMsgs[0].eventData["par"] != "wake_failed" ||
			repo.sysMsgs[0].content != "builder@workstation#abcde can no longer be woken, its messages wait: exit status 1." {
			t.Fatalf("unexpected lines: %+v", repo.sysMsgs)
		}
		if repo.spawn.State != domain.ActionStateDone {
			t.Fatalf("the spawn must be left alone, got %q", repo.spawn.State)
		}
	})

	t.Run("a first turn that fails after its session wrote fails no spawn", func(t *testing.T) {
		svc, repo := newEnv(true)
		repo.written = true
		in := TurnFailureInput{SessionKey: "key", Cause: "connection lost", FirstTurn: true}
		res, err := svc.ReportTurnFailure(ctx, conn, in)
		if err != nil || res.Said || !res.Wait || len(repo.sysMsgs) != 0 {
			t.Fatalf("a first failure must wait for the next ones: res=%+v err=%v lines=%+v", res, err, repo.sysMsgs)
		}
		in.GaveUp = true
		res, err = svc.ReportTurnFailure(ctx, conn, in)
		if err != nil || !res.Said || len(repo.sysMsgs) != 1 || repo.sysMsgs[0].eventData["par"] != "wake_failed" {
			t.Fatalf("no attempt left, it must be said: res=%+v err=%v lines=%+v", res, err, repo.sysMsgs)
		}
		if repo.spawn.State != domain.ActionStateDone {
			t.Fatalf("the spawn must be left alone, got %q", repo.spawn.State)
		}
	})

	t.Run("another machine, or someone else than a connector, says nothing", func(t *testing.T) {
		svc, repo := newEnv(true)
		in := TurnFailureInput{SessionKey: "key", Cause: "exit status 1"}
		for _, a := range []domain.Actor{
			{Kind: domain.ActorMachine, UserID: 2, MachineID: 11},
			{Kind: domain.ActorSession, UserID: 1, SessionID: 5},
		} {
			if res, err := svc.ReportTurnFailure(ctx, a, in); err == nil || res.Said {
				t.Fatalf("actor %+v must be refused", a)
			}
		}
		if len(repo.sysMsgs) != 0 {
			t.Fatalf("unexpected lines: %+v", repo.sysMsgs)
		}
	})
}
