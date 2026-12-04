// Retrying the sessions to be resumed, and the loop of the welcome.
package delivery

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// Retry follows `reessayer`: one try of each pending declaration.
func (a *Welcome) Retry() []int64 {
	a.mu.Lock()
	todo := append([]*waiting(nil), a.pending...)
	a.mu.Unlock()
	var doneList []int64
	for _, x := range todo {
		keep := false
		pid := x.sig.PID
		alive, err := a.Machine.ProcessAlive(pid, "")
		if err != nil {
			alive = false
		}
		if !alive || a.Clock()-x.since > welcomeWaitMu {
			why := "processus mort"
			if alive {
				why = "trop vieille"
			}
			a.journal(fmt.Sprintf("pending declaration abandoned (%s…: %s)", contract.Prefix(x.sig.Key, 8), why))
		} else {
			r, err := a.Declare(x.sig, x.repo, false)
			var inj *api.Unreachable
			var rf *api.Refusal
			switch {
			case errors.As(err, &inj):
				keep = true
			case errors.As(err, &rf):
				a.journal(fmt.Sprintf("pending declaration refused (%s…: %s)", contract.Prefix(x.sig.Key, 8), rf.ErrorName))
			case err == nil:
				ro := pyjson.Obj(r)
				if sid, ok := pyjson.Int(ro.Get("session_id")); ok {
					// the delayed declaration counts as a start — it has
					// lifted any compact suspension of the session.
					a.forgetSuspension(x.sig.Key)
					name := pyjson.Str(pyjson.Or(pyjson.Obj(pyjson.Or(ro.Get("identity"), pyjson.New())).Get("name"), ""))
					_, lines := a.Deliver(x.sig, sid, name, x.repo, ro.Get("wake_mode"), 0, false, true)
					a.journal(fmt.Sprintf("session %d declared on Agora reconnect; %s", sid, strings.Join(lines, " ")))
					doneList = append(doneList, sid)
				}
			}
		}
		if !keep {
			a.mu.Lock()
			var rest []*waiting
			for _, y := range a.pending {
				if y != x {
					rest = append(rest, y)
				}
			}
			a.pending = rest
			a.mu.Unlock()
		}
	}
	return doneList
}

// Loop follows `boucle`: the pending declarations, every RetakeS, and the
// monitoring of the compact pauses.
func (a *Welcome) Loop() {
	for !a.Stop.Wait(time.Duration(RetakeS * float64(time.Second))) {
		func() {
			defer func() {
				if r := recover(); r != nil {
					a.journal(fmt.Sprintf("welcome: error %T", r))
				}
			}()
			a.mu.Lock()
			n := len(a.pending)
			a.mu.Unlock()
			if n > 0 {
				a.Retry()
			}
			a.Monitor()
		}()
	}
}
