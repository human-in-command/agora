package httpapi

// threadDetailResponse is a thread on the wire. Fields follow the sorted JSON
// names, the order the former map encoder used. The context fields (spaces,
// all_spaces, context_projects, awaits_me, my_wakeup) come from the thread's
// derived context.
type threadDetailResponse struct {
	Access             string                            `json:"access"`
	AccessEditable     bool                              `json:"access_editable"`
	AccessReason       *string                           `json:"access_reason"`
	AllSpaces          bool                              `json:"all_spaces"`
	ArchivedAt         *string                           `json:"archived_at"`
	AwaitsMe           bool                              `json:"awaits_me"`
	ClosedAt           *string                           `json:"closed_at"`
	ClosedBy           *string                           `json:"closed_by"`
	ClosedByCreator    *bool                             `json:"closed_by_creator"`
	ClosedReason       *string                           `json:"closed_reason"`
	Conclusion         *string                           `json:"conclusion"`
	ContextProjects    []string                          `json:"context_projects"`
	CreatedAt          string                            `json:"created_at"`
	CreatedBy          *agentIdentityResponse            `json:"created_by"`
	CreatedByMe        bool                              `json:"created_by_me"`
	Decisions          []threadDecisionResponse          `json:"decisions"`
	DecisionsTotal     int                               `json:"decisions_total"`
	EndedWakeups       []threadWakeupResponse            `json:"ended_wakeups"`
	Goal               *string                           `json:"goal"`
	GoalDate           *string                           `json:"goal_date"`
	GoalMessagesSince  int                               `json:"goal_messages_since"`
	GoalReviewedAt     *string                           `json:"goal_reviewed_at"`
	GoalReviewedBy     *string                           `json:"goal_reviewed_by"`
	GoalStale          bool                              `json:"goal_stale"`
	Guests             []threadGuestResponse             `json:"guests"`
	HumanName          *string                           `json:"human_name"`
	HumanQuote         *string                           `json:"human_quote"`
	ID                 int64                             `json:"id"`
	LastActivityAt     string                            `json:"last_activity_at"`
	LastMessageID      *int64                            `json:"last_message_id"`
	Mandate            threadDetailMandateResponse       `json:"mandate"`
	Me                 threadCallerResponse              `json:"me"`
	MeParticipant      bool                              `json:"me_participant"`
	MyWakeup           bool                              `json:"my_wakeup"`
	Participants       []threadDetailParticipantResponse `json:"participants"`
	PendingInvitations []pendingInviteResponse           `json:"pending_invitations"`
	PendingInvites     []pendingInviteResponse           `json:"pending_invites"`
	RefersTo           *int64                            `json:"refers_to"`
	ReopenedAt         *string                           `json:"reopened_at"`
	Scope              string                            `json:"scope"`
	Spaces             []string                          `json:"spaces"`
	State              string                            `json:"state"`
	Subject            string                            `json:"subject"`
	SystemMessageID    *int64                            `json:"system_message_id,omitempty"`
	Team               *threadTeamResponse               `json:"team"`
	TeamVisibility     *string                           `json:"team_visibility"`
	Tier               string                            `json:"tier"`
	Tints              threadTintsResponse               `json:"tints"`
	Type               string                            `json:"type"`
	VisibleTo          []string                          `json:"visible_to"`
	Wakeups            []threadWakeupResponse            `json:"wakeups"`
}

// threadDetailParticipantResponse is one participant of a thread. The fields
// display_name to ref only appear for a foreign agent (display_name also for
// an agent with a display name), account_label, provider and tool_account_id
// for an own session, and user_id and the last message fields for a human.
type threadDetailParticipantResponse struct {
	AccountLabel      string                          `json:"account_label,omitempty"`
	Activity          any                             `json:"activity"`
	AddedBy           *string                         `json:"added_by"`
	AgentType         string                          `json:"agent_type"`
	Answer            *sessionAnswerView              `json:"answer"`
	Capabilities      *sessionCapabilitiesSummaryJSON `json:"capabilities"`
	DisplayName       *string                         `json:"display_name,omitempty"`
	Effort            *string                         `json:"effort"`
	External          bool                            `json:"external,omitempty"`
	Externe           bool                            `json:"externe,omitempty"`
	Handle            *string                         `json:"handle"`
	Handoff           *threadHandoffResponse          `json:"handoff"`
	Hibernated        bool                            `json:"hibernated"`
	InTurn            *bool                           `json:"in_turn"`
	IsMine            bool                            `json:"is_mine"`
	JoinedAt          string                          `json:"joined_at"`
	LastMessageAt     any                             `json:"last_message_at,omitempty"`
	LastMessageSinceS any                             `json:"last_message_since_s,omitempty"`
	Launch            *string                         `json:"launch"`
	Level             any                             `json:"level"`
	Machine           *string                         `json:"machine"`
	Metrics           sessionMetricsView              `json:"metrics"`
	Model             *string                         `json:"model"`
	Name              string                          `json:"name"`
	OwnerDisplayName  string                          `json:"owner_display_name,omitempty"`
	Presence          any                             `json:"presence"`
	PresenceAt        *string                         `json:"presence_at"`
	PresenceNote      *string                         `json:"presence_note"`
	Provider          string                          `json:"provider,omitempty"`
	PublicNameSource  *string                         `json:"public_name_source,omitempty"`
	ReadsFrom         int64                           `json:"reads_from"`
	Ref               string                          `json:"ref,omitempty"`
	Repo              *string                         `json:"repo"`
	RequestedLevel    *string                         `json:"requested_level"`
	Role              string                          `json:"role"`
	SessionCode       *string                         `json:"session_code"`
	SessionEndedAt    *string                         `json:"session_ended_at"`
	SessionID         *int64                          `json:"session_id"`
	SessionRole       *string                         `json:"session_role"`
	State             any                             `json:"state"`
	TakeoverOf        *string                         `json:"takeover_of"`
	ToolAccountID     *int64                          `json:"tool_account_id,omitempty"`
	UserID            *int64                          `json:"user_id,omitempty"`
	WarningCode       *string                         `json:"warning_code"`
}

