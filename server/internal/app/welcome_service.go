package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// WelcomeOptions controls rendering options for GetWelcomeWithOptions.
type WelcomeOptions struct {
	Short   bool
	Access  string // "api" | "command"
	BaseURL string
}

// WelcomeSheet holds the structured and rendered welcome payload for a session.
type WelcomeSheet struct {
	Session domain.SessionDetail
	Data    domain.WelcomeData
	Text    string
	Launch  *ports.WelcomeLaunchAction // the launch this session answers, if any
}

// GetWelcome builds the welcome sheet for an active session using default API options.
func (s *SessionService) GetWelcome(ctx context.Context, actor domain.Actor, sessionID int64) (WelcomeSheet, error) {
	return s.GetWelcomeWithOptions(ctx, actor, sessionID, WelcomeOptions{})
}

// GetWelcomeWithOptions builds the full welcome sheet with parity to Python's
// services/welcome.py + presentation/welcome_sheet.py.
func (s *SessionService) GetWelcomeWithOptions(ctx context.Context, actor domain.Actor, sessionID int64, opts WelcomeOptions) (WelcomeSheet, error) {
	detail, err := s.loadWelcomeSession(ctx, actor, sessionID)
	if err != nil {
		return WelcomeSheet{}, err
	}
	access, baseURL := normalizeWelcomeAccess(opts)
	now := s.clock.Now().UTC()
	data := s.welcomeBaseData(detail, opts, access, baseURL)
	s.applyWelcomeSessionPresence(ctx, detail.ID, &data)
	extras, err := s.sessions.GetWelcomeSessionExtras(ctx, detail.ID)
	if err != nil {
		return WelcomeSheet{}, err
	}
	s.applyWelcomeExtras(detail, extras, now, &data)
	// Origin (_birth).
	launchAct, err := s.sessions.GetAttachedLaunchAction(ctx, detail.ID, detail.AgentID)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.Birth = buildWelcomeBirth(launchAct, extras, detail.RelaunchState)
	s.applyWelcomeBirthTaskContract(launchAct, &data)
	if err := s.applyWelcomeInstallationCapabilities(ctx, detail, extras, &data); err != nil {
		return WelcomeSheet{}, err
	}
	if err := s.applyWelcomeTail(ctx, actor, detail, &data, extras, now); err != nil {
		return WelcomeSheet{}, err
	}
	text := domain.RenderWelcomeSheet(data, now)
	return WelcomeSheet{
		Session: detail,
		Data:    data,
		Text:    text,
		Launch:  launchAct,
	}, nil
}

func (s *SessionService) loadWelcomeSession(ctx context.Context, actor domain.Actor, sessionID int64) (domain.SessionDetail, error) {
	detail, err := s.GetSession(ctx, actor, sessionID)
	if err != nil {
		return domain.SessionDetail{}, err
	}
	if actor.Kind == domain.ActorSession && actor.SessionID != sessionID {
		return domain.SessionDetail{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"A session may only read its own welcome sheet.",
			"Target your own session identifier.",
		)
	}
	return detail, nil
}

func normalizeWelcomeAccess(opts WelcomeOptions) (string, string) {
	access := strings.ToLower(strings.TrimSpace(opts.Access))
	switch access {
	case "command", "commande":
		access = "command"
	default:
		access = "api"
	}
	return access, strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
}

