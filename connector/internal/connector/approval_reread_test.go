package connector

// agora#24: a spawn refused for "project not approved" rereads the
// configuration at once and retries a single time when it changed — an
// approval made just before the spawn no longer waits for the periodic read
// (ConfigS).

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"odea/connector/internal/api"
	"odea/connector/internal/contract"
	"odea/connector/internal/machine"
	"odea/connector/internal/pyjson"
)

// approvalTool: refuses a spawn while the connector does not approve its
// folder, like the real adapters (checkedRepo).
type approvalTool struct {
	launcherTool
	judge    func(string) bool
	attempts int
}

func (o *approvalTool) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	o.attempts++
	if !o.judge(l.Folder) {
		return nil, contract.NewProjectNotApprovedRefusal(contract.RefusalRepositoryNotApproved + " — " + l.Folder + " (cursor-agent)")
	}
	return o.launcherTool.Launch(l)
}

// servingConfig: an in-memory Odea that serves `cfg` on GET
// /api/v3/connector/config and counts the reads.
func servingConfig(t *testing.T, cfg func() any) *int32 {
	t.Helper()
	var reads int32
	before := api.Transport
	api.Transport = &http.Transport{}
	t.Cleanup(func() { api.Transport = before })
	api.Transport.RegisterProtocol("memory", inMemory(func(r *http.Request) (*http.Response, error) {
		body := "{}"
		if r.Method == "GET" && r.URL.Path == "/api/v3/connector/config" {
			atomic.AddInt32(&reads, 1)
			b, _ := json.Marshal(cfg())
			body = string(b)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	return &reads
}

func approvalBench(t *testing.T, served func(folder string) any) (*Connector, *approvalTool, string, *int32) {
	t.Helper()
	root := machine.RealPath(t.TempDir())
	folder := filepath.Join(root, "ws")
	if err := os.MkdirAll(filepath.Join(folder, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	reads := servingConfig(t, func() any { return served(folder) })
	o := &approvalTool{}
	c := &Connector{Conf: pyjson.New(), Machine: machine.LocalePath(), Tools: []contract.Tool{o},
		Journal: func(string) {}, token: "t", URL: "memory://odea.invalid",
		choices:       ReadChoices(nil),
		states:        map[string]string{o.Name(): "confirme"},
		installations: map[string]*contract.Installation{o.Name(): {Binary: "/nulle/part/cursor-agent"}},
		repos:         map[string]repos{},
		rules:         &contract.Rules{Roots: []string{root}}}
	o.judge = c.RepositoryApproved
	return c, o, folder, reads
}

func launchIn(c *Connector, o *approvalTool, folder string) *pyjson.Object {
	res, _ := c.Run(servedAction(pyjson.O("id", "24", "type", CapLaunch, "parametres", pyjson.O("outil", o.Name(),
		"dossier", folder, "nom", "n", "consigne", "Accueil"))))
	return res
}

// The approval is recorded in Odea, not yet read by the connector: the spawn
// passes on its single retry.
func TestLaunchRightAfterApprovalRereadsConfig(t *testing.T) {
	c, o, folder, reads := approvalBench(t, func(folder string) any {
		return servedConfig(pyjson.O("version", "2", "outils", pyjson.O("cursor-agent", "confirme"),
			"depots", pyjson.O(folder, "confirme")))
	})
	res := launchIn(c, o, folder)
	if res.Get("status") != "done" {
		t.Fatalf("spawn right after an approval: %s", pyjson.Dumps(res, -1))
	}
	if o.attempts != 2 || atomic.LoadInt32(reads) != 1 {
		t.Errorf("attempts %d, config reads %d: want 2 and 1", o.attempts, atomic.LoadInt32(reads))
	}
}

// Nothing changed in Odea: one reread, no retry, the refusal stands.
func TestLaunchNotApprovedWithoutChangeRefusesOnce(t *testing.T) {
	served := func(string) any {
		return servedConfig(pyjson.O("version", "1", "outils", pyjson.O("cursor-agent", "confirme")))
	}
	c, o, folder, reads := approvalBench(t, served)
	c.choices = ReadChoices(served("")) // already read: the reread finds nothing new
	res := launchIn(c, o, folder)
	if res.Get("status") != "rejected" ||
		!strings.Contains(pyjson.Str(res.Get("detail")), contract.RefusalRepositoryNotApproved) {
		t.Fatalf("unapproved spawn: %s", pyjson.Dumps(res, -1))
	}
	if o.attempts != 1 || atomic.LoadInt32(reads) != 1 {
		t.Errorf("attempts %d, config reads %d: want 1 and 1", o.attempts, atomic.LoadInt32(reads))
	}
}
