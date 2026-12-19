package httpapi

import (
	"time"

	"agora/server/internal/domain"
)

// proposalResponse is the block proposal wire shape. Fields follow the sorted
// JSON names, the order the former map encoder used.
type proposalResponse struct {
	At             string                `json:"at"`
	Author         actorIdentityResponse `json:"author"`
	BaseVersion    int                   `json:"base_version"`
	BlockID        int64                 `json:"block_id"`
	Caption        *string               `json:"caption"`
	Content        *string               `json:"content"`
	DecidedAt      *string               `json:"decided_at"`
	DecisionReason *string               `json:"decision_reason"`
	DocumentID     int64                 `json:"document_id"`
	ID             int64                 `json:"id"`
	Operation      string                `json:"operation"`
	Reason         *string               `json:"reason"`
	ResultVersion  *int                  `json:"result_version"`
	SecretLike     []any                 `json:"secret_like"`
	State          string                `json:"state"`
	ThreadID       int64                 `json:"thread_id"`
}

// proposalDetailResponse is a proposal read back with its block context: the
// block version, whether the proposal is stale, who decided it and the diff.
// decided_by is absent until someone decides; diff is null for an archive.
type proposalDetailResponse struct {
	At             string                `json:"at"`
	Author         actorIdentityResponse `json:"author"`
	BaseVersion    int                   `json:"base_version"`
	BlockID        int64                 `json:"block_id"`
	BlockVersion   int                   `json:"block_version"`
	Caption        *string               `json:"caption"`
	Content        *string               `json:"content"`
	DecidedAt      *string               `json:"decided_at"`
	DecidedBy      *string               `json:"decided_by,omitempty"`
	DecisionReason *string               `json:"decision_reason"`
	Diff           *string               `json:"diff"`
	DocumentID     int64                 `json:"document_id"`
	ID             int64                 `json:"id"`
	Operation      string                `json:"operation"`
	Reason         *string               `json:"reason"`
	ResultVersion  *int                  `json:"result_version"`
	SecretLike     []any                 `json:"secret_like"`
	Stale          bool                  `json:"stale"`
	State          string                `json:"state"`
	ThreadID       int64                 `json:"thread_id"`
}

// proposalCreateResponse answers a new proposal, with whoever was woken.
type proposalCreateResponse struct {
	Proposal proposalResponse `json:"proposal"`
	Woken    []string         `json:"woken"`
}

// proposalListResponse is the paginated proposal list of a block.
type proposalListResponse struct {
	HasMore    bool               `json:"has_more"`
	Items      []proposalResponse `json:"items"`
	NextCursor *string            `json:"next_cursor"`
	Total      int                `json:"total"`
}

// proposalDecisionResponse answers a rejection.
type proposalDecisionResponse struct {
	Proposal proposalDetailResponse `json:"proposal"`
	Woken    []string               `json:"woken"`
}

// proposalAcceptResponse answers an acceptance: the block as it now stands.
type proposalAcceptResponse struct {
	Block    blockResponse          `json:"block"`
	Proposal proposalDetailResponse `json:"proposal"`
	Woken    []string               `json:"woken"`
}

// proposalWithdrawResponse answers a withdrawal, which wakes nobody.
type proposalWithdrawResponse struct {
	Proposal proposalDetailResponse `json:"proposal"`
}

func proposalToJSON(p domain.BlockProposal) proposalResponse {
	return proposalResponse{
		ID:             p.ID,
		BlockID:        p.BlockID,
		DocumentID:     p.DeckID,
		ThreadID:       p.ThreadID,
		Operation:      p.Operation,
		Content:        p.Content,
		Caption:        p.Caption,
		Reason:         p.Reason,
		BaseVersion:    p.VersionBase,
		State:          p.State,
		Author:         actorIdentityToJSON(p.Author),
		At:             p.At.UTC().Format(time.RFC3339Nano),
		DecidedAt:      optionalTimeString(p.DecidedAt),
		DecisionReason: p.DecisionReason,
		ResultVersion:  p.ResultVersion,
		SecretLike:     []any{},
	}
}

// proposalDetailToJSON adds the block context to a proposal. A proposal is
// stale when it is still open and its block moved past the version it targets.
func proposalDetailToJSON(p domain.BlockProposal, blockVersion int, decidedBy, diff *string) proposalDetailResponse {
	return proposalDetailResponse{
		ID:             p.ID,
		BlockID:        p.BlockID,
		DocumentID:     p.DeckID,
		ThreadID:       p.ThreadID,
		Operation:      p.Operation,
		Content:        p.Content,
		Caption:        p.Caption,
		Reason:         p.Reason,
		BaseVersion:    p.VersionBase,
		State:          p.State,
		Author:         actorIdentityToJSON(p.Author),
		At:             p.At.UTC().Format(time.RFC3339Nano),
		DecidedAt:      optionalTimeString(p.DecidedAt),
		DecisionReason: p.DecisionReason,
		ResultVersion:  p.ResultVersion,
		SecretLike:     []any{},
		BlockVersion:   blockVersion,
		Stale:          p.State == "open" && blockVersion != p.VersionBase,
		DecidedBy:      decidedBy,
		Diff:           diff,
	}
}

// proposalDiff is the unified diff a proposal brings against the block text it
// was written from: the caption for an attachment, the content otherwise, and
// none for an archive.
func proposalDiff(p domain.BlockProposal, blockType string, baseContent, baseCaption *string) *string {
	if p.Operation == "archive" {
		return nil
	}
	var diff string
	if blockType == "attachment" {
		diff = buildSimpleUnifiedDiff(derefStr(baseCaption), derefStr(p.Caption))
	} else {
		diff = buildSimpleUnifiedDiff(derefStr(baseContent), derefStr(p.Content))
	}
	return &diff
}
