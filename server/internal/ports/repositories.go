package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// AuthRepository manages durable user accounts, organizations, authentication
// factors, and web interface sessions.
type AuthRepository interface {
	CountUsers(ctx context.Context) (int64, error)
	CreateUser(ctx context.Context, u domain.User) (domain.User, error)
	GetUserByID(ctx context.Context, id int64) (domain.User, error)
	GetUserByLogin(ctx context.Context, login string) (domain.User, error)
	GetSoleActiveUser(ctx context.Context) (domain.User, error)
	CreateOrganization(ctx context.Context, name string) (domain.Organization, error)
	CreateMembership(ctx context.Context, orgID, userID int64, role string) error
	CreateTeam(ctx context.Context, orgID int64, name string, isDefault bool) (domain.Team, error)
	AddTeamMember(ctx context.Context, teamID, userID int64) error
	UpsertCodeAuthFactor(ctx context.Context, userID int64, data []byte) error
	GetCodeAuthFactor(ctx context.Context, userID int64) ([]byte, error)
	CreateUISession(ctx context.Context, sess domain.UISession) error
	GetUISessionByTokenHash(ctx context.Context, tokenHash string) (domain.UISession, domain.User, error)
	DeleteUISessionByTokenHash(ctx context.Context, tokenHash string) error
	RecordUILogin(ctx context.Context, userID *int64, ok bool, ip, origin, browser, method string) error
}

// MachineRepository manages machines, device-flow enrollments, and machine tokens.
type MachineRepository interface {
	GetMachineByTokenHash(ctx context.Context, tokenHash string) (domain.Machine, domain.MachineToken, domain.User, error)
	TouchMachineToken(ctx context.Context, tokenID int64, ip string, now time.Time) error
	GetMachineByOwnerAndName(ctx context.Context, ownerUserID int64, name string) (domain.Machine, error)
	CreateMachine(ctx context.Context, m domain.Machine) (domain.Machine, error)
	ListMachines(ctx context.Context, ownerUserID int64, includeRetired bool) ([]domain.Machine, error)

	CreateEnrollment(ctx context.Context, e domain.Enrollment) (domain.Enrollment, error)
	GetEnrollmentByUserCode(ctx context.Context, userCode string) (domain.Enrollment, error)
	GetEnrollmentByDeviceCodeHash(ctx context.Context, deviceCodeHash string) (domain.Enrollment, error)
	ApproveEnrollment(ctx context.Context, id int64, ownerUserID int64, decidedBy string, now time.Time) (domain.Enrollment, error)
	DenyEnrollment(ctx context.Context, id int64, decidedBy, note string, now time.Time) (domain.Enrollment, error)
	MarkEnrollmentDelivered(ctx context.Context, id int64, now time.Time) error
	TouchEnrollmentPoll(ctx context.Context, id int64, now time.Time) error

	RevokeActiveMachineTokens(ctx context.Context, machineID int64, revokedBy, reason string, now time.Time) error
	CreateMachineToken(ctx context.Context, t domain.MachineToken) (domain.MachineToken, error)
}

// SessionRepository manages agents and active sessions.
type SessionRepository interface {
	GetOrCreateAgent(ctx context.Context, machineID int64, agentType, name, repo string, now time.Time) (domain.Agent, error)
	CreateSession(ctx context.Context, s domain.Session) (domain.Session, error)
	GetSessionByID(ctx context.Context, id int64) (domain.SessionDetail, error)
	GetSessionByCode(ctx context.Context, code string) (domain.SessionDetail, error)
	FindActiveSessionByKey(ctx context.Context, machineID int64, sessionKey string) (domain.SessionDetail, error)
	TouchSession(ctx context.Context, id int64, now time.Time) error
	ListActiveSessions(ctx context.Context, filter domain.SessionFilter) ([]domain.SessionDetail, error)
	CloseSession(ctx context.Context, sessionID int64, reason string, now time.Time) (domain.SessionDetail, error)
	PatchSession(ctx context.Context, sessionID int64, role *string, clearRole bool, pushPaused *bool, now time.Time) (domain.SessionDetail, error)
	UpdateSessionReasoning(ctx context.Context, sessionID int64, reasoning string, now time.Time) error
}

// GatewayRepository looks up external guest gateway credentials.
type GatewayRepository interface {
	GetGatewayByTokenHash(ctx context.Context, tokenHash string) (domain.Gateway, error)
}
