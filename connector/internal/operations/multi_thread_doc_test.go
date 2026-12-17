package operations

import (
	"net/http"
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

func TestDocAttachAndDetachCLI(t *testing.T) {
	sv, seen := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		switch {
		case rec.Method == "POST" && rec.Path == "/api/v3/threads/42/decks/12/attach":
			return jsonResp(201, map[string]any{
				"document_id":           12,
				"title":                 "Design Spec",
				"origin_thread_id":      10,
				"target_thread_id":      42,
				"access_mode":           "read",
				"effective_access_mode": "read",
				"already":               false,
			})
		case rec.Method == "POST" && rec.Path == "/api/v3/threads/10/decks/12/attach":
			return jsonResp(200, map[string]any{
				"document_id":      12,
				"title":            "Design Spec",
				"origin_thread_id": 10,
				"target_thread_id": 42,
				"already":          true,
			})
		case rec.Method == "POST" && rec.Path == "/api/v3/threads/42/decks/12/detach":
			return jsonResp(200, map[string]any{
				"document_id":      12,
				"title":            "Design Spec",
				"origin_thread_id": 10,
				"target_thread_id": 42,
				"detached":         true,
			})
		case rec.Method == "POST" && rec.Path == "/api/v3/threads/10/decks/12/detach":
			return jsonResp(200, map[string]any{
				"document_id":      12,
				"title":            "Design Spec",
				"origin_thread_id": 10,
				"target_thread_id": 42,
				"detached":         true,
			})
		default:
			return jsonResp(404, map[string]any{"error": "not_found"})
		}
	})

	// 2-arg attach with --readonly
	r := runCLI(t, sv, []string{"doc", "attach", "42", "12", "--readonly"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("doc attach failed: %s", r.Get("output"))
	}
	out := s(r.Get("output"))
	if !strings.Contains(out, "attached to thread 42") || !strings.Contains(out, "origin: thread #10") || !strings.Contains(out, "[read-only]") {
		t.Fatalf("unexpected attach output: %s", out)
	}
	if len(*seen) != 1 || (*seen)[0].Body["readonly"] != true {
		t.Fatalf("expected readonly=true in body, got %+v", *seen)
	}

	// 3-arg attach (source doc target) returning already=true
	r = runCLI(t, sv, []string{"doc", "attach", "10", "12", "42"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("doc attach 3-arg failed: %s", r.Get("output"))
	}
	if !strings.Contains(s(r.Get("output")), "already attached to thread 42") {
		t.Fatalf("unexpected already output: %s", r.Get("output"))
	}
	if (*seen)[1].Body["target_thread_id"] != float64(42) {
		t.Fatalf("expected target_thread_id=42, got %+v", (*seen)[1].Body)
	}

	// 2-arg detach
	r = runCLI(t, sv, []string{"doc", "detach", "42", "12"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("doc detach failed: %s", r.Get("output"))
	}
	if !strings.Contains(s(r.Get("output")), "detached from thread 42") {
		t.Fatalf("unexpected detach output: %s", r.Get("output"))
	}

	// 3-arg detach (origin doc target)
	r = runCLI(t, sv, []string{"doc", "detach", "10", "12", "42"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("doc detach 3-arg failed: %s", r.Get("output"))
	}
	if (*seen)[3].Body["target_thread_id"] != float64(42) {
		t.Fatalf("expected target_thread_id=42 in detach body, got %+v", (*seen)[3].Body)
	}
}

func TestDocAttachConfirmAndForHumanCLI(t *testing.T) {
	var nextConflict bool
	sv, seen := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		if nextConflict {
			nextConflict = false
			return jsonResp(409, map[string]any{
				"error":      "agents_doc_in_human_thread",
				"why":        "This document has audience 'agents' and will stay hidden from the human's 'For me' view when attached to a thread with a human participant.",
				"what_to_do": "Pass audience='human' (--for human) to promote the document for the human, or confirm=true (--confirm) to keep it as an agents-only note.",
			})
		}
		switch {
		case rec.Method == "POST" && rec.Path == "/api/v3/threads/42/decks/12/attach":
			return jsonResp(201, map[string]any{
				"document_id":           12,
				"title":                 "Agent Note",
				"origin_thread_id":      10,
				"target_thread_id":      42,
				"access_mode":           "edit",
				"effective_access_mode": "edit",
				"audience":              "agents",
				"already":               false,
			})
		case rec.Method == "POST" && rec.Path == "/api/v3/threads/10/decks/12/attach":
			return jsonResp(201, map[string]any{
				"document_id":           12,
				"title":                 "Agent Note",
				"origin_thread_id":      10,
				"target_thread_id":      42,
				"access_mode":           "edit",
				"effective_access_mode": "edit",
				"audience":              "human",
				"already":               false,
			})
		default:
			return jsonResp(404, map[string]any{"error": "not_found"})
		}
	})

	// --confirm sends confirm=true without audience
	r := runCLI(t, sv, []string{"doc", "attach", "42", "12", "--confirm"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("doc attach --confirm failed: %s", r.Get("output"))
	}
	if len(*seen) != 1 {
		t.Fatalf("expected 1 HTTP call, got %d", len(*seen))
	}
	if (*seen)[0].Body["confirm"] != true {
		t.Fatalf("expected confirm=true in body, got %+v", (*seen)[0].Body)
	}
	if _, hasAudience := (*seen)[0].Body["audience"]; hasAudience {
		t.Fatalf("did not expect audience in --confirm body, got %+v", (*seen)[0].Body)
	}

	// --for human sends audience="human" without confirm
	r = runCLI(t, sv, []string{"doc", "attach", "42", "12", "--for", "human"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("doc attach --for human failed: %s", r.Get("output"))
	}
	if len(*seen) != 2 {
		t.Fatalf("expected 2 HTTP calls, got %d", len(*seen))
	}
	if (*seen)[1].Body["audience"] != "human" {
		t.Fatalf("expected audience=human in body, got %+v", (*seen)[1].Body)
	}
	if _, hasConfirm := (*seen)[1].Body["confirm"]; hasConfirm {
		t.Fatalf("did not expect confirm in --for human body, got %+v", (*seen)[1].Body)
	}

	// 3-arg attach with --for human and --readonly
	r = runCLI(t, sv, []string{"doc", "attach", "10", "12", "42", "--for", "human", "--readonly"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("doc attach 3-arg --for human --readonly failed: %s", r.Get("output"))
	}
	if len(*seen) != 3 {
		t.Fatalf("expected 3 HTTP calls, got %d", len(*seen))
	}
	if (*seen)[2].Body["target_thread_id"] != float64(42) || (*seen)[2].Body["audience"] != "human" || (*seen)[2].Body["readonly"] != true {
		t.Fatalf("unexpected 3-arg body: %+v", (*seen)[2].Body)
	}

	// --for agents is rejected locally with exit code 2 (no HTTP call)
	r = runCLI(t, sv, []string{"doc", "attach", "42", "12", "--for", "agents"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.USAGE {
		t.Fatalf("expected USAGE (%d) for --for agents on attach, got %d: %s", grammar.USAGE, code, r.Get("output"))
	}
	if len(*seen) != 3 {
		t.Fatalf("expected no HTTP call on invalid --for agents, got %d calls", len(*seen))
	}
	if out := s(r.Get("output")); !strings.Contains(out, "--for human") || !strings.Contains(out, "--confirm") {
		t.Errorf("expected actionable usage mentioning --for human and --confirm, got: %s", out)
	}

	// --for invalid is rejected at grammar parse time with *grammar.UsageError
	if _, err := sv.Grammar.Parse([]string{"doc", "attach", "42", "12", "--for", "invalid"}); err == nil {
		t.Fatalf("expected parse error for --for invalid")
	}

	// 409 agents_doc_in_human_thread renders why + what_to_do with exact CLI flags
	nextConflict = true
	r = runCLI(t, sv, []string{"doc", "attach", "42", "12"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.REFUSAL {
		t.Fatalf("expected REFUSAL (%d) on 409, got %d: %s", grammar.REFUSAL, code, r.Get("output"))
	}
	conflictOut := s(r.Get("output"))
	for _, want := range []string{"agents_doc_in_human_thread", "audience 'agents'", "--for human", "--confirm"} {
		if !strings.Contains(conflictOut, want) {
			t.Errorf("409 output missing %q:\n%s", want, conflictOut)
		}
	}

	// odea help doc documents --confirm and --for human on doc attach
	helpText, err := sv.Grammar.Help("doc")
	if err != nil {
		t.Fatalf("Help(doc): %v", err)
	}
	for _, want := range []string{"[--confirm]", "--confirm: with attach:", "--for human", "odea doc attach 42 12 [--readonly] [--confirm|--for human]"} {
		if !strings.Contains(helpText, want) {
			t.Errorf("help doc missing %q:\n%s", want, helpText)
		}
	}
}

func TestDocListAndReadMultiThreadDisplay(t *testing.T) {
	sv, _ := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		switch {
		case rec.Method == "GET" && rec.Path == "/api/v3/threads/42/decks":
			return jsonResp(200, map[string]any{
				"items": []any{
					map[string]any{
						"id":                    12,
						"title":                 "Origin Doc",
						"state":                 "ready",
						"nature":                "read",
						"round":                 1,
						"block_count":           2,
						"owner":                 map[string]any{"handle": "agent@host"},
						"is_origin":             true,
						"origin_thread_id":      42,
						"attached_count":        2,
						"effective_access_mode": "edit",
					},
					map[string]any{
						"id":                    15,
						"title":                 "Shared From Partner",
						"state":                 "ready",
						"nature":                "read",
						"round":                 1,
						"block_count":           1,
						"owner":                 map[string]any{"handle": "agent@host"},
						"is_origin":             false,
						"origin_thread_id":      7,
						"effective_access_mode": "read",
					},
				},
			})
		case rec.Method == "GET" && rec.Path == "/api/v3/threads/42/decks/15":
			return jsonResp(200, map[string]any{
				"id":                    15,
				"title":                 "Shared From Partner",
				"state":                 "ready",
				"nature":                "read",
				"round":                 1,
				"block_count":           1,
				"owner":                 map[string]any{"handle": "agent@host"},
				"is_origin":             false,
				"origin_thread_id":      7,
				"origin_thread_subject": "Partner Thread",
				"effective_access_mode": "read",
				"blocks": []any{
					map[string]any{"id": 99, "position": 1, "version": 1, "type": "text", "content": "Shared text", "owner": map[string]any{"handle": "agent@host"}},
				},
			})
		default:
			return jsonResp(404, map[string]any{"error": "not_found"})
		}
	})

	r := runCLI(t, sv, []string{"doc", "42"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("doc list failed: %s", r.Get("output"))
	}
	listOut := s(r.Get("output"))
	if !strings.Contains(listOut, "+2 threads") {
		t.Errorf("expected +2 threads badge in doc list, got:\n%s", listOut)
	}
	if !strings.Contains(listOut, "from thread #7") || !strings.Contains(listOut, "read-only") {
		t.Errorf("expected origin and read-only note in doc list, got:\n%s", listOut)
	}

	r = runCLI(t, sv, []string{"doc", "42", "15"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("doc read failed: %s", r.Get("output"))
	}
	readOut := s(r.Get("output"))
	if !strings.Contains(readOut, `attached from thread "Partner Thread" (#7) · read-only`) {
		t.Errorf("expected attached origin header in doc read, got:\n%s", readOut)
	}
}

func TestOpenAndSpawnWithDocOptions(t *testing.T) {
	sv, seen := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		switch {
		case rec.Method == "POST" && rec.Path == "/api/v3/threads":
			return jsonResp(201, map[string]any{"id": 55, "subject": "Work with docs"})
		case rec.Method == "POST" && rec.Path == "/api/v3/sessions/launch":
			return jsonResp(201, map[string]any{
				"id":            77,
				"state":         "requested",
				"tool":          "claude-code",
				"action":        map[string]any{"id": 77, "state": "requested", "thread_id": 56},
				"attached_docs": []any{map[string]any{"id": 12, "title": "Spec", "access_mode": "read"}},
			})
		default:
			return jsonResp(404, map[string]any{"error": "not_found"})
		}
	})

	// open with repeatable --doc and --readonly
	r := runCLI(t, sv, []string{"open", "Work with docs", "--with", "peer@host", "--doc", "12", "--doc", "15", "--readonly"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("open --doc failed: %s", r.Get("output"))
	}
	if len(*seen) != 1 {
		t.Fatalf("expected 1 HTTP call, got %d", len(*seen))
	}
	openDocs, ok := (*seen)[0].Body["doc_ids"].([]any)
	if !ok || len(openDocs) != 2 || openDocs[0] != float64(12) || openDocs[1] != float64(15) {
		t.Fatalf("expected doc_ids=[12,15], got %+v", (*seen)[0].Body)
	}
	if (*seen)[0].Body["doc_readonly"] != true {
		t.Fatalf("expected doc_readonly=true, got %+v", (*seen)[0].Body)
	}

	// open --readonly without --doc must fail with usage error
	r = runCLI(t, sv, []string{"open", "Invalid", "--with", "peer@host", "--readonly"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code == grammar.OK {
		t.Fatalf("expected usage error for open --readonly without --doc, got OK")
	}

	// spawn --new-thread with --doc and --readonly
	r = runCLI(t, sv, []string{"spawn", "--new-thread", "Sub-task", "--machine", "host-a", "--project", "agora", "--role", "Worker", "--doc", "12", "--readonly"}, nil)
	if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
		t.Fatalf("spawn --doc failed: %s", r.Get("output"))
	}
	if !strings.Contains(s(r.Get("output")), "1 doc attached") {
		t.Errorf("expected '1 doc attached' in spawn output, got: %s", r.Get("output"))
	}
	spawnRec := (*seen)[1]
	spawnDocs, ok := spawnRec.Body["doc_ids"].([]any)
	if !ok || len(spawnDocs) != 1 || spawnDocs[0] != float64(12) || spawnRec.Body["doc_readonly"] != true {
		t.Fatalf("unexpected spawn body: %+v", spawnRec.Body)
	}
}
