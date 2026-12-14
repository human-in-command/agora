package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.UIOperationsRepository = (*fakeUIRepo)(nil)
	_ ports.UIOperationsRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) ListOpenThreadPermissions(context.Context, int64, int64, time.Time) ([]ports.ThreadPermissionRow, error) {
	return nil, nil
}

func (s *stubUIRepo) ListOpenThreadSessionIDs(context.Context, int64) (map[int64]struct{}, error) {
	return nil, nil
}

func (s *stubUIRepo) EnsureReconnectTable(context.Context) error {
	return nil
}

func (s *stubUIRepo) OwnedActiveMachineExists(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (s *stubUIRepo) CreateReconnectStream(context.Context, ports.CreateReconnectStreamParams) error {
	return nil
}

func (s *stubUIRepo) GetReconnectStream(context.Context, string, int64) (ports.ReconnectStreamView, error) {
	return ports.ReconnectStreamView{}, domain.ErrNotFound
}

func (s *stubUIRepo) GetSessionForCompact(context.Context, int64) (ports.CompactSessionRow, error) {
	return ports.CompactSessionRow{}, domain.ErrNotFound
}

func (s *stubUIRepo) FindOpenCompactAction(context.Context, int64) (*ports.CompactActionRow, error) {
	return nil, nil
}

func (s *stubUIRepo) CreateCompactAction(context.Context, ports.CreateCompactActionParams) (int64, error) {
	return 0, nil
}
