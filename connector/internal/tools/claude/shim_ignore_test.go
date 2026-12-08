package claude

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// A startup hook shim that declares nothing says so in one log line ("hook
// ignoré : <reason>") — seen on a real machine: a hook replayed by hand, with
// neither output nor log line.

// machineWithoutAncestry: no readable ancestor (neither `claude -p` nor mode).
type machineWithoutAncestry struct{ contract.Machine }

func (machineWithoutAncestry) Name() string    { return "linux" }
func (machineWithoutAncestry) LogHint() string { return "journalctl --user -u agora" }
func (machineWithoutAncestry) CommandLine(int) ([]string, error) {
	return nil, errors.New("illisible")
}
func (machineWithoutAncestry) Parent(int) (int, error) { return 0, errors.New("illisible") }

type trialService struct {
	response    map[string]any
	unsubscribe bool
	sentOnes    []contract.Signal
	journal     []string
}

func (s *trialService) Send(_ string, sig contract.Signal, _ time.Duration, _ bool) map[string]any {
	s.sentOnes = append(s.sentOnes, sig)
	return s.response
}
func (s *trialService) Unsubscribed(string) bool { return s.unsubscribe }
func (s *trialService) Log(l string)             { s.journal = append(s.journal, l) }

func TestShimStartIgnoreIsLogged(t *testing.T) {
	entry := map[string]any{"session_id": "cle-1", "cwd": "/d"}
	pid := map[string]string{"CLAUDE_PID": "4242"}
	cases := []struct {
		name   string
		data   map[string]any
		env    map[string]string
		svc    *trialService
		reason string
	}{
		{"entrée vide", map[string]any{}, pid, &trialService{}, "hook input empty or unreadable"},
		{"sous-agent", map[string]any{"session_id": "c", "agent_id": "a1"}, pid, &trialService{}, "subagent"},
		{"AGORA_OFF", entry, map[string]string{"CLAUDE_PID": "4242", "AGORA_OFF": "1"}, &trialService{}, "AGORA_OFF=1"},
		{"sans session_id", map[string]any{"cwd": "/d"}, pid, &trialService{}, "missing session_id"},
		{"désabonnée", entry, pid, &trialService{unsubscribe: true}, "agora off"},
		{"sans CLAUDE_PID", entry, map[string]string{}, &trialService{}, "CLAUDE_PID missing"},
		{"connecteur arrêté", entry, pid, &trialService{}, "connector unreachable"},
	}
	for _, c := range cases {
		var output bytes.Buffer
		if code := shimStart(c.data, c.env, c.svc, &output, machineWithoutAncestry{}); code != 0 {
			t.Errorf("%s : code %d", c.name, code)
		}
		if len(c.svc.journal) != 1 || !strings.HasPrefix(c.svc.journal[0], "hook ignored: ") ||
			!strings.Contains(c.svc.journal[0], c.reason) {
			t.Errorf("%s : journal %q", c.name, c.svc.journal)
		}
	}
}

func TestShimStartDeclaredWithoutIgnoreLine(t *testing.T) {
	svc := &trialService{response: map[string]any{"code": 0, "output": "Agora — fiche"}}
	var output bytes.Buffer
	shimStart(map[string]any{"session_id": "cle-1", "cwd": "/hors/depot"}, map[string]string{"CLAUDE_PID": "4242"},
		svc, &output, machineWithoutAncestry{})
	if len(svc.sentOnes) != 1 || len(svc.journal) != 0 {
		t.Fatalf("envoyés %d, journal %q", len(svc.sentOnes), svc.journal)
	}
	// Outside a repository, without AGORA_REPO: the hook shim leaves the repository
	// empty, the service resolves it (`aucun` by default, machine.EffectiveRepository).
	if svc.sentOnes[0].Repository != "" || svc.sentOnes[0].Cwd != "/hors/depot" {
		t.Errorf("signal : %+v", svc.sentOnes[0])
	}
	if !strings.Contains(output.String(), "Agora — fiche") {
		t.Errorf("sortie : %q", output.String())
	}
}

func TestShimStartServiceRefusalIsLogged(t *testing.T) {
	svc := &trialService{response: map[string]any{"code": 0, "refusal": "outil_exclu", "output": "Agora — exclu"}}
	var output bytes.Buffer
	shimStart(map[string]any{"session_id": "cle-1"}, map[string]string{"CLAUDE_PID": "4242"}, svc, &output, machineWithoutAncestry{})
	if len(svc.journal) != 1 || !strings.Contains(svc.journal[0], "hook ignored: refused by machine service (outil_exclu)") {
		t.Fatalf("journal %q", svc.journal)
	}
}

func TestShimAgoraOffNoLongerPointsToSkill(t *testing.T) {
	var output bytes.Buffer
	shimStart(map[string]any{"session_id": "c"}, map[string]string{"AGORA_OFF": "1"}, &trialService{}, &output, machineWithoutAncestry{})
	if !strings.Contains(output.String(), "agora help") {
		t.Errorf("expected agora help reference in output: %q", output.String())
	}
	if strings.Contains(output.String(), "skill ") {
		t.Errorf("AGORA_OFF output must not reference a legacy skill: %q", output.String())
	}
}
