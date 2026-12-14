package httpapi

import (
	"context"

	"agora/server/internal/ports"
)

var (
	_ ports.UIEraseRepository = (*fakeUIRepo)(nil)
	_ ports.UIEraseRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) FindParticipatingHumanForErase(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}

func (s *stubUIRepo) EraseDocumentTx(context.Context, ports.EraseDocumentParams) (ports.EraseDocumentResult, error) {
	return ports.EraseDocumentResult{}, nil
}

func (s *stubUIRepo) LoadAttachmentForErase(context.Context, int64, int64) (ports.EraseAttachmentRow, error) {
	return ports.EraseAttachmentRow{}, nil
}

func (s *stubUIRepo) MarkAttachmentErasedTx(context.Context, ports.MarkAttachmentErasedParams) error {
	return nil
}

func (s *stubUIRepo) EraseMessageTx(context.Context, ports.EraseMessageParams) (ports.EraseMessageResult, error) {
	return ports.EraseMessageResult{}, nil
}
