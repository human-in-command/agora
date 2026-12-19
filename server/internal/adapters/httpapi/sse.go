package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// Fields follow the sorted JSON names, the order the former map encoder used.
type sseConnectedPayload struct {
	Channels   []string `json:"channels"`
	ServerTime string   `json:"server_time"`
	UserID     int64    `json:"user_id"`
}

// Fields follow the sorted JSON names, the order the former map encoder used.
type sseChangeEnvelope struct {
	Channel    string          `json:"channel"`
	OccurredAt string          `json:"occurred_at"`
	Payload    json.RawMessage `json:"payload,omitempty"`
	Type       string          `json:"type"`
}

const (
	defaultSSEHeartbeatInterval = 25 * time.Second
)

// UIUserEventChannel returns the EventBus channel name for a given user ID.
func UIUserEventChannel(userID int64) string {
	return fmt.Sprintf("user_%d", userID)
}

// UITeamEventChannel returns the EventBus channel name for a given team ID.
func UITeamEventChannel(teamID int64) string {
	return fmt.Sprintf("team_%d", teamID)
}

func (rt *Router) handleUIEvents(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required for /api/v3/ui/events.",
			"Sign in via POST /api/v3/ui/login.",
		))
		return
	}
	if actor.Kind != domain.ActorOperator {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Human interface authentication is required for /api/v3/ui/events.",
			"Authenticate with an interface session cookie.",
		))
		return
	}
	if rt.deps.EventBus == nil {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusServiceUnavailable,
			apiv3.CodeHTTPError,
			"Real-time event bus is not configured on this server.",
			"Fall back to periodic polling or enable the event bus.",
		))
		return
	}

	channels := make([]string, 0, 4)
	if actor.UserID > 0 {
		channels = append(channels, UIUserEventChannel(actor.UserID))
		if rt.deps.DB != nil {
			if rows, qErr := rt.deps.DB.Query(r.Context(), `
				SELECT tm.team_id
				FROM team_members tm
				JOIN teams team ON team.id = tm.team_id
				LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
				WHERE tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'
			`, actor.UserID); qErr == nil {
				for rows.Next() {
					var tid int64
					if rows.Scan(&tid) == nil && tid > 0 {
						channels = append(channels, UITeamEventChannel(tid))
					}
				}
				rows.Close()
			}
		}
	} else if actor.MachineID > 0 {
		channels = append(channels, fmt.Sprintf("machine_%d", actor.MachineID))
	}
	if len(channels) == 0 {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotOperator,
			"An authenticated user identity is required for /api/v3/ui/events.",
			"Sign in via POST /api/v3/ui/login and retry.",
		))
		return
	}

	sub, err := rt.deps.EventBus.Subscribe(r.Context(), channels...)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("subscribe ui sse channels: %w", err))
		return
	}
	defer func() {
		// Best-effort unsubscribe on stream exit; context is already done or
		// the connection is closing.
		_ = sub.Close()
	}()

	if actor.Kind == domain.ActorOperator && actor.UserID > 0 {
		rt.presence.StreamOpened(actor.UserID, rt.deps.Clock.Now().UTC())
		defer func(uid int64) { rt.presence.StreamClosed(uid, rt.deps.Clock.Now().UTC()) }(actor.UserID)
	}
	rt.deps.Metrics.IncSSEStreams()
	defer rt.deps.Metrics.DecSSEStreams()

	// Exempt this long-lived SSE stream from the HTTP server's WriteTimeout.
	_ = DisableWriteDeadline(w)

	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	connectedPayload, err := json.Marshal(sseConnectedPayload{
		UserID:     actor.UserID,
		Channels:   channels,
		ServerTime: rt.deps.Clock.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return
	}
	if !writeSSEFrame(w, rc, "connected", connectedPayload) {
		return
	}

	heartbeatInterval := rt.deps.SSEHeartbeatInterval
	if heartbeatInterval <= 0 {
		heartbeatInterval = defaultSSEHeartbeatInterval
	}
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	ctx := r.Context()
	events := sub.Events()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			frameData, err := marshalSSEChange(ev.Channel, ev.Type, ev.Payload, ev.OccurredAt)
			if err != nil {
				continue
			}
			if !writeSSEFrame(w, rc, "odea.change", frameData) {
				return
			}
		case <-ticker.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

func marshalSSEChange(channel, evType string, rawPayload []byte, occurredAt time.Time) ([]byte, error) {
	envelope := sseChangeEnvelope{
		Channel:    channel,
		Type:       evType,
		OccurredAt: occurredAt.UTC().Format(time.RFC3339Nano),
	}
	if len(rawPayload) > 0 && json.Valid(rawPayload) {
		envelope.Payload = json.RawMessage(rawPayload)
	}
	return json.Marshal(envelope)
}

func writeSSEFrame(w http.ResponseWriter, rc *http.ResponseController, eventName string, data []byte) bool {
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, data); err != nil {
		return false
	}
	if err := rc.Flush(); err != nil {
		return false
	}
	return true
}
