package ports

import (
	"context"

	"agora/server/internal/domain"
)

// PublicAgentNameResolver resolves public display names (current project sheet
// title · tool, or neutral fallback) and thread-scoped historical agent refs
// for a batch of non-human agents.
type PublicAgentNameResolver interface {
	ResolvePublicAgentNames(ctx context.Context, agentIDs []int64, sessionByAgent map[int64]int64) map[int64]domain.PublicAgentName
	ResolveThreadAgentIDsByRefs(ctx context.Context, threadID int64, handles []string, bareNames []string) []int64
}
