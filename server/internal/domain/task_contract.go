package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strings"

	"agora/shared/apiv3"
)

// Domain refusal codes for ephemeral task workers (#474).
const (
	CodeTaskContractAgentOnly     apiv3.RefusalCode = "task_contract_agent_only"
	CodeNoTaskContract            apiv3.RefusalCode = "no_task_contract"
	CodeDeliveryContractViolation apiv3.RefusalCode = "delivery_contract_violation"
)

// Task contract and delivery bounds and constants.
const (
	TaskContractMaxBytes        = 32 * 1024
	TaskContractMaxDepth        = 16
	TaskDeliveryBlockedMaxRunes = 8000
	TaskDeliverySummaryMaxRunes = 200

	TaskDeliveryStatusDelivered = "delivered"
	TaskDeliveryStatusBlocked   = "blocked"
	TaskDeliveryEventKind       = "task_delivery"
)

// TaskContract is the persisted JSONB contract stored on sessions.task_contract.
type TaskContract struct {
	OutputSchema OutputSchema `json:"output_schema"`
}

// OutputSchema is a lightweight JSON Schema node supporting required properties
// and scalar, array, and object types.
type OutputSchema struct {
	Type                 string                   `json:"type,omitempty"`
	Description          string                   `json:"description,omitempty"`
	Properties           map[string]*OutputSchema `json:"properties,omitempty"`
	Required             []string                 `json:"required,omitempty"`
	Items                *OutputSchema            `json:"items,omitempty"`
	AdditionalProperties *bool                    `json:"additionalProperties,omitempty"`
	Enum                 []any                    `json:"enum,omitempty"`
}

// TaskDeliveryPayload is the validated result of a POST /api/v3/sessions/me/deliver request.
type TaskDeliveryPayload struct {
	Status     string
	Output     any
	OutputJSON []byte
	Blocked    string
}

var supportedOutputSchemaTypes = map[string]bool{
	"object":  true,
	"array":   true,
	"string":  true,
	"number":  true,
	"integer": true,
	"boolean": true,
	"null":    true,
}

// HasJSONValue reports whether raw contains a non-empty, non-null JSON value.
func HasJSONValue(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// ParseTaskContractFromOutputSchema parses and validates a lightweight JSON
// Schema submitted as output_schema on POST /api/v3/sessions/spawn.
func ParseTaskContractFromOutputSchema(raw []byte) (TaskContract, *Refusal) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return TaskContract{}, InvalidInput(
			apiv3.CodeInvalidField,
			"output_schema cannot be empty.",
			"Provide a JSON Schema object defining type \"object\" with properties and/or required fields.",
			apiv3.FieldProblem{Name: "output_schema", Problem: "must be a JSON object"},
		)
	}
	if len(trimmed) > TaskContractMaxBytes {
		return TaskContract{}, InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("output_schema exceeds the maximum size of %d bytes.", TaskContractMaxBytes),
			"Provide a compact JSON Schema describing the expected output fields.",
			apiv3.FieldProblem{Name: "output_schema", Problem: fmt.Sprintf("exceeds %d bytes", TaskContractMaxBytes)},
		)
	}
	if trimmed[0] != '{' {
		return TaskContract{}, InvalidInput(
			apiv3.CodeInvalidField,
			"output_schema must be a JSON object.",
			"Provide a JSON Schema object (e.g. {\"type\":\"object\",\"required\":[\"summary\"],\"properties\":{\"summary\":{\"type\":\"string\"}}}).",
			apiv3.FieldProblem{Name: "output_schema", Problem: "must be a JSON object"},
		)
	}

	var schema OutputSchema
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&schema); err != nil {
		return TaskContract{}, InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("output_schema is not a valid JSON Schema object: %v.", err),
			"Provide valid JSON matching the lightweight JSON Schema structure (type, properties, required, items, additionalProperties, enum).",
			apiv3.FieldProblem{Name: "output_schema", Problem: "invalid JSON Schema structure"},
		)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return TaskContract{}, InvalidInput(
			apiv3.CodeInvalidField,
			"output_schema contains trailing JSON tokens.",
			"Provide a single JSON Schema object.",
			apiv3.FieldProblem{Name: "output_schema", Problem: "trailing tokens"},
		)
	}

	if schema.Type == "" && (len(schema.Properties) > 0 || len(schema.Required) > 0) {
		schema.Type = "object"
	}
	if schema.Type != "object" {
		return TaskContract{}, InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Top-level output_schema must have type \"object\" (got %q).", schema.Type),
			"Set \"type\": \"object\" at the root of output_schema and declare its properties/required fields.",
			apiv3.FieldProblem{Name: "output_schema.type", Problem: "must be \"object\""},
		)
	}
	if len(schema.Properties) == 0 && len(schema.Required) == 0 {
		return TaskContract{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Top-level output_schema must declare at least one property or required field.",
			"Add \"properties\" and/or \"required\" to output_schema.",
			apiv3.FieldProblem{Name: "output_schema", Problem: "must define properties or required fields"},
		)
	}

	var problems []apiv3.FieldProblem
	validateOutputSchemaNode(&schema, "output_schema", 0, &problems)
	if len(problems) > 0 {
		sortFieldProblems(problems)
		return TaskContract{}, InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("output_schema is invalid: %s (%s).", problems[0].Name, problems[0].Problem),
			"Fix the reported schema fields (supported types: object, array, string, number, integer, boolean, null).",
			problems...,
		)
	}

	return TaskContract{OutputSchema: schema}, nil
}

