package httpapi

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.UIOrgMembersRepository = (*fakeUIRepo)(nil)
	_ ports.UIOrgMembersRepository = (*stubUIRepo)(nil)
)

func (s *stubUIRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, nil
}

func (s *stubUIRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}

func (s *stubUIRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}

func (s *stubUIRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}

func (s *stubUIRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}

func (s *stubUIRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, nil
}

func (s *stubUIRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}
