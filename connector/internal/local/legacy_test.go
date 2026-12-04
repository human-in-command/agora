package local

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// olderService: an exchange with a service of the first protocol, French
// envelope and signals. It records the requests of its own version.
func olderService(t *testing.T, seen *[]map[string]any) func(map[string]any) (Response, error) {
	return func(query map[string]any) (Response, error) {
		raw, err := encode(query)
		if err != nil {
			t.Fatal(err)
		}
		var req map[string]any
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatal(err)
		}
		var rep string
		switch {
		case req["v"] != float64(1):
			rep = `{"v":1,"code":1,"sortie":"refus version : la commande parle le protocole 2, le connecteur le 1","notes":[]}`
		case req["commande"] == "ping":
			rep = `{"v":1,"code":0,"sortie":"pong","notes":[],"connecteur":"1","version":"0.1.40","signaux":["arreter","demarrer","outils"]}`
		case req["commande"] == "outils":
			rep = `{"v":1,"code":0,"sortie":"1 outil(s)","notes":[],"outils":[{"outil":"zcode","etat":"confirme","lancer":{"oui":false,"raison":"non"}}],"perimes":[{"chemin":"/x","genre":"skill"}]}`
		default:
			rep = `{"v":1,"code":0,"sortie":"arrêt","notes":[]}`
		}
		if req["v"] == float64(1) {
			*seen = append(*seen, req)
		}
		return decodeResponse([]byte(rep))
	}
}

func TestFallbackToOlderServiceForPingAndStop(t *testing.T) {
	var seen []map[string]any
	service := olderService(t, &seen)

	rep, err := askAgain(map[string]any{"v": 2, "command": "ping"}, service)
	if err != nil || rep.Output() != "pong" || rep["connector"] != "1" || rep["version"] != "0.1.40" {
		t.Fatalf("ping: %v %v", rep, err)
	}
	if got := rep["signals"].([]any); got[0] != contract.SignalStop || got[1] != contract.SignalStart || got[2] != contract.SignalTools {
		t.Errorf("signals: %v", got)
	}

	rep, err = askAgain(map[string]any{"v": 2, "command": contract.SignalStop,
		"signal": map[string]any{"for": "0.2.0"}}, service)
	if err != nil || rep.Code(1) != 0 {
		t.Fatalf("stop: %v %v", rep, err)
	}
	req := seen[len(seen)-1]
	if s, _ := req["signal"].(map[string]any); req["commande"] != "arreter" || s["pour"] != "0.2.0" {
		t.Errorf("stop as sent: %v", req)
	}

	rep, err = askAgain(map[string]any{"v": 2, "command": contract.SignalTools, "signal": nil}, service)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal([]any{rep["tools"], rep["stale"]})
	want := `[[{"launch":{"reason":"non","yes":false},"state":"confirmed","tool":"zcode"}],[{"kind":"skill","path":"/x"}]]`
	if string(got) != want {
		t.Errorf("views: %s", got)
	}

	// An agent command has no translation: the refusal is returned.
	rep, err = askAgain(map[string]any{"v": 2, "command": "read", "args": map[string]any{}}, service)
	if err != nil || rep.Code(0) != 1 {
		t.Fatalf("command: %v %v", rep, err)
	}
}

func TestOlderVersionRefusalOnly(t *testing.T) {
	refusal := "refus version : la commande parle le protocole 2, le connecteur le 1"
	for _, c := range []struct {
		version, code int
		output        string
		older         bool
	}{
		{1, 1, refusal, true},
		{2, 1, refusal, false},
		{3, 1, refusal, false},
		{1, 1, "refus occupe : 8 commandes en cours", false},
		{1, 0, "pong", false},
	} {
		rep := Response{"v": json.Number(strconv.Itoa(c.version)), "code": json.Number(strconv.Itoa(c.code)), "output": c.output}
		if v, ok := olderVersion(rep, 2); ok != c.older || (ok && v != 1) {
			t.Errorf("%+v: %d %v", c, v, ok)
		}
	}
}

