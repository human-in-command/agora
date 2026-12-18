package gemini

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

)

// -- ACP orchestration of a conversation --------------------------------------------------

func isUnknownACPSession(err error) bool {
	var er *acpRPCError
	if !errors.As(err, &er) {
		return false
	}
	m := strings.ToLower(er.Message)
	return strings.Contains(m, "failed to read session") || strings.Contains(m, "not found") || strings.Contains(m, "unknown session")
}

func (a *Agent) acpLock(key string) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.acpLocks == nil {
		a.acpLocks = map[string]*sync.Mutex{}
	}
	m := a.acpLocks[key]
	if m == nil {
		m = &sync.Mutex{}
		a.acpLocks[key] = m
	}
	return m
}

// ensureACPEngine: returns the warm ACP server of `c` (and its active
// `sessionId`), or starts it, initializes it (`initialize` + `session/new` or
// `session/resume`, carrying the resolved project MCP servers) and sets the
// conversation's model on it (`session/set_model`). When `initialMCP` is nil
// (engine restart / resume), global MCP policy and `<folder>/.mcp.json` are
// re-checked and resolved fresh before starting `agy acp`.
// Held under the ACP lock of the key: never two concurrent starts for the same
// session.
func (a *Agent) ensureACPEngine(c *conversation, bin, folder, role string, args []string, extraEnv map[string]string, initialMCP []map[string]any) (acpEngine, string, error) {
	mu := a.acpLock(c.Key)
	mu.Lock()
	defer mu.Unlock()

	a.mu.Lock()
	if c.Terminated {
		a.mu.Unlock()
		return nil, "", errors.New("conversation ended")
	}
	existing := c.acp
	conv := c.Conversation
	model := c.Model
	rel := c.ACPRelay
	a.mu.Unlock()

	if existing != nil && existing.Alive() && conv != "" {
		if rel == nil || rel.PlacedModel == model || model == "" {
			return existing, conv, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), acpCallTimeout)
		_, err := existing.Call(ctx, "session/set_model", map[string]any{"sessionId": conv, "modelId": model})
		cancel()
		if err != nil {
			existing.Close()
			a.forgetACPEngine(c, existing)
			return nil, "", err
		}
		a.mu.Lock()
		if c.ACPRelay != nil {
			c.ACPRelay.PlacedModel = model
		}
		a.mu.Unlock()
		a.persist()
		return existing, conv, nil
	}
	if existing != nil {
		existing.Close()
		a.forgetACPEngine(c, existing)
	}

	mcpServers := initialMCP
	if mcpServers == nil {
		if err := a.checkGlobalMCP(); err != nil {
			return nil, "", err
		}
		var err error
		mcpServers, err = a.prepareACPMCP(folder)
		if err != nil {
			return nil, "", fmt.Errorf("project MCP in %s: %w", folder, err)
		}
	}
	if mcpServers == nil {
		mcpServers = []map[string]any{}
	}

	a.mu.Lock()
	idSnap := *c
	a.mu.Unlock()
	sup := identity(&idSnap)
	cfg := acpConfig{
		Key:    c.Key,
		Binary: bin,
		Args:   args,
		Folder: folder,
		Env:    a.environment(extraEnv, role, sup),
		OnUsage: func(used int64) {
			a.noteACPContext(c, used)
		},
	}

	var m acpEngine
	var newRel *persistedACPRelay
	var err error
	if a.buildACP != nil {
		m, err = a.buildACP(cfg)
	} else {
		m, newRel, err = a.startRealACP(cfg)
	}
	if err != nil {
		return nil, "", err
	}

	failure := func(e error) (acpEngine, string, error) {
		m.Close()
		return nil, "", e
	}

	ctxInit, cancelInit := context.WithTimeout(context.Background(), acpCallTimeout)
	_, err = m.Call(ctxInit, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}})
	cancelInit()
	if err != nil {
		return failure(fmt.Errorf("initialize acp : %w", err))
	}

	sessionID := conv
	if sessionID != "" {
		ctxRes, cancelRes := context.WithTimeout(context.Background(), acpCallTimeout)
		resp, errR := m.Call(ctxRes, "session/resume", map[string]any{
			"sessionId": sessionID, "cwd": folder, "mcpServers": mcpServers,
		})
		cancelRes()
		if errR != nil {
			if !isUnknownACPSession(errR) {
				return failure(fmt.Errorf("session/resume %s : %w", sessionID, errR))
			}
			// As under agy -p: if agy's local database no longer knows the conversation,
			// open a new session and log it.
			ctxNew, cancelNew := context.WithTimeout(context.Background(), acpCallTimeout)
			repN, errN := m.Call(ctxNew, "session/new", map[string]any{"cwd": folder, "mcpServers": mcpServers})
			cancelNew()
			if errN != nil {
				return failure(fmt.Errorf("session/new after missing resume: %w", errN))
			}
			fresh, _ := repN["sessionId"].(string)
			if !ConversationRe.MatchString(fresh) {
				return failure(errors.New("acp session/new without readable sessionId"))
			}
			a.linkAfterResume(c, sessionID, fresh)
			sessionID = fresh
		} else if s, _ := resp["sessionId"].(string); ConversationRe.MatchString(s) {
			if s != sessionID {
				a.linkAfterResume(c, sessionID, s)
			}
			sessionID = s
		}
	} else {
		ctxNew, cancelNew := context.WithTimeout(context.Background(), acpCallTimeout)
		resp, errN := m.Call(ctxNew, "session/new", map[string]any{"cwd": folder, "mcpServers": mcpServers})
		cancelNew()
		if errN != nil {
			return failure(fmt.Errorf("session/new acp : %w", errN))
		}
		s, _ := resp["sessionId"].(string)
		if !ConversationRe.MatchString(s) {
			return failure(errors.New("acp session/new without readable sessionId"))
		}
		sessionID = s
		a.attach(c, sessionID, "session/new acp")
	}

	if model != "" {
		ctxMod, cancelMod := context.WithTimeout(context.Background(), acpCallTimeout)
		_, errM := m.Call(ctxMod, "session/set_model", map[string]any{"sessionId": sessionID, "modelId": model})
		cancelMod()
		if errM != nil {
			return failure(fmt.Errorf("session/set_model %s : %w", model, errM))
		}
	}

	a.mu.Lock()
	if c.Terminated {
		a.mu.Unlock()
		m.Close()
		return nil, "", errors.New("conversation ended during acp startup")
	}
	c.acp = m
	if newRel != nil {
		newRel.ACPSession = sessionID
		newRel.PlacedModel = model
		if c.inACPTurn && c.promptIDACP > 0 {
			sa := c.acpStepBefore
			newRel.InFlightTurn = true
			newRel.First = c.awaitsFirst
			newRel.PromptID = c.promptIDACP
			newRel.StepBefore = &sa
			newRel.InFlightMessages = append([]string(nil), c.acpMessages...)
		}
		c.ACPRelay = newRel
	}
	a.mu.Unlock()
	a.persist()
	return m, sessionID, nil
}

