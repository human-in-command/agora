package ports

import (
	"context"

	"agora/server/internal/domain"
)

// ThreadZDRScope narrows the threads read: one thread, or those a session is in. Zero
// values read every open thread of the owner.
type ThreadZDRScope struct {
	ThreadID  int64
	SessionID int64
}

// ThreadZDRRepository reads the sessions of an owner's open threads, with what tells
// whether they are ZDR. It returns nil when no project of the owner works for a client
// under ZDR.
type ThreadZDRRepository interface {
	LoadThreadZDR(ctx context.Context, ownerUserID int64, scope ThreadZDRScope) (*domain.ThreadZDR, error)
}

// ThreadZDRNoticeRepository also finds where the lines are due, and those already written.
type ThreadZDRNoticeRepository interface {
	ThreadZDRRepository
	ListClientZDROwners(ctx context.Context) ([]int64, error)
	ListThreadZDRNotices(ctx context.Context, threadIDs []int64) ([]domain.ThreadZDRNotice, error)
}
