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
		a.cutACPRelay(rel)
		a.mu.Lock()
		c.ACPRelay = nil
		a.mu.Unlock()
		a.persist()
		return
	}
	if !a.alive(rel.PID, rel.Start) || !a.alive(rel.EnginePID, rel.EngineStart) {
		a.journal("conversation %s: acp relay assumed dead (pid %d); will resume via session/resume on next message",
			c.Key, rel.PID)
		a.cutACPRelay(rel)
		a.mu.Lock()
		c.ACPRelay = nil
		a.mu.Unlock()
		a.persist()
		return
	}

	cut := func() { a.cutACPRelay(rel) }
	conn, err := net.DialTimeout("unix", rel.Socket, 5*time.Second)
	if err != nil {
		a.journal("conversation %s: acp relay socket unreachable (%v); will resume on next message", c.Key, err)
		cut()
		a.mu.Lock()
		c.ACPRelay = nil
		a.mu.Unlock()
		a.persist()
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	_ = conn.SetReadDeadline(time.Time{})
	var banner acpRelayBanner
	if err != nil || json.Unmarshal(line, &banner) != nil || banner.Relay != 1 ||
		banner.PID != rel.PID || banner.Start != rel.Start ||
		banner.Engine.PID != rel.EnginePID || banner.Engine.Start != rel.EngineStart {
		_ = conn.Close()
		cut()
		a.mu.Lock()
		c.ACPRelay = nil
		a.mu.Unlock()
		a.persist()
		return
	}

	cfg := acpConfig{
		Key:     c.Key,
		OnUsage: func(used int64) { a.noteACPContext(c, used) },
	}
	cli := newACPClientFromStream(reader, conn, cfg, true, rel.Errors, cut, false)

	var adoptedCh <-chan acpPromptResponse
	promptID := rel.PromptID
	first := rel.First
	msgs := append([]string(nil), rel.InFlightMessages...)
	stepBefore := -1
	if rel.StepBefore != nil {
		stepBefore = *rel.StepBefore
	}
	if rel.InFlightTurn && promptID > 0 {
		a.mu.Lock()
		c.inACPTurn = true
		c.promptIDACP = promptID
		if promptID > c.lastACPPromptID {
			c.lastACPPromptID = promptID
		}
		c.acpStepBefore = stepBefore
		c.acpMessages = msgs
		if first && c.Conversation == "" && rel.ACPSession == "" {
			c.awaitsFirst = true
		}
		if c.TurnSince == "" {
			c.TurnSince = nowISO()
		}
		a.mu.Unlock()
		adoptedCh = cli.WatchAdoptedPrompt(promptID, func() {
			a.acknowledgeMessages(c, msgs)
		})
	}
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
		c.Key, rel.PID, rel.EnginePID, adoptedCh != nil)

	if adoptedCh != nil {
		a.inBackground(func() {
			resp := <-adoptedCh
			evicted := resp.Err != nil && !cli.Alive() && a.liveACPRelay(c)
			if evicted {
				a.finishEvictedACPTurn(c, promptID)
				a.forgetACPEngineIfDead(c, cli)
				return
			}
			a.finishACPTurn(c, promptID)
			if first {
				a.mu.Lock()
				c.awaitsFirst = false
				a.mu.Unlock()
			}
			if resp.Err == nil {
				a.noteACPTokens(c, resp.Usage)
				a.noteModel(c)
				if !first && len(msgs) > 0 {
					a.acknowledgeMessages(c, msgs)
				}
				a.journal("conversation %s: readopted acp turn completed (%s)", c.Key, a.saidReply(c, resp.Text))
			} else {
				if !cli.Alive() {
					a.forgetACPEngineIfDead(c, cli)
				}
				a.journal("conversation %s: readopted acp turn failed: %v", c.Key, contract.JournalCause(resp.Err.Error()))
				if !a.GaveUpOnModelGone(c.Key, first, resp.Err.Error()) && (first || !OutOfCreditSign(resp.Err.Error())) {
					a.TurnFailed(c.Key, first, resp.Err.Error())
				}
			}
			a.mu.Lock()
			stillActive := c.inACPTurn
			a.mu.Unlock()
			if !stillActive {
				if l, ok := a.deliveries.ByKey(c.Key).(*agentDelivery); ok {
					l.restart()
				}
			}
		})
	}
}
