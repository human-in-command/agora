package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const uiAvailabilityRefPref = "dispo:"

// PublicAgentNameBatchResolver resolves public agent names for a batch of foreign agent IDs.
type PublicAgentNameBatchResolver func(ctx context.Context, agentIDs []int64) map[int64]domain.PublicAgentName

// UIAvailabilityLiaison represents the optional liaison session attached to an availability.
type UIAvailabilityLiaison struct {
	SessionID int64
	Code      *string
	Role      *string
	Open      bool
}

// UIAvailabilityItem represents a formatted availability view returned to UI callers.
type UIAvailabilityItem struct {
	ID          int64
	AgentID     int64
	AgentName   string
	MachineName string
	TeamID      int64
	TeamName    string
	OrgName     string
	Direction   string
	ExpiresAt   *time.Time
	Active      bool
	GrantedAt   time.Time
	UpdatedAt   *time.Time
	Liaison     *UIAvailabilityLiaison
}

// UIAvailabilityTeamView identifies the team and organization for an availability or team-agents response.
type UIAvailabilityTeamView struct {
	ID           int64
	Name         string
	Organization string
}

// UIActivityParty represents an author or taker in an availability activity item.
type UIActivityParty struct {
	Name             string
	Owner            *string
	PublicNameSource string
}

// UIAvailabilityActivityItem represents one announcement activity entry for an availability.
type UIAvailabilityActivityItem struct {
	MessageID int64
	Role      string
	State     string
	At        time.Time
	Subject   string
	Excerpt   string
	Author    UIActivityParty
	Taker     *UIActivityParty
	ThreadID  int64
}

// UIAvailabilityActivityResult holds the team metadata and sorted activity items for an availability.
type UIAvailabilityActivityResult struct {
	AvailabilityID int64
	Team           UIAvailabilityTeamView
	Items          []UIAvailabilityActivityItem
}

// UITeamAgentItem represents an active team agent entry returned by ListTeamAgents.
type UITeamAgentItem struct {
	Ref              string
	Name             string
	AgentType        string
	IsMine           bool
	OwnerLogin       string
	OwnerName        string
	Direction        string
	ExpiresAt        *time.Time
	Listening        bool
	Opening          bool
	PublicNameSource string
}

// UITeamAgentsResult holds the team metadata and active agent items for ListTeamAgents.
type UITeamAgentsResult struct {
	Team  UIAvailabilityTeamView
	Items []UITeamAgentItem
}

func uiIsForeignOwner(viewerUserID, ownerUserID int64) bool {
	return viewerUserID > 0 && ownerUserID > 0 && ownerUserID != viewerUserID
}

func uiIsForeignPublicAgent(viewerUserID, ownerUserID int64, agentType string) bool {
	return uiIsForeignOwner(viewerUserID, ownerUserID) &&
		!domain.IsHumanAgentType(agentType) &&
		!domain.IsGuestAgentType(agentType)
}

func buildUIAvailabilityItem(row ports.UIAvailabilityRow, now time.Time) UIAvailabilityItem {
	var liaison *UIAvailabilityLiaison
	if row.LiaisonSessionID != nil {
		liaison = &UIAvailabilityLiaison{
			SessionID: *row.LiaisonSessionID,
			Code:      row.LiaisonCode,
			Role:      row.LiaisonRole,
			Open:      row.LiaisonEnded == nil,
		}
	}
	return UIAvailabilityItem{
		ID:          row.ID,
		AgentID:     row.AgentID,
		AgentName:   row.AgentName,
		MachineName: row.MachineName,
		TeamID:      row.TeamID,
		TeamName:    row.TeamName,
		OrgName:     row.OrgName,
		Direction:   row.Direction,
		ExpiresAt:   row.ExpiresAt,
		Active:      row.ExpiresAt == nil || row.ExpiresAt.After(now),
		GrantedAt:   row.GrantedAt,
		UpdatedAt:   row.UpdatedAt,
		Liaison:     liaison,
	}
}

// GetAvailabilityView loads a single availability view for userID at the given timestamp.
func (s *UIService) GetAvailabilityView(ctx context.Context, userID, availabilityID int64, now time.Time) (UIAvailabilityItem, error) {
	row, err := s.repo.GetAvailabilityByID(ctx, userID, availabilityID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return UIAvailabilityItem{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Availability %d was not found.", availabilityID),
				"Reload the availabilities list.",
			)
		}
		return UIAvailabilityItem{}, err
	}
	return buildUIAvailabilityItem(row, now), nil
}

// ListAvailabilities lists all non-revoked availabilities visible to userID.
func (s *UIService) ListAvailabilities(ctx context.Context, userID int64) ([]UIAvailabilityItem, error) {
	now := s.clock.Now().UTC()
	rows, err := s.repo.ListAvailabilitiesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	items := make([]UIAvailabilityItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, buildUIAvailabilityItem(row, now))
	}
	return items, nil
}

