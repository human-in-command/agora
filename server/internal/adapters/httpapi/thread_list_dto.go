package httpapi

import (
	"strings"
	"time"

	"agora/server/internal/domain"
)

// threadListItemResponse is one thread of the thread list on the wire. Fields
// follow the sorted JSON names, the order the former map encoder used. The
// context fields (spaces, all_spaces, context_projects, awaits_me, my_wakeup)
// are filled after the item is built, once the contexts are loaded.
type threadListItemResponse struct {
	Access               string                          `json:"access"`
	AllSpaces            bool                            `json:"all_spaces"`
	AwaitsMe             bool                            `json:"awaits_me"`
	BackgroundJobAgents  []string                        `json:"background_job_agents"`
	ContextProjects      []string                        `json:"context_projects"`
	CreatedAt            string                          `json:"created_at"`
	CreatedBy            map[string]any                  `json:"created_by"`
	Dimmed               bool                            `json:"dimmed"`
	Entry                string                          `json:"entry"`
	Goal                 *string                         `json:"goal"`
	GoalDate             *string                         `json:"goal_date"`
	GoalMessagesSince    int                             `json:"goal_messages_since"`
	GoalReviewedAt       *string                         `json:"goal_reviewed_at"`
	GoalReviewedBy       *string                         `json:"goal_reviewed_by"`
	GoalStale            bool                            `json:"goal_stale"`
	HasBackgroundJob     bool                            `json:"has_background_job"`
	HasWorkingAgent      bool                            `json:"has_working_agent"`
	ID                   int64                           `json:"id"`
	LastActivityAt       string                          `json:"last_activity_at"`
	LastDeparture        *string                         `json:"last_departure"`
	LastMessageAuthor    *string                         `json:"last_message_author"`
	LastMessageID        *int64                          `json:"last_message_id"`
	LastMessageKind      *string                         `json:"last_message_kind"`
	LastMessageSilent    bool                            `json:"last_message_silent"`
	LastVisibleMessageID *int64                          `json:"last_visible_message_id"`
	Mandate              threadMandateResponse           `json:"mandate"`
	Mark                 *threadMarkResponse             `json:"mark"`
	MeParticipant        bool                            `json:"me_participant"`
	MessagesCount        int                             `json:"messages_count"`
	MyWakeup             bool                            `json:"my_wakeup"`
	NextWakeup           *threadNextWakeupResponse       `json:"next_wakeup"`
	OpenRequests         int                             `json:"open_requests"`
	Participant          bool                            `json:"participant"`
	Participants         []threadListParticipantResponse `json:"participants"`
	ParticipantsCount    int                             `json:"participants_count"`
	Pinned               bool                            `json:"pinned"`
	RefersTo             *int64                          `json:"refers_to"`
	Scope                string                          `json:"scope"`
	Spaces               []string                        `json:"spaces"`
	State                string                          `json:"state"`
	Subject              string                          `json:"subject"`
	Team                 *threadTeamResponse             `json:"team"`
	TeamVisibility       *string                         `json:"team_visibility"`
	Tier                 string                          `json:"tier"`
	Type                 string                          `json:"type"`
	WorkingAgents        []string                        `json:"working_agents"`
	WorkingVia           *string                         `json:"working_via"`
}

// threadMandateResponse is the mandate of a thread; holder is always null.
type threadMandateResponse struct {
	Holder *string `json:"holder"`
	Mode   string  `json:"mode"`
}

// threadMarkResponse is the pin or mark the viewer set on a thread.
type threadMarkResponse struct {
	Kind  string  `json:"kind"`
	Note  *string `json:"note"`
	Since string  `json:"since"`
}

// threadNextWakeupResponse is the next active wakeup of a thread.
type threadNextWakeupResponse struct {
	At        string `json:"at"`
	Body      string `json:"body"`
	Recurring bool   `json:"recurring"`
}

