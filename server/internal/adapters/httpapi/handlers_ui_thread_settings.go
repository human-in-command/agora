package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type threadPinJSON struct {
	ThreadID int64             `json:"thread_id"`
	Pinned   bool              `json:"pinned"`
	Already  bool              `json:"already"`
	Mark     threadPinMarkJSON `json:"mark"`
}

type threadPinSetJSON struct {
	ThreadID int64             `json:"thread_id"`
	Pinned   bool              `json:"pinned"`
	Mark     threadPinMarkJSON `json:"mark"`
}

type threadPinMarkJSON struct {
	Kind  string `json:"kind"`
	Note  any    `json:"note"`
	Since string `json:"since"`
}

type threadUnpinnedJSON struct {
	ThreadID int64 `json:"thread_id"`
	Pinned   bool  `json:"pinned"`
}

type wakeupPreviewJSON struct {
	Summary string `json:"summary"`
	First   string `json:"first"`
	End     string `json:"end"`
	Count   int    `json:"count"`
}

type threadAccessJSON struct {
	ID      int64  `json:"id"`
	Access  string `json:"access"`
	Changed bool   `json:"changed"`
}

type openThreadToTeamJSON struct {
	ID             int64  `json:"id"`
	TeamVisibility string `json:"team_visibility"`
	OK             bool   `json:"ok"`
}

type networkColorJSON struct {
	Repo  string  `json:"repo"`
	Slot  *int    `json:"slot"`
	Color *string `json:"color"`
}

type joinRequestDismissedJSON struct {
	OK        bool  `json:"ok"`
	RequestID int64 `json:"request_id"`
	Dismissed bool  `json:"dismissed"`
}

type joinRequestRejectedJSON struct {
	OK        bool  `json:"ok"`
	RequestID int64 `json:"request_id"`
	Rejected  bool  `json:"rejected"`
}

type breadcrumbCreatedEventJSON struct {
	BreadcrumbID int64 `json:"breadcrumb_id"`
	ThreadID     int64 `json:"thread_id"`
	SessionID    int64 `json:"session_id"`
}

func (rt *Router) handleUIPinThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.PinThread(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadPinJSON{
		ThreadID: res.ThreadID,
		Pinned:   res.Pinned,
		Already:  res.Already,
		Mark: threadPinMarkJSON{
			Kind:  res.Kind,
			Note:  nil,
			Since: res.Since.Format(time.RFC3339Nano),
		},
	})
}

func (rt *Router) handleUISetThreadPin(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Kind string  `json:"kind"`
		Note *string `json:"note"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.SetThreadPinMark(r.Context(), actor, threadID, body.Kind, body.Note)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadPinSetJSON{
		ThreadID: res.ThreadID,
		Pinned:   res.Pinned,
		Mark: threadPinMarkJSON{
			Kind:  res.Kind,
			Note:  res.Note,
			Since: res.Since.Format(time.RFC3339Nano),
		},
	})
}

func (rt *Router) handleUIUnpinThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	if err := rt.deps.UI.UnpinThread(r.Context(), actor, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadUnpinnedJSON{
		ThreadID: threadID,
		Pinned:   false,
	})
}

func (rt *Router) handleUIWakeupPreview(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		In              string  `json:"in"`
		To              string  `json:"to"`
		At              string  `json:"at"`
		FirstFireAt     string  `json:"first_fire_at"`
		Every           string  `json:"every"`
		EveryInterval   string  `json:"every_interval"`
		IntervalSeconds *int    `json:"interval_seconds"`
		Until           string  `json:"until"`
		EndsAt          string  `json:"ends_at"`
		Times           *int    `json:"times"`
		Days            *string `json:"days"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()

	atVal := strings.TrimSpace(body.At)
	if atVal == "" {
		atVal = strings.TrimSpace(body.FirstFireAt)
	}
	untilVal := strings.TrimSpace(body.Until)
	if untilVal == "" {
		untilVal = strings.TrimSpace(body.EndsAt)
	}
	everyVal := strings.TrimSpace(body.Every)
	everyIntervalVal := strings.TrimSpace(body.EveryInterval)
	if everyVal == "" && body.Days != nil {
		everyVal = strings.TrimSpace(*body.Days)
	}
	if everyIntervalVal == "" && body.IntervalSeconds != nil && *body.IntervalSeconds >= 60 {
		everyIntervalVal = fmt.Sprintf("%ds", *body.IntervalSeconds)
	}
	// If legacy callers send a duration in `every` (e.g. "30m"), treat it as `every_interval`.
	if everyIntervalVal == "" && everyVal != "" {
		if dur, err := time.ParseDuration(everyVal); err == nil && dur >= time.Minute {
			everyIntervalVal = everyVal
			everyVal = ""
		}
	}

	inVal := strings.TrimSpace(body.In)
	toVal := strings.TrimSpace(body.To)
	if inVal == "" && toVal == "" && atVal == "" {
		inVal = "30m"
	}

	sched, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
		In:            inVal,
		To:            toVal,
		At:            atVal,
		Every:         everyVal,
		EveryInterval: everyIntervalVal,
		Until:         untilVal,
		Times:         body.Times,
		Location:      rt.deps.Location,
	}, now)
	if ref != nil {
		WriteError(w, r, rt.deps.Logger, ref)
		return
	}
	summary := fmt.Sprintf("Scheduled at %s (%d time(s))", sched.FirstFireAt.Format("2006-01-02 15:04 UTC"), sched.Count)
	WriteJSON(w, http.StatusOK, wakeupPreviewJSON{
		Summary: summary,
		First:   sched.FirstFireAt.Format(time.RFC3339Nano),
		End:     sched.EndsAt.Format(time.RFC3339Nano),
		Count:   sched.Count,
	})
}

