package ports

import (
	"context"
	"time"
)

// RejectedJoinRequest holds the deleted join request metadata and created
// breadcrumb details needed to emit a realtime wakeup event.
type RejectedJoinRequest struct {
	ThreadID     int64
	AgentID      int64
	SessionID    int64
	BreadcrumbID int64
	MachineID    int64
}

// UIThreadSettingsRepository persists thread pins, access/team-visibility
// settings, repository network colors, and join-request dismissals/rejections.
type UIThreadSettingsRepository interface {
	PinThread(ctx context.Context, userID, threadID int64, now time.Time) (alreadyPinned bool, err error)
	SetThreadPinMark(ctx context.Context, userID, threadID int64, kind string, note *string, now time.Time) (pinnedAt time.Time, err error)
	UnpinThread(ctx context.Context, userID, threadID int64) error
	UpdateThreadAccess(ctx context.Context, threadID int64, access string) error
	IsAgentThreadParticipant(ctx context.Context, threadID, agentID int64) (bool, error)
	OpenThreadToTeam(ctx context.Context, threadID int64) error
	SetRepoColorSlot(ctx context.Context, ownerUserID int64, repo string, slot int, setBy string, now time.Time) error
	SetRepoCustomColor(ctx context.Context, ownerUserID int64, repo, hexColor, setBy string, now time.Time, paletteSize int) error
	DismissJoinRequest(ctx context.Context, requestID, viewerUserID int64) (deleted bool, err error)
	RejectJoinRequest(ctx context.Context, requestID, viewerUserID int64, line string) (RejectedJoinRequest, error)
}
