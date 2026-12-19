package httpapi

// uiPeopleMe is the "me" block of GET /api/v3/ui/people (all keys always present).
type uiPeopleMe struct {
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
}

// uiPeopleResponse is the top-level GET /api/v3/ui/people payload. Me is a
// pointer: nil when no UI profile answered, which still encodes to null.
type uiPeopleResponse struct {
	Me            *uiPeopleMe        `json:"me"`
	PlatformAdmin bool               `json:"platform_admin"`
	Roles         []string           `json:"roles"`
	Organizations []uiPeopleOrgEntry `json:"organizations"`
}

// uiPeopleOrgEntry is one entry of "organizations": an organization the caller
// belongs to (uiPeopleOrg) or, for the platform admin, one reduced to its counts
// (uiPeopleOrgAdmin). Its unexported method closes the list to this package, so
// the generated screen types read it as the union of both.
type uiPeopleOrgEntry interface{ peopleOrgEntry() }

func (uiPeopleOrg) peopleOrgEntry()      {}
func (uiPeopleOrgAdmin) peopleOrgEntry() {}

// uiPeopleOrg is one organization the caller belongs to. All slices are
// always present, [] when empty.
type uiPeopleOrg struct {
	ID          int64                `json:"id"`
	Name        string               `json:"name"`
	State       string               `json:"state"`
	MyRole      string               `json:"my_role"`
	CanManage   bool                 `json:"can_manage"`
	Members     []uiPeopleMember     `json:"members"`
	Teams       []uiPeopleTeam       `json:"teams"`
	Invitations []uiPeopleInvitation `json:"invitations"`
	Former      []uiPeopleFormer     `json:"former"`
	Suspended   []uiPeopleFormer     `json:"suspended"`
}

// uiPeopleOrgAdmin is an organization the platform admin does not belong to,
// reduced to its counts; my_role is always null.
type uiPeopleOrgAdmin struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	MyRole      *string `json:"my_role"`
	CanManage   bool    `json:"can_manage"`
	MemberCount int64   `json:"member_count"`
	TeamCount   int64   `json:"team_count"`
}

// uiPeopleMember is one member row of a People organization.
type uiPeopleMember struct {
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	State       string `json:"state"`
	Role        string `json:"role"`
	Since       string `json:"since"`
	IsMe        bool   `json:"is_me"`
}

// uiPeopleTeam is one team of a People organization. IsDefault stays an
// untyped 0/1 on the wire: the context filter's bool assertion never
// matched the production int payload, and it must keep not matching.
type uiPeopleTeam struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	IsDefault   any      `json:"is_default"`
	ThreadCount int64    `json:"thread_count"`
	ContextTags []string `json:"context_tags"`
	Members     []string `json:"members"`
	CreatedAt   string   `json:"created_at"`
}

// uiPeopleInvitation is one invitation of a People organization. used_at,
// revoked_at, created_by and used_by are null when unset (anonymized).
type uiPeopleInvitation struct {
	ID        int64   `json:"id"`
	TeamID    *int64  `json:"team_id"`
	Team      string  `json:"team"`
	Role      string  `json:"role"`
	Label     string  `json:"label"`
	Email     string  `json:"email"`
	CreatedAt string  `json:"created_at"`
	ExpiresAt string  `json:"expires_at"`
	UsedAt    *string `json:"used_at"`
	RevokedAt *string `json:"revoked_at"`
	State     string  `json:"state"`
	CreatedBy *string `json:"created_by"`
	UsedBy    *string `json:"used_by"`
}

// uiPeopleFormer is an account that arrived through an invitation of the
// organization and is no longer a member.
type uiPeopleFormer struct {
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	State       string `json:"state"`
	Elsewhere   bool   `json:"elsewhere"`
}
