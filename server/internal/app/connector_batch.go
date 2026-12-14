package app

import (
	"context"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// sessionIDsOf extracts the session ID of every batch item.
func sessionIDsOf[T any](items []T, id func(T) int64) []int64 {
	out := make([]int64, len(items))
	for i, it := range items {
		out[i] = id(it)
	}
	return out
}

func hasDuplicateIDs(ids []int64) bool {
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			return true
		}
		seen[id] = struct{}{}
	}
	return false
}

// loadConnectorGuards reads existence, owning machine, ended state and last
// context_used of every session of a connector batch in one query.
func (s *OrchestrationService) loadConnectorGuards(ctx context.Context, ids []int64) (map[int64]ports.ConnectorSessionGuard, error) {
	return s.repo.GetConnectorSessionGuards(ctx, ids)
}

// refuseConnectorItem applies the ownership checks shared by the metrics and
// activity routes. A session that does not exist, belongs to another machine or
// has ended is never written.
func refuseConnectorItem(sessionID, machineID int64, guards map[int64]ports.ConnectorSessionGuard) (ConnectorSessionAck, bool) {
	g, ok := guards[sessionID]
	switch {
	case !ok:
		return ConnectorSessionAck{SessionID: sessionID, Code: "unknown", Reason: "Session was not found."}, true
	case g.MachineID != machineID:
		return ConnectorSessionAck{SessionID: sessionID, Code: "foreign_machine", Reason: "Session belongs to another machine."}, true
	case g.Ended:
		return ConnectorSessionAck{SessionID: sessionID, Code: "session_ended", Reason: "Session has already ended."}, true
	}
	return ConnectorSessionAck{}, false
}

// upsertSessionMetricsMany writes the records with one upsert when the
// repository is set-based and session IDs are distinct, else one by one.
func (s *OrchestrationService) upsertSessionMetricsMany(ctx context.Context, recs []domain.SessionMetricRecord) error {
	ids := sessionIDsOf(recs, func(r domain.SessionMetricRecord) int64 { return r.SessionID })
	if !hasDuplicateIDs(ids) {
		return s.repo.UpsertSessionMetricsBatch(ctx, recs)
	}
	for _, rec := range recs {
		if err := s.repo.UpsertSessionMetrics(ctx, rec); err != nil {
			return err
		}
	}
	return nil
}

// upsertActivityMinutesMany writes activity minute rows with one statement when
// the repository is set-based and (session, minute) pairs are distinct.
func (s *OrchestrationService) upsertActivityMinutesMany(ctx context.Context, recs []domain.ActivityMinuteRecord) error {
	type key struct {
		id     int64
		minute int64
	}
	seen := make(map[key]struct{}, len(recs))
	distinct := true
	for _, r := range recs {
		k := key{r.SessionID, r.Minute.Unix()}
		if _, dup := seen[k]; dup {
			distinct = false
			break
		}
		seen[k] = struct{}{}
	}
	if distinct {
		return s.repo.UpsertActivityMinutesBatch(ctx, recs)
	}
	for _, rec := range recs {
		if err := s.repo.UpsertActivityMinute(ctx, rec); err != nil {
			return err
		}
	}
	return nil
}
