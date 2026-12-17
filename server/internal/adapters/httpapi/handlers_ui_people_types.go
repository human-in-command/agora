package httpapi

// uiPeopleMe is the "me" block of GET /api/v3/ui/people (all keys always present).
type uiPeopleMe struct {
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
}

// uiPeopleResponse is the top-level GET /api/v3/ui/people payload. Me is a pointer:
// nil when no UI profile answered, which still encodes to null. organizations stays []map[string]any on purpose:
// the org tree is consumed as maps by filterPeopleByContext / peopleTeamIDs
// (team_context_visibility.go), retyped in a dedicated PR with pinned tests.
type uiPeopleResponse struct {
	Me            *uiPeopleMe      `json:"me"`
	PlatformAdmin bool             `json:"platform_admin"`
	Roles         []string         `json:"roles"`
	Organizations []map[string]any `json:"organizations"`
}
