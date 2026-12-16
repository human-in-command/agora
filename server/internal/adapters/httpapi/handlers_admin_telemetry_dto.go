package httpapi

import (
	"time"

	"agora/server/internal/domain"
)

type adminFeedbackListJSON struct {
	Items []agentFeedbackItem `json:"items"`
	Count int                 `json:"count"`
}

type adminTelemetryJSON struct {
	ServerTime  string                        `json:"server_time"`
	Endpoints   []FunctionalEndpointStat      `json:"endpoints"`
	Handoffs    handoffsTelemetryJSON         `json:"handoffs"`
	Arbitration arbitrationTelemetryJSON      `json:"arbitration"`
	Feedback    feedbackTelemetryJSON         `json:"feedback"`
	Technical   technicalTelemetryJSON        `json:"technical"`
	Conduct     domain.ConductTelemetryReport `json:"conduct"`
	Commands    domain.CommandUsageReport     `json:"commands"`
}

type handoffsTelemetryJSON struct {
	Total          int64               `json:"total"`
	Done           int64               `json:"done"`
	Abandoned      int64               `json:"abandoned"`
	Pending        int64               `json:"pending"`
	AvgCompletionS float64             `json:"avg_completion_s"`
	Recent         []handoffRecentJSON `json:"recent"`
}

type handoffRecentJSON struct {
	ID                 int64      `json:"id"`
	SessionID          int64      `json:"session_id"`
	AgentID            int64      `json:"agent_id"`
	State              string     `json:"state"`
	RequesterKind      string     `json:"requester_kind"`
	RequesterHandle    string     `json:"requester_handle"`
	EndMode            string     `json:"end_mode"`
	Reason             string     `json:"reason"`
	RequestedAt        time.Time  `json:"requested_at"`
	DepositedAt        *time.Time `json:"deposited_at,omitempty"`
	DoneAt             *time.Time `json:"done_at,omitempty"`
	SuccessorSessionID *int64     `json:"successor_session_id,omitempty"`
}

type arbitrationTelemetryJSON struct {
	Summary arbitrationSummaryJSON  `json:"summary"`
	Recent  []arbitrationRecentJSON `json:"recent"`
}

type arbitrationSummaryJSON struct {
	Total  int64                      `json:"total"`
	ByKind []arbitrationKindCountJSON `json:"by_kind"`
	ByTool []arbitrationToolCountJSON `json:"by_tool"`
}

type arbitrationKindCountJSON struct {
	Kind  string `json:"kind"`
	Count int64  `json:"count"`
}

type arbitrationToolCountJSON struct {
	ChosenTool string `json:"chosen_tool"`
	Count      int64  `json:"count"`
}

type arbitrationRecentJSON struct {
	ID              int64     `json:"id"`
	OwnerUserID     int64     `json:"owner_user_id"`
	Kind            string    `json:"kind"`
	RequestedLevel  string    `json:"requested_level"`
	ChosenTool      string    `json:"chosen_tool"`
	ChosenModel     string    `json:"chosen_model"`
	AccountProvider string    `json:"account_provider"`
	Reason          string    `json:"reason"`
	QuotaSnapshot   any       `json:"quota_snapshot"`
	CreatedAt       time.Time `json:"created_at"`
}

type feedbackTelemetryJSON struct {
	OpenCount  int64               `json:"open_count"`
	TotalCount int64               `json:"total_count"`
	Recent     []agentFeedbackItem `json:"recent"`
}

type technicalTelemetryJSON struct {
	ActiveSSEStreams      int64 `json:"active_sse_streams"`
	UITelemetry24h        int64 `json:"ui_telemetry_24h"`
	ConnectorIncidents24h int64 `json:"connector_incidents_24h"`
	DBOK                  bool  `json:"db_ok"`
}
