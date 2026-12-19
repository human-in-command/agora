package httpapi

import (
	"encoding/json"
	"strconv"

	"odea/server/internal/domain"
)

// Wire shapes of the permission cards shown by For You and by the thread
// permission banner. Fields follow the sorted JSON names, the order the former
// map encoder used. The derived spaces are present only once For You has
// tagged the card.

// permissionRequestCard is an open permission request of a session.
type permissionRequestCard struct {
	*forYouSpaces
	AgentType        *string  `json:"agent_type"`
	Command          string   `json:"command"`
	CommandTruncated bool     `json:"command_truncated"`
	Description      *string  `json:"description"`
	ExpiresOn        *string  `json:"expires_on"`
	Handle           string   `json:"handle"`
	ID               int64    `json:"id"`
	Input            string   `json:"input"`
	InputSHA256      *string  `json:"input_sha256"`
	InputTruncated   bool     `json:"input_truncated"`
	Kind             string   `json:"kind"`
	Machine          string   `json:"machine"`
	Options          []string `json:"options"`
	Repo             *string  `json:"repo"`
	RequestID        string   `json:"request_id"`
	RequestedOn      string   `json:"requested_on"`
	SessionCode      string   `json:"session_code"`
	SessionID        int64    `json:"session_id"`
	SessionRole      *string  `json:"session_role"`
	Since            string   `json:"since"`
	State            string   `json:"state"`
	Tool             *string  `json:"tool"`
	Type             string   `json:"type"`
}

// permissionWaitCard is a session blocked on a permission: from its wait
// action (source "action") or read from live activity (source "activity").
type permissionWaitCard struct {
	*forYouSpaces
	AgentType   *string          `json:"agent_type"`
	Description *string          `json:"description"`
	Handle      string           `json:"handle"`
	ID          permissionWaitID `json:"id"`
	Instruction string           `json:"instruction"`
	Machine     string           `json:"machine"`
	Repo        *string          `json:"repo"`
	RequestedOn string           `json:"requested_on,omitempty"`
	Seen        bool             `json:"seen"`
	SessionCode string           `json:"session_code"`
	SessionID   int64            `json:"session_id"`
	SessionRole *string          `json:"session_role"`
	Since       string           `json:"since"`
	Source      string           `json:"source"`
	Tool        *string          `json:"tool"`
	Type        string           `json:"type"`
}

// permissionWaitID is the number of the wait action, or "activity-<session>"
// for a wait read from live activity, which has no action.
type permissionWaitID struct {
	action          int64
	activitySession int64
}

func (id permissionWaitID) MarshalJSON() ([]byte, error) {
	if id.activitySession != 0 {
		return json.Marshal("activity-" + strconv.FormatInt(id.activitySession, 10))
	}
	return json.Marshal(id.action)
}

// permissionCard is one card of the permission lists: exactly one of the two
// shapes is set.
type permissionCard struct {
	request *permissionRequestCard
	wait    *permissionWaitCard
}

// WebContractType declares the TypeScript shape MarshalJSON writes.
func (permissionCard) WebContractType() string { return "PermissionRequestCard | PermissionWaitCard" }

func (c permissionCard) MarshalJSON() ([]byte, error) {
	if c.wait != nil {
		return json.Marshal(c.wait)
	}
	return json.Marshal(c.request)
}

func (c permissionCard) sessionID() int64 {
	if c.wait != nil {
		return c.wait.SessionID
	}
	return c.request.SessionID
}

func (c permissionCard) since() string {
	if c.wait != nil {
		return c.wait.Since
	}
	return c.request.Since
}

func (c permissionCard) spaces() *forYouSpaces {
	if c.wait != nil {
		return c.wait.forYouSpaces
	}
	return c.request.forYouSpaces
}

func (c permissionCard) spaceSet() domain.SpaceSet {
	if s := c.spaces(); s != nil {
		return s.spaceSet()
	}
	return domain.SpaceSet{}
}

func (c *permissionCard) setSpaces(set domain.SpaceSet) {
	spaces := &forYouSpaces{}
	spaces.setSpaces(set)
	if c.wait != nil {
		c.wait.forYouSpaces = spaces
		return
	}
	c.request.forYouSpaces = spaces
}
