package httpapi

import (
	"encoding/json"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// forYouQuestionJSON is a question waiting for the human in For You. Fields
// follow the sorted JSON names, the order the former map encoder used. A
// foreign author shows only what the viewer may know.
type forYouQuestionJSON struct {
	forYouSpaces
	AuthorAgentType        string  `json:"author_agent_type,omitempty"`
	AuthorExternal         bool    `json:"author_external,omitempty"`
	AuthorHandle           string  `json:"author_handle"`
	AuthorOwnerDisplayName string  `json:"author_owner_display_name,omitempty"`
	AuthorPublicNameSource string  `json:"author_public_name_source,omitempty"`
	AuthorRef              string  `json:"author_ref,omitempty"`
	AuthorRepo             *string `json:"author_repo"`
	AuthorSessionCode      *string `json:"author_session_code"`
	AuthorSessionRole      *string `json:"author_session_role"`
	Content                string  `json:"content"`
	CreatedAt              string  `json:"created_at"`
	Late                   *string `json:"late"`
	MessageID              int64   `json:"message_id"`
	Options                any     `json:"options"`
	Recommended            *int    `json:"recommended"`
	RemindBack             bool    `json:"remind_back,omitempty"`
	RequestID              int64   `json:"request_id"`
	Summary                string  `json:"summary"`
	ThreadID               int64   `json:"thread_id"`
	ThreadSubject          string  `json:"thread_subject"`
}

func (q *forYouQuestionJSON) threadID() int64 { return q.ThreadID }

// forYouQuestions lists the pending requests as For You questions.
func forYouQuestions(pending []ports.UIPendingRequest, now time.Time) []forYouQuestionJSON {
	out := make([]forYouQuestionJSON, 0, len(pending))
	for _, q := range pending {
		out = append(out, forYouQuestionOf(q, now))
	}
	return out
}

func forYouQuestionOf(q ports.UIPendingRequest, now time.Time) forYouQuestionJSON {
	var opts any
	if len(q.Options) > 0 {
		_ = json.Unmarshal(q.Options, &opts)
	}
	content := strings.TrimSpace(q.Content)
	if content == "" {
		content = strings.TrimSpace(q.Summary)
	}
	out := forYouQuestionJSON{
		AuthorHandle:      q.AuthorHandle,
		AuthorRepo:        q.AuthorRepo,
		AuthorSessionCode: q.AuthorSessionCode,
		AuthorSessionRole: q.AuthorSessionRole,
		Content:           content,
		CreatedAt:         q.CreatedAt.UTC().Format(time.RFC3339Nano),
		Late:              computeRequestLate(q, now, 15),
		MessageID:         q.MessageID,
		Options:           opts,
		Recommended:       q.Recommended,
		RemindBack:        domain.ReminderRankAt(q.RemindAt, now) == domain.ReminderRankTop,
		RequestID:         q.MessageID,
		Summary:           q.Summary,
		ThreadID:          q.ThreadID,
		ThreadSubject:     q.ThreadSubject,
	}
	if q.AuthorExternal {
		out.AuthorExternal = true
		if q.AuthorAgentType != "" {
			out.AuthorAgentType = formatAgentTypeV3(q.AuthorAgentType)
		}
		out.AuthorPublicNameSource = q.AuthorPublicNameSource
		out.AuthorOwnerDisplayName = q.AuthorOwnerName
		out.AuthorRef = q.AuthorRef
	}
	return out
}

// forYouQuestionRefTexts collects the texts of the questions in which
// references are resolved: bodies, summaries and option labels.
func forYouQuestionRefTexts(questions []forYouQuestionJSON) []string {
	refTexts := make([]string, 0, len(questions)*2)
	for _, q := range questions {
		if q.Content != "" {
			refTexts = append(refTexts, q.Content)
		}
		if q.Summary != "" {
			refTexts = append(refTexts, q.Summary)
		}
		refTexts = appendOptionRefTexts(refTexts, q.Options)
	}
	return refTexts
}
