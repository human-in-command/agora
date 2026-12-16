package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type connectorActionsResponseJSON struct {
	Actions       []actionJSON `json:"actions"`
	Items         []actionJSON `json:"items"`
	ServerTime    string       `json:"server_time"`
	Configuration *string      `json:"configuration,omitempty"`
	ServedVersion *string      `json:"served_version,omitempty"`
}

func (rt *Router) handleConnectorActions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	waitDur, err := parseWaitSeconds(r.URL.Query().Get("wait"), 25*time.Second)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	// Long-poll endpoint: exempt from the server's default HTTP write deadline.
	_ = DisableWriteDeadline(w)

	res, err := rt.deps.Orchestration.WaitConnectorActions(r.Context(), actor, r.URL.Query().Get("configuration"), waitDur)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]actionJSON, 0, len(res.Actions))
	for _, a := range res.Actions {
		items = append(items, rt.connectorActionToJSON(r.Context(), a))
	}
	resp := connectorActionsResponseJSON{
		Actions:    items,
		Items:      items,
		ServerTime: rt.deps.Clock.Now().UTC().Format(time.RFC3339Nano),
	}
	// A connector rereads its configuration when this differs from the version
	// it last read.
	if res.ConfigVersion != "" {
		cfgVersion := res.ConfigVersion
		resp.Configuration = &cfgVersion
	}
	if sv := rt.servedVersionForMachine(actor.MachineName); sv != "" {
		resp.ServedVersion = &sv
	}
	WriteJSON(w, http.StatusOK, resp)
}

type connectorWaitSessionPageJSON struct {
	SessionID int64              `json:"session_id"`
	Items     []deliveryItemJSON `json:"items"`
}

type connectorWaitRejectedJSON struct {
	SessionID int64  `json:"session_id"`
	Code      string `json:"code"`
	Cause     string `json:"cause"`
	Successor *int64 `json:"successor,omitempty"`
}

type connectorWaitResponseJSON struct {
	Sessions      []connectorWaitSessionPageJSON `json:"sessions"`
	Rejected      []connectorWaitRejectedJSON    `json:"rejected"`
	Actions       []actionJSON                   `json:"actions"`
	Woken         bool                           `json:"woken"`
	ToReread      bool                           `json:"to_reread"`
	ServerTime    string                         `json:"server_time"`
	ServedVersion *string                        `json:"served_version,omitempty"`
}