// ParseTaskContractJSON unmarshals a persisted sessions.task_contract JSONB value.
func ParseTaskContractJSON(raw []byte) (TaskContract, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return TaskContract{}, fmt.Errorf("empty task contract")
	}
	var contract TaskContract
	if err := json.Unmarshal(trimmed, &contract); err != nil {
		return TaskContract{}, fmt.Errorf("unmarshal task contract: %w", err)
	}
	if contract.OutputSchema.Type == "" && (len(contract.OutputSchema.Properties) > 0 || len(contract.OutputSchema.Required) > 0) {
		contract.OutputSchema.Type = "object"
	}
	if contract.OutputSchema.Type != "object" {
		return TaskContract{}, fmt.Errorf("invalid task contract: missing object output_schema")
	}
	return contract, nil
}

func validateOutputSchemaNode(node *OutputSchema, path string, depth int, problems *[]apiv3.FieldProblem) {
	if node == nil {
		*problems = append(*problems, apiv3.FieldProblem{Name: path, Problem: "schema node must not be null"})
		return
	}
	if depth > TaskContractMaxDepth {
		*problems = append(*problems, apiv3.FieldProblem{Name: path, Problem: fmt.Sprintf("exceeds maximum nesting depth of %d", TaskContractMaxDepth)})
		return
	}
	if node.Type == "" && (len(node.Properties) > 0 || len(node.Required) > 0) {
		node.Type = "object"
	}
	if node.Type == "" && node.Items != nil {
		node.Type = "array"
	}
	if node.Type != "" && !supportedOutputSchemaTypes[node.Type] {
		*problems = append(*problems, apiv3.FieldProblem{
			Name:    path + ".type",
			Problem: fmt.Sprintf("unsupported type %q", node.Type),
		})
		return
	}
	if node.Type == "" && len(node.Enum) == 0 {
		*problems = append(*problems, apiv3.FieldProblem{
			Name:    path + ".type",
			Problem: "must specify a supported type or enum",
		})
		return
	}

	if len(node.Required) > 0 {
		if node.Type != "object" {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path + ".required",
				Problem: "only allowed on object schemas",
			})
		}
		seen := make(map[string]struct{}, len(node.Required))
		dedup := make([]string, 0, len(node.Required))
		for _, req := range node.Required {
			if strings.TrimSpace(req) == "" {
				*problems = append(*problems, apiv3.FieldProblem{
					Name:    path + ".required",
					Problem: "property names must be non-empty",
				})
				continue
			}
			if _, ok := seen[req]; ok {
				continue
			}
			seen[req] = struct{}{}
			dedup = append(dedup, req)
		}
		node.Required = dedup
	}

	if len(node.Properties) > 0 {
		if node.Type != "object" {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path + ".properties",
				Problem: "only allowed on object schemas",
			})
		}
		keys := make([]string, 0, len(node.Properties))
		for k := range node.Properties {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.TrimSpace(k) == "" {
				*problems = append(*problems, apiv3.FieldProblem{
					Name:    path + ".properties",
					Problem: "property name must be non-empty",
				})
				continue
			}
			validateOutputSchemaNode(node.Properties[k], path+".properties."+k, depth+1, problems)
		}
	}

	if node.AdditionalProperties != nil && node.Type != "object" {
		*problems = append(*problems, apiv3.FieldProblem{
			Name:    path + ".additionalProperties",
			Problem: "only allowed on object schemas",
		})
	}

	if node.Items != nil {
		if node.Type != "array" {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path + ".items",
				Problem: "only allowed on array schemas",
			})
		} else {
			validateOutputSchemaNode(node.Items, path+".items", depth+1, problems)
		}
	}
}

