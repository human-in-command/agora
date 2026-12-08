package ports

import (
	"context"

	"agora/server/internal/domain"
)

// PublicAgentNameResolver resolves public display names (current project sheet
// title · tool, or neutral fallback) for a batch of non-human agents.
type PublicAgentNameResolver interface {
	ResolvePublicAgentNames(ctx context.Context, agentIDs []int64, sessionByAgent map[int64]int64) map[int64]domain.PublicAgentName
}
