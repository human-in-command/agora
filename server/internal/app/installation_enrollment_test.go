package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

type installFakeTx struct{}

func (installFakeTx) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(ctx)
}

func (installFakeTx) WithinTxOptions(ctx context.Context, _ ports.TxOptions, fn func(ctx context.Context) error) error {
	return fn(ctx)
}

type installFakeClock struct{ now time.Time }

func (c installFakeClock) Now() time.Time { return c.now }

type installMachineStub struct {
	ports.MachineRepository

	codeRec          ports.InstallationCodeRecord
	codeErr          error
	boundMachine     ports.InstallationBoundMachine
	boundErr         error
	isOwnerOp        bool
	retiredMerged    string
	retiredFound     bool
	ownerActiveCount int

	interfaceCollision bool
	unboundMachine     ports.InstallationUnboundMachine
	unboundErr         error
	createdMachineID   int64
	hasActiveToken     bool
	lockReturn         domain.MachineReturn
	broughtBack        bool
	revokedCount       int64
	insertedTokenID    int64
	markedUsed         bool
	selfRevokeInfo     ports.ConnectorSelfRevokeMachine
	selfRevokeErr      error
	endedSessions      int64
	lastRevokeReason   string
}

func (s *installMachineStub) GetInstallationCodeByHash(context.Context, string) (ports.InstallationCodeRecord, error) {
	return s.codeRec, s.codeErr
}

func (s *installMachineStub) LockInstallationCodeByHash(context.Context, string) (ports.InstallationCodeRecord, error) {
	return s.codeRec, s.codeErr
}

func (s *installMachineStub) GetBoundMachineReturnInfo(context.Context, int64) (ports.InstallationBoundMachine, error) {
	return s.boundMachine, s.boundErr
}

func (s *installMachineStub) IsOwnerOperatorMachineName(context.Context, int64, string) (bool, error) {
	return s.isOwnerOp, nil
}

func (s *installMachineStub) FindRetiredMachineMergedTarget(context.Context, int64, string) (string, bool, error) {
	return s.retiredMerged, s.retiredFound, nil
}

func (s *installMachineStub) CountActiveTokensForOwnerMachineName(context.Context, int64, string) (int, error) {
	return s.ownerActiveCount, nil
}

func (s *installMachineStub) GetBoundMachineForEnroll(context.Context, int64) (ports.InstallationBoundMachine, error) {
	return s.boundMachine, s.boundErr
}

func (s *installMachineStub) HasInterfaceMachineNameCollision(context.Context, string) (bool, error) {
	return s.interfaceCollision, nil
}

func (s *installMachineStub) FindUnboundMachineForEnroll(context.Context, *int64, string) (ports.InstallationUnboundMachine, error) {
	return s.unboundMachine, s.unboundErr
}

func (s *installMachineStub) CreateEnrolledMachine(context.Context, *int64, string, time.Time) (int64, error) {
	return s.createdMachineID, nil
}

func (s *installMachineStub) HasActiveMachineToken(context.Context, int64) (bool, error) {
	return s.hasActiveToken, nil
}

func (s *installMachineStub) LockMachineReturn(context.Context, int64) (domain.MachineReturn, error) {
	return s.lockReturn, nil
}

func (s *installMachineStub) BringMachineBack(context.Context, int64, time.Time) error {
	s.broughtBack = true
	return nil
}

func (s *installMachineStub) RevokeActiveMachineTokensCount(_ context.Context, _ int64, _, reason string, _ time.Time) (int64, error) {
	s.lastRevokeReason = reason
	return s.revokedCount, nil
}

func (s *installMachineStub) InsertEnrollmentMachineToken(context.Context, int64, string, time.Time) (int64, error) {
	return s.insertedTokenID, nil
}

func (s *installMachineStub) MarkInstallationCodeUsed(context.Context, int64, time.Time, string, string, int64) error {
	s.markedUsed = true
	return nil
}

func (s *installMachineStub) GetMachineKindAndInterface(context.Context, int64) (ports.ConnectorSelfRevokeMachine, error) {
	return s.selfRevokeInfo, s.selfRevokeErr
}

func (s *installMachineStub) EndMachineSessions(context.Context, int64, apiv3.SessionEndReason, time.Time) (int64, error) {
	return s.endedSessions, nil
}

func assertInstallRefusal(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T (%v)", err, err)
	}
	if ref.HTTPStatus() != wantStatus {
		t.Fatalf("status = %d, want %d (code=%s)", ref.HTTPStatus(), wantStatus, ref.Code)
	}
	if ref.Code != wantCode {
		t.Fatalf("code = %q, want %q", ref.Code, wantCode)
	}
}

