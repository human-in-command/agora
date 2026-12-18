package app

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.UIQuestionsRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubUIOperationsRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubUIThreadSettingsRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubUILaunchRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubUIEraseRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubUIInvitationsRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubUIOrgAdminRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubUIOrgMembersRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubUIAvailabilitiesReadRepo)(nil)
	_ ports.UIQuestionsRepository = (*stubUIAvailabilitiesWriteRepo)(nil)
)

func (s *stubToolAccountUIRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubToolAccountUIRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubToolAccountUIRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubToolAccountUIRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubToolAccountUIRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubToolAccountUIRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubToolAccountUIRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubToolAccountUIRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubMachineActionsUIRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubMachineActionsUIRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubMachineActionsUIRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubMachineActionsUIRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubMachineActionsUIRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubMachineActionsUIRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubMachineActionsUIRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubMachineActionsUIRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIOperationsRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubUIOperationsRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIOperationsRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIOperationsRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIOperationsRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubUIOperationsRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOperationsRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIOperationsRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIThreadSettingsRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubUIThreadSettingsRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIThreadSettingsRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIThreadSettingsRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIThreadSettingsRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubUIThreadSettingsRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIThreadSettingsRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIThreadSettingsRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUILaunchRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubUILaunchRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUILaunchRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUILaunchRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUILaunchRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubUILaunchRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUILaunchRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUILaunchRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIEraseRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubUIEraseRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIEraseRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIEraseRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIEraseRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubUIEraseRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIEraseRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIEraseRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIInvitationsRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubUIInvitationsRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIInvitationsRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIInvitationsRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIInvitationsRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubUIInvitationsRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIInvitationsRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIInvitationsRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIOrgAdminRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubUIOrgAdminRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIOrgAdminRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIOrgAdminRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIOrgAdminRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubUIOrgAdminRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOrgAdminRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIOrgAdminRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIOrgMembersRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubUIOrgMembersRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIOrgMembersRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIOrgMembersRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIOrgMembersRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubUIOrgMembersRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIOrgMembersRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIOrgMembersRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIAvailabilitiesReadRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubUIAvailabilitiesReadRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIAvailabilitiesReadRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIAvailabilitiesReadRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIAvailabilitiesReadRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubUIAvailabilitiesReadRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIAvailabilitiesReadRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIAvailabilitiesReadRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubUIAvailabilitiesWriteRepo) GetUIQuestionForAction(context.Context, int64, int64) (ports.UIQuestionActionRow, error) {
	return ports.UIQuestionActionRow{}, nil
}
func (s *stubUIAvailabilitiesWriteRepo) ResolveHumanRecipientForRequest(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIAvailabilitiesWriteRepo) AnswerUIQuestionTx(context.Context, ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIAvailabilitiesWriteRepo) CloseUIQuestionTx(context.Context, ports.CloseUIQuestionTxParams) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIAvailabilitiesWriteRepo) GetUIAnnouncementActionTarget(context.Context, int64) (ports.UIAnnouncementActionTarget, error) {
	return ports.UIAnnouncementActionTarget{}, nil
}
func (s *stubUIAvailabilitiesWriteRepo) IsUIAnnouncementTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (s *stubUIAvailabilitiesWriteRepo) TakeUIAnnouncement(context.Context, int64, int64, time.Time) (int64, bool, error) {
	return 0, false, nil
}
func (s *stubUIAvailabilitiesWriteRepo) ReleaseUIAnnouncement(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}

func (s *stubToolAccountUIRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubMachineActionsUIRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubUIOperationsRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubUIThreadSettingsRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubUILaunchRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubUIEraseRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubUIInvitationsRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubUIOrgAdminRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubUIOrgMembersRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubUIAvailabilitiesReadRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}

func (s *stubUIAvailabilitiesWriteRepo) SetQuestionReminderTx(context.Context, ports.SetQuestionReminderParams) (int64, error) {
	return 0, nil
}
