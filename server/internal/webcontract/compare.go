package webcontract

import (
	"go/types"
	"sort"
	"strings"
)

// Report is what the hand-written OpenAPI file and the Go server disagree on.
type Report struct {
	// Differences are the routes and fields one side has and the other lacks,
	// and the keys whose requiredness or nullability differ, one sorted line each.
	Differences []string
	// Untypable are the routes of the code that answer something other than
	// JSON (a file, a stream, a redirect): the program has no type for them.
	Untypable []string
}

// Compare checks the routes of pkg under prefix against spec in both
// directions, then the fields of each route whose handler writes one type.
func Compare(pkg *Package, prefix string, spec *Spec) (*Report, error) {
	routes, err := Routes(pkg, prefix)
	if err != nil {
		return nil, err
	}
	found := map[string]bool{}
	untypable := []string{}
	inCode := map[string]bool{}
	for _, route := range routes {
		method, path, hasMethod := strings.Cut(route.Pattern, " ")
		if !hasMethod {
			method, path = "", route.Pattern
		}
		key := opKey(method, path)
		inCode[key] = true
		if len(route.Types) == 0 {
			untypable = append(untypable, route.Pattern)
		}
		op, ok := spec.ops[key]
		if !ok {
			found["route missing from spec: "+route.Pattern] = true
			continue
		}
		compareRoute(spec, route, op, found)
	}
	for key, op := range spec.ops {
		if !inCode[key] {
			found["route missing from code: "+op.label] = true
		}
	}
	sort.Strings(untypable)
	return &Report{Differences: sortedSet(found), Untypable: untypable}, nil
}

func sortedSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for line := range set {
		out = append(out, line)
	}
	sort.Strings(out)
	return out
}

func compareRoute(spec *Spec, route Route, op *specOp, found map[string]bool) {
	switch {
	case len(route.Types) == 0 && op.schema != nil:
		found["response in spec, none in code: "+route.Pattern] = true
	case len(route.Types) > 0 && op.schema == nil:
		found["response missing from spec: "+route.Pattern] = true
	case len(route.Types) == 1:
		// A route writing several types has no single schema to compare field by
		// field: only its route and its response presence are checked.
		c := &comparison{spec: spec, route: route.Pattern, found: found, seen: map[string]bool{}}
		c.value(route.Types[0], op.schema, "$", false)
	}
}

type comparison struct {
	spec  *Spec
	route string
	found map[string]bool
	seen  map[string]bool
}

func (c *comparison) report(at, what string) {
	c.found[c.route+" "+at+": "+what] = true
}

// goShape is a Go type reduced to what the JSON encoding of it shows.
type goShape struct {
	kind     string // object, array, map, string, number, boolean or "" when opaque
	nullable bool
	st       *types.Struct
	elem     types.Type
	key      string // identity of a named struct, to stop recursion
}

func shapeOf(t types.Type) goShape {
	out := goShape{}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		out.nullable = true
		t = types.Unalias(p.Elem())
	}
	if n, ok := t.(*types.Named); ok {
		if implements(n, "MarshalJSON") || implements(n, "MarshalText") || implements(n, declareMethod) {
			return out
		}
		out.key = types.TypeString(n, nil)
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch {
		case u.Info()&types.IsBoolean != 0:
			out.kind = "boolean"
		case u.Info()&types.IsString != 0:
			out.kind = "string"
		case u.Info()&types.IsNumeric != 0:
			out.kind = "number"
		}
	case *types.Struct:
		out.kind, out.st = "object", u
	case *types.Slice:
		if b, ok := types.Unalias(u.Elem()).(*types.Basic); ok && b.Kind() == types.Byte {
			out.kind = "string"
		} else {
			out.kind, out.elem = "array", u.Elem()
		}
		out.nullable = true
	case *types.Array:
		out.kind, out.elem = "array", u.Elem()
	case *types.Map:
		out.kind, out.elem = "map", u.Elem()
		out.nullable = true
	}
	return out
}

// value compares a Go type with a schema at one place of the response.
// nullableChecked is true when the caller already compared nullability.
func (c *comparison) value(t types.Type, schema any, at string, nullableChecked bool) {
	code := shapeOf(t)
	doc := c.spec.shape(schema)
	if code.kind == "" || doc.kind == "" {
		return
	}
	if code.kind == "map" && doc.kind == "object" {
		return // the keys of a Go map are data, the spec may list the ones it knows
	}
	if code.kind != doc.kind {
		c.report(at, "type differs (code "+code.kind+", spec "+doc.kind+")")
		return
	}
	switch code.kind {
	case "array":
		c.value(code.elem, doc.items, at+"[]", true)
	case "map":
		c.value(code.elem, doc.additional, at+"{}", true)
	case "object":
		if code.key != "" {
			if c.seen[code.key] {
				return
			}
			c.seen[code.key] = true
			defer delete(c.seen, code.key)
		}
		c.object(code.st, doc, at)
	}
}

func (c *comparison) object(st *types.Struct, doc specShape, at string) {
	fields := visibleFields(st)
	inCode := map[string]bool{}
	unlisted := false
	for _, f := range fields {
		inCode[f.name] = true
		path := at + "." + f.name
		prop, ok := doc.props[f.name]
		if !ok {
			c.report(path, "field missing from spec")
			continue
		}
		optional, nullable := keyPresence(f)
		switch {
		case optional && doc.required[f.name]:
			c.report(path, "optional in code, required in spec")
		case !optional && !doc.required[f.name] && len(doc.required) > 0:
			c.report(path, "required in code, optional in spec")
		case !optional && len(doc.required) == 0:
			unlisted = true
		}
		fieldDoc := c.spec.shape(prop)
		if nullable && !fieldDoc.nullable && fieldDoc.kind != "" {
			c.report(path, "nullable in code, not in spec")
		}
		if !nullable && fieldDoc.nullable {
			c.report(path, "nullable in spec, not in code")
		}
		c.value(f.typ, prop, path, true)
	}
	if unlisted {
		c.report(at, "spec lists no required keys, the code requires some")
	}
	names := make([]string, 0, len(doc.props))
	for name := range doc.props {
		if !inCode[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		c.report(at+"."+name, "field missing from code")
	}
}

// keyPresence says whether a key may be absent and whether its value may be
// null when present, by the same rules as the generated TypeScript.
func keyPresence(f jsonField) (optional, nullable bool) {
	nullable = shapeOf(f.typ).nullable
	optional = f.viaPointer
	switch {
	case f.omitZero:
		optional = true
		if isNilable(f.typ) {
			nullable = false
		}
	case f.omitEmpty && omitsWhenEmpty(f.typ):
		optional, nullable = true, false
	}
	return optional, nullable
}