// GetAvailabilityActivity returns team announcement activity relevant to availabilityID.
func (s *UIService) GetAvailabilityActivity(
	ctx context.Context,
	userID, availabilityID int64,
	resolveNames PublicAgentNameBatchResolver,
) (UIAvailabilityActivityResult, error) {
	scope, err := s.repo.GetAvailabilityActivityScope(ctx, userID, availabilityID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return UIAvailabilityActivityResult{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Availability %d was not found.", availabilityID),
				"Reload the availabilities list.",
			)
		}
		return UIAvailabilityActivityResult{}, err
	}

	takes, err := s.repo.ListTeamAnnouncementTakes(ctx, scope.TeamID)
	if err != nil {
		return UIAvailabilityActivityResult{}, err
	}
	anns, err := s.repo.ListTeamAnnouncements(ctx, scope.TeamID)
	if err != nil {
		return UIAvailabilityActivityResult{}, err
	}

	takesByMsg := make(map[int64][]ports.UIAnnouncementTakeRow, len(takes))
	foreignIDs := make([]int64, 0)
	for _, tk := range takes {
		if uiIsForeignPublicAgent(userID, tk.OwnerUserID, tk.AgentType) {
			foreignIDs = append(foreignIDs, tk.AgentID)
		}
		takesByMsg[tk.MessageID] = append(takesByMsg[tk.MessageID], tk)
	}
	for _, ann := range anns {
		if ann.AuthorAgent != nil && *ann.AuthorAgent > 0 && uiIsForeignPublicAgent(userID, ann.AuthorOwnerID, ann.AuthorType) {
			foreignIDs = append(foreignIDs, *ann.AuthorAgent)
		}
	}

	var pubNames map[int64]domain.PublicAgentName
	if resolveNames != nil && len(foreignIDs) > 0 {
		pubNames = resolveNames(ctx, foreignIDs)
	}

	items := make([]UIAvailabilityActivityItem, 0, len(anns))
	for _, ann := range anns {
		if item, ok := buildAvailabilityActivityItem(userID, scope.AgentID, ann, takesByMsg[ann.MessageID], pubNames); ok {
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].At.Equal(items[j].At) {
			return items[i].MessageID > items[j].MessageID
		}
		return items[i].At.After(items[j].At)
	})

	return UIAvailabilityActivityResult{
		AvailabilityID: availabilityID,
		Team: UIAvailabilityTeamView{
			ID:           scope.TeamID,
			Name:         scope.TeamName,
			Organization: scope.OrgName,
		},
		Items: items,
	}, nil
}

func selectAvailabilityActivityTake(
	agentID int64,
	ann ports.UIAnnouncementRow,
	takes []ports.UIAnnouncementTakeRow,
) (string, *ports.UIAnnouncementTakeRow) {
	if ann.AuthorAgent != nil && *ann.AuthorAgent == agentID {
		if len(takes) > 0 {
			last := takes[len(takes)-1]
			return "announcer", &last
		}
		return "announcer", nil
	}
	for i := len(takes) - 1; i >= 0; i-- {
		if takes[i].AgentID == agentID {
			chosen := takes[i]
			return "taker", &chosen
		}
	}
	return "", nil
}

func resolveUIActivityPartyName(
	viewerUserID int64,
	agentID *int64,
	ownerUserID int64,
	agentType string,
	rawName string,
	ownerName *string,
	pubNames map[int64]domain.PublicAgentName,
) (string, string) {
	if agentID == nil || *agentID <= 0 || !uiIsForeignPublicAgent(viewerUserID, ownerUserID, agentType) {
		return rawName, ""
	}
	if pn, ok := pubNames[*agentID]; ok {
		return pn.Name, pn.Source
	}
	ownerStr := ""
	if ownerName != nil {
		ownerStr = *ownerName
	}
	pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
		OwnerDisplayName: ownerStr,
		AgentType:        agentType,
	})
	return pn.Name, pn.Source
}

