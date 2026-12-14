package app

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var (
	_ ports.ThreadEntryMandateRepository = (*stubLivenessRepo)(nil)
	_ ports.ThreadEntryMandateRepository = (*lot1aMsgRepo)(nil)
)

// --- *stubLivenessRepo ---

func (r *stubLivenessRepo) GetThreadEntryMeta(context.Context, int64) (ports.ThreadEntryMeta, error) {
	return ports.ThreadEntryMeta{}, nil
}
func (r *stubLivenessRepo) IsNonGuestTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (r *stubLivenessRepo) IsSessionThreadParticipant(context.Context, int64, int64, int64) (bool, error) {
	return false, nil
}
func (r *stubLivenessRepo) CountRecentEntryRequests(context.Context, int64, int64, time.Time) (int, error) {
	return 0, nil
}
func (r *stubLivenessRepo) CreateEntryRequest(context.Context, int64, int64, int64, string, time.Time) (int64, error) {
	return 0, nil
}
func (r *stubLivenessRepo) GetAgentIdentityByID(context.Context, int64) (ports.ThreadCreatorInfo, error) {
	return ports.ThreadCreatorInfo{}, nil
}
func (r *stubLivenessRepo) IsSessionOpen(context.Context, int64) (bool, error) {
	return false, nil
}
func (r *stubLivenessRepo) InsertSignalBreadcrumb(context.Context, int64, int64, string, *int64, time.Time, *int64) error {
	return nil
}
func (r *stubLivenessRepo) ListPendingEntryRequests(context.Context, int64) ([]ports.PendingEntryRequestRow, error) {
	return nil, nil
}
func (r *stubLivenessRepo) DeleteEntryRequest(context.Context, int64) error {
	return nil
}
func (r *stubLivenessRepo) TakeThreadMandateTx(context.Context, ports.TakeThreadMandateTxParams, func(ports.ThreadMandateLockRow) error) (int64, error) {
	return 0, nil
}

// --- *lot1aMsgRepo ---

func (r *lot1aMsgRepo) GetThreadEntryMeta(context.Context, int64) (ports.ThreadEntryMeta, error) {
	return ports.ThreadEntryMeta{}, nil
}
func (r *lot1aMsgRepo) IsNonGuestTeamMember(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (r *lot1aMsgRepo) IsSessionThreadParticipant(context.Context, int64, int64, int64) (bool, error) {
	return false, nil
}
func (r *lot1aMsgRepo) CountRecentEntryRequests(context.Context, int64, int64, time.Time) (int, error) {
	return 0, nil
}
func (r *lot1aMsgRepo) CreateEntryRequest(context.Context, int64, int64, int64, string, time.Time) (int64, error) {
	return 0, nil
}
func (r *lot1aMsgRepo) GetAgentIdentityByID(context.Context, int64) (ports.ThreadCreatorInfo, error) {
	return ports.ThreadCreatorInfo{}, nil
}
func (r *lot1aMsgRepo) IsSessionOpen(context.Context, int64) (bool, error) {
	return false, nil
}
func (r *lot1aMsgRepo) InsertSignalBreadcrumb(context.Context, int64, int64, string, *int64, time.Time, *int64) error {
	return nil
}
func (r *lot1aMsgRepo) ListPendingEntryRequests(context.Context, int64) ([]ports.PendingEntryRequestRow, error) {
	return nil, nil
}
func (r *lot1aMsgRepo) DeleteEntryRequest(context.Context, int64) error {
	return nil
}
func (r *lot1aMsgRepo) TakeThreadMandateTx(context.Context, ports.TakeThreadMandateTxParams, func(ports.ThreadMandateLockRow) error) (int64, error) {
	return 0, nil
}