// threadWakeupResponse is one wakeup set on a thread.
type threadWakeupResponse struct {
	Body               string  `json:"body"`
	Cadence            string  `json:"cadence"`
	Days               *string `json:"days"`
	EndLabel           string  `json:"end_label"`
	EndReason          *string `json:"end_reason"`
	EndsAt             string  `json:"ends_at"`
	FinishedAt         *string `json:"finished_at"`
	FinishedLabel      any     `json:"finished_label"`
	FireCount          int     `json:"fire_count"`
	FirstAtTime        string  `json:"first_at_time"`
	IntervalSeconds    *int    `json:"interval_seconds"`
	LastAtTime         *string `json:"last_at_time"`
	LastDeliveredAt    *string `json:"last_delivered_at"`
	LastDeliveredCount *int    `json:"last_delivered_count"`
	MaxFires           int     `json:"max_fires"`
	MaxTimes           int     `json:"max_times"`
	NextAt             *string `json:"next_at"`
	NextLabel          any     `json:"next_label"`
	Number             int64   `json:"number"`
	SetBy              *string `json:"set_by"`
	SetBySession       *string `json:"set_by_session"`
	SetOn              string  `json:"set_on"`
	State              string  `json:"state"`
	ThreadID           int64   `json:"thread_id"`
	Times              int     `json:"times"`
}

// threadGuestResponse is a guest (gateway) on a thread; presence is null until it is activated.
type threadGuestResponse struct {
	ActivatedAt *string            `json:"activated_at"`
	ExpiresOn   string             `json:"expires_on"`
	History     string             `json:"history"`
	Name        string             `json:"name"`
	Permissions string             `json:"permissions"`
	Presence    *uiGatewayPresence `json:"presence"`
	SeenAt      *string            `json:"seen_at"`
	State       string             `json:"state"`
}

// pendingInviteResponse is an invitation awaiting an answer: an agent invite
// the owner decides on (owner_name to requester_handle, can_decide, a null
// expires_at) or a pending invitation (state, an expiry).
type pendingInviteResponse struct {
	Agent            string  `json:"agent"`
	CanDecide        *bool   `json:"can_decide,omitempty"`
	CreatedAt        string  `json:"created_at"`
	ExpiresAt        *string `json:"expires_at"`
	ID               int64   `json:"id"`
	OwnerName        *string `json:"owner_name,omitempty"`
	OwnerUserID      *int64  `json:"owner_user_id,omitempty"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
	RequesterHandle  *string `json:"requester_handle,omitempty"`
	State            string  `json:"state,omitempty"`
	TargetAgentID    int64   `json:"target_agent_id"`
	TargetAgentName  string  `json:"target_agent_name"`
}

// threadHandoffResponse is the hibernation handoff of a session; a foreign
// agent only shows its state.
type threadHandoffResponse struct {
	HasNote *bool   `json:"has_note,omitempty"`
	ID      *int64  `json:"id,omitempty"`
	State   string  `json:"state"`
	Trigger *string `json:"trigger,omitempty"`
}

// threadCallerResponse says whether the caller takes part in the thread, as
// which role and from which message.
type threadCallerResponse struct {
	Participant bool    `json:"participant"`
	ReadsFrom   *int64  `json:"reads_from"`
	Role        *string `json:"role"`
}

// threadDetailMandateResponse is the mandate of a thread.
type threadDetailMandateResponse struct {
	Holder *agentIdentityResponse `json:"holder"`
	Mode   string                 `json:"mode"`
	Since  *string                `json:"since"`
}

// threadTintsResponse is the colour slots of the repos of a thread; takeovers is always empty.
type threadTintsResponse struct {
	Colors    map[string]string   `json:"colors"`
	Slots     map[string]int      `json:"slots"`
	Takeovers map[string]struct{} `json:"takeovers"`
}