func (s *SessionService) welcomeBaseData(detail domain.SessionDetail, opts WelcomeOptions, access, baseURL string) domain.WelcomeData {
	var rolePtr *string
	if detail.Role != "" {
		r := detail.Role
		rolePtr = &r
	}
	data := domain.WelcomeData{
		Location: s.location,
		Lang:     "en",
		Identity: domain.WelcomeIdentity{
			Handle:      detail.Handle(),
			Name:        detail.AgentName,
			Machine:     detail.MachineName,
			AgentType:   detail.AgentType,
			Repo:        detail.Repo,
			SessionID:   detail.ID,
			SessionCode: detail.Code,
			SessionRole: rolePtr,
		},
		Session: domain.WelcomeSessionInfo{
			ID:            detail.ID,
			Code:          detail.Code,
			Role:          rolePtr,
			WakeMode:      detail.WakeMode,
			EffectiveMode: "poll",
			Adapter:       detail.Adapter,
			StartedAt:     detail.StartedAt,
			RelaunchState: detail.RelaunchState,
		},
		Birth:       domain.WelcomeBirth{Kind: "manual"},
		Invitations: []domain.WelcomeInvitation{},
		Threads: domain.WelcomeThreads{
			Items:  []domain.WelcomeFreshThread{},
			Others: []domain.WelcomeCompactThread{},
			Unread: []domain.WelcomeCompactThread{},
		},
		Requests: domain.WelcomeRequests{
			Items: []domain.WelcomeRequestItem{},
		},
		Breadcrumbs: domain.WelcomeBreadcrumbs{
			Items: []domain.WelcomeBreadcrumbItem{},
		},
		Stale:                 []domain.WelcomeStaleItem{},
		Gaps:                  domain.WelcomeGaps{Tool: detail.AgentType, Items: []domain.WelcomeGapItem{}},
		SharedExternalThreads: []int64{},
		ClientZDRThreads:      []int64{},
		Rules:                 domain.WelcomeSheetRules(),
		BaseRules:             domain.WelcomeBaseRules(),
		Short:                 opts.Short,
		Access:                access,
		BaseURL:               baseURL,
	}
	if len(detail.TaskContract) > 0 {
		if tc, tcErr := domain.ParseTaskContractJSON(detail.TaskContract); tcErr == nil {
			data.TaskContract = &tc
		}
	}
	if !opts.Short && access == "command" {
		data.Commands = domain.WelcomeMainCommands()
	}
	return data
}

func (s *SessionService) applyWelcomeSessionPresence(ctx context.Context, sessionID int64, data *domain.WelcomeData) {
	// Read explicitly declared presence from EphemeralStore when available.
	if s.ephemeral == nil {
		return
	}
	cur, err := s.ephemeral.GetPresence(ctx, sessionID)
	if err != nil || cur == nil || cur.Presence == "" || cur.PresenceAt == nil {
		return
	}
	p := cur.Presence
	data.Session.Presence = &p
	data.Session.PresenceAt = cur.PresenceAt
	if cur.PresenceNote != "" {
		n := cur.PresenceNote
		data.Session.PresenceNote = &n
	}
}

func (s *SessionService) applyWelcomeExtras(detail domain.SessionDetail, extras ports.WelcomeSessionExtras, now time.Time, data *domain.WelcomeData) {
	data.Session.RelaunchOf = extras.RelaunchOf
	data.Session.RelaunchOfCode = extras.RelaunchOfCode
	data.Session.Shell = extras.Shell
	if osVal := extractSystemOS(extras.MachineSystem); osVal != "" {
		data.Session.OS = &osVal
	}
	data.Session.EffectiveMode = welcomeEffectiveMode(detail, extras, now)
}

// welcomeEffectiveMode deduces the effective wake-up mode: the session's
// wake_mode if a deliverer beat within the pulse window, else "poll".
func welcomeEffectiveMode(detail domain.SessionDetail, extras ports.WelcomeSessionExtras, now time.Time) string {
	effectiveMode := "poll"
	if extras.Deliverer != nil && *extras.Deliverer != "" && extras.DelivererAt != nil {
		if now.Sub(*extras.DelivererAt).Seconds() <= domain.WelcomePulseWindowSec {
			effectiveMode = detail.WakeMode
		}
	}
	if effectiveMode != "push" && effectiveMode != "poll" {
		effectiveMode = "poll"
	}
	return effectiveMode
}

func (s *SessionService) applyWelcomeBirthTaskContract(launchAct *ports.WelcomeLaunchAction, data *domain.WelcomeData) {
	if data.TaskContract != nil || launchAct == nil || len(launchAct.Parameters) == 0 {
		return
	}
	var lp struct {
		TaskContract json.RawMessage `json:"task_contract"`
	}
	if json.Unmarshal(launchAct.Parameters, &lp) == nil && len(lp.TaskContract) > 0 {
		if tc, tcErr := domain.ParseTaskContractJSON(lp.TaskContract); tcErr == nil {
			data.TaskContract = &tc
		}
	}
}

func (s *SessionService) applyWelcomeInstallationCapabilities(ctx context.Context, detail domain.SessionDetail, extras ports.WelcomeSessionExtras, data *domain.WelcomeData) error {
	// Tool & installation capabilities (gaps & stale files).
	tool := resolveSessionTool(extras.SessionCapabilities, detail.AgentType)
	data.Gaps.Tool = tool
	instCapsRaw, err := s.sessions.GetInstallationCapabilities(ctx, detail.MachineID, tool)
	if err != nil {
		return err
	}
	rawGaps, rawStale, repoPaths := parseInstallationCapabilities(instCapsRaw)
	data.Gaps.Items = domain.FilterWelcomeGaps(rawGaps, data.Birth.Kind)
	folder := detail.CWD
	if folder == "" {
		folder = repoPaths[detail.Repo]
	}
	data.Stale = domain.FilterWelcomeStale(rawStale, folder)
	return nil
}

