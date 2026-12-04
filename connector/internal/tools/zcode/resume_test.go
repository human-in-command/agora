package zcode

// re-adoption of detached engines when the connector starts. The relay there is FAKE
// (a socket that speaks the protocol: banner then stream), the simulated machine
// states the processes — the pids are implausible (4,000,000,000 and a few: no real
// process ever answers there, no cut can disturb anyone).

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// processMachine: the simulated machine, which states the identities it is
// given (pid → start time).
type processMachine struct {
	simulatedMachine
	process map[int]string
}

func (m *processMachine) ProcessAlive(pid int, start string) (bool, error) {
	d, ok := m.process[pid]
	return ok && start != "" && d == start, nil
}

func (m *processMachine) ProcessStart(pid int) (string, error) {
	return m.process[pid], nil // "" if absent
}

// Tests shorten the cut (the 3 s of SIGTERM→SIGKILL are none of their concern): the
// simulated machine keeps processes that do not exist alive there.
func shortenCut(t *testing.T) {
	t.Helper()
	oldest := cutTimeout.Load()
	cutTimeout.Store(int64(30 * time.Millisecond))
	t.Cleanup(func() { cutTimeout.Store(oldest) })
}

// The test pids: implausible — never a real process.
const (
	relayPID  = 4000000001
	enginePID = 4000000002
)

// resumeBench: a ZCode ready to resume, its machine, its state.
func resumeBench(t *testing.T) (*ZCode, *processMachine, string) {
	t.Helper()
	outsideDevMachine(t)
	shortenCut(t)
	d := t.TempDir()
	mach := &processMachine{process: map[int]string{relayPID: "d1", enginePID: "d2"}}
	if err := os.MkdirAll(filepath.Join(d, "etat"), 0o700); err != nil {
		t.Fatal(err)
	}
	z := &ZCode{gitRoot: fakeRepo, machine: mach, base: filepath.Join(d, "absente.sqlite"),
		mailboxes: filepath.Join(d, "mailbox"), stateDir: filepath.Join(d, "etat"),
		conf: pyjson.New(), metrics: map[string]datedMetric{},
		launchedList: map[string]*launchedConversation{}, Journal: func(string) {},
		holding: holding{byFolder: map[string]*heldEngine{}}}
	// A re-adopted turn monitor writes the state until its last line, sometimes after
	// the last assertion: the directory is only removed after it. This cleanup runs
	// after the fake relay is closed (registered later, hence run before) and before
	// that of the TempDir (registered earlier).
	t.Cleanup(func() {
		done := make(chan struct{})
		go func() { z.followedSet.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("suivi de tour réadopté encore en cours à la fin de l'essai")
		}
	})
	return z, mach, filepath.Join(d, "etat", "m.sock")
}

// TurnsInFlight filters out the sessions of ENDED conversations — defense in depth,
// even if a watcher lingered.
func TestInFlightTurnsFiltersFinished(t *testing.T) {
	fake := newFakeEngine()
	z, _, _ := holdBench(t, fake)
	mt := &heldEngine{m: fake, ends: map[string]chan string{}}
	mt.ends["sess_morte"] = make(chan string, 1)
	mt.ends["sess_vivante"] = make(chan string, 1)
	z.holding.mu.Lock()
	z.holding.byFolder = map[string]*heldEngine{"/w": mt}
	z.holding.mu.Unlock()
	z.lmu.Lock()
	z.launchedList["jm"] = &launchedConversation{Job: "jm", Key: "sess_morte", Folder: "/w", Terminated: true}
	z.launchedList["jv"] = &launchedConversation{Job: "jv", Key: "sess_vivante", Folder: "/w"}
	z.lmu.Unlock()
	v := z.TurnsInFlight()
	if len(v) != 1 || v[0] != "conversation tenue sess_vivante" {
		t.Fatalf("seule la vivante compte : %v", v)
	}
}

// The relay is not set up just anywhere: without offService (tests, a connector
// without scope), neither on Linux nor on Windows, or when the Linux scope did not
// want the command — the engine starts with direct pipes, as before, without a
// word.
func TestSetEngineRelayWithoutScope(t *testing.T) {
	z, _, _ := resumeBench(t)
	cfg := SentinelConfig{Binary: "/x/zcode", Folder: "/w", Builtin: "/x/b.json", Personal: "/x/p.json"}
	if _, err := z.setEngineRelay(cfg, "/w"); !errors.Is(err, errNoRelay) {
		t.Fatalf("sans horsService : errPasDeRelais, pas %v", err)
	}
	z.holding.offService = func(cmd []string, _ string) []string { return cmd } // no scope
	if _, err := z.setEngineRelay(cfg, "/w"); !errors.Is(err, errNoRelay) {
		t.Fatalf("scope refusé : errPasDeRelais, pas %v", err)
	}
	z.holding.offService = func(cmd []string, u string) []string {
		return append([]string{"/bin/systemd-run", "--user"}, cmd...)
	}
	// SUBJECT TO a real environment: here the guard stops — the command would really
	// go out. The real deployment (the binary itself started in a scope) is played in
	// acceptance testing, not in tests.
}

// THE WIRING, not only the brick (observed on a hot resume: the offService field
// was wired in tests but not in the real New — in production it was nil, the
// relay was never set up, and the green tests did not see it). The REAL TOOL is
// built here: its holding must know how to leave the service group.
func TestNewPlugsOutsideService(t *testing.T) {
	outsideDevMachine(t)
	z := New(machine.LocalePath(), pyjson.New(), nil)
	if z.holding.offService == nil {
		t.Fatal("Nouveau branche machine.HorsDuService : sans lui, le relais " +
			"ne se pose jamais (repli silencieux en tuyaux directs)")
	}
	if reflect.ValueOf(z.holding.offService).Pointer() != reflect.ValueOf(machine.OutsideService).Pointer() {
		t.Fatal("c'est machine.HorsDuService qui est branché, pas un autre geste")
	}
}
