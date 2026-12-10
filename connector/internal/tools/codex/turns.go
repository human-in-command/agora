package codex

import "encoding/json"

// noteTurn: a daemon message that says how a turn of a thread Agora spawned
// went. A spent plan is said elsewhere (usage.go), unless it fails the first turn.
func (c *Codex) noteTurn(m Message) {
	var p struct {
		ThreadID  string `json:"threadId"`
		WillRetry bool   `json:"willRetry"`
		Error     struct {
			Message string          `json:"message"`
			Info    json.RawMessage `json:"codexErrorInfo"`
		} `json:"error"`
		Turn struct {
			Status string `json:"status"`
		} `json:"turn"`
	}
	switch m.Method {
	case "error", "turn/completed":
	default:
		return
	}
	if json.Unmarshal(m.Params, &p) != nil || p.ThreadID == "" || p.WillRetry {
		return
	}
	if _, spawned := readLaunchRecord(c.mailboxes, p.ThreadID); !spawned {
		return
	}
	if m.Method == "turn/completed" {
		c.firstTurns.Delete(p.ThreadID)
		if p.Turn.Status == "completed" {
			c.TurnSucceeded(p.ThreadID)
		}
		return
	}
	_, first := c.firstTurns.Load(p.ThreadID)
	var kind string
	_ = json.Unmarshal(p.Error.Info, &kind)
	if !first && limitKind(kind) {
		return
	}
	// Off the goroutine that reads the daemon: the report goes over the network.
	go c.TurnFailed(p.ThreadID, first, p.Error.Message)
}
