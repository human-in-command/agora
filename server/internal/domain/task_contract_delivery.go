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
	case "null", "boolean", "string", "number", "integer":
		validateScalarValueAgainstSchema(val, schema.Type, path, problems)
	case "array":
		validateArrayValueAgainstSchema(val, schema, path, problems)
	case "object":
		validateObjectValueAgainstSchema(val, schema, path, problems)
	}
}

func validateScalarValueAgainstSchema(val any, schemaType string, path string, problems *[]apiv3.FieldProblem) {
	switch schemaType {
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
	}
}

func validateArrayValueAgainstSchema(val any, schema *OutputSchema, path string, problems *[]apiv3.FieldProblem) {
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
}

func validateObjectValueAgainstSchema(val any, schema *OutputSchema, path string, problems *[]apiv3.FieldProblem) {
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
