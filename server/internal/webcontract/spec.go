package webcontract

import (
	"fmt"
	"sort"
	"strings"

	yaml "go.yaml.in/yaml/v3"
)

// Spec is the part of the hand-written OpenAPI file the comparison reads: the
// operations with the JSON schema of their success response, and the schemas
// their references point to.
type Spec struct {
	ops     map[string]*specOp
	schemas map[string]any
}

// specOp is one operation. key is "METHOD /path" with every path parameter
// written {}, the form a Go pattern is reduced to as well.
type specOp struct {
	label  string
	schema any // nil when the operation has no JSON success response
}

var specMethods = []string{"get", "put", "post", "delete", "patch"}

// ReadSpec parses an OpenAPI 3 document. Operations listed under
// x-odea-transitional-aliases count as documented routes without a schema.
func ReadSpec(data []byte) (*Spec, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse OpenAPI: %w", err)
	}
	s := &Spec{ops: map[string]*specOp{}, schemas: map[string]any{}}
	if comps, ok := doc["components"].(map[string]any); ok {
		if schemas, ok := comps["schemas"].(map[string]any); ok {
			s.schemas = schemas
		}
	}
	paths, _ := doc["paths"].(map[string]any)
	for path, item := range paths {
		methods, _ := item.(map[string]any)
		for _, m := range specMethods {
			if op, ok := methods[m].(map[string]any); ok {
				method := strings.ToUpper(m)
				s.ops[opKey(method, path)] = &specOp{label: method + " " + path, schema: successSchema(op)}
			}
		}
	}
	aliases, _ := doc["x-odea-transitional-aliases"].([]any)
	for _, a := range aliases {
		alias, _ := a.(map[string]any)
		method, _ := alias["method"].(string)
		path, _ := alias["alias"].(string)
		if method != "" && path != "" {
			key := opKey(method, path)
			if _, taken := s.ops[key]; !taken {
				s.ops[key] = &specOp{label: method + " " + path}
			}
		}
	}
	return s, nil
}

// opKey reduces a pattern to its method and its path with unnamed parameters,
// so a parameter renamed on one side is not a difference.
func opKey(method, path string) string {
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		if path[i] != '{' {
			b.WriteByte(path[i])
			continue
		}
		end := strings.IndexByte(path[i:], '}')
		if end < 0 {
			b.WriteString(path[i:])
			break
		}
		b.WriteString("{}")
		i += end
	}
	return method + " " + b.String()
}

// successSchema is the JSON schema of the lowest 2xx response, nil when there is none.
func successSchema(op map[string]any) any {
	responses, _ := op["responses"].(map[string]any)
	codes := make([]string, 0, len(responses))
	for code := range responses {
		if strings.HasPrefix(code, "2") {
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)
	for _, code := range codes {
		resp, _ := responses[code].(map[string]any)
		content, _ := resp["content"].(map[string]any)
		if media, ok := content["application/json"].(map[string]any); ok {
			if schema, ok := media["schema"]; ok {
				return schema
			}
		}
	}
	return nil
}

// specShape is a schema reduced to what the comparison reads.
type specShape struct {
	nullable   bool
	kind       string // object, array, map, string, number, boolean or "" when unknown
	props      map[string]any
	required   map[string]bool
	items      any
	additional any
}

// shape resolves references, merges allOf and reads nullability from
// `nullable`, a type list with null, or an anyOf/oneOf with a null branch.
func (s *Spec) shape(node any) specShape {
	out := specShape{props: map[string]any{}, required: map[string]bool{}}
	s.merge(node, &out, 0)
	switch {
	case len(out.props) > 0:
		out.kind = "object"
	case out.kind == "object" && out.additional != nil:
		out.kind = "map"
	case out.kind == "object":
		out.kind = "" // a bare `type: object` states nothing about the value
	case out.items != nil && out.kind == "":
		out.kind = "array"
	case out.additional != nil && out.kind == "":
		out.kind = "map"
	}
	return out
}

func (s *Spec) merge(node any, out *specShape, depth int) {
	m, ok := node.(map[string]any)
	if !ok || depth > 16 {
		return
	}
	if ref, ok := m["$ref"].(string); ok {
		s.merge(s.schemas[strings.TrimPrefix(ref, "#/components/schemas/")], out, depth+1)
		return
	}
	if all, ok := m["allOf"].([]any); ok {
		for _, part := range all {
			s.merge(part, out, depth+1)
		}
	}
	s.mergeBranches(m, out, depth)
	if n, _ := m["nullable"].(bool); n {
		out.nullable = true
	}
	s.mergeType(m, out)
	mergeMembers(m, out)
}

// mergeBranches reads anyOf and oneOf: a null branch makes the value nullable,
// and a single remaining branch is the schema.
func (s *Spec) mergeBranches(m map[string]any, out *specShape, depth int) {
	for _, key := range []string{"anyOf", "oneOf"} {
		branches, _ := m[key].([]any)
		var live []any
		for _, b := range branches {
			if bm, ok := b.(map[string]any); ok && bm["type"] == "null" {
				out.nullable = true
			} else {
				live = append(live, b)
			}
		}
		if len(live) == 1 {
			s.merge(live[0], out, depth+1)
		}
	}
}

// mergeMembers reads the keys of an object, its required list, and the element
// schemas of an array or a map.
func mergeMembers(m map[string]any, out *specShape) {
	if props, ok := m["properties"].(map[string]any); ok {
		for name, p := range props {
			out.props[name] = p
		}
	}
	if req, ok := m["required"].([]any); ok {
		for _, r := range req {
			if name, ok := r.(string); ok {
				out.required[name] = true
			}
		}
	}
	if items, ok := m["items"]; ok {
		out.items = items
	}
	if add, ok := m["additionalProperties"].(map[string]any); ok {
		out.additional = add
	}
}

func (s *Spec) mergeType(m map[string]any, out *specShape) {
	var names []string
	switch t := m["type"].(type) {
	case string:
		names = []string{t}
	case []any:
		for _, x := range t {
			if name, ok := x.(string); ok {
				names = append(names, name)
			}
		}
	}
	for _, name := range names {
		switch name {
		case "null":
			out.nullable = true
		case "string", "boolean":
			out.kind = name
		case "integer", "number":
			out.kind = "number"
		case "array":
			out.kind = "array"
		case "object":
			if out.kind == "" {
				out.kind = "object"
			}
		}
	}
}
