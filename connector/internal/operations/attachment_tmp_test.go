package operations

import (
	"os"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/v3fake"
)

// Through the service: `agora attachment` receives the temporary folder of
// the command that called it (its own TMPDIR, never the service's). Handle
// passes it under the canonical name of the command — the comparison read
// "piece" once the names went English, and the folder was never passed.
func TestAttachmentReceivesTheCommandTempFolder(t *testing.T) {
	b, err := os.ReadFile("testdata/temoins_python.json")
	if err != nil {
		t.Fatal(err)
	}
	root := pyjson.Obj(mustLoad(t, b))
	fixed, _ := time.Parse(time.RFC3339, pyjson.Str(root.Get("fixe")))
	Now = func() time.Time { return fixed }
	defer func() { Now = time.Now }()
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	file := v3fake.Download(t, fakeFilePath("capture.png", "image/png", "octets"))
	sv := &Service{
		API: v3fake.SessionCall(t, func(method, path string, body any, session int64) (any, error) {
			if path == "/v2/poste/sessions" {
				return pyjson.O("sessions", root.Get("sessions")), nil
			}
			return pyjson.New(), nil
		}),
		Machine: fakeMachine{map[int]int{4242: 1000, 1000: 1, 3333: 3000, 3000: 1}},
		Tools:   []contract.Tool{fakeTool{}}, Grammar: g,
		Download: func(path string, _ int64) (*api.File, error) { return file(path) },
	}
	rep := sv.Handle(toMap(t, pyjson.O("v", g.Protocol, "command", "attachment",
		"args", pyjson.O("thread", int64(88), "n", int64(12)), "tmp", tmp)), 4242, true)
	output := pyjson.Str(rep.Get("output"))
	if code, _ := pyjson.Int(rep.Get("code")); code != grammar.OK {
		t.Fatalf("code %d: %s", code, output)
	}
	if !strings.Contains(output, tmp+string(os.PathSeparator)+"agora-piece-") {
		t.Errorf("the attachment is not written in the command's temporary folder (%s):\n%s", tmp, output)
	}
}

func mustLoad(t *testing.T, b []byte) any {
	t.Helper()
	v, err := pyjson.Load(b)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
