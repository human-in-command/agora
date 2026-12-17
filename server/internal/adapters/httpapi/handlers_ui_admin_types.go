package httpapi

// uiAdminPreset is one preset row, as returned by the admin preset endpoints.
type uiAdminPreset struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Place     string `json:"place"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// uiAdminPresetsListResponse is the preset list answer; NextCursor is always null.
type uiAdminPresetsListResponse struct {
	Items      []uiAdminPreset `json:"items"`
	Total      int             `json:"total"`
	HasMore    bool            `json:"has_more"`
	NextCursor any             `json:"next_cursor"`
}

// uiAdminEnrollmentsResponse is the enrollments list answer; NextCursor is
// always null.
type uiAdminEnrollmentsResponse struct {
	Items      []enrollmentJSON `json:"items"`
	Total      int              `json:"total"`
	HasMore    bool             `json:"has_more"`
	NextCursor any              `json:"next_cursor"`
}

// uiAdminPresetDeleteResponse answers a preset deletion; deleted and removed
// both carry the id, as the former map did.
type uiAdminPresetDeleteResponse struct {
	Deleted int64 `json:"deleted"`
	Removed int64 `json:"removed"`
	Ok      bool  `json:"ok"`
}
