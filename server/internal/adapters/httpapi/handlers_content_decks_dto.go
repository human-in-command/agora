package httpapi

import (
	"context"
	"time"

	"odea/server/internal/domain"
)

func (rt *Router) maskDeckForViewer(ctx context.Context, viewerUserID int64, d *domain.Deck) {
	if d == nil {
		return
	}
	ptrs := []*domain.ActorIdentity{&d.Owner}
	for i := range d.GlobalRemarks {
		ptrs = append(ptrs, &d.GlobalRemarks[i].Author)
	}
	for i := range d.Blocks {
		b := &d.Blocks[i]
		ptrs = append(ptrs, &b.Author, &b.Owner, &b.UpdatedByActor)
		for j := range b.Remarks {
			ptrs = append(ptrs, &b.Remarks[j].Author)
		}
		for j := range b.OpenProposals {
			ptrs = append(ptrs, &b.OpenProposals[j].Author)
		}
	}
	rt.maskActorIdentitiesForViewer(ctx, viewerUserID, ptrs...)
}

func (rt *Router) maskDecksForViewer(ctx context.Context, viewerUserID int64, list []domain.Deck) {
	if len(list) == 0 {
		return
	}
	ptrs := make([]*domain.ActorIdentity, 0, len(list))
	for i := range list {
		ptrs = append(ptrs, &list[i].Owner)
	}
	rt.maskActorIdentitiesForViewer(ctx, viewerUserID, ptrs...)
}

// deckChoiceResponse is one choice offered by a panel of the deck.
type deckChoiceResponse struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Resume bool   `json:"resume"`
}

// deckThreadLinkResponse is one thread the deck is attached to, besides its origin.
type deckThreadLinkResponse struct {
	ThreadID      int64   `json:"thread_id"`
	ThreadSubject string  `json:"thread_subject"`
	ThreadState   string  `json:"thread_state"`
	IsOrigin      bool    `json:"is_origin"`
	AccessMode    string  `json:"access_mode"`
	Pinned        bool    `json:"pinned"`
	PinnedAt      *string `json:"pinned_at"`
	PinnedBy      *string `json:"pinned_by"`
	AttachedAt    string  `json:"attached_at"`
}

// deckResponse is the deck wire shape. Blocks stay the block object's own payload,
// so they are only present when the reader asked for them.
type deckResponse struct {
	ID                     int64                    `json:"id"`
	ThreadID               int64                    `json:"thread_id"`
	OriginThreadID         int64                    `json:"origin_thread_id"`
	OriginThreadSubject    string                   `json:"origin_thread_subject"`
	IsOrigin               bool                     `json:"is_origin"`
	AccessMode             string                   `json:"access_mode"`
	EffectiveAccessMode    string                   `json:"effective_access_mode"`
	OriginHasActiveGateway bool                     `json:"origin_has_active_gateway"`
	AttachedThreads        []deckThreadLinkResponse `json:"attached_threads"`
	AttachedCount          int                      `json:"attached_count"`
	Title                  string                   `json:"title"`
	Nature                 string                   `json:"nature"`
	Choices                []deckChoiceResponse     `json:"choices"`
	LaidOut                bool                     `json:"laid_out"`
	Audience               string                   `json:"audience"`
	State                  string                   `json:"state"`
	Round                  int                      `json:"round"`
	ReadyAt                *string                  `json:"ready_at"`
	ReviewedAt             *string                  `json:"reviewed_at"`
	LegacyDocumentID       *int64                   `json:"legacy_document_id"`
	Owner                  actorIdentityResponse    `json:"owner"`
	CreatedAt              string                   `json:"created_at"`
	Archived               bool                     `json:"archived"`
	ArchivedAt             *string                  `json:"archived_at"`
	ArchivedBy             *string                  `json:"archived_by"`
	Pinned                 bool                     `json:"pinned"`
	PinnedAt               *string                  `json:"pinned_at"`
	PinnedBy               *string                  `json:"pinned_by"`
	BlockCount             int                      `json:"block_count"`
	Blocks                 *[]blockResponse         `json:"blocks,omitempty"`
	Rounds                 *[]deckRoundResponse     `json:"rounds,omitempty"`
}

// deckRoundResponse is one round of the deck timeline.
type deckRoundResponse struct {
	N          int     `json:"n"`
	ReadyAt    *string `json:"ready_at"`
	ReviewedAt *string `json:"reviewed_at"`
}

