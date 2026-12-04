package zcode

// Test of the protocol client: the engine is a FAKE — a bit of code that speaks the
// same NDJSON over pipes, makes the server callbacks and records our answers. The
// real engine is played on the test bench (throwaway sessions), not here.

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

type fake struct {
	receivedOnes map[string]map[string]any // our answers to the callbacks, by id
	receivedMu   chan struct{}
	write        func(map[string]any)
	keyCalls     *int
}

// brancher: a Client over pipes, without exec — the core alone.
func plugClient(t *testing.T, headers Headers) (*Client, *fake) {
	t.Helper()
	rMoteur, wClient, err := os.Pipe() // the client writes, the fake reads
	if err != nil {
		t.Fatal(err)
	}
	rClient, wMoteur, err := os.Pipe() // the fake writes, the client reads
	if err != nil {
		t.Fatal(err)
	}
	if headers == nil {
		headers = func() (string, error) { return "cle-factice", nil }
	}
	c := &Client{cfg: SentinelConfig{
		Binary: "faux", Folder: "/tmp", Builtin: "b", Personal: "p",
		Headers: headers, Journal: func(string) {},
		CallTimeout: 2 * time.Second,
	}, calls: map[string]chan map[string]any{},
		evReveil: make(chan struct{}, 1), done: make(chan struct{})}
	c.stdin = wClient
	f := &fake{receivedOnes: map[string]map[string]any{}, receivedMu: make(chan struct{}, 1)}
	f.write = func(obj map[string]any) {
		b, _ := json.Marshal(obj)
		wMoteur.Write(append(b, '\n'))
	}
	go func() {
		defer rMoteur.Close()
		defer wMoteur.Close()
		r := bufio.NewReader(rMoteur)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			var d map[string]any
			if json.Unmarshal([]byte(line), &d) != nil {
				continue
			}
			if id, ok := d["id"].(string); ok && d["method"] != nil {
				// a request FROM the client: the fake answers an empty list.
				f.write(map[string]any{"id": id, "result": map[string]any{
					"sessions": []any{}}})
				continue
			}
			if id, ok := d["id"].(string); ok {
				f.receivedMu <- struct{}{}
				f.receivedOnes[id] = d
				<-f.receivedMu
			}
		}
	}()
	go c.read(bufio.NewReader(rClient))
	return c, f
}

func TestClientCallRoundTrip(t *testing.T) {
	c, _ := plugClient(t, nil)
	resp, err := c.Call(context.Background(), "session/list", nil)
	if err != nil {
		t.Fatalf("session/list : %v", err)
	}
	if resp == nil {
		t.Fatal("réponse vide")
	}
}

// REAL line from the test bench (flat form: type and payload in params).
const realLine = `{"method":"session/event","params":{"deliveryKind":"desktop-continuous","eventId":"f9d22f5e","payload":{"response":"PREMIER","tokenCount":19120},"seq":19,"sessionId":"sess_x","timestamp":1791220104050,"traceId":"741c","turnId":"turn_7b","type":"turn.completed"}}`

func TestNotificationRealShape(t *testing.T) {
	c, _ := plugClient(t, nil)
	c.handle([]byte(realLine))
	ev := waitEvent(t, c)
	if ev.Type != "turn.completed" || ev.SessionID != "sess_x" {
		t.Fatalf("forme réelle mal lue : %+v", ev)
	}
	if ev.Payload == nil || ev.Payload["response"] != "PREMIER" {
		t.Fatalf("payload à plat mal lu : %+v", ev.Payload)
	}
}

func TestNotificationNestedShapeFallback(t *testing.T) {
	// A future variant that would go back to the nested form must not break the driver:
	// the fallback reads it.
	c, _ := plugClient(t, nil)
	c.handle([]byte(`{"method":"session/event","params":{"sessionId":"sess_y",
		"event":{"type":"turn.failed","payload":{"error":"x"}}}}`))
	ev := waitEvent(t, c)
	if ev.Type != "turn.failed" || ev.SessionID != "sess_y" {
		t.Fatalf("repli mal lu : %+v", ev)
	}
}

func waitEvent(t *testing.T, c *Client) Event {
	t.Helper()
	output := c.Events()
	select {
	case ev := <-output:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("pas d'événement")
		return Event{}
	}
}
