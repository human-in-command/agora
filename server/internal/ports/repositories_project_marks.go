package ports

import (
	"context"

	"agora/server/internal/domain"
)

// ProjectMarksRepository finds the project a launch or a session is for, with its marks
// (domain.ProjectMarks). LoadMarkedProjects returns nil when no project of the owner
// carries one and none of their subscriptions is supervised.
type ProjectMarksRepository interface {
	LoadMarkedProjects(ctx context.Context, ownerUserID int64) (*domain.ProjectIndex, error)
	LoadSessionProjectInput(ctx context.Context, sessionID int64) (domain.SessionProjectInput, error)
}
