package httpapi

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.UIThreadAdminRepository = (*fakeUIRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIRepo)(nil)
)

func (f *fakeUIRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (f *fakeUIRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (f *fakeUIRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (f *fakeUIRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (f *fakeUIRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}
