package codex

// The model catalog (daemon `model/list`, local cache fallback), the current
// model read, and the reasoning effort repeated on every turn. The fake
// daemon below records the requests it receives and answers like the real
// one (the probe error of testdata/sonde-0.167.2.json).

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// recordedCall: one request the recording fake daemon received.
type recordedCall struct {
	Method string
	Params map[string]any
}

// callLog: thread-safe log of requests received by the recording fake daemon.
type callLog struct {
	mu    sync.Mutex
	calls []recordedCall
}

func (l *callLog) record(c recordedCall) {
	l.mu.Lock()
	l.calls = append(l.calls, c)
	l.mu.Unlock()
}

func (l *callLog) snapshot() []recordedCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]recordedCall(nil), l.calls...)
}

func (l *callLog) find(method string) (map[string]any, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.calls {
		if c.Method == method {
			return c.Params, true
		}
	}
	return nil, false
}

func (l *callLog) count(method string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, c := range l.calls {
		if c.Method == method {
			n++
		}
	}
	return n
}

// recordingCompose: a fake daemon behind `Daemon.compose` which records every
// request in `calls` and answers by `answer` (nil results become `{}`); the
// probe is answered with the real daemon's error, like `fakeDaemon`.
func recordingCompose(t *testing.T, calls *callLog, answer func(m Message) (json.RawMessage, *RPCError)) func() (net.Conn, error) {
	t.Helper()
	probe := realProbe(t)
	return func() (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			r := bufio.NewReader(server)
			req, err := http.ReadRequest(r)
			if err != nil {
				return
			}
			_, _ = fmt.Fprintf(server, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
				"Sec-WebSocket-Accept: %s\r\n\r\n", wsKey(req.Header.Get("Sec-WebSocket-Key")))
			w := &wsConn{c: server, r: r}
			for {
				raw, err := w.Read()
				if err != nil {
					return
				}
				var m Message
				if json.Unmarshal(raw, &m) != nil || m.ID == nil {
					continue // a notification gets no answer
				}
				var params map[string]any
				_ = json.Unmarshal(m.Params, &params)
				if calls != nil {
					calls.record(recordedCall{Method: m.Method, Params: params})
				}
				reply := Message{ID: m.ID, Result: json.RawMessage(`{}`)}
				switch {
				case m.Method == probeMethod:
					reply.Result, reply.Error = nil, probe
				case answer != nil:
					reply.Result, reply.Error = answer(m)
				}
				b, _ := json.Marshal(reply)
				if serverFrame(server, b) != nil {
					return
				}
			}
		}()
		return client, nil
	}
}

// joinRecording: `c`'s daemon client over the recording fake, joined.
func joinRecording(t *testing.T, c *Codex, calls *callLog, answer func(m Message) (json.RawMessage, *RPCError)) *Daemon {
	t.Helper()
	sock := DaemonSocket(c.home)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sock, nil, 0o600); err != nil { // the socket is there: any file does
		t.Fatal(err)
	}
	d := NewDaemon(sock, nil)
	d.compose = recordingCompose(t, calls, answer)
	joined := onJoined(d)
	d.Start()
	c.dmu.Lock()
	c.daemon = d
	c.dmu.Unlock()
	await(t, joined)
	joinedComplete(t, d)
	return d
}

// -- the catalog parsers (pure) --------------------------------------------------

