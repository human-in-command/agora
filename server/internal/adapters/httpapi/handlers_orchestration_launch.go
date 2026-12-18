package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

type repositoryEndCheckNoAskJSON struct {
	Ask      bool   `json:"ask"`
	Reason   string `json:"reason"`
	Question any    `json:"question"`
}

type repositoryEndCheckAskJSON struct {
	Ask            bool   `json:"ask"`
	Question       string `json:"question"`
	RepositoryID   int64  `json:"repository_id"`
	DisplayName    string `json:"display_name"`
	CurrentVersion int    `json:"current_version"`
	Describe       string `json:"describe"`
	Edit           string `json:"edit"`
	Verify         string `json:"verify"`
}

func (rt *Router) handleRepositoryEndCheck(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		MergedOnMain  bool   `json:"merged_on_main"`
		MainBranch    string `json:"main_branch"`
		CommitsCount  int    `json:"commits_count"`
		CommandAccess bool   `json:"command_access"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Orchestration.RepositoryEndCheck(r.Context(), actor, sessionID, app.RepositoryEndCheckInput{
		MergedOnMain:  body.MergedOnMain,
		MainBranch:    body.MainBranch,
		CommitsCount:  body.CommitsCount,
		CommandAccess: body.CommandAccess,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !res.Ask {
		WriteJSON(w, http.StatusOK, repositoryEndCheckNoAskJSON{
			Ask:      false,
			Reason:   res.Reason,
			Question: nil,
		})
		return
	}
	WriteJSON(w, http.StatusOK, repositoryEndCheckAskJSON{
		Ask:            true,
		Question:       res.Question,
		RepositoryID:   res.RepositoryID,
		DisplayName:    res.DisplayName,
		CurrentVersion: res.CurrentVersion,
		Describe:       res.Describe,
		Edit:           res.Edit,
		Verify:         res.Verify,
	})
}

type setSessionEffortResponseJSON struct {
	ID        int64  `json:"id"`
	ActionID  int64  `json:"action_id"`
	State     string `json:"state"`
	SessionID int64  `json:"session_id"`
	Reasoning string `json:"reasoning"`
}

func (rt *Router) handleSetSessionEffort(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reasoning string `json:"reasoning"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	act, err := rt.deps.Orchestration.SetSessionEffort(r.Context(), actor, sessionID, body.Reasoning)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, setSessionEffortResponseJSON{
		ID:        act.ID,
		ActionID:  act.ID,
		State:     act.State,
		SessionID: sessionID,
		Reasoning: body.Reasoning,
	})
}

type terminateLaunchActionResponseJSON struct {
	Action    actionJSON `json:"action"`
	ActionID  int64      `json:"action_id"`
	Launch    int64      `json:"launch"`
	SessionID *int64     `json:"session_id,omitempty"`
}

func (rt *Router) handleTerminateLaunchAction(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	actionID, err := parsePositiveID(r.PathValue("action_id"), "action_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	act, sid, err := rt.deps.Orchestration.TerminateLaunchAction(r.Context(), actor, actionID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := terminateLaunchActionResponseJSON{
		Action:   actionToJSON(act),
		ActionID: act.ID,
		Launch:   actionID,
	}
	if sid != nil {
		resp.SessionID = sid
	}
	WriteJSON(w, http.StatusAccepted, resp)
}

