package httpapi

type deckNewsJSON struct {
	Added    int `json:"added"`
	Modified int `json:"modified"`
	Remarks  int `json:"remarks"`
	Replies  int `json:"replies"`
}
type deckViewCountsJSON struct {
	ForMe    int `json:"for_me"`
	ToDecide int `json:"to_decide"`
	Notes    int `json:"notes"`
	Filed    int `json:"filed"`
	Archived int `json:"archived"`
	New      int `json:"new"`
}
type deckInboxItemJSON struct {
	ID                   int64        `json:"id"`
	ThreadID             int64        `json:"thread_id"`
	ThreadSubject        string       `json:"thread_subject"`
	OriginThreadID       int64        `json:"origin_thread_id"`
	OriginThreadSubject  string       `json:"origin_thread_subject"`
	IsOrigin             bool         `json:"is_origin"`
	AccessMode           string       `json:"access_mode"`
	AttachedThreads      any          `json:"attached_threads"`
	AttachedCount        int          `json:"attached_count"`
	Title                string       `json:"title"`
	Nature               string       `json:"nature"`
	Audience             string       `json:"audience"`
	DeckState            string       `json:"deck_state"`
	Round                int          `json:"round"`
	ToReview             int          `json:"to_review"`
	Blocks               int          `json:"blocks"`
	ActivityAt           string       `json:"activity_at"`
	SeenAt               any          `json:"seen_at"`
	News                 deckNewsJSON `json:"news"`
	State                string       `json:"state"`
	Comment              *string      `json:"comment"`
	OpenedAt             any          `json:"opened_at"`
	FiledAt              any          `json:"filed_at"`
	ArchivedAt           any          `json:"archived_at"`
	Pinned               bool         `json:"pinned"`
	PinnedAt             any          `json:"pinned_at"`
	PinnedBy             *string      `json:"pinned_by"`
	Author               string       `json:"author"`
	AuthorRole           any          `json:"author_role"`
	ThreadState          string       `json:"thread_state"`
	CreatedAt            string       `json:"created_at"`
	VersionMax           int          `json:"version_max"`
	Resuming             bool         `json:"resuming"`
	PreviewAttachmentIDs []int64      `json:"preview_attachment_ids"`
	Excerpt              string       `json:"excerpt"`
	HasImages            bool         `json:"has_images"`
	HasText              bool         `json:"has_text"`
	HasFiles             bool         `json:"has_files"`
	Spaces               *[]string    `json:"spaces,omitempty"`
	AllSpaces            *bool        `json:"all_spaces,omitempty"`
	ContextProjects      *[]string    `json:"context_projects,omitempty"`
}