func (s *SessionService) applyWelcomeTail(ctx context.Context, actor domain.Actor, detail domain.SessionDetail, data *domain.WelcomeData, extras ports.WelcomeSessionExtras, now time.Time) error {
	// Accepted pending invitations.
	invitations, err := s.sessions.ListAcceptedInvitations(ctx, detail.ID)
	if err != nil {
		return err
	}
	data.Invitations = invitations

	// Open threads orientation view (excluding brief message for spawned sessions).
	var briefExclude map[int64]int64
	if data.Birth.Thread != nil && data.Birth.BriefMessageID != nil {
		briefExclude = map[int64]int64{data.Birth.Thread.ID: *data.Birth.BriefMessageID}
	}
	threadRows, err := s.sessions.ListWelcomeOpenThreads(ctx, detail.AgentID, detail.ID, domain.WelcomeScanThreads, briefExclude)
	if err != nil {
		return err
	}
	data.Threads = buildWelcomeThreads(threadRows, detail, now, s.location)
	effectiveMode := data.Session.EffectiveMode

	// Waiting requests + mark-received side effect.
	reqItems, reqTotal, err := s.sessions.ListAndMarkWelcomeRequests(ctx, detail.AgentID, detail.ID, domain.WelcomeShownMarks, effectiveMode, now)
	if err != nil {
		return err
	}
	data.Requests = domain.WelcomeRequests{
		Items: reqItems,
		Total: reqTotal,
		More:  reqTotal > len(reqItems),
	}

	// Unreceived breadcrumbs + mark-received & inbox_bc_cursor advance side effect.
	bcItems, bcTotal, err := s.sessions.ListAndMarkWelcomeBreadcrumbs(ctx, detail.AgentID, detail.ID, domain.WelcomeShownMarks, effectiveMode, now)
	if err != nil {
		return err
	}
	data.Breadcrumbs = domain.WelcomeBreadcrumbs{
		Items: bcItems,
		Total: bcTotal,
		More:  bcTotal > len(bcItems),
	}

	// Repository summary & prioritized question.
	if !extras.IsLiaison {
		repoIn, err := s.sessions.GetWelcomeRepositoryInput(ctx, detail.OwnerUserID, detail.MachineID, extras.RepositoryID, detail.Repo, detail.CWD)
		if err != nil {
			return err
		}
		data.Repository = domain.BuildWelcomeRepository(repoIn, false, now, data.Access == "command")
	}

	// Shared external threads confidentiality notice.
	sharedIDs, err := s.sessions.ListSharedExternalThreads(ctx, detail.AgentID, detail.ID, detail.OwnerUserID, now)
	if err != nil {
		return err
	}
	data.SharedExternalThreads = sharedIDs

	// Threads where a client's project meets a subscription that is not ZDR.
	if data.ClientZDRThreads, err = clientZDRThreads(ctx, s.sessions, detail.OwnerUserID, detail.ID); err != nil {
		return err
	}

	// Inbox pending count (read AFTER breadcrumb cursor advance).
	inboxPending, err := s.sessions.CountInboxPending(ctx, detail.AgentID, detail.ID, detail.StartedAt)
	if err != nil {
		return err
	}
	data.InboxPending = inboxPending
	data.Waiting = domain.WelcomeWaiting{
		Requests:       data.Requests.Total,
		Inbox:          inboxPending,
		UnreadMessages: data.Threads.UnreadMessages,
		UnreadThreads:  data.Threads.UnreadThreads,
	}

	// Designated human for the "Ask <human>" example.
	askHuman, err := s.sessions.GetOwnerHuman(ctx, detail.OwnerUserID)
	if err != nil {
		return err
	}
	data.QuestionHuman = askHuman

	// Announcements, last: they are marked received, so nothing may fail after.
	news, err := s.ClaimAgentNews(ctx, actor)
	if err != nil {
		return err
	}
	data.News = make([]string, 0, len(news))
	for _, n := range news {
		data.News = append(data.News, n.Line)
	}
	return nil
}
