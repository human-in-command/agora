package app

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.UIOperationsRepository = (*stubToolAccountUIRepo)(nil)
	_ ports.UIOperationsRepository = (*stubMachineActionsUIRepo)(nil)
)

func (s *stubToolAccountUIRepo) ListOpenThreadPermissions(context.Context, int64, int64, time.Time) ([]ports.ThreadPermissionRow, error) {
	return nil, nil
}

func (s *stubToolAccountUIRepo) ListOpenThreadSessionIDs(context.Context, int64) (map[int64]struct{}, error) {
	return nil, nil
}

func (s *stubToolAccountUIRepo) EnsureReconnectTable(context.Context) error {
	return nil
}

func (s *stubToolAccountUIRepo) OwnedActiveMachineExists(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (s *stubToolAccountUIRepo) CreateReconnectStream(context.Context, ports.CreateReconnectStreamParams) error {
	return nil
}

func (s *stubToolAccountUIRepo) GetReconnectStream(context.Context, string, int64) (ports.ReconnectStreamView, error) {
	return ports.ReconnectStreamView{}, domain.ErrNotFound
}

func (s *stubToolAccountUIRepo) GetSessionForCompact(context.Context, int64) (ports.CompactSessionRow, error) {
	return ports.CompactSessionRow{}, domain.ErrNotFound
}

func (s *stubToolAccountUIRepo) FindOpenCompactAction(context.Context, int64) (*ports.CompactActionRow, error) {
	return nil, nil
}

func (s *stubToolAccountUIRepo) CreateCompactAction(context.Context, ports.CreateCompactActionParams) (int64, error) {
	return 0, nil
}

func (s *stubMachineActionsUIRepo) ListOpenThreadPermissions(context.Context, int64, int64, time.Time) ([]ports.ThreadPermissionRow, error) {
	return nil, nil
}

func (s *stubMachineActionsUIRepo) ListOpenThreadSessionIDs(context.Context, int64) (map[int64]struct{}, error) {
	return nil, nil
}

func (s *stubMachineActionsUIRepo) EnsureReconnectTable(context.Context) error {
	return nil
}

func (s *stubMachineActionsUIRepo) OwnedActiveMachineExists(context.Context, int64, int64) (bool, error) {
	return false, nil
}

func (s *stubMachineActionsUIRepo) CreateReconnectStream(context.Context, ports.CreateReconnectStreamParams) error {
	return nil
}

func (s *stubMachineActionsUIRepo) GetReconnectStream(context.Context, string, int64) (ports.ReconnectStreamView, error) {
	return ports.ReconnectStreamView{}, domain.ErrNotFound
}

func (s *stubMachineActionsUIRepo) GetSessionForCompact(context.Context, int64) (ports.CompactSessionRow, error) {
	return ports.CompactSessionRow{}, domain.ErrNotFound
}

func (s *stubMachineActionsUIRepo) FindOpenCompactAction(context.Context, int64) (*ports.CompactActionRow, error) {
	return nil, nil
}

func (s *stubMachineActionsUIRepo) CreateCompactAction(context.Context, ports.CreateCompactActionParams) (int64, error) {
	return 0, nil
}
