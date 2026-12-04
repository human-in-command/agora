// The wake-up: driven by the delivery watch. The held conversation (hold.go) is the
// only mode — one turn through session/send on the live engine, its end awaited by
// event.
package zcode

import (
	"os"
	"path/filepath"

	"agora/connector/internal/state"
)

func move(de, toPath string) error {
	if err := os.Rename(de, toPath); err == nil {
		return nil
	}
	b, err := os.ReadFile(de)
	if err != nil {
		return err
	}
	if err := os.WriteFile(toPath, b, 0o600); err != nil {
		return err
	}
	return os.Remove(de)
}

func (z *ZCode) inProgressFolder(key string) string {
	return filepath.Join(z.stateDir, inProgressFolder, state.Safe(key))
}

// agoraMessages: the unread Agora messages of the box, in order.
func agoraMessages(unread string) []string {
	var out []string
	for _, f := range files(unread) {
		if identOf(filepath.Base(f)) != "" {
			out = append(out, f)
		}
	}
	return out
}

// drive: called by the delivery watch (every 500 ms), for a conversation spawned
// by the connector: the holding serves it (handleHold). Exhausted GLM plan: no turn
// before the resume, the messages wait in the box.
func (z *ZCode) drive(l *zcodeDelivery) {
	z.lmu.Lock()
	r := z.byKey(l.key)
	if r == nil || r.Terminated {
		z.lmu.Unlock()
		return
	}
	// the held conversation lives in its engine — its turn goes through session/send,
	// its end arrives by event. The lock is released BEFORE: handleHold takes z.lmu
	// again (a sync.Mutex is not reentrant — from an expert review).
	z.lmu.Unlock()
	z.handleHold(r, l)
}
