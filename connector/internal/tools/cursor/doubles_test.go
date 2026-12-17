package cursor

import (
	"errors"
	"sync"
	"time"

	"agora/connector/internal/contract"
)

// The test doubles: a machine (ancestry, live processes), the machine service as
// seen from a hook shim, and a cursor-agent turn.

type fakeMachine struct {
	contract.Machine
	name     string
	argv     map[int][]string
	parents  map[int]int
	liveOnes map[int]bool
}

func (m *fakeMachine) Name() string { return m.name }
func (m *fakeMachine) CommandLine(pid int) ([]string, error) {
	a, ok := m.argv[pid]
	if !ok {
		return nil, errors.New("processus absent")
	}
	return a, nil
}
func (m *fakeMachine) Parent(pid int) (int, error) {
	p, ok := m.parents[pid]
	if !ok {
		return 0, errors.New("processus absent")
	}
	return p, nil
}
func (m *fakeMachine) ProcessAlive(pid int, _ string) (bool, error) { return m.liveOnes[pid], nil }
func (m *fakeMachine) ProcessStart(pid int) (string, error) {
	if m.liveOnes[pid] {
		return "debut", nil
	}
	return "", nil
}
func (m *fakeMachine) LogHint() string { return "journal du poste" }

// alienCursor: the tree measured on a Windows machine (spec §2-3) — the hook is
// started by powershell, child of Cursor's Node service, child of the main
// Cursor.exe.
func alienCursor() *fakeMachine {
	return &fakeMachine{name: "windows",
		argv: map[int][]string{
			300: {`C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe`, "-Command", "..."},
			200: {`C:\Users\emma\AppData\Local\Programs\cursor\Cursor.exe`, "--type=utility", "--utility-sub-type=node.mojom.NodeService"},
			100: {`C:\Users\emma\AppData\Local\Programs\cursor\Cursor.exe`},
			50:  {`C:\WINDOWS\Explorer.EXE`},
		},
		parents:  map[int]int{300: 200, 200: 100, 100: 50, 50: 4},
		liveOnes: map[int]bool{100: true, 200: true},
	}
}

// fakeTurn: a finished cursor-agent turn (replaceable by tests).
type fakeTurn struct {
	output string
	errs   string
	err    error
	done   chan struct{}
}

func newFakeTurn(output string, err error, errs string) *fakeTurn {
	done := make(chan struct{})
	close(done)
	return &fakeTurn{output: output, err: err, errs: errs, done: done}
}

func (f *fakeTurn) Finished() <-chan struct{}          { return f.done }
func (f *fakeTurn) Result() (string, error)            { return f.output, f.err }
func (f *fakeTurn) Errors() string                     { return f.errs }
func (f *fakeTurn) Active() bool                       { return false }
func (f *fakeTurn) Fingerprint() (int, string, string) { return 0, "", "" }
func (f *fakeTurn) Stop() error                        { return nil }

type fakeService struct {
	mu              sync.Mutex
	commands        []string
	sentOnes        []contract.Signal
	response        map[string]any
	journal         []string
	unsubscribedSet map[string]bool
}

func (s *fakeService) Send(command string, sig contract.Signal, _ time.Duration, _ bool) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, command)
	s.sentOnes = append(s.sentOnes, sig)
	return s.response
}
func (s *fakeService) Unsubscribed(key string) bool { return s.unsubscribedSet[key] }
func (s *fakeService) Log(l string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.journal = append(s.journal, l)
}