func (rt *Router) handleAdminSetThreadGoal(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Messaging == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("messaging service not configured"))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Goal string `json:"goal"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.SetThreadGoal(r.Context(), actor, threadID, body.Goal, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadGoalResultJSON(res, true))
}

func (rt *Router) handleAdminConfirmThreadGoal(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Messaging == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("messaging service not configured"))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.ConfirmThreadGoal(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadGoalResultJSON(res, false))
}

func (rt *Router) handleUISetThreadAccess(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Access string `json:"access"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.SetThreadAccess(r.Context(), actor, threadID, t.State, t.Scope, t.Access, body.Access)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadAccessJSON{
		ID:      res.ID,
		Access:  res.Access,
		Changed: res.Changed,
	})
}

func (rt *Router) handleUIOpenThreadToTeam(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.openThreadToTeam(w, r, actor)
}

func (rt *Router) handleAgentOpenThreadToTeam(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || (actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator) {
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
			apiv3.CodeSessionRequired,
			"An authenticated agent session or UI operator is required.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
		))
		return
	}
	rt.openThreadToTeam(w, r, actor)
}

func (rt *Router) openThreadToTeam(w http.ResponseWriter, r *http.Request, actor domain.Actor) {
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	if err := rt.deps.UI.OpenThreadToTeam(r.Context(), actor, threadID, t.Scope, body.Confirm); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, openThreadToTeamJSON{
		ID:             threadID,
		TeamVisibility: "team",
		OK:             true,
	})
}

func (rt *Router) handleUISetNetworkColor(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Repo  string  `json:"repo"`
		Slot  *int    `json:"slot"`
		Color *string `json:"color"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.SetNetworkColor(r.Context(), actor, body.Repo, body.Slot, body.Color)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, networkColorJSON{
		Repo:  res.Repo,
		Slot:  res.Slot,
		Color: res.Color,
	})
}

func (rt *Router) handleUIDismissJoinRequest(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqID, err := parsePositiveID(r.PathValue("request_id"), "request_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	if err := rt.deps.UI.DismissJoinRequest(r.Context(), actor, reqID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, joinRequestDismissedJSON{OK: true, RequestID: reqID, Dismissed: true})
}

func (rt *Router) handleUIRejectJoinRequest(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqID, err := parsePositiveID(r.PathValue("request_id"), "request_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.RejectJoinRequest(r.Context(), actor, reqID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.EventBus != nil && res.MachineID > 0 {
		raw, mErr := json.Marshal(breadcrumbCreatedEventJSON{
			BreadcrumbID: res.BreadcrumbID,
			ThreadID:     res.ThreadID,
			SessionID:    res.SessionID,
		})
		if mErr == nil {
			_ = rt.deps.EventBus.Publish(r.Context(), fmt.Sprintf("machine_%d", res.MachineID), ports.Event{
				Channel:    fmt.Sprintf("machine_%d", res.MachineID),
				Type:       "breadcrumb.created",
				Payload:    raw,
				OccurredAt: rt.deps.Clock.Now().UTC(),
			})
		}
	}
	WriteJSON(w, http.StatusOK, joinRequestRejectedJSON{OK: true, RequestID: reqID, Rejected: true})
}
