package httpapi

import (
	"time"

	"agora/server/internal/domain"
)

// proposalToJSON serializes a block proposal to its wire shape. Keys follow
// the sorted JSON names so the bytes match the former map encoder output.
func proposalToJSON(p domain.BlockProposal) map[string]any {
	return map[string]any{
		"id":              p.ID,
		"block_id":        p.BlockID,
		"document_id":     p.DeckID,
		"thread_id":       p.ThreadID,
		"operation":       p.Operation,
		"content":         p.Content,
		"caption":         p.Caption,
		"reason":          p.Reason,
		"base_version":    p.VersionBase,
		"state":           p.State,
		"author":          actorIdentityToJSON(p.Author),
		"at":              p.At.UTC().Format(time.RFC3339Nano),
		"decided_at":      formatTimePtr(p.DecidedAt),
		"decision_reason": p.DecisionReason,
		"result_version":  p.ResultVersion,
		"secret_like":     []any{},
	}
}
