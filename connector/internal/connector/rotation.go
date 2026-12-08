package connector

// The rotation of the machine's token, at the connector's initiative. The
// server decides whether it is time (`POST /api/v3/connector/rotation`: 7 days by
// default, adjustable on its side); the connector asks at its startup then
// every `RotationEntreS`.
//
// Without losing the connection:
//   - the new token is written to disk like the old one (0600, atomic: temporary file in the same folder then rename) BEFORE being adopted in memory;
//   - the old token is still valid for a few minutes at Agora's (overlap): a stop between the response and the write does not cut the machine off, and the next request, made with the old token, returns a new token;
//   - a failure (network, server, disk) keeps the old token, is said in the log, and the request is made again earlier (`RotationRetourS`).

import (
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

var (
	// RotationDebutS: the first try, a little after startup (the time for
	// the service to be ready). It also catches up an interrupted rotation.
	RotationStart = 45 * time.Second
	// RotationBetween: the gap between two requests when all is well. The
	// server alone decides the deadline; a "not yet" request costs nothing.
	RotationBetween = 6 * time.Hour
	// RotationReturn: the wait after a failure.
	RotationReturn = 10 * time.Minute
)

// tokenPrefix: the form of a v2 token (auth.PREFIX on the server side).
const tokenPrefix = "agora2-"

func (c *Connector) theToken() string {
	c.tokenMu.RLock()
	defer c.tokenMu.RUnlock()
	return c.token
}

// Token returns the connector's current machine authentication token.
func (c *Connector) Token() string {
	return c.theToken()
}

func (c *Connector) setToken(j string) {
	c.tokenMu.Lock()
	c.token = j
	c.tokenMu.Unlock()
}

// Renew asks for the renewal of the token; true if a new token was
// written to disk and adopted. False without error: not time yet. On error,
// the old token stays in place, file and memory.
func (c *Connector) Renew() (bool, error) {
	if c.TokenPath == "" {
		return false, fmt.Errorf("unknown token file path")
	}
	rep, err := c.Call("POST", "/api/v3/connector/rotation", pyjson.New(), 0, 0)
	if err != nil {
		return false, err
	}
	o := pyjson.Obj(rep)
	if o == nil || !pyjson.Truthy(o.Get("renewed")) {
		return false, nil
	}
	fresh := strings.TrimSpace(pyjson.Str(o.Get("token")))
	if !strings.HasPrefix(fresh, tokenPrefix) {
		return false, fmt.Errorf("rotation response missing valid token")
	}
	if err := machine.WriteAtomic(machine.Expand(c.TokenPath), []byte(fresh+"\n"), 0o600); err != nil {
		return false, fmt.Errorf("writing new token: %w", err)
	}
	c.setToken(fresh)
	return true, nil
}

// RotationLoop: ask, log, start again. Never cuts anything.
func (c *Connector) RotationLoop() {
	waiting := RotationStart
	for {
		time.Sleep(waiting)
		done, err := c.Renew()
		switch {
		case err != nil:
			waiting = RotationReturn
			if ok, code := isAgora(err); ok && code != 0 {
				c.Journal(fmt.Sprintf("token rotation: Agora refused (%s); keeping old token, retrying in %s", err, waiting))
			} else if ok {
				c.Journal(fmt.Sprintf("token rotation: Agora unreachable (%s); keeping old token, retrying in %s", err, waiting))
			} else {
				c.Journal(fmt.Sprintf("token rotation: failed (%s); keeping old token, retrying in %s", err, waiting))
			}
		case done:
			waiting = RotationBetween
			c.Journal("token rotation: new token written (0600) and adopted; old token remains valid for a few minutes on Agora")
		default:
			waiting = RotationBetween
		}
	}
}