// threadListParticipantResponse is one participant of a thread in the list.
// The fields from display_name to ref only appear for a foreign agent, and
// account_label, model, provider and tool_account_id only for an own session.
type threadListParticipantResponse struct {
	AccountLabel     string  `json:"account_label,omitempty"`
	AgentType        string  `json:"agent_type"`
	DisplayName      *string `json:"display_name,omitempty"`
	External         bool    `json:"external,omitempty"`
	Externe          bool    `json:"externe,omitempty"`
	Handle           *string `json:"handle"`
	Machine          *string `json:"machine"`
	Messages         int     `json:"messages"`
	Model            string  `json:"model,omitempty"`
	Name             string  `json:"name"`
	OwnerDisplayName string  `json:"owner_display_name,omitempty"`
	Presence         *string `json:"presence"`
	PresenceAt       *string `json:"presence_at"`
	PresenceNote     *string `json:"presence_note"`
	Provider         string  `json:"provider,omitempty"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
	Ref              string  `json:"ref,omitempty"`
	Repo             *string `json:"repo"`
	Role             string  `json:"role"`
	SessionCode      *string `json:"session_code"`
	SessionID        *int64  `json:"session_id"`
	SessionRole      *string `json:"session_role"`
	ToolAccountID    *int64  `json:"tool_account_id,omitempty"`
}

// threadListParticipantToJSON renders one participant for the viewer: a
// foreign owner's machine and repo are hidden, and a foreign agent shows only
// its public name. handle is the participant's resolved handle; si is the
// runtime row of its session, nil when it has none.
func threadListParticipantToJSON(viewerUserID int64, p domain.ThreadParticipant, handle string, ident agentIdentityRow, si *sessionRuntimeRow, messages int) threadListParticipantResponse {
	repo := ident.Repo
	if repo == "" {
		repo = "aucun"
	}
	var sCode, sRole, presVal, presNote, presAt *string
	if si != nil {
		sCode = nullableStrPtr(si.code)
		sRole = nullableStrPtr(si.role)
		if si.presence != nil {
			presVal = nullableStrPtr(si.presence.Presence)
			presNote = nullableStrPtr(si.presence.PresenceNote)
			presAt = nullableTimeStr(si.presence.PresenceAt)
		}
	}
	partOwnerID := ident.OwnerUserID
	if partOwnerID == 0 {
		partOwnerID = p.OwnerUserID
	}
	isForeign := isForeignOwner(viewerUserID, partOwnerID)
	foreignAgent := isForeign && !isHumanAgentType(p.AgentType) && !isHumanAgentType(ident.AgentType)
	partName := p.AgentName
	if ident.Name != "" {
		partName = ident.Name
	}
	handleVal, machineVal, repoVal := &handle, &p.MachineName, &repo
	if isForeign {
		machineVal, repoVal = nil, nil
	}
	if foreignAgent {
		handleVal, sCode, presNote = nil, nil, nil
		partName = ident.publicNameForForeign()
	}
	item := threadListParticipantResponse{
		AgentType:    formatAgentTypeV3(p.AgentType),
		Handle:       handleVal,
		Machine:      machineVal,
		Messages:     messages,
		Name:         partName,
		Presence:     presVal,
		PresenceAt:   presAt,
		PresenceNote: presNote,
		Repo:         repoVal,
		Role:         p.Role,
		SessionCode:  sCode,
		SessionID:    p.SessionID,
		SessionRole:  sRole,
	}
	if foreignAgent {
		item.DisplayName = &partName
		item.PublicNameSource = ptrOf(ident.publicNameSourceForForeign())
		item.OwnerDisplayName = ident.OwnerDisplayName
		item.Ref = ident.publicRefForForeign()
		item.External = true
		item.Externe = true
	}
	if !foreignAgent && si != nil {
		item.setOwnedSessionQuadruplet(si.toolAccountID, si.provider, si.accountLabel, si.model)
	}
	return item
}

// setOwnedSessionQuadruplet is the typed twin of applyOwnedSessionQuadruplet
// for an own session: a blank value stays absent.
func (p *threadListParticipantResponse) setOwnedSessionQuadruplet(toolAccountID *int64, provider, accountLabel string, model *string) {
	if toolAccountID != nil && *toolAccountID > 0 {
		p.ToolAccountID = ptrOf(*toolAccountID)
	}
	p.Provider = strings.TrimSpace(provider)
	p.AccountLabel = strings.TrimSpace(accountLabel)
	if model != nil {
		p.Model = strings.TrimSpace(*model)
	}
}

// threadMarkToJSON renders the viewer's pin or mark on a thread.
func threadMarkToJSON(kind string, note *string, pinnedAt time.Time) *threadMarkResponse {
	return &threadMarkResponse{Kind: kind, Note: note, Since: pinnedAt.UTC().Format(time.RFC3339Nano)}
}