func deckChoicesToJSON(choices []domain.DeckChoice) []deckChoiceResponse {
	out := make([]deckChoiceResponse, 0, len(choices))
	for _, c := range choices {
		out = append(out, deckChoiceResponse{
			Key:    c.Key,
			Label:  c.Label,
			Resume: c.Resume || c.Key == "a_refaire" || c.Key == "to_redo",
		})
	}
	return out
}

func deckToJSON(d domain.Deck, includeBlocks bool) deckResponse {
	state := d.State
	if state == "" {
		state = "ready"
	}
	round := d.Round
	if round <= 0 {
		round = 1
	}
	originThreadID := d.OriginThreadID
	if originThreadID <= 0 {
		originThreadID = d.ThreadID
	}
	accessMode, _ := domain.NormalizeDeckAccessMode(d.AccessMode)
	if accessMode == "" {
		accessMode = domain.DeckAccessModeEdit
	}
	effectiveMode := domain.EffectiveDeckAccessMode(d.IsOrigin, accessMode, d.OriginHasActiveGateway)
	attachedJSON, attachedCount := deckThreadLinksToJSON(d.AttachedThreads)
	panelCount := 0 // a panel counts once, whatever it holds
	for _, b := range d.Blocks {
		if b.PanelID == nil {
			panelCount++
		}
	}
	out := deckResponse{
		ID:                     d.ID,
		ThreadID:               d.ThreadID,
		OriginThreadID:         originThreadID,
		OriginThreadSubject:    d.OriginThreadSubject,
		IsOrigin:               d.IsOrigin,
		AccessMode:             accessMode,
		EffectiveAccessMode:    effectiveMode,
		OriginHasActiveGateway: d.OriginHasActiveGateway,
		AttachedThreads:        attachedJSON,
		AttachedCount:          attachedCount,
		Title:                  d.Title,
		Nature:                 d.Nature,
		Choices:                deckChoicesToJSON(domain.DeckChoicesOf(d.Blocks)),
		LaidOut:                domain.DeckLaidOut(d.Blocks),
		Audience:               d.Audience,
		State:                  state,
		Round:                  round,
		ReadyAt:                optionalTimeString(d.ReadyAt),
		ReviewedAt:             optionalTimeString(d.ReviewedAt),
		LegacyDocumentID:       d.LegacyDocumentID,
		Owner:                  actorIdentityToJSON(d.Owner),
		CreatedAt:              d.CreatedAt.UTC().Format(time.RFC3339Nano),
		Archived:               d.ArchivedAt != nil,
		ArchivedAt:             optionalTimeString(d.ArchivedAt),
		ArchivedBy:             optionalString(d.ArchivedBy),
		Pinned:                 d.PinnedAt != nil,
		PinnedAt:               optionalTimeString(d.PinnedAt),
		PinnedBy:               optionalString(d.PinnedBy),
		BlockCount:             panelCount,
	}
	if includeBlocks {
		blocks := make([]blockResponse, 0, len(d.Blocks))
		for _, b := range d.Blocks {
			blocks = append(blocks, blockToJSON(b))
		}
		out.Blocks = &blocks
	}
	return out
}

func deckThreadLinkToJSON(l domain.DeckThreadLink) deckThreadLinkResponse {
	mode, _ := domain.NormalizeDeckAccessMode(l.AccessMode)
	if mode == "" {
		mode = domain.DeckAccessModeEdit
	}
	return deckThreadLinkResponse{
		ThreadID:      l.ThreadID,
		ThreadSubject: l.ThreadSubject,
		ThreadState:   l.ThreadState,
		IsOrigin:      l.IsOrigin,
		AccessMode:    mode,
		Pinned:        l.PinnedAt != nil,
		PinnedAt:      optionalTimeString(l.PinnedAt),
		PinnedBy:      optionalString(l.PinnedBy),
		AttachedAt:    l.AttachedAt.UTC().Format(time.RFC3339Nano),
	}
}

func deckThreadLinksToJSON(links []domain.DeckThreadLink) ([]deckThreadLinkResponse, int) {
	out := make([]deckThreadLinkResponse, 0)
	for _, l := range links {
		if l.IsOrigin {
			continue
		}
		out = append(out, deckThreadLinkToJSON(l))
	}
	return out, len(out)
}

// deckHumanState is the human read state of one deck.
type deckHumanState struct {
	Human    *string `json:"human"`
	State    string  `json:"state"`
	Comment  *string `json:"comment"`
	OpenedAt *string `json:"opened_at"`
	FiledAt  *string `json:"filed_at"`
}