// pipeMachine: a peer of an unknown process, for a server fed by net.Pipe.
type pipeMachine struct{ contract.Machine }

func (pipeMachine) Peer(net.Conn) (int, int, error) { return 0, 0, errors.New("pipe") }

func trialServer(watched chan map[string]any) *Server {
	return &Server{Machine: pipeMachine{}, Protocol: 2, MaxRequest: 1 << 20,
		places: make(chan struct{}, Concurrency),
		Handle: func(req any, _ int, _ bool) *pyjson.Object {
			m, _ := req.(map[string]any)
			if !pyjson.Equal(m["v"], int64(2)) {
				return pyjson.O("v", 2, "code", 1, "output", "refus version : x", "notes", []any{})
			}
			return pyjson.O("v", 2, "code", 0, "output", "pong", "notes", []any{}, "connector", "1",
				"signals", []any{contract.SignalStart, contract.SignalStop})
		},
		LongSlots: map[string]LongCommand{contract.SignalWait: func(req map[string]any, _ int, _ bool, c net.Conn) *pyjson.Object {
			s, _ := req["signal"].(map[string]any)
			if s["key"] == "refused" {
				return pyjson.O("v", 2, "code", 1, "output", "refus non_servie", "notes", []any{})
			}
			watched <- s
			_, _ = io.Copy(io.Discard, c)
			return nil
		}}}
}

// open: a connection to the server, the request already written.
func open(t *testing.T, s *Server, query string) net.Conn {
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close() })
	s.places <- struct{}{}
	go s.serve(server)
	if err := writeFrame(client, []byte(query)); err != nil {
		t.Fatal(err)
	}
	return client
}

func ask(t *testing.T, s *Server, query string) map[string]any {
	raw, err := readFrame(open(t, s, query), 1<<20, nil)
	if err != nil {
		t.Fatal(err)
	}
	var rep map[string]any
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func watch(t *testing.T, watched chan map[string]any, key string) {
	select {
	case s := <-watched:
		if s["key"] != key || s["tool"] != "zcode" {
			t.Errorf("watch: %v", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watch is not held")
	}
}

func TestCurrentProtocolEndToEnd(t *testing.T) {
	watched := make(chan map[string]any, 1)
	s := trialServer(watched)
	rep := ask(t, s, `{"v":2,"command":"ping"}`)
	if rep["output"] != "pong" || rep["sortie"] != nil || rep["connector"] != "1" {
		t.Fatalf("%v", rep)
	}
	open(t, s, `{"v":2,"command":"wait","signal":{"key":"sess_a","tool":"zcode"}}`)
	watch(t, watched, "sess_a")
}

// An older process still in memory: its ping is answered in its words, and its
// idle watch is held as before.
func TestOlderCallerOfNewService(t *testing.T) {
	watched := make(chan map[string]any, 1)
	s := trialServer(watched)
	rep := ask(t, s, `{"v":1,"commande":"ping"}`)
	signals, _ := rep["signaux"].([]any)
	if rep["sortie"] != "pong" || rep["connecteur"] != "1" || len(signals) != 2 || signals[0] != "demarrer" {
		t.Errorf("ping: %v", rep)
	}
	rep = ask(t, s, `{"v":1,"commande":"attendre","signal":{"cle":"refused","outil":"zcode"}}`)
	if rep["sortie"] != "refus non_servie" {
		t.Errorf("refused watch: %v", rep)
	}
	// An older agent command is refused for its version, readably.
	rep = ask(t, s, `{"v":1,"commande":"lire","args":{}}`)
	if rep["sortie"] != "refus version : x" {
		t.Errorf("command: %v", rep)
	}
	open(t, s, `{"v":1,"commande":"attendre","signal":{"cle":"sess_b","outil":"zcode"}}`)
	watch(t, watched, "sess_b")
}