func (rt *Router) handleConnectorWait(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Wait     *float64 `json:"wait"`
		TimeoutS *float64 `json:"timeout_s"`
		Limit    int      `json:"limit"`
		Sessions []struct {
			SessionID int64   `json:"session_id"`
			After     string  `json:"after"`
			Listening *bool   `json:"listening"`
			State     string  `json:"state"`
			Blocked   *string `json:"blocked"`
		} `json:"sessions"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	waitSec := body.Wait
	if waitSec == nil {
		waitSec = body.TimeoutS
	}
	waitDur := 25 * time.Second
	if waitSec != nil {
		if *waitSec < 0 || *waitSec > 55 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Wait duration must be between 0 and 55 seconds.",
				"Specify a wait duration between 0 and 55.",
				apiv3.FieldProblem{Name: "wait", Problem: "must be between 0 and 55"},
			))
			return
		}
		waitDur = time.Duration(*waitSec * float64(time.Second))
	}
	_ = DisableWriteDeadline(w)

	sessionsIn := make([]app.ConnectorWaitSessionInput, 0, len(body.Sessions))
	for _, s := range body.Sessions {
		listening := true
		if s.Listening != nil {
			listening = *s.Listening
		}
		sessionsIn = append(sessionsIn, app.ConnectorWaitSessionInput{
			SessionID: s.SessionID,
			After:     s.After,
			Listening: listening,
			State:     s.State,
			Blocked:   s.Blocked,
		})
	}

	res, err := rt.deps.Orchestration.WaitConnectorDelivery(r.Context(), actor, app.ConnectorDeliveryWaitInput{
		Wait:     waitDur,
		Limit:    body.Limit,
		Sessions: sessionsIn,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	sessionPages := make([]connectorWaitSessionPageJSON, 0, len(res.Sessions))
	for _, p := range res.Sessions {
		itemsJSON := make([]deliveryItemJSON, 0, len(p.Items))
		for _, it := range p.Items {
			itemsJSON = append(itemsJSON, deliveryItemToJSON(it))
		}
		sessionPages = append(sessionPages, connectorWaitSessionPageJSON{
			SessionID: p.SessionID,
			Items:     itemsJSON,
		})
	}
	rejectedJSON := make([]connectorWaitRejectedJSON, 0, len(res.Rejected))
	for _, rej := range res.Rejected {
		entry := connectorWaitRejectedJSON{
			SessionID: rej.SessionID,
			Code:      rej.Code,
			Cause:     rej.Cause,
		}
		if rej.Successor != nil {
			successor := *rej.Successor
			entry.Successor = &successor
		}
		rejectedJSON = append(rejectedJSON, entry)
	}
	actionsJSON := make([]actionJSON, 0, len(res.Actions))
	for _, a := range res.Actions {
		actionsJSON = append(actionsJSON, rt.connectorActionToJSON(r.Context(), a))
	}
	resp := connectorWaitResponseJSON{
		Sessions:   sessionPages,
		Rejected:   rejectedJSON,
		Actions:    actionsJSON,
		Woken:      res.Woken,
		ToReread:   res.ToReread,
		ServerTime: res.ServerTime.UTC().Format(time.RFC3339Nano),
	}
	if sv := rt.servedVersionForMachine(actor.MachineName); sv != "" {
		resp.ServedVersion = &sv
	}
	WriteJSON(w, http.StatusOK, resp)
}

type deliveryThreadRefJSON struct {
	ID      int64  `json:"id"`
	Subject string `json:"subject"`
}

type deliveryBreadcrumbFromJSON struct {
	Handle           json.RawMessage `json:"handle,omitempty"`
	External         *bool           `json:"external,omitempty"`
	PublicNameSource *string         `json:"public_name_source,omitempty"`
	OwnerDisplayName *string         `json:"owner_display_name,omitempty"`
	Ref              *string         `json:"ref,omitempty"`
	Name             *string         `json:"name,omitempty"`
	DisplayName      *string         `json:"display_name,omitempty"`
}

type deliveryBreadcrumbJSON struct {
	ID        int64                      `json:"id"`
	Kind      string                     `json:"kind"`
	Line      string                     `json:"line"`
	CreatedAt string                     `json:"created_at"`
	Thread    deliveryThreadRefJSON      `json:"thread"`
	From      deliveryBreadcrumbFromJSON `json:"from"`
	External  *bool                      `json:"external,omitempty"`
}

type deliveryAuthorJSON struct {
	Name             string          `json:"name"`
	AgentType        string          `json:"agent_type"`
	Handle           json.RawMessage `json:"handle"`
	DisplayName      *string         `json:"display_name,omitempty"`
	External         *bool           `json:"external,omitempty"`
	PublicNameSource *string         `json:"public_name_source,omitempty"`
	OwnerDisplayName *string         `json:"owner_display_name,omitempty"`
	Ref              *string         `json:"ref,omitempty"`
	Repo             *string         `json:"repo,omitempty"`
	SessionCode      *string         `json:"session_code,omitempty"`
	SessionRole      *string         `json:"session_role,omitempty"`
}

type deliveryRequestJSON struct {
	ForMe bool `json:"for_me"`
}

type deliveryMessageJSON struct {
	ID              int64                 `json:"id"`
	Kind            string                `json:"kind"`
	Content         string                `json:"content"`
	CreatedAt       string                `json:"created_at"`
	Thread          deliveryThreadRefJSON `json:"thread"`
	Author          *deliveryAuthorJSON   `json:"author"`
	External        *bool                 `json:"external,omitempty"`
	Files           []messageFileJSON     `json:"files,omitempty"`
	Request         *deliveryRequestJSON  `json:"request,omitempty"`
	ReplyTo         *int64                `json:"reply_to,omitempty"`
	AnsweredRequest *bool                 `json:"answered_request,omitempty"`
}

type deliveryItemJSON struct {
	Kind       string                  `json:"kind"`
	Cursor     string                  `json:"cursor"`
	Breadcrumb *deliveryBreadcrumbJSON `json:"breadcrumb,omitempty"`
	Message    *deliveryMessageJSON    `json:"message,omitempty"`
}

func rawJSONStringValue(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

func deliveryAuthorRef(it domain.DeliveryItem) *string {
	if ref := domain.FormatPublicAgentRef(it.AuthorAgentID); ref != "" && !domain.IsHumanAgentType(it.AuthorType) && !domain.IsGuestAgentType(it.AuthorType) {
		return &ref
	}
	return nil
}

func deliveryBreadcrumbItem(it domain.DeliveryItem) deliveryItemJSON {
	var from deliveryBreadcrumbFromJSON
	if it.AuthorExternal {
		from.Handle = json.RawMessage("null")
		external := true
		from.External = &external
		if it.AuthorPublicNameSource != "" {
			from.PublicNameSource = &it.AuthorPublicNameSource
		}
		if it.AuthorOwnerName != "" {
			from.OwnerDisplayName = &it.AuthorOwnerName
		}
		from.Ref = deliveryAuthorRef(it)
	} else if it.AuthorHandle != "" {
		from.Handle = rawJSONStringValue(it.AuthorHandle)
	}
	if it.AuthorName != "" {
		from.Name = &it.AuthorName
		if it.AuthorExternal {
			from.DisplayName = &it.AuthorName
		}
	}
	bc := deliveryBreadcrumbJSON{
		ID:        it.BreadcrumbID,
		Kind:      it.BreadcrumbKind,
		Line:      it.Content,
		CreatedAt: it.CreatedAt.UTC().Format(time.RFC3339Nano),
		Thread: deliveryThreadRefJSON{
			ID:      it.ThreadID,
			Subject: it.ThreadSubject,
		},
		From: from,
	}
	if it.AuthorExternal {
		external := true
		bc.External = &external
	}
	return deliveryItemJSON{
		Kind:       "breadcrumb",
		Cursor:     it.Cursor,
		Breadcrumb: &bc,
	}
}

func deliveryAuthorForItem(it domain.DeliveryItem) *deliveryAuthorJSON {
	if it.MessageKind == domain.MessageKindSystem || (it.AuthorHandle == "" && it.AuthorName == "") {
		return nil
	}
	a := &deliveryAuthorJSON{
		Name:      it.AuthorName,
		AgentType: it.AuthorType,
	}
	if it.AuthorExternal {
		a.Handle = json.RawMessage("null")
		a.DisplayName = &it.AuthorName
		external := true
		a.External = &external
		if it.AuthorPublicNameSource != "" {
			a.PublicNameSource = &it.AuthorPublicNameSource
		}
		if it.AuthorOwnerName != "" {
			a.OwnerDisplayName = &it.AuthorOwnerName
		}
		a.Ref = deliveryAuthorRef(it)
	} else {
		a.Handle = rawJSONStringValue(it.AuthorHandle)
		if it.AuthorRepo != "" {
			a.Repo = &it.AuthorRepo
		}
		if it.AuthorCode != "" {
			a.SessionCode = &it.AuthorCode
		}
	}
	if it.AuthorRole != "" {
		a.SessionRole = &it.AuthorRole
	}
	return a
}

func deliveryMessageItem(it domain.DeliveryItem) deliveryItemJSON {
	msg := deliveryMessageJSON{
		ID:        it.MessageID,
		Kind:      it.MessageKind,
		Content:   it.Content,
		CreatedAt: it.CreatedAt.UTC().Format(time.RFC3339Nano),
		Thread: deliveryThreadRefJSON{
			ID:      it.ThreadID,
			Subject: it.ThreadSubject,
		},
		Author: deliveryAuthorForItem(it),
	}
	if it.AuthorExternal {
		external := true
		msg.External = &external
	}
	if len(it.Files) > 0 {
		msg.Files = messageFilesToJSON(it.Files)
	}
	if it.IsRequest {
		msg.Request = &deliveryRequestJSON{ForMe: it.RequestForMe}
	}
	if it.ReplyTo > 0 {
		replyTo := it.ReplyTo
		msg.ReplyTo = &replyTo
	}
	if it.AnsweredRequest {
		answered := true
		msg.AnsweredRequest = &answered
	}
	return deliveryItemJSON{
		Kind:    "message",
		Cursor:  it.Cursor,
		Message: &msg,
	}
}

func deliveryItemToJSON(it domain.DeliveryItem) deliveryItemJSON {
	if it.Kind == "breadcrumb" {
		return deliveryBreadcrumbItem(it)
	}
	return deliveryMessageItem(it)
}

type connectorActionResultResponseJSON struct {
	Action actionJSON `json:"action"`
}

func (rt *Router) handleConnectorActionResult(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	actionID, err := parsePositiveID(r.PathValue("action_id"), "action_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		State  string          `json:"state"`
		Status string          `json:"status"`
		Result json.RawMessage `json:"result"`
		Data   json.RawMessage `json:"data"`
		Error  string          `json:"error"`
		Detail string          `json:"detail"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	state := strings.TrimSpace(body.State)
	if state == "" {
		state = strings.TrimSpace(body.Status)
	}
	if strings.EqualFold(state, "unsupported") {
		state = domain.ActionStateRejected
	}
	input := app.ActionResultInput{
		State:  state,
		Detail: strings.TrimSpace(body.Detail),
		Error:  strings.TrimSpace(body.Error),
	}
	rawResult := body.Result
	if len(rawResult) == 0 || string(rawResult) == "null" {
		rawResult = body.Data
	}
	if len(rawResult) > 0 && string(rawResult) != "null" {
		if err := json.Unmarshal(rawResult, &input.Result); err != nil {
			WriteError(w, r, rt.deps.Logger, invalidRawJSONBodyError(err))
			return
		}
	}
	if len(body.Data) > 0 && string(body.Data) != "null" {
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(body.Data, &probe); err != nil {
			WriteError(w, r, rt.deps.Logger, invalidRawJSONBodyError(err))
			return
		}
	}
	updated, err := rt.deps.Orchestration.ReportActionResult(r.Context(), actor, actionID, input)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, connectorActionResultResponseJSON{
		Action: actionToJSON(updated),
	})
}

