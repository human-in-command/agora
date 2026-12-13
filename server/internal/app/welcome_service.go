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
}

// GetWelcome builds the welcome sheet for an active session using default API options.
func (s *SessionService) GetWelcome(ctx context.Context, actor domain.Actor, sessionID int64) (WelcomeSheet, error) {
	return s.GetWelcomeWithOptions(ctx, actor, sessionID, WelcomeOptions{})
}

// GetWelcomeWithOptions builds the full welcome sheet with parity to Python's
// services/welcome.py + presentation/welcome_sheet.py.
func (s *SessionService) GetWelcomeWithOptions(ctx context.Context, actor domain.Actor, sessionID int64, opts WelcomeOptions) (WelcomeSheet, error) {
	detail, err := s.GetSession(ctx, actor, sessionID)
	if err != nil {
		return WelcomeSheet{}, err
	}
	if actor.Kind == domain.ActorSession && actor.SessionID != sessionID {
		return WelcomeSheet{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"A session may only read its own welcome sheet.",
			"Target your own session identifier.",
		)
	}

	access := strings.ToLower(strings.TrimSpace(opts.Access))
	switch access {
	case "command", "commande":
		access = "command"
	default:
		access = "api"
	}
	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	now := s.clock.Now().UTC()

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

	// Read explicitly declared presence from EphemeralStore when available.
	if s.ephemeral != nil {
		if cur, err := s.ephemeral.GetPresence(ctx, detail.ID); err == nil && cur != nil && cur.Presence != "" && cur.PresenceAt != nil {
			p := cur.Presence
			data.Session.Presence = &p
			data.Session.PresenceAt = cur.PresenceAt
			if cur.PresenceNote != "" {
				n := cur.PresenceNote
				data.Session.PresenceNote = &n
			}
		}
	}

	wrepo, ok := s.sessions.(ports.WelcomeRepository)
	if !ok {
		text := domain.RenderWelcomeSheet(data, now)
		return WelcomeSheet{Session: detail, Data: data, Text: text}, nil
	}

	extras, err := wrepo.GetWelcomeSessionExtras(ctx, detail.ID)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.Session.RelaunchOf = extras.RelaunchOf
	data.Session.RelaunchOfCode = extras.RelaunchOfCode
	data.Session.Shell = extras.Shell
	if osVal := extractSystemOS(extras.MachineSystem); osVal != "" {
		data.Session.OS = &osVal
	}

	// Deduce effective wake-up mode: session's wake_mode if a deliverer beat within the pulse window, else "poll".
	effectiveMode := "poll"
	if extras.Deliverer != nil && *extras.Deliverer != "" && extras.DelivererAt != nil {
		if now.Sub(*extras.DelivererAt).Seconds() <= domain.WelcomePulseWindowSec {
			effectiveMode = detail.WakeMode
		}
	}
	if effectiveMode != "push" && effectiveMode != "poll" {
		effectiveMode = "poll"
	}
	data.Session.EffectiveMode = effectiveMode

	// Origin (_birth).
	launchAct, err := wrepo.GetAttachedLaunchAction(ctx, detail.ID, detail.AgentID)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.Birth = buildWelcomeBirth(launchAct, extras, detail.RelaunchState)
	if data.TaskContract == nil && launchAct != nil && len(launchAct.Parameters) > 0 {
		var lp struct {
			TaskContract json.RawMessage `json:"task_contract"`
		}
		if json.Unmarshal(launchAct.Parameters, &lp) == nil && len(lp.TaskContract) > 0 {
			if tc, tcErr := domain.ParseTaskContractJSON(lp.TaskContract); tcErr == nil {
				data.TaskContract = &tc
			}
		}
	}

	// Tool & installation capabilities (gaps & stale files).
	tool := resolveSessionTool(extras.SessionCapabilities, detail.AgentType)
	data.Gaps.Tool = tool
	instCapsRaw, err := wrepo.GetInstallationCapabilities(ctx, detail.MachineID, tool)
	if err != nil {
		return WelcomeSheet{}, err
	}
	rawGaps, rawStale, repoPaths := parseInstallationCapabilities(instCapsRaw)
	data.Gaps.Items = domain.FilterWelcomeGaps(rawGaps, data.Birth.Kind)
	folder := detail.CWD
	if folder == "" {
		folder = repoPaths[detail.Repo]
	}
	data.Stale = domain.FilterWelcomeStale(rawStale, folder)

	// Accepted pending invitations.
	invitations, err := wrepo.ListAcceptedInvitations(ctx, detail.ID)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.Invitations = invitations

	// Open threads orientation view (excluding brief message for spawned sessions).
	var briefExclude map[int64]int64
	if data.Birth.Thread != nil && data.Birth.BriefMessageID != nil {
		briefExclude = map[int64]int64{data.Birth.Thread.ID: *data.Birth.BriefMessageID}
	}
	threadRows, err := wrepo.ListWelcomeOpenThreads(ctx, detail.AgentID, detail.ID, domain.WelcomeScanThreads, briefExclude)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.Threads = buildWelcomeThreads(threadRows, detail, now, s.location)

	// Waiting requests + mark-received side effect.
	reqItems, reqTotal, err := wrepo.ListAndMarkWelcomeRequests(ctx, detail.AgentID, detail.ID, domain.WelcomeShownMarks, effectiveMode, now)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.Requests = domain.WelcomeRequests{
		Items: reqItems,
		Total: reqTotal,
		More:  reqTotal > len(reqItems),
	}

	// Unreceived breadcrumbs + mark-received & inbox_bc_cursor advance side effect.
	bcItems, bcTotal, err := wrepo.ListAndMarkWelcomeBreadcrumbs(ctx, detail.AgentID, detail.ID, domain.WelcomeShownMarks, effectiveMode, now)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.Breadcrumbs = domain.WelcomeBreadcrumbs{
		Items: bcItems,
		Total: bcTotal,
		More:  bcTotal > len(bcItems),
	}

	// Repository summary & prioritized question.
	if !extras.IsLiaison {
		repoIn, err := wrepo.GetWelcomeRepositoryInput(ctx, detail.OwnerUserID, detail.MachineID, extras.RepositoryID, detail.Repo, detail.CWD)
		if err != nil {
			return WelcomeSheet{}, err
		}
		data.Repository = domain.BuildWelcomeRepository(repoIn, false, now, access == "command")
	}

	// Shared external threads confidentiality notice.
	sharedIDs, err := wrepo.ListSharedExternalThreads(ctx, detail.AgentID, detail.ID, detail.OwnerUserID, now)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.SharedExternalThreads = sharedIDs

	// Threads where a client's project meets a subscription that is not ZDR.
	if data.ClientZDRThreads, err = clientZDRThreads(ctx, s.sessions, detail.OwnerUserID, detail.ID); err != nil {
		return WelcomeSheet{}, err
	}

	// Inbox pending count (read AFTER breadcrumb cursor advance).
	inboxPending, err := wrepo.CountInboxPending(ctx, detail.AgentID, detail.ID, detail.StartedAt)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.InboxPending = inboxPending
	data.Waiting = domain.WelcomeWaiting{
		Requests:       data.Requests.Total,
		Inbox:          inboxPending,
		UnreadMessages: data.Threads.UnreadMessages,
		UnreadThreads:  data.Threads.UnreadThreads,
	}

	// Designated human for the "Ask <human>" example.
	askHuman, err := wrepo.GetOwnerHuman(ctx, detail.OwnerUserID)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.QuestionHuman = askHuman

	// Announcements, last: they are marked received, so nothing may fail after.
	news, err := s.ClaimAgentNews(ctx, actor)
	if err != nil {
		return WelcomeSheet{}, err
	}
	data.News = make([]string, 0, len(news))
	for _, n := range news {
		data.News = append(data.News, n.Line)
	}

	text := domain.RenderWelcomeSheet(data, now)
	return WelcomeSheet{
		Session: detail,
		Data:    data,
		Text:    text,
	}, nil
}

