package gemini

import (
	"bufio"
	"encoding/json"
	"net"
	"time"

	"agora/connector/internal/contract"
)

// -- re-adoption of ACP relays when the connector starts ----------------------------------

func (a *Agent) resumeACPRelay() {
	a.mu.Lock()
	var list []*conversation
	for _, c := range a.convs {
		if c != nil && c.ACPRelay != nil {
			list = append(list, c)
		}
	}
	a.mu.Unlock()
	for _, c := range list {
		a.adoptACPRelay(c)
	}
}

func (a *Agent) adoptACPRelay(c *conversation) {
	a.mu.Lock()
	rel := c.ACPRelay
	finished := c.Terminated
	a.mu.Unlock()
	if rel == nil {
		return
	}
	if finished {
		a.dropACPRelay(c, rel)
		return
	}
	if !a.alive(rel.PID, rel.Start) || !a.alive(rel.EnginePID, rel.EngineStart) {
		a.journal("conversation %s: acp relay assumed dead (pid %d); will resume via session/resume on next message",
			c.Key, rel.PID)
		a.dropACPRelay(c, rel)
		return
	}

	conn, err := net.DialTimeout("unix", rel.Socket, 5*time.Second)
	if err != nil {
		a.journal("conversation %s: acp relay socket unreachable (%v); will resume on next message", c.Key, err)
		a.dropACPRelay(c, rel)
		return
	}
	reader, ok := readACPRelayBanner(conn, rel)
	if !ok {
		_ = conn.Close()
		a.dropACPRelay(c, rel)
		return
	}

	cfg := acpConfig{
		Key:     c.Key,
		OnUsage: func(used int64) { a.noteACPContext(c, used) },
	}
	cli := newACPClientFromStream(reader, conn, cfg, true, rel.Errors, func() { a.cutACPRelay(rel) }, false)

	adopted := a.restoreACPTurn(c, cli, rel)
	a.mu.Lock()
	c.acp = cli
	if rel.ACPSession != "" && c.Conversation == "" {
		c.Conversation = rel.ACPSession
	}
	a.mu.Unlock()

	// Start reading AFTER the watcher is registered: the buffer replayed by the relay
	// goes through handleLine without losing anything.
	cli.launchReading(reader, nil)
	a.journal("conversation %s: agy acp server readopted (relay %d, engine %d, turn in flight: %v)",
		c.Key, rel.PID, rel.EnginePID, adopted.ch != nil)

	if adopted.ch != nil {
		a.inBackground(func() { a.finishAdoptedTurn(c, cli, adopted) })
	}
}

// dropACPRelay: cuts a relay that cannot be re-adopted and forgets it.
func (a *Agent) dropACPRelay(c *conversation, rel *persistedACPRelay) {
	a.cutACPRelay(rel)
	a.mu.Lock()
	c.ACPRelay = nil
	a.mu.Unlock()
	a.persist()
}

// readACPRelayBanner: reads the banner the relay sends on connection and checks it
// designates the relay and the engine recorded for the conversation.
func readACPRelayBanner(conn net.Conn, rel *persistedACPRelay) (*bufio.Reader, bool) {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	_ = conn.SetReadDeadline(time.Time{})
	var banner acpRelayBanner
	if err != nil || json.Unmarshal(line, &banner) != nil || banner.Relay != 1 ||
		banner.PID != rel.PID || banner.Start != rel.Start ||
		banner.Engine.PID != rel.EnginePID || banner.Engine.Start != rel.EngineStart {
		return nil, false
	}
	return reader, true
}

// adoptedTurn: the turn a re-adopted relay was running when the connector restarted
// (ch is nil when there was none).
type adoptedTurn struct {
	ch       <-chan acpPromptResponse
	promptID int64
	first    bool
	msgs     []string
}

// restoreACPTurn: puts the conversation back in the turn the relay recorded, and
// watches for its end.
func (a *Agent) restoreACPTurn(c *conversation, cli *acpClient, rel *persistedACPRelay) adoptedTurn {
	t := adoptedTurn{
		promptID: rel.PromptID,
		first:    rel.First,
		msgs:     append([]string(nil), rel.InFlightMessages...),
	}
	stepBefore := -1
	if rel.StepBefore != nil {
		stepBefore = *rel.StepBefore
	}
	if !rel.InFlightTurn || t.promptID <= 0 {
		return t
	}
	a.mu.Lock()
	c.inACPTurn = true
	c.promptIDACP = t.promptID
	if t.promptID > c.lastACPPromptID {
		c.lastACPPromptID = t.promptID
	}
	c.acpStepBefore = stepBefore
	c.acpMessages = t.msgs
	if t.first && c.Conversation == "" && rel.ACPSession == "" {
		c.awaitsFirst = true
	}
	if c.TurnSince == "" {
		c.TurnSince = nowISO()
	}
	a.mu.Unlock()
	t.ch = cli.WatchAdoptedPrompt(t.promptID, func() {
		a.acknowledgeMessages(c, t.msgs)
	})
	return t
}

// finishAdoptedTurn: waits for the end of a re-adopted turn and settles it.
func (a *Agent) finishAdoptedTurn(c *conversation, cli *acpClient, t adoptedTurn) {
	resp := <-t.ch
	evicted := resp.Err != nil && !cli.Alive() && a.liveACPRelay(c)
	if evicted {
		a.finishEvictedACPTurn(c, t.promptID)
		a.forgetACPEngineIfDead(c, cli)
		return
	}
	a.finishACPTurn(c, t.promptID)
	if t.first {
		a.mu.Lock()
		c.awaitsFirst = false
		a.mu.Unlock()
	}
	if resp.Err == nil {
		a.noteACPTokens(c, resp.Usage)
		a.noteModel(c)
		if !t.first && len(t.msgs) > 0 {
			a.acknowledgeMessages(c, t.msgs)
		}
		a.journal("conversation %s: readopted acp turn completed (%s)", c.Key, a.saidReply(c, resp.Text))
	} else {
		a.failAdoptedTurn(c, cli, t.first, resp.Err)
	}
	a.mu.Lock()
	stillActive := c.inACPTurn
	a.mu.Unlock()
	if !stillActive {
		if l, ok := a.deliveries.ByKey(c.Key).(*agentDelivery); ok {
			l.restart()
		}
	}
}

func (a *Agent) failAdoptedTurn(c *conversation, cli *acpClient, first bool, err error) {
	if !cli.Alive() {
		a.forgetACPEngineIfDead(c, cli)
	}
	a.journal("conversation %s: readopted acp turn failed: %v", c.Key, contract.JournalCause(err.Error()))
	if !a.GaveUpOnModelGone(c.Key, first, err.Error()) && (first || !OutOfCreditSign(err.Error())) {
		a.TurnFailed(c.Key, first, err.Error())
	}
}
