package httpapi

// uiPreset is one preset row, as returned by the preset endpoints.
type uiPreset struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Place     string `json:"place"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// uiPresetsListResponse is the preset list answer; NextCursor is always null.
type uiPresetsListResponse struct {
	Items      []uiPreset `json:"items"`
	Total      int        `json:"total"`
	HasMore    bool       `json:"has_more"`
	NextCursor any        `json:"next_cursor"`
}

// uiPresetDeleteResponse answers a preset deletion; deleted and removed both
// carry the id, as the former map did.
type uiPresetDeleteResponse struct {
	Deleted int64 `json:"deleted"`
	Removed int64 `json:"removed"`
	Ok      bool  `json:"ok"`
}
