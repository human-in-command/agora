package opencode

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"agora/connector/internal/tools/turnspine"
)

// sessionMessage: a message of a session as the server lists it.
type sessionMessage struct {
	ID       string
	Role     string
	ParentID string
	Text     string
	// Done: an assistant message whose answer is complete.
	Done bool
}

// fetchMessages: `GET /session/{id}/message` — the last `limit` messages (0: all of them).
func fetchMessages(hc *http.Client, url, pw, sid string, limit int) ([]sessionMessage, error) {
	target := url + "/session/" + sid + "/message"
	if limit > 0 {
		target += "?limit=" + strconv.Itoa(limit)
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(serverUser, pw)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("messages: %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	return parseMessages(raw)
}

// errTruncated: the cap is reached before the first message handed — it will not change by asking again.
var errTruncated = errors.New("messages: the last ones read do not reach the first one handed")

// fetchSince: the messages of the session back to the first one handed to the turn (`floor`):
// the window grows (finalLimit, then 4× each time) until it reaches that id or the whole
// session. Past maxLimit the reading FAILS — a truncated listing is never taken for "not seen".
func fetchSince(hc *http.Client, url, pw, sid, floor string) ([]sessionMessage, error) {
	for limit := finalLimit; ; limit *= 4 {
		msgs, err := fetchMessages(hc, url, pw, sid, limit)
		if err != nil {
			return nil, err
		}
		if len(msgs) < limit || floor == "" || (len(msgs) > 0 && msgs[0].ID <= floor) {
			return msgs, nil
		}
		if limit*4 > maxLimit {
			return nil, errTruncated
		}
	}
}

// parseMessages (pure): the server's listing of a session.
func parseMessages(raw []byte) ([]sessionMessage, error) {
	var list []struct {
		Info struct {
			ID       string `json:"id"`
			Role     string `json:"role"`
			ParentID string `json:"parentID"`
			Time     struct {
				Completed *float64 `json:"completed"`
			} `json:"time"`
		} `json:"info"`
		Parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"parts"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	out := make([]sessionMessage, 0, len(list))
	for _, m := range list {
		var text []string
		for _, p := range m.Parts {
			if p.Type == "text" && p.Text != "" {
				text = append(text, p.Text)
			}
		}
		out = append(out, sessionMessage{ID: m.Info.ID, Role: m.Info.Role, ParentID: m.Info.ParentID, Text: strings.Join(text, "\n"),
			Done: m.Info.Time.Completed != nil})
	}
	return out, nil
}

// answeredUsers (pure): the user messages a step of the model started after AND with them
// in view: the assistant's `parentID` is the last user message it saw when it began, so a
// message is answered once an assistant has a parent at or after it (ids ascend with time).
// A message posted after a step read the session, but before that step's assistant was
// created, has an id below the assistant's yet is NOT seen by it: its parent is earlier.
// (Two messages posted in one step share one answer.)
func answeredUsers(msgs []sessionMessage) []sessionMessage {
	var lastParent string
	for _, m := range msgs {
		if m.Role == "assistant" && m.ParentID > lastParent {
			lastParent = m.ParentID
		}
	}
	var out []sessionMessage
	for _, m := range msgs {
		if m.Role == "user" && lastParent >= m.ID {
			out = append(out, m)
		}
	}
	return out
}

// settled (pure): nothing is left for the server to do FOR THIS TURN — every message
// the turn handed (those with a hand marker) is answered, and the answers from the first
// of them on are complete. Older messages of the session, with or without an answer,
// are not waited for. No message handed: settled.
func settled(msgs []sessionMessage) bool {
	first := ""
	answered := map[string]bool{}
	for _, m := range answeredUsers(msgs) {
		answered[m.ID] = true
	}
	for _, m := range msgs {
		if m.Role != "user" || len(turnspine.MarkersIn(m.Text)) == 0 {
			continue
		}
		if first == "" {
			first = m.ID
		}
		if !answered[m.ID] {
			return false
		}
	}
	for _, m := range msgs {
		if first != "" && m.Role == "assistant" && m.ID > first && !m.Done {
			return false
		}
	}
	return true
}

// enteredLines (pure): the `odea_entered` lines written for the answered user messages
// that carry a hand marker.
func enteredLines(sid string, msgs []sessionMessage) []string {
	var lines []string
	for _, m := range answeredUsers(msgs) {
		if len(turnspine.MarkersIn(m.Text)) == 0 {
			continue
		}
		b, _ := json.Marshal(map[string]any{"type": "odea_entered", "sessionID": sid, "part": map[string]string{"text": m.Text}})
		lines = append(lines, string(b))
	}
	return lines
}
