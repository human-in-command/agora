package httpapi

import (
	"context"
	"time"

	"agora/server/internal/ports"
)

var _ ports.SessionUIListRepository = (*f1StubSessionRepo)(nil)

func (r *f1StubSessionRepo) ListUISessions(context.Context, int64) ([]ports.UISessionListRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListAgentThreadParticipations(context.Context, []int64) ([]ports.AgentThreadParticipationRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListUISessionLastMessages(context.Context, []int64) (map[int64]time.Time, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListOpenSessionActions(context.Context, []int64) ([]ports.SessionOpenActionRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListSessionTakeoverSources(context.Context, []int64) ([]ports.SessionTakeoverRow, error) {
	return nil, nil
}
func (r *f1StubSessionRepo) ListSpawnedSessionIDs(context.Context, []int64) (map[int64]bool, error) {
	return nil, nil
}
