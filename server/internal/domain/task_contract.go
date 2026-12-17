package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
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
	validateOutputSchemaRequired(node, path, problems)
	validateOutputSchemaProperties(node, path, depth, problems)
	validateOutputSchemaTail(node, path, depth, problems)
}

func validateOutputSchemaRequired(node *OutputSchema, path string, problems *[]apiv3.FieldProblem) {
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
}

func validateOutputSchemaProperties(node *OutputSchema, path string, depth int, problems *[]apiv3.FieldProblem) {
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
}

func validateOutputSchemaTail(node *OutputSchema, path string, depth int, problems *[]apiv3.FieldProblem) {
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