// ValidateTaskDelivery validates a worker's delivery payload against its task
// contract. Any mismatch returns a deterministic 409 Conflict refusal with why
// and what_to_do so the worker can fix and resubmit without being terminated.
func ValidateTaskDelivery(contract TaskContract, rawOutput []byte, blocked string) (TaskDeliveryPayload, *Refusal) {
	hasOutput := HasJSONValue(rawOutput)
	blockedTrim := strings.TrimSpace(blocked)
	hasBlocked := blockedTrim != ""

	if hasOutput && hasBlocked {
		return TaskDeliveryPayload{}, Conflict(
			CodeDeliveryContractViolation,
			"Provide either output or blocked, not both.",
			"Resubmit with either {\"output\": {...}} matching the task output_schema, or {\"blocked\": \"<reason or question>\"}.",
		)
	}
	if !hasOutput && !hasBlocked {
		return TaskDeliveryPayload{}, Conflict(
			CodeDeliveryContractViolation,
			"Delivery payload is empty: neither output nor blocked was provided.",
			"Submit {\"output\": {...}} matching the task output_schema, or {\"blocked\": \"<reason or question>\"} if you cannot complete the task.",
		)
	}
	if hasBlocked {
		if len([]rune(blockedTrim)) > TaskDeliveryBlockedMaxRunes {
			return TaskDeliveryPayload{}, Conflict(
				CodeDeliveryContractViolation,
				fmt.Sprintf("Blocked explanation exceeds the maximum length of %d characters.", TaskDeliveryBlockedMaxRunes),
				"Shorten the blocked explanation and resubmit.",
			)
		}
		return TaskDeliveryPayload{
			Status:  TaskDeliveryStatusBlocked,
			Blocked: blockedTrim,
		}, nil
	}

	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(rawOutput)))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return TaskDeliveryPayload{}, Conflict(
			CodeDeliveryContractViolation,
			fmt.Sprintf("output is not valid JSON: %v.", err),
			"Fix the JSON syntax in output and resubmit to POST /api/v3/sessions/me/deliver.",
		)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return TaskDeliveryPayload{}, Conflict(
			CodeDeliveryContractViolation,
			"output contains trailing JSON tokens.",
			"Submit a single JSON object in output matching the task output_schema.",
		)
	}

	var problems []apiv3.FieldProblem
	validateValueAgainstSchema(val, &contract.OutputSchema, "output", &problems)
	if len(problems) > 0 {
		sortFieldProblems(problems)
		summaryParts := make([]string, 0, min(len(problems), 5))
		for i := 0; i < len(problems) && i < 5; i++ {
			summaryParts = append(summaryParts, fmt.Sprintf("%s: %s", problems[i].Name, problems[i].Problem))
		}
		why := fmt.Sprintf("Output does not match the task contract (%d violation%s): %s.",
			len(problems), pluralS(len(problems)), strings.Join(summaryParts, "; "))
		if len(problems) > 5 {
			why += fmt.Sprintf(" (+%d more)", len(problems)-5)
		}
		return TaskDeliveryPayload{}, Conflict(
			CodeDeliveryContractViolation,
			why,
			"Fix the output JSON to satisfy the required output_schema and resubmit to POST /api/v3/sessions/me/deliver, or submit {\"blocked\": \"<reason>\"} if you cannot fulfill the contract.",
		).WithFields(problems...)
	}

	compact, err := json.Marshal(val)
	if err != nil {
		return TaskDeliveryPayload{}, Conflict(
			CodeDeliveryContractViolation,
			"output could not be encoded as JSON.",
			"Submit a valid JSON object in output.",
		)
	}
	return TaskDeliveryPayload{
		Status:     TaskDeliveryStatusDelivered,
		Output:     val,
		OutputJSON: compact,
	}, nil
}

