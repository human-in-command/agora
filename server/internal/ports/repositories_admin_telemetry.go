package ports

import (
	"context"
	"time"
)

// CreateAgentFeedbackParams holds validated fields for inserting an agent_feedback entry.
type CreateAgentFeedbackParams struct {
	OwnerUserID *int64
	SessionID   *int64
	ActorHandle string
	Category    string
	Title       string
	Detail      string
	Command     string
	ThreadID    *int64
}

// AgentFeedbackRow represents a durable agent_feedback record.
type AgentFeedbackRow struct {
	ID          int64
	OwnerUserID *int64
	SessionID   *int64
	ActorHandle string
	Category    string
	Title       string
	Detail      string
	Command     string
	ThreadID    *int64
	Status      string
	TriageNote  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// AdminHandoffRecentRow represents a recent handoff summary (no handoff_note body).
type AdminHandoffRecentRow struct {
	ID                 int64
	SessionID          int64
	AgentID            int64
	State              string
	RequesterKind      string
	RequesterHandle    string
	EndMode            string
	Reason             string
	RequestedAt        time.Time
	DepositedAt        *time.Time
	DoneAt             *time.Time
	SuccessorSessionID *int64
}

// AdminHandoffsTelemetryRow holds aggregate handoff counters and recent rows.
type AdminHandoffsTelemetryRow struct {
	Total, Done, Abandoned, Pending int64
	AvgCompletionS                  float64
	Recent                          []AdminHandoffRecentRow
}

// AdminArbitrationCountRow holds a grouped arbitration count by key.
type AdminArbitrationCountRow struct {
	Key   string
	Count int64
}

// AdminArbitrationRecentRow represents a recent arbitration_audit_log entry.
type AdminArbitrationRecentRow struct {
	ID              int64
	OwnerUserID     int64
	Kind            string
	RequestedLevel  string
	ChosenTool      string
	ChosenModel     string
	AccountProvider string
	Reason          string
	RawQuota        []byte
	CreatedAt       time.Time
}

// AdminArbitrationTelemetryRow holds arbitration summary counts and recent rows.
type AdminArbitrationTelemetryRow struct {
	Total  int64
	ByKind []AdminArbitrationCountRow
	ByTool []AdminArbitrationCountRow
	Recent []AdminArbitrationRecentRow
}

// AdminFeedbackTelemetryRow holds feedback open/total counts and recent entries.
type AdminFeedbackTelemetryRow struct {
	OpenCount, TotalCount int64
	Recent                []AgentFeedbackRow
}

// AdminConsoleSystemStatsRow holds live DB health and fleet counters for /admin.
type AdminConsoleSystemStatsRow struct {
	DBOK                                               bool
	ActiveSessions, ActiveMachines, PendingEnrollments int64
}

// AdminConsoleUserRow holds administrative user metadata and fleet counts.
type AdminConsoleUserRow struct {
	ID            int64
	Login         string
	DisplayName   string
	PlatformAdmin bool
	State         string
	CreatedAt     time.Time
	MachineCount  int64
	SessionCount  int64
}

// AdminConsoleOrgRow holds administrative organization metadata and counts.
type AdminConsoleOrgRow struct {
	ID                     int64
	Name                   string
	MemberCount, TeamCount int64
}

// AdminConsoleMachineRow holds administrative machine fleet summary metadata.
type AdminConsoleMachineRow struct {
	Name       string
	OwnerLogin string
	OwnerName  string
	Retired    bool
	Online     bool
	LastSeenAt *time.Time
}

// AdminTelemetryRepository manages agent feedback persistence and admin
// telemetry/console queries.
type AdminTelemetryRepository interface {
	CreateAgentFeedback(ctx context.Context, p CreateAgentFeedbackParams) (AgentFeedbackRow, error)
	ListAgentFeedback(ctx context.Context, statusFilter string, limit int) ([]AgentFeedbackRow, error)
	UpdateAgentFeedback(ctx context.Context, id int64, status, triageNote *string) (AgentFeedbackRow, error)
	GetHandoffsTelemetry(ctx context.Context, recentLimit int) (AdminHandoffsTelemetryRow, error)
	GetArbitrationTelemetry(ctx context.Context, recentLimit int) (AdminArbitrationTelemetryRow, error)
	GetFeedbackTelemetry(ctx context.Context, recentLimit int) (AdminFeedbackTelemetryRow, error)
	GetTechnicalDBTelemetry(ctx context.Context) (dbOK bool, incidents24h int64)
	GetAdminConsoleSystemStats(ctx context.Context, now time.Time) AdminConsoleSystemStatsRow
	ListAdminConsoleUsers(ctx context.Context) ([]AdminConsoleUserRow, error)
	ListAdminConsoleOrganizations(ctx context.Context) ([]AdminConsoleOrgRow, error)
	ListAdminConsoleMachines(ctx context.Context, pulseCutoff time.Time) ([]AdminConsoleMachineRow, error)
}
