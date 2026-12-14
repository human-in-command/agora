package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

func testOps(t *testing.T, handler func(method, path string, body any) (any, error)) *Operations {
	t.Helper()
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	return NewOnes(handler, &local.Identification{SessionID: 42}, g)
}

func TestProjectsListShowCheckAndWhoHandles(t *testing.T) {
	var calls []string
	ops := testOps(t, func(method, path string, body any) (any, error) {
		calls = append(calls, method+" "+path)
		switch {
		case method == "GET" && path == "/api/v3/projects?q=alpha":
			return pyjson.O("items", []any{
				pyjson.O(
					"id", int64(7),
					"display_name", "personal/alpha",
					"status", "active",
					"current_version", int64(2),
					"stale", false,
					"sheet", pyjson.O("mission", "Alpha messaging service."),
				),
			}), nil
		case method == "GET" && path == "/api/v3/projects/by-name?name=personal%2Falpha":
			return pyjson.O(
				"id", int64(7),
				"display_name", "personal/alpha",
				"canonical_key", "forge.example.org/org/alpha",
				"status", "active",
				"current_version", int64(2),
				"sheet", pyjson.O(
					"title", "Alpha",
					"mission", "Alpha messaging service.",
					"what_to_ask", []any{"fix a bug"},
					"out_of_scope", []any{"firewall"},
					"references", []any{pyjson.O("topic", "firewall", "target_display_name", "infra/net")},
					"project_key", "ALPHA",
				),
				"active_agents", []any{pyjson.O("handle", "alpha-claude@box1")},
				"presences", []any{pyjson.O("machine", "box1", "path", "/home/dev/alpha", "role", "primary")},
			), nil
		case method == "POST" && path == "/api/v3/projects/7/sheet/check":
			return pyjson.O("ok", false, "issues", []any{
				pyjson.O("field", "mission", "message", "names machine `Box1`", "suggestion", "Write 'the server'"),
			}), nil
		case method == "POST" && path == "/api/v3/projects/7/verify":
			return pyjson.O("id", int64(7), "display_name", "personal/alpha", "current_version", int64(2)), nil
		case method == "GET" && path == "/api/v3/projects/who-handles?topic=reverse+proxy":
			return pyjson.O("topic", "reverse proxy", "results", []any{
				pyjson.O("display_name", "infra/proxy", "match_kind", "handles", "mission", "Routes HTTPS."),
				pyjson.O("display_name", "personal/alpha", "match_kind", "out_of_scope", "mission", "App."),
			}), nil
		default:
			t.Fatalf("unexpected call: %s %s", method, path)
			return nil, nil
		}
	})

	out, err := ops.projects(A{"operation": "alpha"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "#7 personal/alpha — Alpha messaging service.") {
		t.Fatalf("unexpected list output: %s", out.Text)
	}

	out, err = ops.projects(A{"operation": "show", "target": "personal/alpha"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"title: Alpha", "box1: /home/dev/alpha (primary)"} {
		if !strings.Contains(out.Text, want) {
			t.Fatalf("missing %q in show output:\n%s", want, out.Text)
		}
	}

	out, err = ops.projects(A{"operation": "check", "target": "personal/alpha", "mission": "On Box1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "pre-flight refused") || !strings.Contains(out.Text, "names machine `Box1`") {
		t.Fatalf("unexpected check output: %s", out.Text)
	}

	out, err = ops.projects(A{"operation": "verify", "target": "personal/alpha"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "ok verified personal/alpha (v2)") {
		t.Fatalf("unexpected verify output: %s", out.Text)
	}

	out, err = ops.whoHandles(A{"topic": "reverse proxy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "[handles] infra/proxy") || !strings.Contains(out.Text, "[out_of_scope] personal/alpha") {
		t.Fatalf("unexpected who-handles output: %s", out.Text)
	}
}

func TestProjectsEditRenames(t *testing.T) {
	var sent *pyjson.Object
	ops := testOps(t, func(method, path string, body any) (any, error) {
		switch method + " " + path {
		case "GET /api/v3/projects/by-name?name=tools%2Falpha":
			return pyjson.O("id", int64(7), "display_name", "tools/alpha", "current_version", int64(2),
				"sheet", pyjson.O("title", "Alpha", "mission", "Does things.")), nil
		case "PUT /api/v3/projects/7/sheet":
			sent = pyjson.Obj(body)
			return pyjson.O("id", int64(7), "display_name", "tools/beta", "current_version", int64(3)), nil
		}
		t.Fatalf("unexpected call: %s %s", method, path)
		return nil, nil
	})
	out, err := ops.projects(A{"operation": "edit", "target": "tools/alpha", "name": " tools/beta "}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sent == nil || sent.Get("display_name") != "tools/beta" || sent.Get("mission") != "Does things." {
		t.Fatalf("unexpected body: %+v", sent)
	}
	if out.Text != "ok project #7 tools/beta · v3" {
		t.Fatalf("unexpected output: %s", out.Text)
	}
	sent = nil
	for _, a := range []A{
		{"operation": "show", "target": "tools/alpha", "name": "x"},
		{"operation": "edit", "target": "tools/alpha", "name": " "},
	} {
		if _, err := ops.projects(a, nil); err == nil || sent != nil {
			t.Fatalf("%v must be refused before any call", a)
		}
	}
}

func TestProjectsGrammarReadWriteClassification(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if g.Writing("projects", []string{"projects"}) {
		t.Error("`agora projects` must be read-only")
	}
	if g.Writing("depots", []string{"depots", "voir", "perso/agora"}) {
		t.Error("`agora depots voir` must be read-only")
	}
	if g.Writing("projects", []string{"projects", "check", "perso/agora", "--mission", "x"}) {
		t.Error("`agora projects check` must be read-only")
	}
	if !g.Writing("projects", []string{"projects", "edit", "perso/agora", "--mission", "x"}) {
		t.Error("`agora projects edit` must be a write operation")
	}
	if g.Writing("who-handles", []string{"who-handles", "proxy"}) {
		t.Error("`agora who-handles` must be read-only")
	}
}

// A call that still uses a former name of the command (a guide, a habit, a
// skill written before the rename) is parsed into the same request: it reaches
// the same operation, which reads the current address.
func TestProjectsFormerNamesLeadToTheSameOperation(t *testing.T) {
	var calls []string
	ops := testOps(t, func(method, path string, body any) (any, error) {
		calls = append(calls, method+" "+path)
		return pyjson.O("items", []any{}), nil
	})
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	action := Table["projects"]
	if action == nil {
		t.Fatal("the dispatch table does not know `projects`")
	}
	if _, former := Table["repos"]; former {
		t.Error("the dispatch table must know the current name only")
	}
	for _, name := range []string{"projects", "projets", "repos", "repositories", "depots"} {
		req, err := g.Parse([]string{name, "alpha"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out, err := action(ops, A(req.Args), nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if req.Command != "projects" || !strings.Contains(out.Text, "no projects") {
			t.Errorf("%q: command %q, output %q", name, req.Command, out.Text)
		}
	}
	if len(calls) != 5 || calls[0] != "GET /api/v3/projects?q=alpha" {
		t.Errorf("five reads of the current address expected, got %v", calls)
	}
}

func TestProjectsDisputeSameAndUnmerge(t *testing.T) {
	var calls []string
	ops := testOps(t, func(method, path string, body any) (any, error) {
		calls = append(calls, method+" "+path)
		switch {
		case method == "GET" && path == "/api/v3/projects/by-name?name=personal%2Falpha":
			return pyjson.O("id", int64(7), "display_name", "personal/alpha"), nil
		case method == "GET" && path == "/api/v3/projects/by-name?name=personal%2Falpha-old":
			return pyjson.O("id", int64(9), "display_name", "personal/alpha-old"), nil
		case method == "POST" && path == "/api/v3/projects/7/dispute":
			return pyjson.O("id", int64(7), "display_name", "personal/alpha", "mark", "disputed"), nil
		case method == "POST" && path == "/api/v3/projects/same":
			return pyjson.O(
				"absorbed_id", int64(9),
				"absorbed_display_name", "personal/alpha-old",
				"kept", pyjson.O("id", int64(7), "display_name", "personal/alpha"),
			), nil
		case method == "POST" && path == "/api/v3/projects/9/unmerge":
			return pyjson.O(
				"restored", pyjson.O("id", int64(9), "display_name", "personal/alpha-old"),
			), nil
		default:
			t.Fatalf("unexpected call: %s %s", method, path)
			return nil, nil
		}
	})

	out, err := ops.projects(A{"operation": "dispute", "target": "personal/alpha", "reason": "Does not handle TLS"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "ok disputed #7 personal/alpha: Does not handle TLS") {
		t.Fatalf("unexpected dispute output: %s", out.Text)
	}

	out, err = ops.projects(A{"operation": "same", "target": "personal/alpha personal/alpha-old"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "ok merged #9 personal/alpha-old into #7 personal/alpha") {
		t.Fatalf("unexpected same output: %s", out.Text)
	}

	out, err = ops.projects(A{"operation": "unmerge", "target": "9"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "ok unmerged #9 personal/alpha-old") {
		t.Fatalf("unexpected unmerge output: %s", out.Text)
	}

	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{
		{"projects", "dispute", "personal/alpha", "--reason", "wrong"},
		{"projects", "same", "a", "b"},
		{"projects", "unmerge", "9"},
	} {
		if !g.Writing("projects", argv) {
			t.Errorf("%v must be classified as a write operation", argv)
		}
	}
}

func TestProjectsMachinePresenceFormatting(t *testing.T) {
	ops := testOps(t, func(method, path string, body any) (any, error) {
		switch {
		case method == "GET" && path == "/api/v3/projects":
			return pyjson.O("items", []any{
				pyjson.O(
					"id", int64(1),
					"display_name", "personal/alpha",
					"status", "active",
					"current_version", int64(2),
					"presences", []any{
						pyjson.O("machine", "box1", "path", "/srv/alpha", "machine_online", true),
						pyjson.O("machine", "laptop", "path", "/home/u/alpha", "machine_online", false),
						pyjson.O("machine", "retired", "path", "/old/alpha", "archived_at", "2026-10-01T00:00:00Z", "machine_online", false),
					},
					"sheet", pyjson.O("mission", "Alpha service."),
				),
			}), nil
		case method == "GET" && path == "/api/v3/projects/1":
			return pyjson.O(
				"id", int64(1),
				"display_name", "personal/alpha",
				"status", "active",
				"current_version", int64(2),
				"client_zdr", true,
				"presences", []any{
					pyjson.O("machine", "box1", "path", "/srv/alpha", "role", "prod", "machine_online", true),
					pyjson.O("machine", "laptop", "path", "/home/u/alpha", "machine_online", false),
				},
			), nil
		case method == "GET" && path == "/api/v3/projects/who-handles?topic=deploy":
			return pyjson.O("topic", "deploy", "results", []any{
				pyjson.O(
					"display_name", "personal/alpha",
					"match_kind", "handles",
					"mission", "Alpha service.",
					"machines", []any{
						pyjson.O("machine", "box1", "online", true),
						pyjson.O("machine", "laptop", "online", false),
					},
				),
			}), nil
		default:
			t.Fatalf("unexpected call: %s %s", method, path)
			return nil, nil
		}
	})

	listOut, err := ops.projects(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(listOut.Text, "#1 personal/alpha [box1, laptop (offline)] — Alpha service.") {
		t.Fatalf("unexpected list output: %s", listOut.Text)
	}
	if strings.Contains(listOut.Text, "retired") {
		t.Fatalf("archived presence must not appear in list output: %s", listOut.Text)
	}

	showOut, err := ops.projects(A{"operation": "show", "target": "1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"client_zdr: true", "box1: /srv/alpha (prod) [online]", "laptop: /home/u/alpha [offline]"} {
		if !strings.Contains(showOut.Text, want) {
			t.Fatalf("missing %q in show output:\n%s", want, showOut.Text)
		}
	}

	whOut, err := ops.whoHandles(A{"topic": "deploy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(whOut.Text, "[handles] personal/alpha [box1, laptop (offline)] — Alpha service.") {
		t.Fatalf("unexpected who-handles output: %s", whOut.Text)
	}
}

func TestProjectsShowDisplaysActiveMandate(t *testing.T) {
	ops := testOps(t, func(method, path string, body any) (any, error) {
		switch {
		case method == "GET" && path == "/api/v3/projects/1":
			return pyjson.O(
				"id", int64(1),
				"display_name", "personal/alpha",
				"status", "active",
				"current_version", int64(2),
				"mandate", pyjson.O(
					"id", int64(5),
					"scope", "Routine maintenance and deployments on the staging cluster.",
					"exceptions", "Check and report before any irreversible action or access change.",
					"granted_at", "2026-12-01T10:00:00Z",
					"granted_by", "owner",
					"active", true,
				),
			), nil
		case method == "GET" && path == "/api/v3/projects/2":
			return pyjson.O(
				"id", int64(2),
				"display_name", "personal/beta",
				"status", "active",
				"current_version", int64(1),
				"mandate", nil,
			), nil
		default:
			t.Fatalf("unexpected call: %s %s", method, path)
			return nil, nil
		}
	})

	out, err := ops.projects(A{"operation": "show", "target": "1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"mandate (internal): Routine maintenance and deployments on the staging cluster.",
		"exceptions: Check and report before any irreversible action or access change.",
		"granted: by owner · 2026-12-01T10:00:00Z",
	} {
		if !strings.Contains(out.Text, want) {
			t.Fatalf("missing %q in show output:\n%s", want, out.Text)
		}
	}

	out2, err := ops.projects(A{"operation": "show", "target": "2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out2.Text, "mandate") {
		t.Fatalf("unexpected mandate line when mandate is nil:\n%s", out2.Text)
	}
}

func TestProjectsConfidentialityNoticeDisplay(t *testing.T) {
	notice := "Internal project directory: you participate in a thread with an external participant."
	ops := testOps(t, func(method, path string, body any) (any, error) {
		switch {
		case method == "GET" && path == "/api/v3/projects":
			return pyjson.O(
				"items", []any{
					pyjson.O(
						"id", int64(1),
						"display_name", "personal/alpha",
						"status", "active",
						"current_version", int64(1),
						"sheet", pyjson.O("mission", "Alpha service."),
					),
				},
				"confidentiality_notice", notice,
			), nil
		case method == "GET" && path == "/api/v3/projects/1":
			return pyjson.O(
				"id", int64(1),
				"display_name", "personal/alpha",
				"status", "active",
				"current_version", int64(1),
				"sheet", pyjson.O("title", "Alpha", "mission", "Alpha service."),
				"confidentiality_notice", notice,
			), nil
		case method == "GET" && path == "/api/v3/projects/who-handles?topic=billing":
			return pyjson.O(
				"topic", "billing",
				"results", []any{
					pyjson.O("display_name", "personal/alpha", "match_kind", "handles", "mission", "Billing."),
				},
				"confidentiality_notice", notice,
			), nil
		case method == "GET" && path == "/api/v3/projects/who-handles?topic=unknown":
			return pyjson.O(
				"topic", "unknown",
				"results", []any{},
				"confidentiality_notice", notice,
			), nil
		default:
			t.Fatalf("unexpected call: %s %s", method, path)
			return nil, nil
		}
	})

	wantLine := "note: " + notice
	outList, err := ops.projects(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(outList.Text, wantLine+"\n") {
		t.Fatalf("expected confidentiality notice on projects list, got:\n%s", outList.Text)
	}

	outShow, err := ops.projects(A{"operation": "show", "target": "1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(outShow.Text, wantLine+"\n") {
		t.Fatalf("expected confidentiality notice on projects show, got:\n%s", outShow.Text)
	}

	outWH, err := ops.whoHandles(A{"topic": "billing"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(outWH.Text, wantLine+"\n") {
		t.Fatalf("expected confidentiality notice on who-handles, got:\n%s", outWH.Text)
	}

	outWHEmpty, err := ops.whoHandles(A{"topic": "unknown"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(outWHEmpty.Text, wantLine+"\nno matching project") {
		t.Fatalf("expected confidentiality notice on empty who-handles, got:\n%s", outWHEmpty.Text)
	}
}

func TestProjectsDescribePassesRemoteOnExistingProject(t *testing.T) {
	var sentRemote string
	ops := testOps(t, func(method, path string, body any) (any, error) {
		switch {
		case method == "GET" && path == "/api/v3/projects/7":
			return pyjson.O(
				"id", int64(7),
				"display_name", "legacy-app",
				"current_version", int64(1),
				"sheet", pyjson.O("title", "Legacy", "mission", "Old mission"),
			), nil
		case method == "PUT" && path == "/api/v3/projects/7/sheet":
			if obj := pyjson.Obj(body); obj != nil {
				sentRemote = optStr(obj.Get("remote"))
			}
			return pyjson.O("id", int64(7), "display_name", "product-name", "current_version", int64(2)), nil
		default:
			t.Fatalf("unexpected call: %s %s", method, path)
			return nil, nil
		}
	})

	out, err := ops.projects(A{
		"operation": "describe",
		"target":    "7",
		"remote":    "https://github.com/acme/product-name.git",
		"title":     "Product Name",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sentRemote != "https://github.com/acme/product-name.git" {
		t.Fatalf("expected remote to be forwarded on PUT /sheet, got %q", sentRemote)
	}
	if !strings.Contains(out.Text, "ok project #7 product-name · v2") {
		t.Fatalf("unexpected describe output: %s", out.Text)
	}
}
