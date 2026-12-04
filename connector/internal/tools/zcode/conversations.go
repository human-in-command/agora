// The table of spawned conversations, and that of detached engines, persisted on
// the machine.
package zcode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"

	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

func (z *ZCode) launchedPath() string { return filepath.Join(z.stateDir, launchedFile) }

func (z *ZCode) loadLaunched() {
	z.launchedList = map[string]*launchedConversation{}
	b, err := os.ReadFile(z.launchedPath())
	if err != nil {
		return
	}
	var l []*launchedConversation
	if state.Unmarshal(b, &l) != nil {
		return
	}
	threshold := float64(time.Now().Add(-forgetAfter).Unix())
	for _, r := range l {
		if r == nil || r.Job == "" || (r.Terminated && r.LaunchedAt < threshold) {
			continue
		}
		// a DETACHED engine survives the connector — its conversation keeps being held,
		// ResumeTurns confirms it by re-adopting it (or lets it fall: engine considered
		// dead, resumed on the first wake-up as before, resume + subscription in the new
		// engine).
		z.launchedList[r.Job] = r
	}
}

// persistedEngine: a detached engine that survived the connector — the relay that
// holds it, designated by pid AND start time (never the pid alone: a pid is
// reused), the address of its socket and its files.
type persistedEngine struct {
	Folder      string `json:"folder"`
	Socket      string `json:"socket"`
	Errors      string `json:"errors,omitempty"`
	Journal     string `json:"journal,omitempty"`
	SystemdUnit string `json:"unit,omitempty"` // the systemd scope of the relay ("" before: fixed name of the directory)
	PID         int    `json:"pid"`
	Start       string `json:"start"`
}

func (z *ZCode) enginesPath() string { return filepath.Join(z.stateDir, enginesFile) }

// readEngines: the registry of detached engines (empty without a file — an older
// connector writes none: nothing to re-adopt, the previous behaviour holds).
func (z *ZCode) readEngines() map[string]*persistedEngine {
	out := map[string]*persistedEngine{}
	b, err := os.ReadFile(z.enginesPath())
	if err != nil {
		return out
	}
	var l []*persistedEngine
	if state.Unmarshal(b, &l) != nil {
		return out
	}
	for _, ev := range l {
		if ev != nil && ev.Folder != "" && ev.Socket != "" {
			out[ev.Folder] = ev
		}
	}
	return out
}

// writeEngines: the registry, sorted array (readable by the previous version,
// which ignores it without complaint).
func (z *ZCode) writeEngines(reg map[string]*persistedEngine) {
	l := make([]*persistedEngine, 0, len(reg))
	for _, ev := range reg {
		l = append(l, ev)
	}
	sort.Slice(l, func(i, j int) bool { return l[i].Folder < l[j].Folder })
	b, err := json.MarshalIndent(l, "", " ")
	if err != nil {
		return
	}
	_ = machine.WriteAtomic(z.enginesPath(), b, 0o600)
}

// noteEngine: a detached engine enters the registry (tenue.mu held by the caller —
// engineOf and re-adoption serialize on it).
func (z *ZCode) noteEngine(ev *persistedEngine) {
	reg := z.readEngines()
	reg[ev.Folder] = ev
	z.writeEngines(reg)
}

// removeEngine: the engine is no more (cut or considered dead) — the entry goes,
// and the lingering socket with it (the relay usually takes it when it exits; a
// killed relay could not always). Without an entry: nothing.
func (z *ZCode) removeEngine(folder string) {
	reg := z.readEngines()
	ev, ok := reg[folder]
	if !ok {
		return
	}
	delete(reg, folder)
	z.writeEngines(reg)
	if ev != nil && ev.Socket != "" {
		_ = os.Remove(ev.Socket)
	}
}

// persist: lmu held.
func (z *ZCode) persist() {
	l := make([]*launchedConversation, 0, len(z.launchedList))
	for _, r := range z.launchedList {
		l = append(l, r)
	}
	sort.Slice(l, func(i, j int) bool { return l[i].LaunchedAt < l[j].LaunchedAt })
	b, err := json.MarshalIndent(l, "", " ")
	if err != nil {
		return
	}
	_ = machine.WriteAtomic(z.launchedPath(), b, 0o600)
}

func (z *ZCode) byKey(key string) *launchedConversation {
	if key == "" {
		return nil
	}
	for _, r := range z.launchedList {
		if r.Key == key {
			return r
		}
	}
	return nil
}

func (z *ZCode) launchedByKey(key string) *launchedConversation {
	z.lmu.Lock()
	defer z.lmu.Unlock()
	return z.byKey(key)
}