func TestVerifyInstallationCode(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ownerID := int64(42)
	machID := int64(7)
	usedAt := now.Add(-time.Minute)
	retiredBeforeCode := now.Add(-2 * time.Hour)
	retiredAfterCode := now.Add(-10 * time.Minute)

	svc := func(st *installMachineStub) *EnrollmentService {
		return NewEnrollmentService(installFakeTx{}, nil, st, installFakeClock{now: now})
	}

	t.Run("unknown_used_expired", func(t *testing.T) {
		_, err := svc(&installMachineStub{codeErr: domain.ErrNotFound}).VerifyInstallationCode(context.Background(), "h", "")
		assertInstallRefusal(t, err, 400, "code_unknown")

		_, err = svc(&installMachineStub{codeRec: ports.InstallationCodeRecord{ExpiresAt: now.Add(time.Hour), UsedAt: &usedAt}}).VerifyInstallationCode(context.Background(), "h", "")
		assertInstallRefusal(t, err, 409, "code_used")

		_, err = svc(&installMachineStub{codeRec: ports.InstallationCodeRecord{ExpiresAt: now}}).VerifyInstallationCode(context.Background(), "h", "")
		assertInstallRefusal(t, err, 410, "code_expired")
	})

	t.Run("linked_machine", func(t *testing.T) {
		res, err := svc(&installMachineStub{
			codeRec:      ports.InstallationCodeRecord{MachineID: &machID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
			boundMachine: ports.InstallationBoundMachine{Return: domain.MachineReturn{Name: "workstation"}},
		}).VerifyInstallationCode(context.Background(), "h", "")
		if err != nil || res.State != "linked" || res.Linked != "workstation" {
			t.Fatalf("got (%+v, %v), want linked workstation", res, err)
		}

		_, err = svc(&installMachineStub{
			codeRec:      ports.InstallationCodeRecord{MachineID: &machID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
			boundMachine: ports.InstallationBoundMachine{IsOperator: true, Return: domain.MachineReturn{Name: "op"}},
		}).VerifyInstallationCode(context.Background(), "h", "")
		assertInstallRefusal(t, err, 409, apiv3.CodeInvalidMachine)

		_, err = svc(&installMachineStub{
			codeRec:      ports.InstallationCodeRecord{MachineID: &machID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
			boundMachine: ports.InstallationBoundMachine{Return: domain.MachineReturn{Name: "old", RetiredAt: &retiredAfterCode}},
		}).VerifyInstallationCode(context.Background(), "h", "")
		assertInstallRefusal(t, err, 409, apiv3.CodeMachineRetired)

		res, err = svc(&installMachineStub{
			codeRec:      ports.InstallationCodeRecord{MachineID: &machID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
			boundMachine: ports.InstallationBoundMachine{Return: domain.MachineReturn{Name: "revivable", RetiredAt: &retiredBeforeCode}},
		}).VerifyInstallationCode(context.Background(), "h", "")
		if err != nil || res.State != "linked" {
			t.Fatalf("expected revivable machine to be linked, got (%+v, %v)", res, err)
		}
	})

	t.Run("unbound_machine_states", func(t *testing.T) {
		baseRec := ports.InstallationCodeRecord{OwnerUserID: &ownerID, ExpiresAt: now.Add(time.Hour)}

		res, err := svc(&installMachineStub{codeRec: baseRec}).VerifyInstallationCode(context.Background(), "h", "   ")
		if err != nil || res.State != "free" {
			t.Fatalf("empty machine got (%+v, %v)", res, err)
		}

		_, err = svc(&installMachineStub{codeRec: baseRec}).VerifyInstallationCode(context.Background(), "h", "agora")
		assertInstallRefusal(t, err, 422, apiv3.CodeInvalidMachine)

		_, err = svc(&installMachineStub{codeRec: baseRec, isOwnerOp: true}).VerifyInstallationCode(context.Background(), "h", "box1")
		assertInstallRefusal(t, err, 409, apiv3.CodeInvalidMachine)

		res, err = svc(&installMachineStub{codeRec: baseRec, retiredFound: true, retiredMerged: "box2"}).VerifyInstallationCode(context.Background(), "h", "box1")
		if err != nil || res.State != "retired" || res.MergedInto != "box2" {
			t.Fatalf("retired got (%+v, %v)", res, err)
		}

		res, err = svc(&installMachineStub{codeRec: baseRec, ownerActiveCount: 1}).VerifyInstallationCode(context.Background(), "h", "box1")
		if err != nil || res.State != "exists" {
			t.Fatalf("exists got (%+v, %v)", res, err)
		}

		res, err = svc(&installMachineStub{codeRec: baseRec}).VerifyInstallationCode(context.Background(), "h", "box1")
		if err != nil || res.State != "free" {
			t.Fatalf("free got (%+v, %v)", res, err)
		}
	})
}

func TestEnrollInstallation(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ownerID := int64(42)
	machID := int64(7)
	retiredBeforeCode := now.Add(-2 * time.Hour)

	svc := func(st *installMachineStub) *EnrollmentService {
		return NewEnrollmentService(installFakeTx{}, nil, st, installFakeClock{now: now})
	}

	t.Run("bound_happy_revives_retired_and_replaces", func(t *testing.T) {
		st := &installMachineStub{
			codeRec:         ports.InstallationCodeRecord{ID: 1, MachineID: &machID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
			boundMachine:    ports.InstallationBoundMachine{ID: machID, Name: "workstation"},
			lockReturn:      domain.MachineReturn{Name: "workstation", RetiredAt: &retiredBeforeCode},
			revokedCount:    2,
			insertedTokenID: 99,
		}
		res, err := svc(st).EnrollInstallation(context.Background(), "h", "", "203.0.113.10")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !res.Replaced || res.Machine != "workstation" || res.Kind != "machine" || !strings.HasPrefix(res.Token, "agora2-") {
			t.Fatalf("unexpected result: %+v", res)
		}
		if !st.broughtBack || !st.markedUsed {
			t.Fatalf("expected broughtBack and markedUsed, got %+v", st)
		}
	})

	t.Run("bound_rejects_interface_and_operator", func(t *testing.T) {
		_, err := svc(&installMachineStub{
			codeRec:      ports.InstallationCodeRecord{ID: 1, MachineID: &machID, ExpiresAt: now.Add(time.Hour)},
			boundMachine: ports.InstallationBoundMachine{ID: machID, Name: "ui", IsInterface: true},
		}).EnrollInstallation(context.Background(), "h", "", "203.0.113.10")
		assertInstallRefusal(t, err, 409, apiv3.CodeInvalidMachine)

		_, err = svc(&installMachineStub{
			codeRec:      ports.InstallationCodeRecord{ID: 1, MachineID: &machID, ExpiresAt: now.Add(time.Hour)},
			boundMachine: ports.InstallationBoundMachine{ID: machID, Name: "op", IsOperator: true},
		}).EnrollInstallation(context.Background(), "h", "", "203.0.113.10")
		assertInstallRefusal(t, err, 409, apiv3.CodeInvalidMachine)
	})

	t.Run("unbound_create_and_conflicts", func(t *testing.T) {
		baseRec := ports.InstallationCodeRecord{ID: 2, OwnerUserID: &ownerID, ExpiresAt: now.Add(time.Hour)}

		st := &installMachineStub{codeRec: baseRec, unboundErr: domain.ErrNotFound, createdMachineID: 55, insertedTokenID: 88}
		res, err := svc(st).EnrollInstallation(context.Background(), "h", "laptop", "203.0.113.10")
		if err != nil || res.Machine != "laptop" || res.Replaced || !st.markedUsed {
			t.Fatalf("create failed: (%+v, %v)", res, err)
		}

		_, err = svc(&installMachineStub{codeRec: baseRec, interfaceCollision: true}).EnrollInstallation(context.Background(), "h", "laptop", "203.0.113.10")
		assertInstallRefusal(t, err, 409, apiv3.CodeInvalidMachine)

		_, err = svc(&installMachineStub{
			codeRec:        baseRec,
			unboundMachine: ports.InstallationUnboundMachine{ID: 55, RetiredAt: &retiredBeforeCode},
		}).EnrollInstallation(context.Background(), "h", "laptop", "203.0.113.10")
		assertInstallRefusal(t, err, 409, apiv3.CodeMachineRetired)

		_, err = svc(&installMachineStub{
			codeRec:        baseRec,
			unboundMachine: ports.InstallationUnboundMachine{ID: 55},
			hasActiveToken: true,
		}).EnrollInstallation(context.Background(), "h", "laptop", "203.0.113.10")
		assertInstallRefusal(t, err, 409, apiv3.CodeMachineExists)
	})
}

func TestRevokeConnectorSelf(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	actor := domain.Actor{Kind: domain.ActorMachine, MachineID: 7, MachineName: "workstation"}
	svc := func(st *installMachineStub) *EnrollmentService {
		return NewEnrollmentService(installFakeTx{}, nil, st, installFakeClock{now: now})
	}

	_, err := svc(&installMachineStub{selfRevokeErr: domain.ErrNotFound}).RevokeConnectorSelf(context.Background(), actor, "")
	assertInstallRefusal(t, err, 404, apiv3.CodeNotFound)

	_, err = svc(&installMachineStub{
		selfRevokeInfo: ports.ConnectorSelfRevokeMachine{Kind: "machine", IsInterface: true},
	}).RevokeConnectorSelf(context.Background(), actor, "")
	assertInstallRefusal(t, err, 403, apiv3.CodeAccessDenied)

	_, err = svc(&installMachineStub{
		selfRevokeInfo: ports.ConnectorSelfRevokeMachine{Kind: "application"},
	}).RevokeConnectorSelf(context.Background(), actor, "")
	assertInstallRefusal(t, err, 403, apiv3.CodeAccessDenied)

	st := &installMachineStub{
		selfRevokeInfo: ports.ConnectorSelfRevokeMachine{Kind: "machine"},
		revokedCount:   1,
		endedSessions:  3,
	}
	res, err := svc(st).RevokeConnectorSelf(context.Background(), actor, "   ")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !res.Revoked || res.Reason != "revoked by connector" || res.SessionsEnded != 3 || !res.RevokedAt.Equal(now) {
		t.Fatalf("unexpected result: %+v", res)
	}

	longReason := strings.Repeat("a", 350)
	res, err = svc(st).RevokeConnectorSelf(context.Background(), actor, longReason)
	if err != nil || len([]rune(res.Reason)) != 300 {
		t.Fatalf("expected truncated 300-rune reason, got len=%d err=%v", len([]rune(res.Reason)), err)
	}
}
