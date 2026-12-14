package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.PasskeyRepository = (*fakeAuthRepo)(nil)

func (f *fakeAuthRepo) GetPasskeyFactorByCredentialID(context.Context, string) (ports.PasskeyLoginFactor, error) {
	return ports.PasskeyLoginFactor{}, domain.ErrNotFound
}

func (f *fakeAuthRepo) UpdatePasskeyFactorUsage(context.Context, int64, []byte, time.Time) error {
	return nil
}

func (f *fakeAuthRepo) GetUserPasskeyIdentity(context.Context, int64) (string, string, error) {
	return "", "", domain.ErrNotFound
}

func (f *fakeAuthRepo) ListUserPasskeyCredentialIDs(context.Context, int64) ([]string, error) {
	return nil, nil
}

func (f *fakeAuthRepo) InsertPasskeyFactor(context.Context, int64, []byte, string, string, time.Time) (int64, error) {
	return 1, nil
}

func (f *fakeAuthRepo) RenamePasskeyFactor(context.Context, int64, int64, string) (bool, error) {
	return false, nil
}

func (f *fakeAuthRepo) CountUserAuthFactors(context.Context, int64) (int64, error) {
	return 0, nil
}

func (f *fakeAuthRepo) DeletePasskeyFactor(context.Context, int64, int64) (*string, error) {
	return nil, domain.ErrNotFound
}

func (f *fakeAuthRepo) InsertAuthFactorAlert(context.Context, ports.AuthFactorAlertParams) error {
	return nil
}

func (f *fakeAuthRepo) MarkAuthFactorAlertSeen(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}