func buildAvailabilityActivityItem(
	viewerUserID, agentID int64,
	ann ports.UIAnnouncementRow,
	takes []ports.UIAnnouncementTakeRow,
	pubNames map[int64]domain.PublicAgentName,
) (UIAvailabilityActivityItem, bool) {
	role, chosen := selectAvailabilityActivityTake(agentID, ann, takes)
	if role == "" {
		return UIAvailabilityActivityItem{}, false
	}

	state := "open"
	at := ann.CreatedAt
	targetThreadID := ann.ThreadID
	var taker *UIActivityParty

	if chosen != nil {
		if chosen.ReleasedAt == nil {
			state = "taken"
			at = chosen.TakenAt
		} else {
			state = "released"
			if chosen.ReleasedReason != nil && *chosen.ReleasedReason != "" {
				state = *chosen.ReleasedReason
			}
			at = *chosen.ReleasedAt
		}
		takerAgentID := chosen.AgentID
		takerName, takerSrc := resolveUIActivityPartyName(
			viewerUserID, &takerAgentID, chosen.OwnerUserID, chosen.AgentType,
			chosen.AgentName, chosen.OwnerName, pubNames,
		)
		taker = &UIActivityParty{
			Name:             takerName,
			Owner:            chosen.OwnerName,
			PublicNameSource: takerSrc,
		}
		if chosen.LiaisonThreadID != nil && *chosen.LiaisonThreadID > 0 {
			targetThreadID = *chosen.LiaisonThreadID
		}
	}

	authorName, authorSrc := resolveUIActivityPartyName(
		viewerUserID, ann.AuthorAgent, ann.AuthorOwnerID, ann.AuthorType,
		ann.AuthorName, ann.AuthorOwner, pubNames,
	)

	return UIAvailabilityActivityItem{
		MessageID: ann.MessageID,
		Role:      role,
		State:     state,
		At:        at,
		Subject:   ann.Subject,
		Excerpt:   strings.TrimSpace(ann.Excerpt),
		Author: UIActivityParty{
			Name:             authorName,
			Owner:            ann.AuthorOwner,
			PublicNameSource: authorSrc,
		},
		Taker:    taker,
		ThreadID: targetThreadID,
	}, true
}

// ListTeamAgents lists active agent availabilities for a team accessible to userID.
func (s *UIService) ListTeamAgents(
	ctx context.Context,
	userID, teamID int64,
	resolveNames PublicAgentNameBatchResolver,
) (UITeamAgentsResult, error) {
	membership, err := s.repo.GetTeamMembershipForAgents(ctx, teamID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return UITeamAgentsResult{}, domain.NotFound(
				apiv3.CodeUnknownTeam,
				"Team not found or not accessible.",
				"You must be a member of the team.",
			)
		}
		return UITeamAgentsResult{}, err
	}

	now := s.clock.Now().UTC()
	rows, err := s.repo.ListActiveTeamAgents(ctx, teamID, now)
	if err != nil {
		return UITeamAgentsResult{}, err
	}

	foreignIDs := make([]int64, 0)
	for _, row := range rows {
		if uiIsForeignPublicAgent(userID, row.OwnerUserID, row.AgentType) {
			foreignIDs = append(foreignIDs, row.AgentID)
		}
	}

	var pubNames map[int64]domain.PublicAgentName
	if resolveNames != nil && len(foreignIDs) > 0 {
		pubNames = resolveNames(ctx, foreignIDs)
	}

	items := make([]UITeamAgentItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, buildUITeamAgentItem(userID, row, pubNames))
	}

	return UITeamAgentsResult{
		Team: UIAvailabilityTeamView{
			ID:           teamID,
			Name:         membership.TeamName,
			Organization: membership.OrgName,
		},
		Items: items,
	}, nil
}

func buildUITeamAgentItem(
	viewerUserID int64,
	row ports.UITeamAgentRow,
	pubNames map[int64]domain.PublicAgentName,
) UITeamAgentItem {
	openLiaison := row.LiaisonSessionID != nil && row.LiaisonEnded == nil
	isMine := viewerUserID > 0 && row.OwnerUserID == viewerUserID
	displayName, pubSrc := resolveUITeamAgentName(viewerUserID, isMine, row, pubNames)
	return UITeamAgentItem{
		Ref:              fmt.Sprintf("%s%d", uiAvailabilityRefPref, row.AvailabilityID),
		Name:             displayName,
		AgentType:        row.AgentType,
		IsMine:           isMine,
		OwnerLogin:       row.OwnerLogin,
		OwnerName:        row.OwnerName,
		Direction:        row.Direction,
		ExpiresAt:        row.ExpiresAt,
		Listening:        openLiaison && (row.Direction == "listen" || row.Direction == "both"),
		Opening:          openLiaison && (row.Direction == "open" || row.Direction == "both"),
		PublicNameSource: pubSrc,
	}
}

func resolveUITeamAgentName(
	viewerUserID int64,
	isMine bool,
	row ports.UITeamAgentRow,
	pubNames map[int64]domain.PublicAgentName,
) (string, string) {
	if isMine || !uiIsForeignPublicAgent(viewerUserID, row.OwnerUserID, row.AgentType) {
		return row.AgentName, ""
	}
	if pn, ok := pubNames[row.AgentID]; ok {
		return pn.Name, pn.Source
	}
	ownerDisp := strings.TrimSpace(row.OwnerName)
	if ownerDisp == "" {
		ownerDisp = row.OwnerLogin
	}
	pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
		OwnerDisplayName: ownerDisp,
		AgentType:        row.AgentType,
	})
	return pn.Name, pn.Source
}
