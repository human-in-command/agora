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
	blockage   []turnBlockage
	cleared    []int64
	projIndex  *domain.ProjectIndex
}

// LoadMarkedProjects serves the fixture's project index, when it has one.
func (r *turnFailureRepo) LoadMarkedProjects(_ context.Context, _ int64) (*domain.ProjectIndex, error) {
	return r.projIndex, nil
}

type turnBlockage struct {
	sessionID int64
	cause     string
}

// SetTurnFailureBlockage records the 'turn'-authored state on the session.
func (r *turnFailureRepo) SetTurnFailureBlockage(_ context.Context, sessionID int64, cause, _ string, _ time.Time) error {
	r.blockage = append(r.blockage, turnBlockage{sessionID, cause})
	return nil
}

// ClearTurnBlockage records a success report's clearing.
func (r *turnFailureRepo) ClearTurnBlockage(_ context.Context, sessionID int64) error {
	r.cleared = append(r.cleared, sessionID)
	return nil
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
			Parameters: []byte(`{"machine":"workstation","tool":"cursor-agent","role":"Builder","thread_id":101,"origin_thread_id":101}`),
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
		if err != nil || !res.Said || len(repo.sysMsgs) != 2 || repo.sysMsgs[0].eventData["par"] != "wake_failed" {
			t.Fatalf("no attempt left, it must be said: res=%+v err=%v lines=%+v", res, err, repo.sysMsgs)
		}
		// the wake thread, then the launch's origin thread
		if repo.sysMsgs[0].threadID != 202 || repo.sysMsgs[1].threadID != 101 {
			t.Fatalf("the wake thread and the launch origin thread: %+v", repo.sysMsgs)
		}
		if repo.spawn.State != domain.ActionStateDone {
			t.Fatalf("the spawn must be left alone, got %q", repo.spawn.State)
		}
	})

	t.Run("a gave-up wake-up also tells the launch's origin thread, once", func(t *testing.T) {
		svc, repo := newEnv(true)
		in := TurnFailureInput{SessionKey: "key", Cause: "exit status 1", GaveUp: true}
		if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
			t.Fatal(err)
		}
		if len(repo.sysMsgs) != 2 || repo.sysMsgs[0].threadID != 202 || repo.sysMsgs[1].threadID != 101 {
			t.Fatalf("the wake thread, then the launch's origin thread: %+v", repo.sysMsgs)
		}
		// when both are the same thread, the line is said once
		svc2, repo2 := newEnv(true)
		repo2.wakeThread = 101
		if _, err := svc2.ReportTurnFailure(ctx, conn, in); err != nil {
			t.Fatal(err)
		}
		if len(repo2.sysMsgs) != 1 || repo2.sysMsgs[0].threadID != 101 {
			t.Fatalf("the same thread on both sides must be said once: %+v", repo2.sysMsgs)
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

func TestReportTurnFailureSetsSessionState(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	newEnv := func(declared bool) (*OrchestrationService, *turnFailureRepo) {
		svc, base, _ := newSpawnCatalogTestEnv(nil, map[int64]domain.Thread{101: {ID: 101}, 202: {ID: 202}}, nil)
		origin := int64(101)
		repo := &turnFailureRepo{spawnCatalogTestOrchRepo: base, wakeThread: 202, spawn: domain.Action{
			ID: 7, Type: domain.ActionTypeSessionSpawn, State: domain.ActionStateDone, OriginThreadID: &origin,
			Parameters: []byte(`{"machine":"workstation","tool":"cursor-agent","role":"Builder","thread_id":101,"origin_thread_id":101}`),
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

	t.Run("a wake failure sets the state on the known session", func(t *testing.T) {
		svc, repo := newEnv(true)
		in := TurnFailureInput{SessionKey: "key", Cause: "exit status 1", Kind: "network"}
		if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
			t.Fatal(err)
		}
		if len(repo.blockage) != 1 || repo.blockage[0].sessionID != 5 || repo.blockage[0].cause != "exit status 1" {
			t.Fatalf("the failure must be on the session (author turn): %+v", repo.blockage)
		}
	})

	t.Run("a failed first turn sets the state too when the session is known", func(t *testing.T) {
		svc, repo := newEnv(true)
		in := TurnFailureInput{SessionKey: "key", Cause: "exit status 1", FirstTurn: true, Kind: "network"}
		if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
			t.Fatal(err)
		}
		if len(repo.blockage) != 1 || repo.blockage[0].sessionID != 5 {
			t.Fatalf("a failed first turn on a known session sets the state: %+v", repo.blockage)
		}
	})

	t.Run("a session that never declared itself gets no state", func(t *testing.T) {
		svc, repo := newEnv(false)
		in := TurnFailureInput{SessionKey: "key", Cause: "exit status 1", FirstTurn: true, Kind: "network"}
		if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
			t.Fatal(err)
		}
		if len(repo.blockage) != 0 {
			t.Fatalf("no session row, no state: %+v", repo.blockage)
		}
	})

	t.Run("the state is set even with no thread to write in", func(t *testing.T) {
		svc, repo := newEnv(true)
		repo.wakeThread = 0 // ThreadForWakeFailure finds nothing
		in := TurnFailureInput{SessionKey: "key", Cause: "exit status 1", Kind: "network"}
		res, err := svc.ReportTurnFailure(ctx, conn, in)
		if err != nil {
			t.Fatal(err)
		}
		if res.Said {
			t.Fatal("no thread: nothing said")
		}
		if len(repo.blockage) != 1 || repo.blockage[0].sessionID != 5 {
			t.Fatalf("the state does not depend on a thread: %+v", repo.blockage)
		}
	})

	t.Run("an older connector (no kind) keeps today's behaviour: no state", func(t *testing.T) {
		svc, repo := newEnv(true)
		in := TurnFailureInput{SessionKey: "key", Cause: "exit status 1"} // no Kind
		if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
			t.Fatal(err)
		}
		if len(repo.blockage) != 0 {
			t.Fatalf("a report without a kind must not set the state: %+v", repo.blockage)
		}
	})

	t.Run("an unknown kind is refused, an empty kind is other", func(t *testing.T) {
		svc, _ := newEnv(true)
		if _, err := svc.ReportTurnFailure(ctx, conn, TurnFailureInput{SessionKey: "key", Cause: "x", Kind: "banana"}); err == nil {
			t.Fatal("an unknown kind must be refused")
		}
		if _, err := svc.ReportTurnFailure(ctx, conn, TurnFailureInput{SessionKey: "key", Cause: "x"}); err != nil {
			t.Fatalf("empty kind (older connector) must be accepted as other: %v", err)
		}
	})

	t.Run("model_gone: the line says relaunch with another model, no credit backoff", func(t *testing.T) {
		svc, repo := newEnv(true)
		// the real sentence, model id in the middle; the backoff trigger would
		// match on it — the kind skips the backoff instead.
		in := TurnFailureInput{SessionKey: "key", Cause: "Not Found: The requested model demo-7b does not exist (HTTP 404)", Kind: "model_gone"}
		if _, err := svc.ReportTurnFailure(ctx, conn, in); err != nil {
			t.Fatal(err)
		}
		if len(repo.sysMsgs) != 1 || !strings.Contains(repo.sysMsgs[0].content, domain.ModelGoneHint) {
			t.Fatalf("the line must carry the relaunch hint: %+v", repo.sysMsgs)
		}
		// the state carries what to do BEFORE the cause, within 200 chars
		if len(repo.blockage) != 1 || !strings.HasPrefix(repo.blockage[0].cause, "The model no longer exists on its provider: relaunch the session with another model.") ||
			!strings.Contains(repo.blockage[0].cause, "Not Found: The requested model demo-7b does not exist (HTTP 404)") {
			t.Fatalf("state cause must be hint then cause: %+v", repo.blockage)
		}
	})
}

func TestReportTurnSuccessClearsOnlyTurnState(t *testing.T) {
	ctx := context.Background()
	conn := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
	svc, base, _ := newSpawnCatalogTestEnv(nil, nil, nil)
	repo := &turnFailureRepo{spawnCatalogTestOrchRepo: base}
	sessions := &turnFailureSessions{sess: &domain.SessionDetail{
		Session:   domain.Session{ID: 5, Code: "abcde", SessionKey: "key", Adapter: "cursor-agent"},
		AgentName: "builder", MachineID: 10, MachineName: "workstation",
	}}
	svc.repo, svc.sessions = repo, sessions
	if err := svc.ReportTurnSuccess(ctx, conn, "key"); err != nil {
		t.Fatal(err)
	}
	if len(repo.cleared) != 1 || repo.cleared[0] != 5 {
		t.Fatalf("the success must clear the turn state of the session: %+v", repo.cleared)
	}
	// an unknown session: no-op, no error
	if err := svc.ReportTurnSuccess(ctx, conn, "other-key"); err != nil {
		t.Fatalf("unknown session is a no-op: %v", err)
	}
	if len(repo.cleared) != 1 {
		t.Fatalf("nothing more to clear: %+v", repo.cleared)
	}
	// a non-machine actor is refused
	if err := svc.ReportTurnSuccess(ctx, domain.Actor{Kind: domain.ActorSession, UserID: 1, SessionID: 5}, "key"); err == nil {
		t.Fatal("a session actor must be refused")
	}
}