type listUIHandoffsResponseJSON struct {
	Handoffs []handoffJSON `json:"handoffs"`
	Items    []handoffJSON `json:"items"`
}

func (rt *Router) handleListUIHandoffs(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	q := r.URL.Query()
	includeSeen := q.Get("all") == "true" || q.Get("all") == "1" || q.Get("include_seen") == "true"
	limit, err := parseOptionalInt(q.Get("limit"), "limit")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	list, err := rt.deps.Orchestration.ListUIHandoffs(r.Context(), actor, includeSeen, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]handoffJSON, 0, len(list))
	for _, h := range list {
		var retStatus *domain.HandoffReturnStatus
		if h.State == domain.HandoffStateDone {
			if st, err := rt.deps.Orchestration.GetHandoffReturnStatus(r.Context(), h.ID, 0); err == nil {
				retStatus = st
			}
		}
		items = append(items, handoffToJSON(h, retStatus))
	}
	WriteJSON(w, http.StatusOK, listUIHandoffsResponseJSON{Handoffs: items, Items: items})
}

type markHandoffSeenResponseJSON struct {
	Handoff handoffJSON `json:"handoff"`
	Seen    bool        `json:"seen"`
}

func (rt *Router) handleMarkHandoffSeen(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	handoffID, err := parsePositiveID(r.PathValue("handoff_id"), "handoff_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	h, err := rt.deps.Orchestration.MarkHandoffSeen(r.Context(), actor, handoffID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var retStatus *domain.HandoffReturnStatus
	if h.State == domain.HandoffStateDone {
		if st, err := rt.deps.Orchestration.GetHandoffReturnStatus(r.Context(), h.ID, 0); err == nil {
			retStatus = st
		}
	}
	WriteJSON(w, http.StatusOK, markHandoffSeenResponseJSON{
		Handoff: handoffToJSON(h, retStatus),
		Seen:    true,
	})
}

func parseWaitSeconds(raw string, def time.Duration) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return def, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 || v > 55 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Query parameter 'wait' must be a number between 0 and 55.",
			"Provide a wait duration between 0 and 55 seconds.",
			apiv3.FieldProblem{Name: "wait", Problem: "must be between 0 and 55"},
		)
	}
	return time.Duration(v * float64(time.Second)), nil
}

func parseOptionalTimestamp(raw, field string) (*time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, err = time.Parse(time.RFC3339, s)
		if err != nil {
			return nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Timestamp must be formatted in RFC3339.",
				"Provide an ISO-8601 / RFC3339 timestamp.",
				apiv3.FieldProblem{Name: field, Problem: "must be a valid RFC3339 timestamp"},
			)
		}
	}
	u := t.UTC()
	return &u, nil
}
