package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseTaskContractFromOutputSchema(t *testing.T) {
	t.Run("valid schema with scalars array and nested object", func(t *testing.T) {
		raw := []byte(`{
			"type": "object",
			"required": ["status", "count", "tags", "meta"],
			"additionalProperties": false,
			"properties": {
				"status": {"type": "string", "enum": ["ok", "error"]},
				"count": {"type": "integer"},
				"score": {"type": "number"},
				"done": {"type": "boolean"},
				"note": {"type": "null"},
				"tags": {"type": "array", "items": {"type": "string"}},
				"meta": {
					"type": "object",
					"required": ["file"],
					"properties": {
						"file": {"type": "string"}
					}
				}
			}
		}`)
		contract, ref := ParseTaskContractFromOutputSchema(raw)
		if ref != nil {
			t.Fatalf("unexpected refusal: %v", ref)
		}
		if contract.OutputSchema.Type != "object" {
			t.Fatalf("type = %q, want object", contract.OutputSchema.Type)
		}
		if len(contract.OutputSchema.Required) != 4 {
			t.Fatalf("required len = %d, want 4", len(contract.OutputSchema.Required))
		}
	})

	t.Run("rejects non-object root and empty object", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			raw  string
		}{
			{"empty", ""},
			{"null", "null"},
			{"array", `[]`},
			{"string root type", `{"type":"string"}`},
			{"empty object", `{}`},
			{"object without properties or required", `{"type":"object"}`},
			{"unsupported type", `{"type":"object","properties":{"x":{"type":"date"}}}`},
			{"items on non-array", `{"type":"object","properties":{"x":{"type":"string","items":{"type":"string"}}}}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if _, ref := ParseTaskContractFromOutputSchema([]byte(tc.raw)); ref == nil {
					t.Fatalf("expected refusal for %s", tc.name)
				} else if ref.HTTPStatus() != 422 {
					t.Fatalf("status = %d, want 422", ref.HTTPStatus())
				}
			})
		}
	})
}

func TestValidateTaskDelivery(t *testing.T) {
	contract, ref := ParseTaskContractFromOutputSchema([]byte(`{
		"type": "object",
		"required": ["status", "files", "count", "meta"],
		"additionalProperties": false,
		"properties": {
			"status": {"type": "string", "enum": ["ok", "partial"]},
			"files": {"type": "array", "items": {"type": "string"}},
			"count": {"type": "integer"},
			"score": {"type": "number"},
			"dry_run": {"type": "boolean"},
			"meta": {
				"type": "object",
				"required": ["sha"],
				"properties": {
					"sha": {"type": "string"}
				}
			}
		}
	}`))
	if ref != nil {
		t.Fatalf("parse contract: %v", ref)
	}

	t.Run("accepts valid structured output", func(t *testing.T) {
		payload, ref := ValidateTaskDelivery(contract, []byte(`{
			"status": "ok",
			"files": ["a.go", "b.go"],
			"count": 2,
			"score": 0.95,
			"dry_run": false,
			"meta": {"sha": "abc123"}
		}`), "")
		if ref != nil {
			t.Fatalf("unexpected refusal: %v", ref)
		}
		if payload.Status != TaskDeliveryStatusDelivered {
			t.Fatalf("status = %q, want %q", payload.Status, TaskDeliveryStatusDelivered)
		}
		if len(payload.OutputJSON) == 0 {
			t.Fatal("expected non-empty OutputJSON")
		}
	})

	t.Run("accepts explicit blocked payload without schema validation", func(t *testing.T) {
		payload, ref := ValidateTaskDelivery(contract, nil, "Missing database credentials to verify migration.")
		if ref != nil {
			t.Fatalf("unexpected refusal: %v", ref)
		}
		if payload.Status != TaskDeliveryStatusBlocked {
			t.Fatalf("status = %q, want %q", payload.Status, TaskDeliveryStatusBlocked)
		}
		if payload.Blocked != "Missing database credentials to verify migration." {
			t.Fatalf("blocked = %q", payload.Blocked)
		}
	})

	t.Run("rejects empty or mutually exclusive payloads with 409", func(t *testing.T) {
		if _, ref := ValidateTaskDelivery(contract, nil, ""); ref == nil || ref.HTTPStatus() != 409 {
			t.Fatalf("empty payload: got %v, want 409", ref)
		}
		if _, ref := ValidateTaskDelivery(contract, []byte(`{"status":"ok"}`), "stuck"); ref == nil || ref.HTTPStatus() != 409 {
			t.Fatalf("both output and blocked: got %v, want 409", ref)
		}
	})

	t.Run("returns deterministic 409 with why and what_to_do on schema violations", func(t *testing.T) {
		_, ref := ValidateTaskDelivery(contract, []byte(`{
			"status": "bad",
			"files": ["ok.go", 42],
			"count": 1.5,
			"extra": true,
			"meta": {}
		}`), "")
		if ref == nil {
			t.Fatal("expected 409 refusal")
		}
		if ref.HTTPStatus() != 409 {
			t.Fatalf("status = %d, want 409", ref.HTTPStatus())
		}
		if ref.Code != CodeDeliveryContractViolation {
			t.Fatalf("code = %q, want %q", ref.Code, CodeDeliveryContractViolation)
		}
		if ref.Why == "" || ref.WhatToDo == "" {
			t.Fatalf("expected non-empty why and what_to_do, got why=%q what_to_do=%q", ref.Why, ref.WhatToDo)
		}
		joined := ref.Why
		for _, want := range []string{"output.count", "output.extra", "output.files[1]", "output.meta.sha", "output.status"} {
			if !strings.Contains(joined, want) {
				t.Errorf("expected violation %q in why=%q", want, joined)
			}
		}
	})
}

func TestFormatTaskDeliveryMessage(t *testing.T) {
	content, summary, raw := FormatTaskDeliveryMessage(TaskDeliveryPayload{
		Status:     TaskDeliveryStatusDelivered,
		OutputJSON: []byte(`{"ok":true}`),
	}, 42, "abcde", "")
	if !strings.Contains(content, `"ok": true`) {
		t.Fatalf("unexpected content: %q", content)
	}
	if summary != "Task delivery" {
		t.Fatalf("summary = %q", summary)
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("unmarshal event_data: %v", err)
	}
	if meta["kind"] != TaskDeliveryEventKind || meta["status"] != TaskDeliveryStatusDelivered {
		t.Fatalf("unexpected meta: %v", meta)
	}
	if outObj, ok := meta["output"].(map[string]any); !ok || outObj["ok"] != true {
		t.Fatalf("unexpected meta.output: %#v", meta["output"])
	}

	bContent, bSummary, bRaw := FormatTaskDeliveryMessage(TaskDeliveryPayload{
		Status:  TaskDeliveryStatusBlocked,
		Blocked: "Cannot access upstream API",
	}, 42, "abcde", "")
	if !strings.Contains(bContent, "Cannot access upstream API") {
		t.Fatalf("unexpected blocked content: %q", bContent)
	}
	if !strings.HasPrefix(bSummary, "Task blocked:") {
		t.Fatalf("unexpected blocked summary: %q", bSummary)
	}
	var bMeta map[string]any
	if err := json.Unmarshal(bRaw, &bMeta); err != nil {
		t.Fatalf("unmarshal blocked event_data: %v", err)
	}
	if bMeta["status"] != TaskDeliveryStatusBlocked || bMeta["blocked"] != "Cannot access upstream API" {
		t.Fatalf("unexpected blocked meta: %v", bMeta)
	}
}