// deckListItemResponse is one row of the deck list, with the aggregates its screen
// shows and the preview of the content.
type deckListItemResponse struct {
	deckResponse
	AudienceHuman        *string        `json:"audience_human"`
	ModifiedAt           string         `json:"modified_at"`
	Remarks              int            `json:"remarks"`
	ToReview             int            `json:"to_review"`
	VersionMax           int            `json:"version_max"`
	HumanState           deckHumanState `json:"human_state"`
	PreviewAttachmentIDs []int64        `json:"preview_attachment_ids"`
	Excerpt              string         `json:"excerpt"`
	HasImages            bool           `json:"has_images"`
	HasText              bool           `json:"has_text"`
	HasFiles             bool           `json:"has_files"`
}

type deckListResponse struct {
	Items      []deckListItemResponse `json:"items"`
	Total      int                    `json:"total"`
	HasMore    bool                   `json:"has_more"`
	NextCursor *string                `json:"next_cursor"`
}

// deckDetailResponse is one deck read, with the aggregates only the detail screen
// asks for. Feedback and refs stay absent when there is nothing to report.
type deckDetailResponse struct {
	deckResponse
	ModifiedAt    string              `json:"modified_at"`
	GlobalRemarks []remarkResponse    `json:"global_remarks"`
	OpenProposals int                 `json:"open_proposals"`
	ToReview      int                 `json:"to_review"`
	HumanState    deckHumanState      `json:"human_state"`
	Feedback      *deckFeedbackLookup `json:"feedback,omitempty"`
	Refs          *textRefsResponse   `json:"refs,omitempty"`
}

type deckReadyResponse struct {
	Deck   deckResponse `json:"deck"`
	Round  int          `json:"round"`
	Blocks int          `json:"blocks"`
	Files  int          `json:"files"`
}

// deckVisitResponse is the outcome of recording a deck visit. News is always
// null on this route.
type deckVisitResponse struct {
	OK     bool          `json:"ok"`
	SeenAt string        `json:"seen_at"`
	News   *deckNewsJSON `json:"news"`
}

// applyDeckListPreview copies the deck preview onto a list row, keeping an empty
// attachment list rather than a null one.
func applyDeckListPreview(item *deckListItemResponse, p deckPreview) {
	ids := p.PreviewAttachmentIDs
	if ids == nil {
		ids = []int64{}
	}
	item.PreviewAttachmentIDs = ids
	item.Excerpt = p.Excerpt
	item.HasImages = p.HasImages
	item.HasText = p.HasText
	item.HasFiles = p.HasFiles
}

// deckLifecycleResponse is a deck returned by an archive, pin or audience gesture,
// with the agents the gesture woke.
type deckLifecycleResponse struct {
	deckResponse
	Woken []string `json:"woken"`
}

// deckAttachResponse is the outcome of attaching a deck to another thread.
type deckAttachResponse struct {
	DocumentID          int64                    `json:"document_id"`
	DeckID              int64                    `json:"deck_id"`
	Title               string                   `json:"title"`
	OriginThreadID      int64                    `json:"origin_thread_id"`
	TargetThreadID      int64                    `json:"target_thread_id"`
	AccessMode          string                   `json:"access_mode"`
	EffectiveAccessMode string                   `json:"effective_access_mode"`
	Audience            string                   `json:"audience"`
	Already             bool                     `json:"already"`
	MessageID           int64                    `json:"message_id"`
	AttachedThreads     []deckThreadLinkResponse `json:"attached_threads"`
	AttachedCount       int                      `json:"attached_count"`
}

type deckDetachResponse struct {
	DocumentID     int64  `json:"document_id"`
	DeckID         int64  `json:"deck_id"`
	Title          string `json:"title"`
	OriginThreadID int64  `json:"origin_thread_id"`
	TargetThreadID int64  `json:"target_thread_id"`
	Detached       bool   `json:"detached"`
	MessageID      int64  `json:"message_id"`
}

type deckThreadsResponse struct {
	DocumentID      int64                    `json:"document_id"`
	OriginThreadID  int64                    `json:"origin_thread_id"`
	Threads         []deckThreadLinkResponse `json:"threads"`
	AttachedThreads []deckThreadLinkResponse `json:"attached_threads"`
	AttachedCount   int                      `json:"attached_count"`
}

type deckAccessModeResponse struct {
	DocumentID          int64  `json:"document_id"`
	DeckID              int64  `json:"deck_id"`
	Title               string `json:"title"`
	OriginThreadID      int64  `json:"origin_thread_id"`
	TargetThreadID      int64  `json:"target_thread_id"`
	AccessMode          string `json:"access_mode"`
	EffectiveAccessMode string `json:"effective_access_mode"`
	Changed             bool   `json:"changed"`
	MessageID           int64  `json:"message_id"`
}
