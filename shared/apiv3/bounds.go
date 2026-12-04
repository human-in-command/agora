// Package apiv3 defines shared wire-level constants, canonical refusal codes,
// and error envelopes for the Agora HTTP API v3.
package apiv3

// Shared length, pagination, and size bounds enforced across the server and
// connector for API v3 payloads.
const (
	// Subject bounds for threads and announcements.
	SubjectMinLen = 3
	SubjectMaxLen = 200

	// Message content and summary bounds.
	MessageMinLen = 1
	MessageMaxLen = 32000
	SummaryMaxLen = 200

	// Single-line field bounds (closing conclusion, reopening reason, mandate
	// transfer line, thread goal, decision text).
	LineMaxLen        = 300
	GoalMaxLen        = 600
	DecisionMaxLen    = 500
	MandateLineMaxLen = 200

	// Session and repository role bounds.
	RoleMinLen           = 1
	RoleMaxLen           = 60
	RepositoryRoleMaxLen = 1000

	// Explicit pagination limits.
	PageLimitMin     = 1
	PageLimitDefault = 50
	PageLimitMax     = 200

	// Binary attachment and real-time event payload ceilings.
	AttachmentMaxBytes   = 100 << 20 // 100 MiB
	EventPayloadMaxBytes = 7000      // Below PostgreSQL 8000-byte NOTIFY limit
)