func extractSystemOS(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	if v, ok := m["os"].(string); ok {
		return strings.ToLower(strings.TrimSpace(v))
	}
	return ""
}

func resolveSessionTool(capsRaw []byte, agentType string) string {
	if len(capsRaw) > 0 {
		var m map[string]any
		if err := json.Unmarshal(capsRaw, &m); err == nil {
			for _, key := range []string{"tool", "outil"} {
				if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
		}
	}
	return agentType
}

func buildWelcomeBirth(act *ports.WelcomeLaunchAction, extras ports.WelcomeSessionExtras, relaunchState string) domain.WelcomeBirth {
	if act != nil {
		var params map[string]any
		if len(act.Parameters) > 0 {
			_ = json.Unmarshal(act.Parameters, &params)
		}
		aid := act.ActionID
		out := domain.WelcomeBirth{
			Kind:   "launched",
			Action: &aid,
			Signer: act.RequesterHandle,
		}
		if v := jsonInt64(params, "brief_msg", "brief_message_id"); v != nil {
			out.BriefMessageID = v
		}
		if v := jsonString(params, "modele", "model"); v != "" {
			out.Model = &v
		}
		if v := jsonString(params, "modele_source", "model_source"); v != "" {
			norm := normalizeModelSource(v)
			out.ModelSource = &norm
		} else if out.Model == nil {
			src := "tool"
			out.ModelSource = &src
		}
		out.LevelFallback = levelFallbackOf(params)
		if params != nil && (params["relais"] != nil || params["handoff"] != nil) {
			out.Kind = "successor"
			if prev := jsonString(params, "ancienne", "previous"); prev != "" {
				out.Previous = &prev
			}
			if first := jsonFirstThreadID(params, "fils", "threads"); first != nil {
				out.FirstThread = first
			}
		}
		if act.OriginThreadID != nil {
			out.Thread = &domain.WelcomeBirthThread{
				ID:          *act.OriginThreadID,
				Subject:     act.OriginSubject,
				Participant: act.IsParticipant,
			}
		}
		return out
	}
	if extras.RelaunchOf != nil && (relaunchState == "restarted" || relaunchState == "relance") {
		var name *string
		if extras.RelaunchOfRole != nil && *extras.RelaunchOfRole != "" {
			n := *extras.RelaunchOfRole
			name = &n
		} else if extras.RelaunchOfCode != nil && *extras.RelaunchOfCode != "" {
			n := *extras.RelaunchOfCode
			name = &n
		}
		return domain.WelcomeBirth{
			Kind:       "resumed",
			RelaunchOf: extras.RelaunchOf,
			Name:       name,
		}
	}
	return domain.WelcomeBirth{Kind: "manual"}
}

func normalizeModelSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "agora":
		return "agora"
	case "demande", "requested":
		return "requested"
	case "arbitrage", "arbitration":
		return "arbitration"
	case "outil", "tool":
		return "tool"
	default:
		return raw
	}
}