// The local cache: the entries the tool lists (`visibility == "list"`), the
// announced default kept, duplicates and hidden entries dropped; without an
// announced default, the first listed.
func TestCacheModels(t *testing.T) {
	got := cacheModels([]byte(`{"models":[
		{"slug":"gpt-6-luna","visibility":"list"},
		{"slug":"gpt-5.6-luna","visibility":"list","default":true},
		{"slug":"draft-x","visibility":"hide"},
		{"slug":"gpt-6-luna","visibility":"list"}]}`))
	want := []contract.CatalogModel{
		{ID: "gpt-6-luna"},
		{ID: "gpt-5.6-luna", Default: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cache models:\n got %+v\nwant %+v", got, want)
	}

	// A bare array, the other spellings of the identifier; no default
	// announced: the first listed carries it.
	got = cacheModels([]byte(`[{"id":"m-one"},{"model":"m-two"}]`))
	want = []contract.CatalogModel{{ID: "m-one", Default: true}, {ID: "m-two"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bare array:\n got %+v\nwant %+v", got, want)
	}

	// Label and window spellings of the daemon's source.
	got = cacheModels([]byte(`{"data":[{"slug":"m-win","display_name":"Model Win","context_window":258400,"is_default":true}]}`))
	want = []contract.CatalogModel{{ID: "m-win", Label: "Model Win", Default: true, Window: 258400}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("label/window:\n got %+v\nwant %+v", got, want)
	}

	// An unreadable identifier is dropped.
	got = cacheModels([]byte(`{"models":[{"slug":"not valid"},{"slug":"valid-1"}]}`))
	want = []contract.CatalogModel{{ID: "valid-1", Default: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unreadable id:\n got %+v\nwant %+v", got, want)
	}
}

// The bound of the declared catalogue applies to the cache too.
func TestCacheModelsBound(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"models":[`)
	for i := range 350 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"slug":"m-%d","visibility":"list"}`, i)
	}
	b.WriteString(`]}`)
	got := cacheModels([]byte(b.String()))
	if len(got) != contract.MaxModels {
		t.Fatalf("%d models, want %d", len(got), contract.MaxModels)
	}
	if !got[0].Default {
		t.Fatalf("no default announced: the first should carry it: %+v", got[0])
	}
}

// One `model/list` answer: its raw entries (a bare string is an identifier
// alone, without synthesizing a default per page) and the cursor of the next
// page.
func TestDaemonModelsPage(t *testing.T) {
	list, next := daemonModelsPage(json.RawMessage(`{"data":[{"slug":"m1"}],"nextCursor":"cur-2"}`))
	if next != "cur-2" || len(list) != 1 || list[0].Slug != "m1" || list[0].Default != nil {
		t.Fatalf("page: %+v next=%q", list, next)
	}
	list, next = daemonModelsPage(json.RawMessage(`{"data":["m1","m2"]}`))
	if next != "" || len(list) != 2 || list[0].Slug != "m1" || list[0].Default != nil || list[1].Slug != "m2" || list[1].Default != nil {
		t.Fatalf("string entries: %+v next=%q", list, next)
	}
}

// -- the catalog (daemon, fallback, configuration) -------------------------------

// Without a joined daemon, the local cache serves; the machine configuration
// (`modeles`) replaces everything.
func TestCatalogFallsBackToLocalCache(t *testing.T) {
	c := trialCodex(t, nil) // home <d>/h, daemon never started
	if err := os.MkdirAll(c.home, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"models":[{"slug":"gpt-6-luna","visibility":"list"},{"slug":"gpt-5.6-luna","visibility":"list","default":true},{"slug":"internal","visibility":"hide"}]}`
	if err := os.WriteFile(filepath.Join(c.home, "models_cache.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got := c.CatalogModels()
	want := []contract.CatalogModel{{ID: "gpt-6-luna"}, {ID: "gpt-5.6-luna", Default: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("from the local cache:\n got %+v\nwant %+v", got, want)
	}

	c.conf = pyjson.O("modeles", []any{"conf-model"})
	got = c.CatalogModels()
	want = []contract.CatalogModel{{ID: "conf-model"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("from the configuration:\n got %+v\nwant %+v", got, want)
	}
}

// With a joined daemon, `model/list` serves (hidden entries dropped, the
// announced default kept); RefreshModels forgets the read.
func TestCatalogFromDaemon(t *testing.T) {
	var calls callLog
	var list atomic.Value // string: the fake daemon's current `model/list` answer
	list.Store(`{"data":[{"slug":"gpt-6-luna","visibility":"list"},{"slug":"gpt-6.2-sol","visibility":"list","default":true},{"slug":"draft","visibility":"hide"}]}`)
	answer := func(m Message) (json.RawMessage, *RPCError) {
		if m.Method == ModelListMethod {
			return json.RawMessage(list.Load().(string)), nil
		}
		return json.RawMessage(`{}`), nil
	}
	c := trialCodex(t, nil)
	joinRecording(t, c, &calls, answer)

	got := c.CatalogModels()
	want := []contract.CatalogModel{{ID: "gpt-6-luna"}, {ID: "gpt-6.2-sol", Default: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("from the daemon:\n got %+v\nwant %+v", got, want)
	}
	if _, ok := calls.find(ModelListMethod); !ok {
		t.Fatal("model/list was not asked")
	}

	c.RefreshModels()
	if c.modelsRead != nil || !c.modelsTriedAt.IsZero() {
		t.Fatal("RefreshModels did not forget the catalog")
	}
	list.Store(`{"data":[{"slug":"gpt-9-x","visibility":"list"}]}`)
	got = c.CatalogModels()
	want = []contract.CatalogModel{{ID: "gpt-9-x", Default: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after a refresh:\n got %+v\nwant %+v", got, want)
	}
}

// Multi-page `model/list`: page 1 announces no default, page 2 carries
// `default: true`; only page 2's model is marked Default in the combined
// catalog.
func TestCatalogFromDaemonPaginated(t *testing.T) {
	var calls callLog
	answer := func(m Message) (json.RawMessage, *RPCError) {
		if m.Method != ModelListMethod {
			return json.RawMessage(`{}`), nil
		}
		var p map[string]any
		_ = json.Unmarshal(m.Params, &p)
		if p["cursor"] == "cur-2" {
			return json.RawMessage(`{"data":[{"slug":"gpt-5.6-luna","visibility":"list","default":true}]}`), nil
		}
		return json.RawMessage(`{"data":[{"slug":"gpt-6-luna","visibility":"list"}],"nextCursor":"cur-2"}`), nil
	}
	c := trialCodex(t, nil)
	joinRecording(t, c, &calls, answer)

	got := c.CatalogModels()
	want := []contract.CatalogModel{
		{ID: "gpt-6-luna", Default: false},
		{ID: "gpt-5.6-luna", Default: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paginated catalog:\n got %+v\nwant %+v", got, want)
	}
	if n := calls.count(ModelListMethod); n != 2 {
		t.Fatalf("%d model/list calls, want 2", n)
	}
}

// After a failed catalog read (daemon fails and no local cache), an immediate
// second call respects the modelsRetry backoff and queries neither the daemon
// nor the disk.
func TestCatalogRetryBackoff(t *testing.T) {
	var calls callLog
	answer := func(m Message) (json.RawMessage, *RPCError) {
		if m.Method == ModelListMethod {
			return nil, &RPCError{Code: -32000, Message: "unavailable"}
		}
		return json.RawMessage(`{}`), nil
	}
	c := trialCodex(t, nil)
	joinRecording(t, c, &calls, answer)

	if got := c.CatalogModels(); len(got) != 0 {
		t.Fatalf("first failed read: want empty, got %+v", got)
	}
	if n := calls.count(ModelListMethod); n != 1 {
		t.Fatalf("after first failure: %d model/list calls, want 1", n)
	}

	// Place a local cache file while inside the backoff window: an immediate
	// second call must not touch the daemon or the disk.
	if err := os.MkdirAll(c.home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.home, "models_cache.json"),
		[]byte(`{"models":[{"slug":"gpt-6-luna","visibility":"list"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := c.CatalogModels(); len(got) != 0 {
		t.Fatalf("immediate retry during backoff: want empty, got %+v", got)
	}
	if n := calls.count(ModelListMethod); n != 1 {
		t.Fatalf("during backoff: %d model/list calls, want 1", n)
	}

	// Once modelsRetry has elapsed, the next call retries and picks up the cache.
	c.mmu.Lock()
	c.modelsTriedAt = time.Now().Add(-modelsRetry - time.Second)
	c.mmu.Unlock()
	got := c.CatalogModels()
	want := []contract.CatalogModel{{ID: "gpt-6-luna", Default: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after backoff elapsed:\n got %+v\nwant %+v", got, want)
	}
	if n := calls.count(ModelListMethod); n != 2 {
		t.Fatalf("after backoff elapsed: %d model/list calls, want 2", n)
	}
}

// -- the current model -----------------------------------------------------------

// The daemon's `thread/read` first; without a daemon, the model asked at
// spawn (the launch record); unknown: "".
func TestReadModel(t *testing.T) {
	var calls callLog
	answer := func(m Message) (json.RawMessage, *RPCError) {
		if m.Method == ReadMethod {
			return json.RawMessage(`{"thread":{"id":"` + trialThread + `","model":"gpt-6-luna"}}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	c := trialCodex(t, nil)
	joinRecording(t, c, &calls, answer)
	s := &contract.LocalSession{Tool: Tool, Key: trialThread}
	got, err := c.ReadModel(s)
	if err != nil || got != "gpt-6-luna" {
		t.Fatalf("model from the daemon: %q err=%v", got, err)
	}
	if c.ReadModelCondition(s) != "" {
		t.Fatal("the model read holds")
	}

	c2 := trialCodex(t, nil) // no daemon: the launch record serves
	if err := writeLaunchRecord(c2.mailboxes, trialThread, launchRecord{Model: "gpt-5.6-luna"}); err != nil {
		t.Fatal(err)
	}
	got, err = c2.ReadModel(s)
	if err != nil || got != "gpt-5.6-luna" {
		t.Fatalf("model from the spawn record: %q err=%v", got, err)
	}
	got, err = c2.ReadModel(&contract.LocalSession{Tool: Tool, Key: "unknown-thread-1"})
	if err != nil || got != "" {
		t.Fatalf("unknown thread: %q err=%v", got, err)
	}
}

// -- the effort on every turn ----------------------------------------------------

// The spawn's model and reasoning effort: on the thread (`reasoningEffort` at
// thread/start, the first turn's `effort`), in the launch record, and on the
// queued turn that follows (`thread/queue/add`).
func TestEffortOnEveryTurn(t *testing.T) {
	var calls callLog
	answer := func(m Message) (json.RawMessage, *RPCError) {
		if m.Method == ThreadStartMethod {
			return json.RawMessage(`{"thread":{"id":"` + trialThread + `"}}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	c := trialCodex(t, nil)
	exe := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(exe, []byte("not run"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.conf = pyjson.O("binaire", exe)
	c.WireApproval(func(string) bool { return true })
	d := joinRecording(t, c, &calls, answer)

	if _, err := c.Launch(contract.Launch{
		Folder: t.TempDir(), Instruction: "brief", Model: "gpt-6-luna", Reasoning: "High",
	}); err != nil {
		t.Fatal(err)
	}
	start, ok := calls.find(ThreadStartMethod)
	if !ok || start["model"] != "gpt-6-luna" || start["reasoningEffort"] != "high" {
		t.Fatalf("thread/start: ok=%v params=%v", ok, start)
	}
	turn, ok := calls.find(TurnStartMethod)
	if !ok || turn["model"] != "gpt-6-luna" || turn["effort"] != "high" {
		t.Fatalf("first turn/start: ok=%v params=%v", ok, turn)
	}
	r, ok := readLaunchRecord(c.mailboxes, trialThread)
	if !ok || r.Model != "gpt-6-luna" || r.Effort != "high" {
		t.Fatalf("launch record: %+v ok=%v", r, ok)
	}

	// The following turn, at rest: queued with the spawn's choice.
	model, effort := c.spawnModelEffort(trialThread)
	lane, err := d.Deposit(trialThread, "agora-9", "suite", model, effort)
	if err != nil || lane != QueueLane {
		t.Fatalf("deposit: lane=%q err=%v", lane, err)
	}
	queue, ok := calls.find(QueueAddMethod)
	if !ok || queue["model"] != "gpt-6-luna" || queue["effort"] != "high" {
		t.Fatalf("queued turn: ok=%v params=%v", ok, queue)
	}
}

// A daemon that refuses the overrides on the queued turn still receives the
// message, without them (the thread's own settings serve the turn).
func TestDepositRetriesWithoutOverrides(t *testing.T) {
	var calls callLog
	answer := func(m Message) (json.RawMessage, *RPCError) {
		if m.Method == QueueAddMethod {
			var p map[string]any
			_ = json.Unmarshal(m.Params, &p)
			if _, has := p["effort"]; has {
				return nil, &RPCError{Code: -32600, Message: "unknown field `effort`"}
			}
			return json.RawMessage(`{"queuedSubmission":{}}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	c := trialCodex(t, nil)
	d := joinRecording(t, c, &calls, answer)

	lane, err := d.Deposit(trialThread, "agora-10", "suite", "gpt-6-luna", "high")
	if err != nil || lane != QueueLane {
		t.Fatalf("deposit: lane=%q err=%v", lane, err)
	}
	queues := 0
	for _, call := range calls.snapshot() {
		if call.Method != QueueAddMethod {
			continue
		}
		queues++
		if queues == 2 {
			if _, has := call.Params["effort"]; has {
				t.Fatalf("the retry still carries the overrides: %v", call.Params)
			}
		}
	}
	if queues != 2 {
		t.Fatalf("%d queued attempts, want 2 (with, then without)", queues)
	}
}
