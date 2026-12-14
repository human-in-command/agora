package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.InstallationEnrollmentRepository = (*fakeMachineRepo)(nil)

func (f *fakeMachineRepo) GetInstallationCodeByHash(context.Context, string) (ports.InstallationCodeRecord, error) {
	return ports.InstallationCodeRecord{}, domain.ErrNotFound
}

func (f *fakeMachineRepo) LockInstallationCodeByHash(context.Context, string) (ports.InstallationCodeRecord, error) {
	return ports.InstallationCodeRecord{}, domain.ErrNotFound
}

func (f *fakeMachineRepo) GetBoundMachineReturnInfo(context.Context, int64) (ports.InstallationBoundMachine, error) {
	return ports.InstallationBoundMachine{}, domain.ErrNotFound
}

func (f *fakeMachineRepo) IsOwnerOperatorMachineName(context.Context, int64, string) (bool, error) {
	return false, nil
}

func (f *fakeMachineRepo) FindRetiredMachineMergedTarget(context.Context, int64, string) (string, bool, error) {
	return "", false, nil
}

func (f *fakeMachineRepo) CountActiveTokensForOwnerMachineName(context.Context, int64, string) (int, error) {
	return 0, nil
}

func (f *fakeMachineRepo) GetBoundMachineForEnroll(context.Context, int64) (ports.InstallationBoundMachine, error) {
	return ports.InstallationBoundMachine{}, domain.ErrNotFound
}

func (f *fakeMachineRepo) HasInterfaceMachineNameCollision(context.Context, string) (bool, error) {
	return false, nil
}

func (f *fakeMachineRepo) FindUnboundMachineForEnroll(context.Context, *int64, string) (ports.InstallationUnboundMachine, error) {
	return ports.InstallationUnboundMachine{}, domain.ErrNotFound
}

func (f *fakeMachineRepo) CreateEnrolledMachine(context.Context, *int64, string, time.Time) (int64, error) {
	return 0, nil
}

func (f *fakeMachineRepo) RevokeActiveMachineTokensCount(context.Context, int64, string, string, time.Time) (int64, error) {
	return 0, nil
}

func (f *fakeMachineRepo) InsertEnrollmentMachineToken(context.Context, int64, string, time.Time) (int64, error) {
	return 0, nil
}

func (f *fakeMachineRepo) MarkInstallationCodeUsed(context.Context, int64, time.Time, string, string, int64) error {
	return nil
}

func (f *fakeMachineRepo) GetMachineKindAndInterface(context.Context, int64) (ports.ConnectorSelfRevokeMachine, error) {
	return ports.ConnectorSelfRevokeMachine{}, domain.ErrNotFound
}