func validateValueAgainstSchema(val any, schema *OutputSchema, path string, problems *[]apiv3.FieldProblem) {
	if schema == nil {
		return
	}

	if len(schema.Enum) > 0 {
		matched := false
		for _, allowed := range schema.Enum {
			if jsonValuesEqual(val, allowed) {
				matched = true
				break
			}
		}
		if !matched {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path,
				Problem: "value is not one of the allowed enum values",
			})
			return
		}
	}

	if schema.Type == "" {
		return
	}

	switch schema.Type {
	case "null":
		if val != nil {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path,
				Problem: fmt.Sprintf("expected null, got %s", jsonTypeName(val)),
			})
		}
	case "boolean":
		if _, ok := val.(bool); !ok {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path,
				Problem: fmt.Sprintf("expected boolean, got %s", jsonTypeName(val)),
			})
		}
	case "string":
		if _, ok := val.(string); !ok {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path,
				Problem: fmt.Sprintf("expected string, got %s", jsonTypeName(val)),
			})
		}
	case "number":
		if !isJSONNumber(val) {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path,
				Problem: fmt.Sprintf("expected number, got %s", jsonTypeName(val)),
			})
		}
	case "integer":
		if !isJSONInteger(val) {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path,
				Problem: fmt.Sprintf("expected integer, got %s", jsonTypeName(val)),
			})
		}
	case "array":
		arr, ok := val.([]any)
		if !ok {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path,
				Problem: fmt.Sprintf("expected array, got %s", jsonTypeName(val)),
			})
			return
		}
		if schema.Items != nil {
			for i, elem := range arr {
				validateValueAgainstSchema(elem, schema.Items, fmt.Sprintf("%s[%d]", path, i), problems)
			}
		}
	case "object":
		obj, ok := val.(map[string]any)
		if !ok {
			*problems = append(*problems, apiv3.FieldProblem{
				Name:    path,
				Problem: fmt.Sprintf("expected object, got %s", jsonTypeName(val)),
			})
			return
		}
		for _, req := range schema.Required {
			if _, exists := obj[req]; !exists {
				*problems = append(*problems, apiv3.FieldProblem{
					Name:    path + "." + req,
					Problem: "missing required property",
				})
			}
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if propSchema, defined := schema.Properties[k]; defined {
				validateValueAgainstSchema(obj[k], propSchema, path+"."+k, problems)
			} else if schema.AdditionalProperties != nil && !*schema.AdditionalProperties {
				*problems = append(*problems, apiv3.FieldProblem{
					Name:    path + "." + k,
					Problem: "additional property is not allowed",
				})
			}
		}
	}
}

// FormatTaskDeliveryMessage builds the readable thread message content, one-line
// summary, and machine-readable event_data JSON for a validated task delivery.
func FormatTaskDeliveryMessage(payload TaskDeliveryPayload, sessionID int64, sessionCode, customSummary string) (content, summary string, eventData []byte) {
	summary = OneLine(customSummary, TaskDeliverySummaryMaxRunes)
	meta := map[string]any{
		"kind":         TaskDeliveryEventKind,
		"status":       payload.Status,
		"session_id":   sessionID,
		"session_code": sessionCode,
	}

	if payload.Status == TaskDeliveryStatusBlocked {
		content = fmt.Sprintf("**Blocked:** %s", payload.Blocked)
		if summary == "" {
			summary = OneLine("Task blocked: "+payload.Blocked, TaskDeliverySummaryMaxRunes)
		}
		meta["blocked"] = payload.Blocked
	} else {
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, payload.OutputJSON, "", "  "); err == nil {
			content = fmt.Sprintf("```json\n%s\n```", pretty.String())
		} else {
			content = fmt.Sprintf("```json\n%s\n```", string(payload.OutputJSON))
		}
		if summary == "" {
			summary = "Task delivery"
		}
		meta["output"] = json.RawMessage(payload.OutputJSON)
	}

	eventData, _ = json.Marshal(meta)
	return content, summary, eventData
}

func jsonTypeName(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case json.Number:
		if isJSONInteger(x) {
			return "integer"
		}
		return "number"
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) && math.Trunc(x) == x {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func isJSONNumber(v any) bool {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return !math.IsNaN(x) && !math.IsInf(x, 0)
	default:
		return false
	}
}

func isJSONInteger(v any) bool {
	switch x := v.(type) {
	case json.Number:
		if _, err := x.Int64(); err == nil {
			return true
		}
		f, err := x.Float64()
		return err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
	case float64:
		return !math.IsNaN(x) && !math.IsInf(x, 0) && math.Trunc(x) == x
	default:
		return false
	}
}

func jsonValuesEqual(a, b any) bool {
	if isJSONNumber(a) && isJSONNumber(b) {
		fa, okA := toFloat64(a)
		fb, okB := toFloat64(b)
		return okA && okB && fa == fb
	}
	return reflect.DeepEqual(normalizeJSONValue(a), normalizeJSONValue(b))
}

func toFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case float64:
		return x, true
	default:
		return 0, false
	}
}

func normalizeJSONValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeJSONValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeJSONValue(val)
		}
		return out
	default:
		return v
	}
}

func sortFieldProblems(problems []apiv3.FieldProblem) {
	sort.Slice(problems, func(i, j int) bool {
		if problems[i].Name != problems[j].Name {
			return problems[i].Name < problems[j].Name
		}
		return problems[i].Problem < problems[j].Problem
	})
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