func (a *Agent) forgetACPEngine(c *conversation, m acpEngine) {
	a.mu.Lock()
	if c.acp == m {
		c.acp = nil
		c.ACPRelay = nil
	}
	a.mu.Unlock()
	a.persist()
}

// liveACPRelay: true if and only if the conversation is held by a detached
// relay whose relay process AND `agy acp` engine are still alive (the case of an
// in-place restart where the new connector has just evicted our socket).
func (a *Agent) liveACPRelay(c *conversation) bool {
	if c == nil {
		return false
	}
	a.mu.Lock()
	rel := c.ACPRelay
	a.mu.Unlock()
	if rel == nil || rel.PID <= 0 || rel.EnginePID <= 0 {
		return false
	}
	return a.alive(rel.PID, rel.Start) && a.alive(rel.EnginePID, rel.EngineStart)
}

// forgetACPEngineIfDead: after an observed closing of the ACP stream
// (`!m.Alive()`), detaches `m` in memory, but only purges `c.ACPRelay` on disk
// if the relay or its engine is really dead (prevents a former connector evicted
// by an update from overwriting the new one's `gemini_agy.json`).
func (a *Agent) forgetACPEngineIfDead(c *conversation, m acpEngine) {
	if a.liveACPRelay(c) {
		a.mu.Lock()
		if c.acp == m {
			c.acp = nil
		}
		a.mu.Unlock()
		return
	}
	a.forgetACPEngine(c, m)
}

func (a *Agent) closeACPEngineOf(c *conversation) bool {
	a.mu.Lock()
	m := c.acp
	rel := c.ACPRelay
	inFlight := c.inACPTurn || (rel != nil && rel.InFlightTurn)
	c.acp = nil
	c.inACPTurn = false
	c.promptIDACP = 0
	c.acpStepBefore = -1
	c.acpMessages = nil
	c.ACPRelay = nil
	a.mu.Unlock()
	a.persist()
	if m != nil {
		m.Close()
		return inFlight || true
	}
	if rel != nil {
		wasAlive := a.alive(rel.PID, rel.Start) || a.alive(rel.EnginePID, rel.EngineStart)
		a.cutACPRelay(rel)
		return wasAlive
	}
	return false
}