func jsonString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if m == nil {
			return ""
		}
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func jsonInt64(m map[string]any, keys ...string) *int64 {
	for _, k := range keys {
		if m == nil {
			return nil
		}
		switch v := m[k].(type) {
		case float64:
			n := int64(v)
			return &n
		case int64:
			n := v
			return &n
		}
	}
	return nil
}

func jsonFirstThreadID(m map[string]any, keys ...string) *int64 {
	for _, k := range keys {
		if m == nil {
			return nil
		}
		arr, ok := m[k].([]any)
		if !ok || len(arr) == 0 {
			continue
		}
		if obj, ok := arr[0].(map[string]any); ok {
			if id := jsonInt64(obj, "id"); id != nil {
				return id
			}
		}
	}
	return nil
}

func parseInstallationCapabilities(raw []byte) ([]domain.WelcomeGapItem, []domain.WelcomeStaleItem, map[string]string) {
	repoPaths := make(map[string]string)
	if len(raw) == 0 {
		return nil, nil, repoPaths
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, repoPaths
	}

	var gaps []domain.WelcomeGapItem
	for _, key := range []string{"gaps", "ecarts"} {
		if arr, ok := m[key].([]any); ok {
			for _, elem := range arr {
				obj, ok := elem.(map[string]any)
				if !ok {
					continue
				}
				gaps = append(gaps, domain.WelcomeGapItem{
					Instruction: jsonString(obj, "instruction", "consigne"),
					Reading:     jsonString(obj, "reading", "lecture"),
					When:        jsonString(obj, "when", "quand"),
				})
			}
			break
		}
	}

	var stale []domain.WelcomeStaleItem
	for _, key := range []string{"stale", "perimes"} {
		if arr, ok := m[key].([]any); ok {
			for _, elem := range arr {
				obj, ok := elem.(map[string]any)
				if !ok {
					continue
				}
				item := domain.WelcomeStaleItem{
					Kind:       jsonString(obj, "kind", "genre"),
					Path:       jsonString(obj, "path", "chemin"),
					Repository: jsonString(obj, "repository", "depot"),
				}
				for _, lk := range []string{"lines", "lignes"} {
					if larr, ok := obj[lk].([]any); ok {
						for _, lv := range larr {
							if f, ok := lv.(float64); ok {
								item.Lines = append(item.Lines, int(f))
							}
						}
						break
					}
				}
				for _, rk := range []string{"reasons", "motifs"} {
					if rarr, ok := obj[rk].([]any); ok {
						for _, rv := range rarr {
							if s, ok := rv.(string); ok {
								item.Reasons = append(item.Reasons, s)
							}
						}
						break
					}
				}
				stale = append(stale, item)
			}
			break
		}
	}

	for _, key := range []string{"repositories_detail", "depots_detail"} {
		if arr, ok := m[key].([]any); ok {
			for _, elem := range arr {
				obj, ok := elem.(map[string]any)
				if !ok {
					continue
				}
				name := jsonString(obj, "name", "nom")
				path := jsonString(obj, "path", "chemin")
				if name != "" && path != "" {
					repoPaths[name] = path
				}
			}
			break
		}
	}

	return gaps, stale, repoPaths
}

