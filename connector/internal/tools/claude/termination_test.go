package claude

// (G2): the end outside a spawn, without processes: simulated machine (pid →
// start), registry written in a temporary directory, stop recorded instead of
// sent.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

type startsMachine struct {
	contract.Machine
	starts     map[int]string
	notCarried bool
}

func (m *startsMachine) Name() string { return "linux" }
func (m *startsMachine) ProcessAlive(pid int, start string) (bool, error) {
	if m.notCarried {
		return false, contract.NotSupported("processus_vivant")
	}
	d, ok := m.starts[pid]
	return ok && (start == "" || start == d), nil
}
func (m *startsMachine) ProcessStart(pid int) (string, error) {
	if m.notCarried {
		return "", contract.NotSupported("debut")
	}
	return m.starts[pid], nil
}

type fakeDeliverer struct{ sid int64 }

func (l fakeDeliverer) Deliver(string, map[string]any) error { return nil }
func (l fakeDeliverer) Pulse() (bool, string, bool)          { return true, "", false }
func (l fakeDeliverer) Refresh(contract.Signal)              {}
func (l fakeDeliverer) Detail() string                       { return "" }
func (l fakeDeliverer) SessionID() int64                     { return l.sid }
func (l fakeDeliverer) Close() error                         { return nil }

type shutdown struct {
	pid   int
	start string
}

type endBench struct {
	t     *testing.T
	c     *Claude
	m     *startsMachine
	stops []shutdown
	fail  error
}

func newEndBench(t *testing.T) *endBench {
	if !machine.ShutdownSupported() {
		t.Skip("arrêt non porté sur ce système")
	}
	d := t.TempDir()
	b := &endBench{t: t, m: &startsMachine{starts: map[int]string{}}}
	b.c = &Claude{machine: b.m, root: filepath.Join(d, "claude"), stateDir: filepath.Join(d, "etat"),
		readings: map[string]*reading{}, launchedList: map[string]*launchedConversation{}}
	b.c.stopProc = func(pid int, start string) (machine.Shutdown, error) {
		if b.fail != nil {
			return machine.ShutdownAlreadyDone, b.fail
		}
		b.stops = append(b.stops, shutdown{pid, start})
		return machine.ShutdownTermed, nil
	}
	if err := os.MkdirAll(filepath.Join(b.c.root, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.c.stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return b
}

// session: a registry entry (procStart = registryStart) and the process alive
// at this pid (start realStart).
func (b *endBench) session(pid int, key, cwd, registryStart, realStart, entrypoint string) {
	e := map[string]any{"pid": pid, "sessionId": key, "cwd": cwd, "procStart": registryStart,
		"entrypoint": entrypoint, "kind": "interactive"}
	bytesList, _ := json.Marshal(e)
	if err := os.WriteFile(filepath.Join(b.c.root, "sessions", strconv.Itoa(pid)+".json"), bytesList, 0o600); err != nil {
		b.t.Fatal(err)
	}
	b.m.starts[pid] = realStart
}

func (b *endBench) refused(f contract.EndOutsideLaunch, contains string) {
	b.t.Helper()
	before := len(b.stops)
	r, err := b.c.TerminateOutsideLaunch(f)
	var refusal *contract.Refusal
	if !errors.As(err, &refusal) {
		b.t.Fatalf("%+v : attendu un refus, %+v %v", f, r, err)
	}
	if !strings.Contains(refusal.Reason, contains) {
		b.t.Errorf("%+v : raison %q, attendu « %s »", f, refusal.Reason, contains)
	}
	if len(b.stops) != before {
		b.t.Fatalf("%+v : refusé mais un processus a été arrêté (%v)", f, b.stops[before:])
	}
}

const (
	k1 = "11111111-aaaa-4aaa-8aaa-111111111111"
	k2 = "22222222-bbbb-4bbb-8bbb-222222222222"
)

func TestDeclaredModes(t *testing.T) {
	b := newEndBench(t)
	if m := b.c.Modes("agora/session.terminate", nil); strings.Join(m, ",") != "cle,pid" {
		t.Errorf("modes : %v", m)
	}
	if m := b.c.Modes("agora/host.session.spawn", nil); m != nil {
		t.Errorf("modes d'une autre capacité : %v", m)
	}
	// negative proof: start not ported (macOS today) → no mode
	b.m.notCarried = true
	if m := b.c.Modes("agora/session.terminate", nil); m != nil {
		t.Errorf("modes sans primitive : %v", m)
	}
	b.refused(contract.EndOutsideLaunch{By: "cle", SessionKey: k1}, "not supported")
}

func TestEndByKey(t *testing.T) {
	b := newEndBench(t)
	b.session(500, k1, "/d", "d500", "d500", "claude-desktop")
	b.session(501, k2, "/d", "d501", "d501", "cli")
	r, err := b.c.TerminateOutsideLaunch(contract.EndOutsideLaunch{By: "cle", SessionKey: k1, SessionID: 42})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.stops) != 1 || b.stops[0] != (shutdown{500, "d500"}) {
		t.Fatalf("arrêts : %v", b.stops)
	}
	if r.Key != k1 || !strings.Contains(r.Detail, "processus 500") || !strings.Contains(r.Detail, "appli de bureau") {
		t.Errorf("rendu : %+v", r)
	}
	if !b.c.endDecided(k1) || b.c.endDecided(k2) {
		t.Error("fin décidée mal posée")
	}
}

func TestEndByPID(t *testing.T) {
	b := newEndBench(t)
	b.session(500, k1, "/depot", "d500", "d500", "sdk-cli")
	r, err := b.c.TerminateOutsideLaunch(contract.EndOutsideLaunch{By: "pid", PID: 500, Cwd: "/depot"})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.stops) != 1 || b.stops[0].pid != 500 || r.Key != k1 || !strings.Contains(r.Detail, "Remote Control") {
		t.Fatalf("%v %+v", b.stops, r)
	}
	// with the right key too
	b2 := newEndBench(t)
	b2.session(500, k1, "/depot", "d500", "d500", "cli")
	if _, err := b2.c.TerminateOutsideLaunch(contract.EndOutsideLaunch{By: "pid", PID: 500, SessionKey: k1}); err != nil {
		t.Fatal(err)
	}
}