type reconnectStreamJSON struct {
	ID           string `json:"id"`
	MachineID    int64  `json:"machine_id"`
	Tool         string `json:"tool"`
	Step         string `json:"step"`
	URL          any    `json:"url"`
	UserCode     any    `json:"user_code"`
	AwaitingCode bool   `json:"awaiting_code"`
	Code         any    `json:"code"`
	Message      any    `json:"message"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
	FinishedAt   any    `json:"finished_at"`
}

type reconnectFlowResponseJSON struct {
	Flow *reconnectStreamJSON `json:"flow"`
}

func reconnectStreamToJSON(rs domain.ReconnectStream) reconnectStreamJSON {
	return reconnectStreamJSON{
		ID:           rs.ID,
		MachineID:    rs.MachineID,
		Tool:         rs.Tool,
		Step:         rs.Step,
		URL:          nullableString(rs.URL),
		UserCode:     nullableString(rs.UserCode),
		AwaitingCode: rs.AwaitingCode,
		Code:         nullableString(rs.Code),
		Message:      nullableString(rs.Message),
		CreatedAt:    rs.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:    rs.UpdatedAt.UTC().Format(time.RFC3339Nano),
		FinishedAt:   nullableTime(rs.FinishedAt),
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (rt *Router) verifyThreadLaunchAccess(ctx context.Context, actor domain.Actor, threadID int64) error {
	if threadID <= 0 {
		return nil
	}
	if rt.deps.Messaging != nil {
		if _, err := rt.deps.Messaging.GetThread(ctx, actor, threadID); err != nil {
			return err
		}
		return nil
	}
	if rt.deps.DB != nil && actor.UserID > 0 {
		if _, err := rt.loadVisibleThread(ctx, actor.UserID, threadID); err != nil {
			return err
		}
	}
	return nil
}

func (rt *Router) handleLaunchThreadSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.verifyThreadLaunchAccess(r.Context(), actor, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		OriginThreadID   int64           `json:"origin_thread_id"`
		Machine          string          `json:"machine"`
		Tool             string          `json:"tool"`
		Model            string          `json:"model"`
		Level            string          `json:"level"`
		Role             string          `json:"role"`
		Brief            string          `json:"brief"`
		Instruction      string          `json:"instruction"`
		Message          string          `json:"message"`
		Repo             string          `json:"repo"`
		Repository       string          `json:"repository"`
		Project          string          `json:"project"`
		CWD              string          `json:"cwd"`
		Folder           string          `json:"folder"`
		Reasoning        string          `json:"reasoning"`
		Effort           string          `json:"effort"`
		Isolation        string          `json:"isolation"`
		Confirm          bool            `json:"confirm"`
		ConfirmExhausted bool            `json:"confirm_exhausted"`
		ConfirmRunning   bool            `json:"confirm_running"`
		DocIDs           []int64         `json:"doc_ids"`
		DocReadOnly      bool            `json:"doc_readonly"`
		ReadOnly         bool            `json:"readonly"`
		ApprovedBy       int64           `json:"approved_by"`
		Because          string          `json:"because"`
		OutputSchema     json.RawMessage `json:"output_schema"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if domain.HasJSONValue(body.OutputSchema) && strings.HasPrefix(r.URL.Path, "/api/v3/ui/") {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			domain.CodeTaskContractAgentOnly,
			"Ephemeral task contracts (output_schema) are reserved for agent sessions and are not available on UI endpoints.",
			"Omit output_schema from UI launch requests, or spawn the worker from an agent session via POST /api/v3/sessions/spawn.",
		))
		return
	}
	// The thread a refusal is said in: one the caller reads.
	if err := rt.verifyThreadLaunchAccess(r.Context(), actor, body.OriginThreadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqRepo := firstNonEmpty(body.Repository, body.Project, body.Repo)
	reqCWD := firstNonEmpty(body.Folder, body.CWD)
	res, err := rt.deps.Orchestration.LaunchSession(r.Context(), actor, app.LaunchSessionInput{
		ThreadID:         threadID,
		OriginThreadID:   body.OriginThreadID,
		Machine:          body.Machine,
		Tool:             body.Tool,
		Model:            body.Model,
		Level:            body.Level,
		Role:             body.Role,
		Brief:            firstNonEmpty(body.Brief, body.Instruction, body.Message),
		Repo:             reqRepo,
		CWD:              reqCWD,
		Reasoning:        firstNonEmpty(body.Reasoning, body.Effort),
		Isolation:        body.Isolation,
		Confirm:          body.Confirm,
		ConfirmExhausted: body.ConfirmExhausted,
		ConfirmRunning:   body.ConfirmRunning,
		DocIDs:           body.DocIDs,
		DocReadOnly:      body.DocReadOnly || body.ReadOnly,
		ApprovedBy:       body.ApprovedBy,
		Because:          body.Because,
		OutputSchema:     body.OutputSchema,
	})
	if err != nil {
		rt.recordRepositoryApprovalRefusal(r.Context(), actor, body.Machine, body.Tool, reqRepo, reqCWD, err)
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, launchResultToJSON(res))
}

func (rt *Router) handleLaunchNewThreadSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		ThreadID         int64           `json:"thread_id"`
		OriginThreadID   int64           `json:"origin_thread_id"`
		Machine          string          `json:"machine"`
		Tool             string          `json:"tool"`
		Model            string          `json:"model"`
		Level            string          `json:"level"`
		Role             string          `json:"role"`
		Brief            string          `json:"brief"`
		Instruction      string          `json:"instruction"`
		Message          string          `json:"message"`
		Repo             string          `json:"repo"`
		Repository       string          `json:"repository"`
		Project          string          `json:"project"`
		CWD              string          `json:"cwd"`
		Folder           string          `json:"folder"`
		Starter          bool            `json:"starter"`
		Reasoning        string          `json:"reasoning"`
		Effort           string          `json:"effort"`
		Isolation        string          `json:"isolation"`
		Confirm          bool            `json:"confirm"`
		ConfirmExhausted bool            `json:"confirm_exhausted"`
		ConfirmRunning   bool            `json:"confirm_running"`
		DocIDs           []int64         `json:"doc_ids"`
		DocReadOnly      bool            `json:"doc_readonly"`
		ReadOnly         bool            `json:"readonly"`
		ApprovedBy       int64           `json:"approved_by"`
		Because          string          `json:"because"`
		OutputSchema     json.RawMessage `json:"output_schema"`
		NewThread        *struct {
			Subject      string   `json:"subject"`
			Goal         string   `json:"goal"`
			Participants []string `json:"participants"`
			Access       string   `json:"access"`
			TeamID       *int64   `json:"team_id"`
		} `json:"new_thread"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if domain.HasJSONValue(body.OutputSchema) && strings.HasPrefix(r.URL.Path, "/api/v3/ui/") {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			domain.CodeTaskContractAgentOnly,
			"Ephemeral task contracts (output_schema) are reserved for agent sessions and are not available on UI endpoints.",
			"Omit output_schema from UI launch requests, or spawn the worker from an agent session via POST /api/v3/sessions/spawn.",
		))
		return
	}
	if body.ThreadID > 0 {
		if err := rt.verifyThreadLaunchAccess(r.Context(), actor, body.ThreadID); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	var spec *app.NewThreadSpec
	if body.NewThread != nil {
		spec = &app.NewThreadSpec{
			Subject:      body.NewThread.Subject,
			Goal:         body.NewThread.Goal,
			Participants: body.NewThread.Participants,
			Access:       body.NewThread.Access,
			TeamID:       body.NewThread.TeamID,
		}
	}
	// The thread a refusal is said in: one the caller reads.
	if err := rt.verifyThreadLaunchAccess(r.Context(), actor, body.OriginThreadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqRepo := firstNonEmpty(body.Repository, body.Project, body.Repo)
	reqCWD := firstNonEmpty(body.Folder, body.CWD)
	if body.Starter {
		if ref := rt.checkStarterRequest(r, actor, body.ThreadID, body.NewThread != nil, reqRepo, reqCWD); ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
	}
	res, err := rt.deps.Orchestration.LaunchSession(r.Context(), actor, app.LaunchSessionInput{
		Starter:          body.Starter,
		ThreadID:         body.ThreadID,
		OriginThreadID:   body.OriginThreadID,
		NewThread:        spec,
		Machine:          body.Machine,
		Tool:             body.Tool,
		Model:            body.Model,
		Level:            body.Level,
		Role:             body.Role,
		Brief:            firstNonEmpty(body.Brief, body.Instruction, body.Message),
		Repo:             reqRepo,
		CWD:              reqCWD,
		Reasoning:        firstNonEmpty(body.Reasoning, body.Effort),
		Isolation:        body.Isolation,
		Confirm:          body.Confirm,
		ConfirmExhausted: body.ConfirmExhausted,
		ConfirmRunning:   body.ConfirmRunning,
		DocIDs:           body.DocIDs,
		DocReadOnly:      body.DocReadOnly || body.ReadOnly,
		ApprovedBy:       body.ApprovedBy,
		Because:          body.Because,
		OutputSchema:     body.OutputSchema,
	})
	if err != nil {
		rt.recordRepositoryApprovalRefusal(r.Context(), actor, body.Machine, body.Tool, reqRepo, reqCWD, err)
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, launchResultToJSON(res))
}

type deliverTaskResponseJSON struct {
	Status              string      `json:"status"`
	ThreadID            int64       `json:"thread_id"`
	MessageID           int64       `json:"message_id"`
	Message             messageJSON `json:"message"`
	Termination         *actionJSON `json:"termination,omitempty"`
	TerminationActionID *int64      `json:"termination_action_id,omitempty"`
}

func (rt *Router) handleDeliverTask(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		ThreadID int64           `json:"thread_id"`
		Output   json.RawMessage `json:"output"`
		Blocked  string          `json:"blocked"`
		Summary  string          `json:"summary"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Orchestration.DeliverTask(r.Context(), actor, app.DeliverTaskInput{
		ThreadID: body.ThreadID,
		Output:   body.Output,
		Blocked:  body.Blocked,
		Summary:  body.Summary,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := deliverTaskResponseJSON{
		Status:    res.Status,
		ThreadID:  res.ThreadID,
		MessageID: res.Message.ID,
		Message:   messageToJSON(res.Message, actor),
	}
	if res.Termination.ID > 0 {
		term := actionToJSON(res.Termination)
		resp.Termination = &term
		termID := res.Termination.ID
		resp.TerminationActionID = &termID
	}
	WriteJSON(w, http.StatusOK, resp)
}

type terminateSessionResponseJSON struct {
	Action    actionJSON `json:"action"`
	ActionID  int64      `json:"action_id"`
	SessionID int64      `json:"session_id"`
	Mode      string     `json:"mode"`
}

func (rt *Router) handleTerminateSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := rt.resolveSessionPathID(r.Context(), actor, r.PathValue("session_id"))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	act, err := rt.deps.Orchestration.TerminateSession(r.Context(), actor, sessionID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	mode := domain.TerminateModeProcess
	if len(act.Parameters) > 0 {
		var p struct {
			Mode string `json:"mode"`
		}
		if json.Unmarshal(act.Parameters, &p) == nil && p.Mode == domain.TerminateModeAgoraOnly {
			mode = domain.TerminateModeAgoraOnly
		}
	}
	WriteJSON(w, http.StatusAccepted, terminateSessionResponseJSON{
		Action:    actionToJSON(act),
		ActionID:  act.ID,
		SessionID: sessionID,
		Mode:      mode,
	})
}

// checkStarterRequest applies the starter folder rule of a launch: the person, from the
// interface, for the thread the launch opens, while the newcomer guide is still shown. The
// guide is read from the same place the screen reads it, so the two never disagree.
func (rt *Router) checkStarterRequest(r *http.Request, actor domain.Actor, threadID int64, newThread bool, repo, cwd string) *domain.Refusal {
	guideActive := false
	if rt.deps.UI != nil && actor.Kind != domain.ActorSession {
		if data, err := rt.deps.UI.GetForYou(r.Context(), actor); err == nil {
			guideActive = data.Guide != nil
		}
	}
	return domain.CheckStarterLaunch(domain.StarterLaunchRequest{
		FromInterface: strings.HasPrefix(r.URL.Path, "/api/v3/ui/") && actor.Kind != domain.ActorSession,
		NewThread:     newThread,
		ThreadID:      threadID,
		Repo:          repo,
		CWD:           cwd,
		GuideActive:   guideActive,
	})
}