func buildWelcomeThreads(rows []ports.WelcomeOpenThreadRow, detail domain.SessionDetail, now time.Time, loc *time.Location) domain.WelcomeThreads {
	var freshRows, otherRows []ports.WelcomeOpenThreadRow
	for _, r := range rows {
		ageH := now.Sub(r.LastActivityAt).Hours()
		if ageH < domain.WelcomeFreshAfterHours {
			freshRows = append(freshRows, r)
		} else {
			otherRows = append(otherRows, r)
		}
	}

	shownFresh := freshRows
	if len(shownFresh) > domain.WelcomeShownThreads {
		shownFresh = shownFresh[:domain.WelcomeShownThreads]
	}

	items := make([]domain.WelcomeFreshThread, 0, len(shownFresh))
	for _, r := range shownFresh {
		var mandate *domain.WelcomeMandate
		if r.MandateHolder != nil {
			holder := ""
			if *r.MandateHolder == detail.AgentID && (r.MandateSession == nil || *r.MandateSession == detail.ID) {
				holder = "you"
			} else if r.HolderName != "" {
				if detail.OwnerUserID > 0 && r.HolderOwnerID > 0 && r.HolderOwnerID != detail.OwnerUserID {
					holder = r.HolderName
				} else if r.HolderMachine != "" {
					holder = r.HolderName + "@" + r.HolderMachine
				} else {
					holder = r.HolderName
				}
			}
			if holder != "" {
				mandate = &domain.WelcomeMandate{Holder: holder, Mode: r.MandateMode}
			}
		}
		goalStr := ""
		if r.Goal != nil {
			goalStr = *r.Goal
		}
		var goalDate *string
		if goalStr != "" {
			goalDate = domain.WelcomeGoalShortDate(r.GoalAt, loc)
		}
		items = append(items, domain.WelcomeFreshThread{
			ID:             r.ID,
			Subject:        r.Subject,
			Type:           r.Type,
			LastActivityAt: r.LastActivityAt,
			Unreceived:     r.Unreceived,
			Goal:           r.Goal,
			GoalStale:      domain.GoalIsStale(goalStr, r.GoalAt, r.MessagesSince, now),
			GoalDate:       goalDate,
			Mandate:        mandate,
		})
	}

	rem := domain.WelcomeShownThreads - len(items)
	if rem < 0 {
		rem = 0
	}
	shownOthers := otherRows
	if len(shownOthers) > rem {
		shownOthers = shownOthers[:rem]
	}
	others := make([]domain.WelcomeCompactThread, 0, len(shownOthers))
	for _, r := range shownOthers {
		others = append(others, domain.WelcomeCompactThread{
			ID:         r.ID,
			Subject:    r.Subject,
			Unreceived: r.Unreceived,
		})
	}

	hidden := len(freshRows) + len(otherRows) - len(items) - len(others)
	unread := make([]domain.WelcomeCompactThread, 0)
	unreadMsgs := 0
	for _, r := range rows {
		if r.Unreceived > 0 {
			unread = append(unread, domain.WelcomeCompactThread{
				ID:         r.ID,
				Subject:    r.Subject,
				Unreceived: r.Unreceived,
			})
			unreadMsgs += r.Unreceived
		}
	}

	return domain.WelcomeThreads{
		Items:          items,
		Total:          len(freshRows),
		Others:         others,
		OthersTotal:    len(otherRows),
		Hidden:         hidden,
		More:           hidden > 0,
		Unread:         unread,
		UnreadMessages: unreadMsgs,
		UnreadThreads:  len(unread),
	}
}
