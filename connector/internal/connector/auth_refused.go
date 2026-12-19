package connector

// A refused machine checks its update at once. When the server stops
// recognising the headers or the token of an old connector (an interface
// renamed on the server side), every authenticated call is answered 401 and
// the machine is deaf until the hourly update loop reads the manifest. A
// refusal that repeats is therefore the signal to wake that loop right away:
// the manifest route is public, so the machine can always read it and take
// the version that speaks the new interface.
//
// The decision is pure (authRefusals): how many consecutive 401s, and when
// the manifest may be read again. The wake-up itself is the one of
// said_update.go; update.Pick keeps all its guards (signature, refused
// versions, rollbacks).

import (
	"errors"
	"sync"
	"time"

	"agora/connector/internal/api"
)

const (
	// AuthRefusedBeforeCheck: the consecutive 401s that trigger a check. One
	// refusal can be a token being rotated; three in a row are not.
	AuthRefusedBeforeCheck = 3
	// AuthCheckEveryS: the shortest interval between two checks asked this
	// way, however many calls are refused.
	AuthCheckEveryS = 60
)

type authRefusals struct {
	mu          sync.Mutex
	consecutive int
	lastWake    time.Time
}

// after: what a call to Odea returned. True when the update loop must be
// woken: AuthRefusedBeforeCheck consecutive 401s, and AuthCheckEveryS elapsed
// since the last wake-up. A 401 counts only as an Odea refusal; an answer
// that is not a 401 (success, another refusal) ends the series; a network
// error decides nothing (it is not a refusal of the token).
func (k *authRefusals) after(now time.Time, err error) bool {
	var r *api.Refusal
	isRefusal := errors.As(err, &r)
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case isRefusal && r.Code == 401:
		k.consecutive++
	case err == nil || isRefusal:
		k.consecutive = 0
		return false
	default:
		return false
	}
	if k.consecutive < AuthRefusedBeforeCheck {
		return false
	}
	if !k.lastWake.IsZero() && now.Sub(k.lastWake) < AuthCheckEveryS*time.Second {
		return false // the series goes on; the next 401 after the delay wakes
	}
	k.consecutive, k.lastWake = 0, now
	return true
}
