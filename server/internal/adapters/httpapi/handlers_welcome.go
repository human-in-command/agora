package httpapi

import (
	"net/http"
	"strings"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

type sessionWelcomeJSON struct {
	SessionID             int64                      `json:"session_id"`
	Code                  string                     `json:"code"`
	Handle                string                     `json:"handle"`
	Machine               string                     `json:"machine"`
	Repo                  string                     `json:"repo"`
	Role                  string                     `json:"role"`
	Text                  string                     `json:"text"`
	Welcome               string                     `json:"welcome"`
	Lang                  string                     `json:"lang"`
	Identity              domain.WelcomeIdentity     `json:"identity"`
	Session               domain.WelcomeSessionInfo  `json:"session"`
	Birth                 domain.WelcomeBirth        `json:"birth"`
	Invitations           []domain.WelcomeInvitation `json:"invitations"`
	Threads               domain.WelcomeThreads      `json:"threads"`
	Requests              domain.WelcomeRequests     `json:"requests"`
	Breadcrumbs           domain.WelcomeBreadcrumbs  `json:"breadcrumbs"`
	Stale                 []domain.WelcomeStaleItem  `json:"stale"`
	Gaps                  domain.WelcomeGaps         `json:"gaps"`
	Repository            *domain.WelcomeRepository  `json:"repository"`
	SharedExternalThreads []int64                    `json:"shared_external_threads"`
	ClientZDRThreads      []int64                    `json:"client_zdr_threads"`
	Rules                 []string                   `json:"rules"`
	BaseRules             []string                   `json:"base_rules"`
	Commands              string                     `json:"commands"`
	Short                 bool                       `json:"short"`
	Access                string                     `json:"access"`
	BaseURL               string                     `json:"base_url"`
	InboxPending          int                        `json:"inbox_pending"`
	Waiting               domain.WelcomeWaiting      `json:"waiting"`
	QuestionHuman         domain.WelcomeAskHuman     `json:"question_human"`
	News                  []string                   `json:"news"`
}

func (rt *Router) handleSessionWelcome(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	q := r.URL.Query()
	shortRaw := strings.ToLower(strings.TrimSpace(q.Get("short")))
	if shortRaw == "" {
		shortRaw = strings.ToLower(strings.TrimSpace(q.Get("court")))
	}
	short := shortRaw == "true" || shortRaw == "1"

	access := strings.ToLower(strings.TrimSpace(q.Get("access")))
	if access == "" {
		access = strings.ToLower(strings.TrimSpace(q.Get("acces")))
	}

	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	baseURL := ""
	if r.Host != "" {
		baseURL = scheme + "://" + r.Host
	}

	sheet, err := rt.deps.Sessions.GetWelcomeWithOptions(r.Context(), actor, sessionID, app.WelcomeOptions{
		Short:   short,
		Access:  access,
		BaseURL: baseURL,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	// A launch brief too long for the command line is served by the full sheet.
	if !short && sheet.Launch != nil {
		sheet.Text = domain.AppendLaunchBrief(sheet.Text, rt.launchInstruction(r.Context(), *sheet.Launch))
	}

	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "text" {
		text := sheet.Text
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(text))
		return
	}

	WriteJSON(w, http.StatusOK, sessionWelcomeJSON{
		SessionID:             sheet.Session.ID,
		Code:                  sheet.Session.Code,
		Handle:                sheet.Session.Handle(),
		Machine:               sheet.Session.MachineName,
		Repo:                  sheet.Session.Repo,
		Role:                  sheet.Session.Role,
		Text:                  sheet.Text,
		Welcome:               sheet.Text,
		Lang:                  sheet.Data.Lang,
		Identity:              sheet.Data.Identity,
		Session:               sheet.Data.Session,
		Birth:                 sheet.Data.Birth,
		Invitations:           sheet.Data.Invitations,
		Threads:               sheet.Data.Threads,
		Requests:              sheet.Data.Requests,
		Breadcrumbs:           sheet.Data.Breadcrumbs,
		Stale:                 sheet.Data.Stale,
		Gaps:                  sheet.Data.Gaps,
		Repository:            sheet.Data.Repository,
		SharedExternalThreads: sheet.Data.SharedExternalThreads,
		ClientZDRThreads:      sheet.Data.ClientZDRThreads,
		Rules:                 sheet.Data.Rules,
		BaseRules:             sheet.Data.BaseRules,
		Commands:              sheet.Data.Commands,
		Short:                 sheet.Data.Short,
		Access:                sheet.Data.Access,
		BaseURL:               sheet.Data.BaseURL,
		InboxPending:          sheet.Data.InboxPending,
		Waiting:               sheet.Data.Waiting,
		QuestionHuman:         sheet.Data.QuestionHuman,
		News:                  sheet.Data.News,
	})
}
