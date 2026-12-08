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
	if !strings.Contains(readOut, `attached from thread #7 "Partner Thread" · read-only`) {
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
