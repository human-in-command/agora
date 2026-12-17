package httpapi

// autoHandoffSettingsResponse is the payload of GET/PUT /api/v3/ui/settings/auto-handoff.
// Every key is always present, exactly as the former map[string]any did; the two
// warm_hibernate_fallback_* fields are pointers without omitempty, so an unset value
// still renders as null (never absent).
type autoHandoffSettingsResponse struct {
	Active                        bool     `json:"active"`
	Threshold                     int      `json:"threshold"`
	OnUnavailable                 bool     `json:"on_unavailable"`
	WakeupsPaused                 bool     `json:"wakeups_paused"`
	WarmHibernateEnabled          bool     `json:"warm_hibernate_enabled"`
	WarmHibernateIdleMinutes      int      `json:"warm_hibernate_idle_minutes"`
	WarmHibernateContextMin       int      `json:"warm_hibernate_context_min"`
	WarmHibernateFallbackRequests *int     `json:"warm_hibernate_fallback_requests"`
	WarmHibernateFallbackTokens   *int64   `json:"warm_hibernate_fallback_tokens"`
	Default                       int      `json:"default"`
	Min                           int      `json:"min"`
	Max                           int      `json:"max"`
	Proposed                      []int    `json:"proposed"`
	Tools                         []string `json:"tools"`
	Today                         int64    `json:"today"`
}

// autoHandoffSettingsFallbackResponse is the same settings served from the UI profile
// when no database is attached (deps.DB == nil): it carries "enabled" alongside
// "active" and its own proposed/tools lists. All keys always present; the two
// warm_hibernate_fallback_* fields render null when unset.
type autoHandoffSettingsFallbackResponse struct {
	Active                        bool     `json:"active"`
	Enabled                       bool     `json:"enabled"`
	Threshold                     int      `json:"threshold"`
	Default                       int      `json:"default"`
	Min                           int      `json:"min"`
	Max                           int      `json:"max"`
	Proposed                      []int    `json:"proposed"`
	Tools                         []string `json:"tools"`
	Today                         int      `json:"today"`
	OnUnavailable                 bool     `json:"on_unavailable"`
	WakeupsPaused                 bool     `json:"wakeups_paused"`
	WarmHibernateEnabled          bool     `json:"warm_hibernate_enabled"`
	WarmHibernateIdleMinutes      int      `json:"warm_hibernate_idle_minutes"`
	WarmHibernateContextMin       int      `json:"warm_hibernate_context_min"`
	WarmHibernateFallbackRequests *int     `json:"warm_hibernate_fallback_requests"`
	WarmHibernateFallbackTokens   *int64   `json:"warm_hibernate_fallback_tokens"`
}

// sessionAutoHandoffResponse is the answer of PUT /api/v3/ui/sessions/{id}/auto-handoff.
type sessionAutoHandoffResponse struct {
	SessionID int64 `json:"session_id"`
	Excluded  bool  `json:"excluded"`
}
