package operations

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

func TestSpawnOutputSchemaInlineAndFile(t *testing.T) {
	sv, seen := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		if rec.Method == "POST" && rec.Path == "/api/v3/sessions/spawn" {
			return jsonResp(201, map[string]any{
				"id":        77,
				"state":     "requested",
				"tool":      "codex",
				"thread_id": 42,
				"action": map[string]any{
					"id":        77,
					"state":     "requested",
					"thread_id": 42,
				},
			})
		}
		return jsonResp(404, map[string]any{"error": "not_found"})
	})

	// 1. Inline JSON Schema on existing thread
	inlineSchema := `{"type":"object","required":["summary"],"properties":{"summary":{"type":"string"}}}`
	r := runCLI(t, sv, []string{
		"spawn", "42",
		"--machine", "host-a",
		"--project", "agora",
		"--role", "Extractor",
		"--output-schema", inlineSchema,
	}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("inline spawn failed (code %d): %s", code, r.Get("output"))
	}
	if len(*seen) != 1 {
		t.Fatalf("expected 1 HTTP call, got %d", len(*seen))
	}
	rec := (*seen)[0]
	if rec.Method != "POST" || rec.Path != "/api/v3/sessions/spawn" {
		t.Fatalf("expected POST /api/v3/sessions/spawn, got %s %s", rec.Method, rec.Path)
	}
	if rec.Body["thread_id"] != float64(42) {
		t.Fatalf("expected thread_id=42, got %#v", rec.Body["thread_id"])
	}
	osMap, ok := rec.Body["output_schema"].(map[string]any)
	if !ok || osMap["type"] != "object" {
		t.Fatalf("expected output_schema object in body, got %#v", rec.Body["output_schema"])
	}
	if !strings.Contains(s(r.Get("output")), "agora deliver") {
		t.Fatalf("expected ephemeral task worker hint in spawn output, got: %s", r.Get("output"))
	}

	// 2. @file JSON Schema with UTF-8 BOM (Windows PowerShell safe) and --new-thread
	schemaPath := filepath.Join(t.TempDir(), "contract.json")
	fileContent := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}`)...)
	if err := os.WriteFile(schemaPath, fileContent, 0o600); err != nil {
		t.Fatal(err)
	}
	r = runCLI(t, sv, []string{
		"spawn", "--new-thread", "Extract metrics",
		"--machine", "host-a",
		"--project", "agora",
		"--role", "Extractor",
		"--output-schema", "@" + schemaPath,
	}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("@file spawn failed (code %d): %s", code, r.Get("output"))
	}
	if len(*seen) != 2 {
		t.Fatalf("expected 2 HTTP calls, got %d", len(*seen))
	}
	rec2 := (*seen)[1]
	if rec2.Method != "POST" || rec2.Path != "/api/v3/sessions/spawn" {
		t.Fatalf("expected POST /api/v3/sessions/spawn, got %s %s", rec2.Method, rec2.Path)
	}
	if _, hasNewThread := rec2.Body["new_thread"].(map[string]any); !hasNewThread {
		t.Fatalf("expected new_thread object in body, got %#v", rec2.Body["new_thread"])
	}
	osMap2, ok := rec2.Body["output_schema"].(map[string]any)
	if !ok || osMap2["type"] != "object" {
		t.Fatalf("expected output_schema from @file in body, got %#v", rec2.Body["output_schema"])
	}
}

func TestSpawnOutputSchemaInvalidRejectedLocally(t *testing.T) {
	sv, seen := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		return jsonResp(500, map[string]any{"error": "must_not_be_called"})
	})

	badFile := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badFile, []byte(`{"type":`), 0o600); err != nil {
		t.Fatal(err)
	}
	missingFile := filepath.Join(t.TempDir(), "missing.json")

	cases := []struct {
		name  string
		value string
	}{
		{"malformed inline JSON", `{"type":`},
		{"non-object array JSON", `["a","b"]`},
		{"non-object scalar JSON", `"string"`},
		{"empty @file path", `@`},
		{"missing @file", `@` + missingFile},
		{"malformed @file JSON", `@` + badFile},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := runCLI(t, sv, []string{
				"spawn", "42",
				"--machine", "host-a",
				"--project", "agora",
				"--role", "Extractor",
				"--output-schema", tc.value,
			}, nil)
			if code, _ := pyjson.Int(r.Get("code")); code != grammar.USAGE {
				t.Fatalf("expected USAGE (%d), got %d: %s", grammar.USAGE, code, r.Get("output"))
			}
		})
	}
	if len(*seen) != 0 {
		t.Fatalf("invalid --output-schema must never hit HTTP, got %d calls", len(*seen))
	}
}

func TestDeliverJSONStdinAndBlocked(t *testing.T) {
	sv, seen := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		if rec.Method == "POST" && rec.Path == "/api/v3/sessions/me/deliver" {
			status := "delivered"
			if _, ok := rec.Body["blocked"]; ok {
				status = "blocked"
			}
			return jsonResp(200, map[string]any{
				"status":                status,
				"thread_id":             42,
				"message_id":            901,
				"termination_action_id": 55,
			})
		}
		return jsonResp(404, map[string]any{"error": "not_found"})
	})

	// 1. --json inline payload
	r := runCLI(t, sv, []string{"deliver", "--json", `{"summary":"all good","count":3}`}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("deliver --json failed (code %d): %s", code, r.Get("output"))
	}
	out := s(r.Get("output"))
	if !strings.Contains(out, "ok delivered #901") || !strings.Contains(out, "thread 42") || !strings.Contains(out, "action 55") {
		t.Fatalf("unexpected deliver output: %s", out)
	}
	if len(*seen) != 1 || (*seen)[0].Method != "POST" || (*seen)[0].Path != "/api/v3/sessions/me/deliver" {
		t.Fatalf("unexpected HTTP call: %+v", *seen)
	}
	outObj, ok := (*seen)[0].Body["output"].(map[string]any)
	if !ok || outObj["summary"] != "all good" || outObj["count"] != float64(3) {
		t.Fatalf("expected output object in deliver body, got %#v", (*seen)[0].Body["output"])
	}

	// 2. JSON payload from stdin
	stdinBody := "{\"summary\":\"from stdin\"}\n"
	r = runCLI(t, sv, []string{"deliver", "--summary", "Short summary"}, &stdinBody)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("deliver stdin failed (code %d): %s", code, r.Get("output"))
	}
	if len(*seen) != 2 {
		t.Fatalf("expected 2 HTTP calls, got %d", len(*seen))
	}
	outObj2, ok := (*seen)[1].Body["output"].(map[string]any)
	if !ok || outObj2["summary"] != "from stdin" {
		t.Fatalf("expected stdin output object, got %#v", (*seen)[1].Body["output"])
	}
	if (*seen)[1].Body["summary"] != "Short summary" {
		t.Fatalf("expected summary in deliver body, got %#v", (*seen)[1].Body["summary"])
	}

	// 3. --blocked explicit blockage
	r = runCLI(t, sv, []string{"deliver", "--blocked", "Missing staging API key"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("deliver --blocked failed (code %d): %s", code, r.Get("output"))
	}
	if !strings.Contains(s(r.Get("output")), "ok blocked #901") {
		t.Fatalf("unexpected blocked output: %s", r.Get("output"))
	}
	if len(*seen) != 3 || (*seen)[2].Body["blocked"] != "Missing staging API key" {
		t.Fatalf("expected blocked field in body, got %#v", (*seen)[2].Body)
	}
	if _, hasOutput := (*seen)[2].Body["output"]; hasOutput {
		t.Fatalf("blocked delivery must not include output field: %#v", (*seen)[2].Body)
	}
}

func TestDeliver409ConflictFormatting(t *testing.T) {
	sv, seen := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		if rec.Method == "POST" && rec.Path == "/api/v3/sessions/me/deliver" {
			return jsonResp(409, map[string]any{
				"error":      "delivery_contract_violation",
				"why":        "output.summary: missing required property",
				"what_to_do": "Include a string 'summary' field matching output_schema and resubmit.",
			})
		}
		return jsonResp(404, map[string]any{"error": "not_found"})
	})

	r := runCLI(t, sv, []string{"deliver", "--json", `{}`}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.REFUSAL {
		t.Fatalf("expected REFUSAL (%d) on 409, got %d: %s", grammar.REFUSAL, code, r.Get("output"))
	}
	if len(*seen) != 1 {
		t.Fatalf("expected 1 HTTP call, got %d", len(*seen))
	}
	out := s(r.Get("output"))
	for _, want := range []string{
		"409 Conflict",
		"delivery_contract_violation",
		"output.summary: missing required property",
		"what_to_do: Include a string 'summary' field matching output_schema and resubmit.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("409 output missing %q:\n%s", want, out)
		}
	}
}

func TestDeliverLocalValidationErrors(t *testing.T) {
	sv, seen := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		return jsonResp(500, map[string]any{"error": "must_not_be_called"})
	})

	stdinJSON := `{"ok":true}`
	cases := []struct {
		name string
		argv []string
		body *string
	}{
		{"neither payload nor blocked", []string{"deliver"}, nil},
		{"both --json and --blocked", []string{"deliver", "--json", `{"ok":true}`, "--blocked", "stuck"}, nil},
		{"both stdin and --blocked", []string{"deliver", "--blocked", "stuck"}, &stdinJSON},
		{"both --json and stdin", []string{"deliver", "--json", `{"ok":true}`}, &stdinJSON},
		{"invalid JSON via --json", []string{"deliver", "--json", `{broken`}, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := runCLI(t, sv, tc.argv, tc.body)
			if code, _ := pyjson.Int(r.Get("code")); code != grammar.USAGE {
				t.Fatalf("expected USAGE (%d), got %d: %s", grammar.USAGE, code, r.Get("output"))
			}
		})
	}
	if len(*seen) != 0 {
		t.Fatalf("local validation failures must not hit HTTP, got %d calls", len(*seen))
	}
}

func TestHelpDocumentsOutputSchemaAndDeliver(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	spawnHelp, err := g.Help("spawn")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(spawnHelp, "--output-schema") {
		t.Errorf("spawn help missing --output-schema:\n%s", spawnHelp)
	}
	deliverHelp, err := g.Help("deliver")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"agora deliver", "--json <payload>", "--blocked <reason>"} {
		if !strings.Contains(deliverHelp, want) {
			t.Errorf("deliver help missing %q:\n%s", want, deliverHelp)
		}
	}
	if strings.Count(deliverHelp, "  --json") != 1 {
		t.Errorf("deliver help should list --json exactly once:\n%s", deliverHelp)
	}
	generalHelp, err := g.Help("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(generalHelp, "agora deliver") {
		t.Errorf("general help missing agora deliver:\n%s", generalHelp)
	}
}
