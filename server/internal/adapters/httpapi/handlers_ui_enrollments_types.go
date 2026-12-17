package httpapi

// uiEnrollmentsResponse is the enrollments list answer; NextCursor is
// always null, Items is [] when empty.
type uiEnrollmentsResponse struct {
	Items      []enrollmentJSON `json:"items"`
	Total      int              `json:"total"`
	HasMore    bool             `json:"has_more"`
	NextCursor any              `json:"next_cursor"`
}