// Negative proofs: nothing is stopped.
func TestEndRefused(t *testing.T) {
	b := newEndBench(t)
	b.session(500, k1, "/depot", "d500", "d500", "cli")
	// reused pid: the registry says d600-ancien, the process alive at 600 started
	// at d600-nouveau → the entry is set aside.
	b.session(600, k2, "/depot", "d600-ancien", "d600-nouveau", "cli")

	// unknown session
	b.refused(contract.EndOutsideLaunch{By: "cle", SessionKey: "33333333-cccc-4ccc-8ccc-333333333333"}, "session unknown")
	b.refused(contract.EndOutsideLaunch{By: "pid", PID: 777, Cwd: "/depot"}, "session unknown")
	// reused pid, by pid as by key
	b.refused(contract.EndOutsideLaunch{By: "pid", PID: 600, SessionKey: k2}, "session unknown")
	b.refused(contract.EndOutsideLaunch{By: "cle", SessionKey: k2}, "session unknown")
	// process of another session
	b.refused(contract.EndOutsideLaunch{By: "pid", PID: 500, SessionKey: k2}, "another session")
	b.refused(contract.EndOutsideLaunch{By: "pid", PID: 500, Cwd: "/ailleurs"}, "another folder")
	b.refused(contract.EndOutsideLaunch{By: "pid", PID: 500}, "neither key nor folder")
	// the key is served for another Agora session
	b.c.deliveries.Keep(k1, fakeDeliverer{sid: 41})
	b.refused(contract.EndOutsideLaunch{By: "cle", SessionKey: k1, SessionID: 42}, "Agora session 41")
	// parameters
	b.refused(contract.EndOutsideLaunch{By: "cle"}, "without session key")
	b.refused(contract.EndOutsideLaunch{By: "pid", PID: 1}, "pid valide")
	b.refused(contract.EndOutsideLaunch{By: "job", SessionKey: k1}, "not supported")
	if b.c.endDecided(k1) || b.c.endDecided(k2) {
		t.Error("une fin refusée a été décidée")
	}
}

// The stop refuses at the last moment (pid reused between the registry read and
// the signal): refusal, and the end is no longer decided.
func TestEndStopRefusedCancelled(t *testing.T) {
	b := newEndBench(t)
	b.session(500, k1, "/d", "d500", "d500", "cli")
	b.fail = contract.NewRefusal("pid 500 réutilisé")
	b.refused(contract.EndOutsideLaunch{By: "cle", SessionKey: k1}, "réutilisé")
	if b.c.endDecided(k1) {
		t.Error("fin restée décidée après un arrêt refusé")
	}
}

// Dead, but known to the wake-up table: it leaves it (no more claude --resume),
// without stopping anything.
func TestEndKnownDead(t *testing.T) {
	b := newEndBench(t)
	b.c.launchedList["j1"] = &launchedConversation{Job: "j1", Key: k1, Folder: "/d"}
	r, err := b.c.TerminateOutsideLaunch(contract.EndOutsideLaunch{By: "cle", SessionKey: k1})
	if err != nil || r.Key != k1 || !strings.Contains(r.Detail, "removed from connector wake-ups") {
		t.Fatalf("%+v %v", r, err)
	}
	if !b.c.launchedList["j1"].Terminated || len(b.stops) != 0 {
		t.Fatalf("termine %v, arrêts %v", b.c.launchedList["j1"].Terminated, b.stops)
	}
	if b.c.WokenByConnector(k1) {
		t.Error("toujours réveillée par le connecteur")
	}
}
