package httpapi

import (
	"time"
)

// Typed JSON payloads and responses for the UI action handlers. Every struct
// mirrors the exact keys and nullability the previous untyped literals
// produced: nullable fields use pointers, optional fields use omitempty.

// uiMessageCreatedEvent is the SSE payload published on "message.created".
type uiMessageCreatedEvent struct {
	ThreadID  int64 `json:"thread_id"`
	MessageID int64 `json:"message_id"`
}

// uiPostedMessageAuthor is the author object of a message posted from the UI.
type uiPostedMessageAuthor struct {
	Handle      string  `json:"handle"`
	Name        string  `json:"name"`
	DisplayName string  `json:"display_name"`
	Machine     string  `json:"machine"`
	AgentType   string  `json:"agent_type"`
	Repo        string  `json:"repo"`
	SessionID   *int64  `json:"session_id"`
	SessionCode *string `json:"session_code"`
	SessionRole *string `json:"session_role"`
}

// uiPostedMessage is the message object of the POST /api/v3/ui/message response.
type uiPostedMessage struct {
	ID         int64                 `json:"id"`
	ThreadID   int64                 `json:"thread_id"`
	Kind       string                `json:"kind"`
	Author     uiPostedMessageAuthor `json:"author"`
	Content    string                `json:"content"`
	ReplyTo    *int64                `json:"reply_to"`
	ViewingDoc *int64                `json:"viewing_doc"`
	CreatedAt  string                `json:"created_at"`
}

// uiPostMessageResponse is the top-level POST /api/v3/ui/message response;
// refs is only present when the text carries resolvable references.
type uiPostMessageResponse struct {
	Message uiPostedMessage `json:"message"`
	Refs    any             `json:"refs,omitempty"`
}

// uiTerminateBatchResult is one entry of the terminate-sessions batch results.
type uiTerminateBatchResult struct {
	SessionID int64  `json:"session_id"`
	OK        bool   `json:"ok"`
	Status    int    `json:"status,omitempty"`
	Code      string `json:"code,omitempty"`
	Reason    string `json:"reason,omitempty"`
	State     string `json:"state,omitempty"`
	ActionID  *int64 `json:"action_id,omitempty"`
}

// uiTerminateBatchResponse is the terminate-sessions batch response.
type uiTerminateBatchResponse struct {
	Results []uiTerminateBatchResult `json:"results"`
	Done    int                      `json:"done"`
	Refused int                      `json:"refused"`
}

// uiHandoffBatchResult is one entry of the handoffs batch results.
type uiHandoffBatchResult struct {
	SessionID int64  `json:"session_id"`
	OK        bool   `json:"ok"`
	Status    int    `json:"status,omitempty"`
	Reason    string `json:"reason,omitempty"`
	HandoffID *int64 `json:"handoff_id,omitempty"`
	State     string `json:"state,omitempty"`
}

// uiHandoffBatchResponse is the handoffs batch response.
type uiHandoffBatchResponse struct {
	Results []uiHandoffBatchResult `json:"results"`
	Done    int                    `json:"done"`
	Refused int                    `json:"refused"`
}

// uiHandoffNoteResponse is the GET handoff-note response.
type uiHandoffNoteResponse struct {
	ID          int64   `json:"id"`
	SessionID   int64   `json:"session_id"`
	State       string  `json:"state"`
	Body        string  `json:"body"`
	HandoffNote string  `json:"handoff_note"`
	DepositedAt *string `json:"deposited_at"`
}

// uiSetSessionRoleResponse is the POST session role response.
type uiSetSessionRoleResponse struct {
	ID        int64  `json:"id"`
	SessionID int64  `json:"session_id"`
	Code      string `json:"code"`
	Role      string `json:"role"`
}

// uiSetSessionEffortResponse is the POST session effort response.
type uiSetSessionEffortResponse struct {
	ID        int64  `json:"id"`
	ActionID  int64  `json:"action_id"`
	State     string `json:"state"`
	SessionID int64  `json:"session_id"`
	Reasoning string `json:"reasoning"`
}

// uiCloseActionSeenResponse is the "seen" branch of the close-action response.
type uiCloseActionSeenResponse struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	State string `json:"state"`
	Seen  bool   `json:"seen"`
}

// uiCloseActionResponse is the terminal close-action response.
type uiCloseActionResponse struct {
	ID         int64  `json:"id"`
	Type       string `json:"type"`
	State      string `json:"state"`
	FinishedAt string `json:"finished_at"`
}

// uiInstallationCodeResponse is the POST installation code response.
type uiInstallationCodeResponse struct {
	Code      string            `json:"code"`
	ExpiresAt string            `json:"expires_at"`
	ExpiresIn int               `json:"expires_in"`
	Commands  map[string]string `json:"commands"`
	Machine   string            `json:"machine,omitempty"`
}

// uiActionFinishedAt formats a completion timestamp the way the previous
// untyped literals did (RFC3339Nano, UTC).
func uiActionFinishedAt(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// nilableTimeStr formats an optional timestamp: nil stays null.
func nilableTimeStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	v := t.UTC().Format(time.RFC3339Nano)
	return &v
}
