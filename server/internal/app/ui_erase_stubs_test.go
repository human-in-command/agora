package app

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.UIEraseRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIEraseRepository = (*stubMachineActionsUIRepo)(nil)
	_ ports.UIEraseRepository = (*stubUIOperationsRepo)(nil)
	_ ports.UIEraseRepository = (*stubUIThreadSettingsRepo)(nil)
	_ ports.UIEraseRepository = (*stubUILaunchRepo)(nil)
)

func (s *stubToolAccountUIRepo) FindParticipatingHumanForErase(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubToolAccountUIRepo) EraseDocumentTx(context.Context, ports.EraseDocumentParams) (ports.EraseDocumentResult, error) {
	return ports.EraseDocumentResult{}, nil
}
func (s *stubToolAccountUIRepo) LoadAttachmentForErase(context.Context, int64, int64) (ports.EraseAttachmentRow, error) {
	return ports.EraseAttachmentRow{}, nil
}
func (s *stubToolAccountUIRepo) MarkAttachmentErasedTx(context.Context, ports.MarkAttachmentErasedParams) error {
	return nil
}
func (s *stubToolAccountUIRepo) EraseMessageTx(context.Context, ports.EraseMessageParams) (ports.EraseMessageResult, error) {
	return ports.EraseMessageResult{}, nil
}

func (s *stubMachineActionsUIRepo) FindParticipatingHumanForErase(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubMachineActionsUIRepo) EraseDocumentTx(context.Context, ports.EraseDocumentParams) (ports.EraseDocumentResult, error) {
	return ports.EraseDocumentResult{}, nil
}
func (s *stubMachineActionsUIRepo) LoadAttachmentForErase(context.Context, int64, int64) (ports.EraseAttachmentRow, error) {
	return ports.EraseAttachmentRow{}, nil
}
func (s *stubMachineActionsUIRepo) MarkAttachmentErasedTx(context.Context, ports.MarkAttachmentErasedParams) error {
	return nil
}
func (s *stubMachineActionsUIRepo) EraseMessageTx(context.Context, ports.EraseMessageParams) (ports.EraseMessageResult, error) {
	return ports.EraseMessageResult{}, nil
}

func (s *stubUIOperationsRepo) FindParticipatingHumanForErase(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIOperationsRepo) EraseDocumentTx(context.Context, ports.EraseDocumentParams) (ports.EraseDocumentResult, error) {
	return ports.EraseDocumentResult{}, nil
}
func (s *stubUIOperationsRepo) LoadAttachmentForErase(context.Context, int64, int64) (ports.EraseAttachmentRow, error) {
	return ports.EraseAttachmentRow{}, nil
}
func (s *stubUIOperationsRepo) MarkAttachmentErasedTx(context.Context, ports.MarkAttachmentErasedParams) error {
	return nil
}
func (s *stubUIOperationsRepo) EraseMessageTx(context.Context, ports.EraseMessageParams) (ports.EraseMessageResult, error) {
	return ports.EraseMessageResult{}, nil
}

func (s *stubUIThreadSettingsRepo) FindParticipatingHumanForErase(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUIThreadSettingsRepo) EraseDocumentTx(context.Context, ports.EraseDocumentParams) (ports.EraseDocumentResult, error) {
	return ports.EraseDocumentResult{}, nil
}
func (s *stubUIThreadSettingsRepo) LoadAttachmentForErase(context.Context, int64, int64) (ports.EraseAttachmentRow, error) {
	return ports.EraseAttachmentRow{}, nil
}
func (s *stubUIThreadSettingsRepo) MarkAttachmentErasedTx(context.Context, ports.MarkAttachmentErasedParams) error {
	return nil
}
func (s *stubUIThreadSettingsRepo) EraseMessageTx(context.Context, ports.EraseMessageParams) (ports.EraseMessageResult, error) {
	return ports.EraseMessageResult{}, nil
}

func (s *stubUILaunchRepo) FindParticipatingHumanForErase(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (s *stubUILaunchRepo) EraseDocumentTx(context.Context, ports.EraseDocumentParams) (ports.EraseDocumentResult, error) {
	return ports.EraseDocumentResult{}, nil
}
func (s *stubUILaunchRepo) LoadAttachmentForErase(context.Context, int64, int64) (ports.EraseAttachmentRow, error) {
	return ports.EraseAttachmentRow{}, nil
}
func (s *stubUILaunchRepo) MarkAttachmentErasedTx(context.Context, ports.MarkAttachmentErasedParams) error {
	return nil
}
func (s *stubUILaunchRepo) EraseMessageTx(context.Context, ports.EraseMessageParams) (ports.EraseMessageResult, error) {
	return ports.EraseMessageResult{}, nil
}
