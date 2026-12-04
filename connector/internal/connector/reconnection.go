// "Reconnect" from the "For You" card. During an outage of a tool that can
// redo its login (contract.Reconnection), or during a login in progress, the
// connector waits for Agora (`GET /api/v3/connector/reconnect`, long wait):
//
//   - `request`: it runs the tool's login and returns the link (`POST /api/v3/connector/reconnect/{id}` `{step: link, url, awaiting_code}`);
//   - `code`: it writes into the login the code pasted by the human;
//   - the outcome of the login: `{step: done|failed, message}`;
//   - a flow finished on the Agora side (cancelled, expired) or gone: it abandons the login in progress.
//
// The code only goes through memory: never to the log, never to disk.
// Outside an outage and without a login in progress, nothing is asked of
// Agora. An older Agora (404, 405): a new try every ConnectionsAgeS.
package connector

import (
	"errors"
	"net/url"
	"strconv"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// ReconnectionWaitS: the long wait (a variable: trials).
var ReconnectionWaitS = 25

type loginRunning struct {
	id    string
	tool  string
	login contract.Login
}

func (c *Connector) reconnectableTool(name string) contract.Reconnection {
	for _, o := range c.Tools {
		if o.Name() != name {
			continue
		}
		if r, ok := o.(contract.Reconnection); ok {
			return r
		}
	}
	return nil
}

// reportReconnection: a step reported to Agora; a 4xx error says the flow is
// no longer current (cancelled, expired, Agora restarted).
func (c *Connector) reportReconnection(id string, body *pyjson.Object) error {
	_, err := c.Call("POST", "/api/v3/connector/reconnect/"+url.PathEscape(id), body, 30*time.Second, 0)
	return err
}

func finalRefusal(err error) bool {
	var r *api.Refusal
	return errors.As(err, &r) && r.Code >= 400 && r.Code < 500
}

// ReconnectionLoop: see the header.
func (c *Connector) ReconnectionLoop() {
	var en *loginRunning
	var agedAt time.Time
	known := ""
	pause := time.Second
	abandon := func(why string) {
		if en != nil {
			en.login.Abandon()
			c.Journal("reconnect " + en.tool + ": login abandoned (" + why + ")")
			en = nil
		}
	}
	for {
		if en == nil && !c.reconnectableOutage.Load() {
			known = ""
			time.Sleep(ConnectionsS)
			continue
		}
		if !agedAt.IsZero() && time.Since(agedAt) < ConnectionsAgeS {
			time.Sleep(ConnectionsS)
			continue
		}
		path := "/api/v3/connector/reconnect?wait=" + itoa(ReconnectionWaitS)
		if known != "" {
			path += "&known=" + url.QueryEscape(known)
		}
		r, err := c.Call("GET", path, nil, time.Duration(ReconnectionWaitS+15)*time.Second, 0)
		if err != nil {
			if missingRoute(err) {
				if agedAt.IsZero() {
					c.Journal("reconnect: Agora does not yet support GET /api/v3/connector/reconnect; retrying in " +
						ConnectionsAgeS.String())
				}
				agedAt = time.Now()
				continue
			}
			time.Sleep(pause)
			pause = min(pause*2, 60*time.Second)
			continue
		}
		pause, agedAt = time.Second, time.Time{}
		f := pyjson.Obj(pyjson.Obj(r).Get("flow"))
		if f == nil {
			abandon("plus de reconnexion chez Agora")
			known = ""
			continue
		}
		id, step, tool := pyjson.Str(f.Get("id")), pyjson.Str(f.Get("step")), pyjson.Str(f.Get("tool"))
		// The server compares `known` with the step under its own stored
		// word, which it does not translate in a query parameter.
		known = id + ":" + pyjson.Str(words.Local(words.ReconnectStep, step))
		if en != nil && en.id != id {
			abandon("une autre reconnexion la remplace")
		}
		switch step {
		case "request":
			if en == nil {
				en = c.startReconnection(id, tool)
			}
		case "code":
			code := pyjson.Str(f.Get("code"))
			if en == nil {
				// The login of this flow is no longer there (connector
				// restarted).
				_ = c.reportReconnection(id, pyjson.O("step", "failed",
					"message", "login is no longer running on this machine: restart reconnection"))
				continue
			}
			if err := en.login.Paste(code); err != nil {
				_ = c.reportReconnection(id, pyjson.O("step", "failed",
					"message", "failed to send code to login ("+err.Error()+")"))
				abandon("code non transmis")
			}
		case "link", "verification":
			if en == nil {
				_ = c.reportReconnection(id, pyjson.O("step", "failed",
					"message", "login is no longer running on this machine: restart reconnection"))
			}
		case "done", "failed":
			// The outcome is reported (by us): the login is over.
			if en != nil && en.id == id {
				en.login.Abandon() // no effect on a finished login
				en = nil
			}
		default: // expired, cancelled
			if en != nil && en.id == id {
				abandon("reconnexion " + step)
			}
		}
	}
}

// startReconnection: the tool's login, its link returned to Agora, and the
// follow-up of its outcome. Nil if nothing is in progress afterwards
// (failure, refusal).
func (c *Connector) startReconnection(id, tool string) *loginRunning {
	rc := c.reconnectableTool(tool)
	if rc == nil {
		_ = c.reportReconnection(id, pyjson.O("step", "failed",
			"message", "connector does not know how to reconnect this tool"))
		return nil
	}
	c.Journal("reconnect " + tool + ": login started at owner's request")
	login, err := rc.Reconnect()
	if err != nil {
		c.Journal("reconnexion " + tool + " : " + err.Error())
		_ = c.reportReconnection(id, pyjson.O("step", "failed", "message", err.Error()))
		return nil
	}
	body := pyjson.O("step", "link", "url", login.Link(), "awaiting_code", login.AwaitsCode())
	if cu := login.UserCode(); cu != "" {
		body.Set("user_code", cu)
	}
	if err := c.reportReconnection(id, body); err != nil {
		login.Abandon()
		c.Journal("reconnect " + tool + ": link not reported, login abandoned")
		return nil
	}
	go func() {
		outcome := <-login.Finish()
		step := "failed"
		if outcome.Connected {
			step = "done"
			c.Journal("reconnect " + tool + ": reconnected")
		} else {
			c.Journal("reconnexion " + tool + " : " + outcome.Message)
		}
		// A flow cancelled or expired in the meantime: the refusal is
		// expected.
		if err := c.reportReconnection(id, pyjson.O("step", step, "message", outcome.Message)); err != nil && !finalRefusal(err) {
			time.Sleep(2 * time.Second)
			_ = c.reportReconnection(id, pyjson.O("step", step, "message", outcome.Message))
		}
	}()
	return &loginRunning{id: id, tool: tool, login: login}
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
