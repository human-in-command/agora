package app

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.UIThreadAdminRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIOperationsRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIThreadSettingsRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUILaunchRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIEraseRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIInvitationsRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIOrgAdminRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIOrgMembersRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIAvailabilitiesReadRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIAvailabilitiesWriteRepo)(nil)
	_ ports.UIThreadAdminRepository = (*stubUIQuestionsRepo)(nil)
)

func (s *stubToolAccountUIRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubToolAccountUIRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubToolAccountUIRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubToolAccountUIRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubToolAccountUIRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubToolAccountUIRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubMachineActionsUIRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubMachineActionsUIRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubMachineActionsUIRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubMachineActionsUIRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubMachineActionsUIRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubMachineActionsUIRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIOperationsRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIOperationsRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOperationsRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIOperationsRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIOperationsRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIOperationsRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIThreadSettingsRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIThreadSettingsRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIThreadSettingsRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIThreadSettingsRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIThreadSettingsRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIThreadSettingsRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUILaunchRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUILaunchRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUILaunchRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUILaunchRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUILaunchRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUILaunchRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIEraseRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIEraseRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIEraseRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIEraseRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIEraseRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIEraseRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIInvitationsRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIInvitationsRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIInvitationsRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIInvitationsRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIInvitationsRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIInvitationsRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIOrgAdminRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIOrgAdminRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOrgAdminRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIOrgAdminRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIOrgAdminRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIOrgAdminRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIOrgMembersRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIOrgMembersRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOrgMembersRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIOrgMembersRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIOrgMembersRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIOrgMembersRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIAvailabilitiesReadRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIAvailabilitiesReadRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIAvailabilitiesReadRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIAvailabilitiesReadRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIAvailabilitiesReadRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIAvailabilitiesReadRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIAvailabilitiesWriteRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIAvailabilitiesWriteRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIAvailabilitiesWriteRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIAvailabilitiesWriteRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIAvailabilitiesWriteRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIAvailabilitiesWriteRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}

func (s *stubUIQuestionsRepo) GetUIThreadForAdmin(context.Context, int64, int64) (ports.UIAdminThreadMeta, error) {
	return ports.UIAdminThreadMeta{}, nil
}
func (s *stubUIQuestionsRepo) IsUIThreadTeamOperable(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIQuestionsRepo) ListUIThreadPendingRequests(context.Context, int64) ([]ports.UIThreadPendingRecipientRow, error) {
	return nil, nil
}
func (s *stubUIQuestionsRepo) CloseUIThreadTx(context.Context, ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIQuestionsRepo) ReopenUIThreadTx(context.Context, ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	return 0, "", false, nil
}
func (s *stubUIQuestionsRepo) RenameUIThread(context.Context, ports.RenameUIThreadParams) (int64, error) {
	return 0, nil
}
