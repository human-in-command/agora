package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// ConnectorActivityPermission is the optional `permission` block of an activity
// report: the tool a blocked session asks to run and what it would do.
type ConnectorActivityPermission struct {
	Tool        string
	Description string
}

// SetPermissionWaitThreshold sets how long a permission blockage must last
// before a "For You" card is created. Zero disables card creation (open cards
// still close). The default is ten minutes.
func (s *OrchestrationService) SetPermissionWaitThreshold(d time.Duration) {
	s.permissionWaitThreshold = &d
}

func (s *OrchestrationService) permissionWaitThresholdValue() time.Duration {
	if s.permissionWaitThreshold != nil {
		return *s.permissionWaitThreshold
	}
	return domain.PermissionWaitDefaultThreshold
}

// closedPermissionRequest identifies a permission request closed by activity,
// so the caller can wake long-polling connectors after the transaction.
type closedPermissionRequest struct {
	RequestID string
	State     string
}

// followPermissionWait reacts to an activity report inside the caller's
// transaction: it closes, creates or completes the session's permission wait
// card, and closes the session's open permission requests when the activity
// shows the session left the permission dialog.
func (s *OrchestrationService) followPermissionWait(
	ctx context.Context,
	sessionID int64,
	state, detail string,
	since *time.Time,
	perm *domain.PermissionBlock,
	now time.Time,
) ([]closedPermissionRequest, error) {
	var closedRequests []closedPermissionRequest

	if wr, ok := s.repo.(ports.PermissionWaitRepository); ok {
		key := domain.PermissionBlockKey(state, detail, since, perm)
		if key != "" {
			// Only a report that may create a card needs to be serialized.
			if err := wr.LockSessionRow(ctx, sessionID); err != nil {
				return nil, err
			}
		}
		open, err := wr.ListOpenPermissionWaits(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		existing := false
		if key != "" {
			existing, err = wr.PermissionWaitExistsForKey(ctx, sessionID, key)
			if err != nil {
				return nil, err
			}
		}
		closeIDs, create := domain.DecidePermissionWait(state, key, open, existing, now, s.permissionWaitThresholdValue())
		for _, id := range closeIDs {
			if _, err := wr.ClosePermissionWait(ctx, id, domain.ActionStateDone,
				map[string]any{"observed": "resumed", "by": "agora"}, now); err != nil {
				return nil, err
			}
		}
		if create {
			if _, err := wr.CreatePermissionWait(ctx, sessionID, key, perm, now); err != nil {
				return nil, err
			}
		} else if !perm.IsEmpty() && perm.Description != "" {
			// The connector read the command after the card was created.
			skip := make(map[int64]struct{}, len(closeIDs))
			for _, id := range closeIDs {
				skip[id] = struct{}{}
			}
			for _, o := range open {
				if _, closed := skip[o.ID]; closed || o.Key != key || o.HasDescription {
					continue
				}
				if err := wr.SetPermissionWaitDescription(ctx, o.ID, perm); err != nil {
					return nil, err
				}
			}
		}
	}

	if lr, ok := s.repo.(ports.PermissionRequestLifecycleRepository); ok &&
		(state == "working" || state == "idle") && since != nil {
		reqs, err := lr.ListOpenPermissionRequestsForSession(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		for _, pr := range reqs {
			// Only a known non-waiting state that started after the request
			// says the dialog was answered elsewhere.
			if !since.After(pr.Since) {
				continue
			}
			closed, err := s.repo.ClosePermissionRequest(ctx, pr.RequestID, pr.MachineID, "answered_elsewhere", "answered_elsewhere", now)
			if err != nil {
				return nil, err
			}
			if !closed {
				continue
			}
			sid, oid := pr.SessionID, pr.ID
			details, _ := json.Marshal(map[string]any{
				"request_id": pr.RequestID,
				"state":      "answered_elsewhere",
				"by":         "activity",
			})
			if err := s.repo.RecordAuditLog(ctx, domain.AuditLogEntry{
				At:             now,
				ActorKind:      "service",
				ActorSessionID: &sid,
				Action:         "permission.closed",
				ObjectType:     "permission_request",
				ObjectID:       &oid,
				Details:        details,
			}); err != nil {
				return nil, err
			}
			closedRequests = append(closedRequests, closedPermissionRequest{RequestID: pr.RequestID, State: "answered_elsewhere"})
		}
	}
	return closedRequests, nil
}

func (s *OrchestrationService) publishClosedPermissionRequests(ctx context.Context, closed []closedPermissionRequest, now time.Time) {
	if s.bus == nil {
		return
	}
	for _, c := range closed {
		raw, _ := json.Marshal(map[string]any{"request_id": c.RequestID, "state": c.State})
		_ = s.bus.Publish(ctx, permissionChannel(c.RequestID), ports.Event{
			Type:       "permission.closed",
			Payload:    raw,
			OccurredAt: now,
		})
	}
}

// Withdrawal reasons a connector may give when it deletes a permission request.
const (
	permissionReasonWithdrawn         = "withdrawn"
	permissionReasonExpired           = "expired"
	permissionReasonAnsweredElsewhere = "answered_elsewhere"
)

// permissionWithdrawalState maps a connector withdrawal reason to the final
// request state. An empty reason means a plain withdrawal. ok is false for an
// unknown reason.
func permissionWithdrawalState(reason string) (state string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "", permissionReasonWithdrawn, "cancelled":
		return "cancelled", true
	case permissionReasonExpired:
		return "expired", true
	case permissionReasonAnsweredElsewhere:
		return "answered_elsewhere", true
	}
	return "", false
}
