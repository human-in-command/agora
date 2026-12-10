package connector

// The background loops (extracted from loops.go, which mixed actions,
// loops and detection): the main loop (choices, detection, declaration,
// actions) and its neighbours (sessions, accounts, restart if the binary
// changes on disk).

import (
	"errors"
	"fmt"
	"os"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

func isAgora(err error) (bool, int) {
	var r *api.Refusal
	if errors.As(err, &r) {
		return true, r.Code
	}
	var i *api.Unreachable
	return errors.As(err, &i), 0
}

// TimeoutsBeforeClose: after that many timeouts in a row, Loop closes the
// idle connections of the transport, as a reinforcement of the HTTP/2 health
// check of api.Transport (a dead connection that would still be reused).
const TimeoutsBeforeClose = 3

// consecutiveTimeouts: the count of timeouts in a row after `err` (a timeout
// increases it, a success or another error resets it).
func consecutiveTimeouts(n int, err error) int {
	if errors.Is(err, api.ErrTimeout) {
		return n + 1
	}
	return 0
}

// Loop follows `boucle`: choices, detection, declaration, actions.
func (c *Connector) Loop() {
	var lastOne, loadedConf time.Time
	pause := time.Second
	timeouts := 0
	for {
		err := func() error {
			c.mu.Lock()
			toReread := c.configToReread
			c.mu.Unlock()
			if toReread || time.Since(loadedConf) > ConfigS {
				change, err := c.ReadConfig()
				if err != nil {
					return err
				}
				if change {
					c.mu.Lock()
					c.discoveredAt = time.Time{}
					c.mu.Unlock()
					lastOne = time.Time{}
					select {
					case c.wakeup <- struct{}{}:
					default:
					}
				}
				loadedConf = time.Now()
			}
			period := machine.DiscoveryS
			if r := c.Rules(); r != nil && r.EveryS != 0 {
				period = r.EveryS
			}
			c.mu.Lock()
			discovered := c.discoveredAt
			c.mu.Unlock()
			if time.Since(discovered).Seconds() > period {
				change := c.Detect()
				if (c.Reread(true) || change) && !lastOne.IsZero() {
					lastOne = time.Time{}
				}
			}
			for _, l := range c.HookConfirmedTools() {
				c.Journal(l)
			}
			if time.Since(lastOne) > RedeclareS {
				if err := c.Declare(); err != nil {
					return err
				}
				lastOne = time.Now()
			}
			path := fmt.Sprintf("/api/v3/connector/actions?wait=%d", WaitS)
			c.mu.Lock()
			vc := c.configVersion
			c.mu.Unlock()
			if pyjson.Truthy(vc) {
				path += "&configuration=" + pyjson.Str(vc)
			}
			r, err := c.Call("GET", path, nil, (WaitS+15)*time.Second, 0)
			if err != nil {
				return err
			}
			ro := pyjson.Obj(r)
			if v := ro.Get("configuration"); pyjson.Truthy(v) && !pyjson.Equal(v, vc) {
				c.mu.Lock()
				c.configToReread = true
				c.mu.Unlock()
			}
			// the served version said by Agora wakes the update loop (once
			// per version — said_update.go).
			c.SayServedVersion(pyjson.Str(ro.Get("served_version")))
			pause = time.Second
			for _, x := range pyjson.List(ro.Get("actions")) {
				c.handleAction(pyjson.Obj(x))
			}
			return nil
		}()
		timeouts = consecutiveTimeouts(timeouts, err)
		if err == nil {
			continue
		}
		if ok, code := isAgora(err); ok {
			if code == 404 {
				lastOne = time.Time{}
			}
			c.Journal(fmt.Sprintf("Agora: %s; retrying in %.0f s", err, pause.Seconds()))
		} else {
			c.Journal(fmt.Sprintf("error %T; retrying in %.0f s", err, pause.Seconds()))
		}
		time.Sleep(pause)
		pause = min(pause*2, 60*time.Second)
		// After the pause, not before: the expired stream of the last call
		// is only freed a moment after its return, and a connection that
		// still carries it is not idle — CloseIdleConnections would leave
		// it.
		if timeouts >= TimeoutsBeforeClose {
			api.Transport.CloseIdleConnections()
			c.Journal(fmt.Sprintf("%d consecutive timeouts: closing Agora connections, next one will be fresh", timeouts))
			timeouts = 0
		}
	}
}

// SessionsLoop follows `boucle_sessions`.
func (c *Connector) SessionsLoop() {
	var sessions []*pyjson.Object
	var readAt time.Time
	sentOnes := map[string]sentOk{}
	inError := false
	for {
		err := func() error {
			if time.Since(readAt) >= SessionsS || c.TakeRereadSessions() {
				s, err := c.ReadSessions()
				if err != nil {
					return err
				}
				sessions, readAt = s, time.Now()
				opened := map[string]bool{}
				for _, x := range sessions {
					opened[pyjson.Str(x.Get("session_id"))] = true
				}
				for k := range sentOnes {
					if !opened[k] {
						delete(sentOnes, k)
					}
				}
			}
			return c.SessionsRound(sessions, sentOnes)
		}()
		switch {
		case err == nil:
			if inError {
				c.Journal("sessions: restored")
			}
			inError = false
		default:
			if ok, _ := isAgora(err); ok {
				if !inError {
					c.Journal("sessions: Agora " + err.Error())
				}
				inError = true
			} else {
				c.Journal(fmt.Sprintf("sessions: error %T", err))
			}
		}
		step := time.Duration(*c.Metrics * float64(time.Second))
		if c.wakeSessionsCh == nil {
			time.Sleep(step)
			continue
		}
		select {
		case <-c.wakeSessionsCh:
			// a short debounce to let the tool start its turn right after
			// the delivery or declaration before reading ReadActivity.
			time.Sleep(250 * time.Millisecond)
			select {
			case <-c.wakeSessionsCh:
			default:
			}
		case <-time.After(step):
		}
	}
}

// AccountsLoop follows `boucle_comptes`: every QuotasS, earlier after a
// choice of the owner, never more than one reading every MinQuotasS. Each
// push first asks Agora for the slot of the accounts to read again
// (PushAccounts); the reading follows, for those it gives.
func (c *Connector) AccountsLoop() {
	for {
		start := time.Now()
		if err := c.PushAccounts(); err != nil {
			if ok, _ := isAgora(err); ok {
				c.Journal("accounts: Agora " + err.Error())
			} else {
				c.Journal(fmt.Sprintf("accounts: error %T", err))
			}
		}
		select {
		case <-c.wakeup:
		// earlier if Agora allows reading an account again before then.
		case <-time.After(c.accountsWait(time.Now())):
		}
		if rest := time.Duration(MinQuotasS*float64(time.Second)) - time.Since(start); rest > 0 {
			time.Sleep(rest)
		}
	}
}

// RestartLoop follows `boucle_relance`: the binary changed on disk
// (update): we stop, the service manager restarts.
func (c *Connector) RestartLoop() {
	for {
		time.Sleep(RestartS)
		if Fingerprint() != c.Fingerprint {
			c.Journal("connector files changed: stopping to restart on new version")
			if c.Stop != nil {
				c.Stop()
			} else {
				os.Exit(0)
			}
			return
		}
	}
}
