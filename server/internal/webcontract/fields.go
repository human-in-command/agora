package webcontract

import (
	"go/types"
	"reflect"
	"strings"
)

// jsonField is one key of a struct's JSON object, as encoding/json computes it.
type jsonField struct {
	name       string
	typ        types.Type
	depth      int
	tagged     bool
	viaPointer bool
	omitEmpty  bool
	omitZero   bool
	quoted     bool
}

// object renders a struct as a TypeScript object type: one key per line for a
// declared interface, on one line for an anonymous struct.
func (r *Renderer) object(st *types.Struct, multiline bool) string {
	fields := visibleFields(st)
	if len(fields) == 0 {
		return "{}"
	}
	open, sep, end := "{ ", "; ", " }"
	if multiline {
		open, sep, end = "{\n  ", ";\n  ", ";\n}"
	}
	keys := make([]string, 0, len(fields))
	for _, f := range fields {
		value, optional := r.field(f)
		key := quoteKey(f.name)
		if optional {
			key += "?"
		}
		keys = append(keys, key+": "+value)
	}
	return open + strings.Join(keys, sep) + end
}

// field renders one key: its type and whether the key may be absent. An omitted
// empty value is never null when present, so omission drops the null.
func (r *Renderer) field(f jsonField) (string, bool) {
	t := r.expr(f.typ)
	if f.quoted && isScalar(f.typ) {
		t.text = "string"
	}
	optional := f.viaPointer
	switch {
	case f.omitZero:
		optional = true
		if isNilable(f.typ) {
			t.null = false
		}
	case f.omitEmpty && omitsWhenEmpty(f.typ):
		optional = true
		t.null = false
	}
	return t.String(), optional
}

// omitsWhenEmpty: omitempty drops false, 0, "", nil pointers and interfaces, and
// empty slices, maps and arrays; it never drops a struct.
func omitsWhenEmpty(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Struct:
		return false
	case *types.Array:
		return u.Len() == 0
	}
	return true
}

func isNilable(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Slice, *types.Map, *types.Interface:
		return true
	}
	return false
}

// isScalar reports the field types the `,string` option applies to (after one pointer).
func isScalar(t types.Type) bool {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&(types.IsBoolean|types.IsNumeric|types.IsString) != 0
}

func quoteKey(name string) string {
	for i, c := range name {
		ident := c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9')
		if !ident {
			return "'" + strings.ReplaceAll(name, "'", `\'`) + "'"
		}
	}
	if name == "" {
		return "''"
	}
	return name
}

// visibleFields applies encoding/json's rules: embedded structs without a name
// promote their fields; among keys of the same name the shallowest wins, then
// the tagged one; a remaining tie hides the key. Order is declaration order.
func visibleFields(st *types.Struct) []jsonField {
	var all []jsonField
	collectFields(st, 0, false, map[*types.Struct]bool{}, &all)
	best := map[string][]jsonField{}
	for _, f := range all {
		cur := best[f.name]
		switch {
		case len(cur) == 0 || f.depth < cur[0].depth:
			best[f.name] = []jsonField{f}
		case f.depth == cur[0].depth:
			best[f.name] = append(cur, f)
		}
	}
	var out []jsonField
	for _, f := range all {
		if winner, ok := dominant(best[f.name]); ok && winner == f {
			out = append(out, f)
		}
	}
	return out
}

func dominant(fields []jsonField) (jsonField, bool) {
	if len(fields) == 1 {
		return fields[0], true
	}
	var tagged []jsonField
	for _, f := range fields {
		if f.tagged {
			tagged = append(tagged, f)
		}
	}
	if len(tagged) == 1 {
		return tagged[0], true
	}
	return jsonField{}, false
}

func collectFields(st *types.Struct, depth int, viaPointer bool, seen map[*types.Struct]bool, out *[]jsonField) {
	if seen[st] {
		return
	}
	seen[st] = true
	defer delete(seen, st)
	for i := 0; i < st.NumFields(); i++ {
		v := st.Field(i)
		tag, opts, hasTag := strings.Cut(reflect.StructTag(st.Tag(i)).Get("json"), ",")
		if tag == "-" && !hasTag {
			continue
		}
		if v.Embedded() && tag == "" {
			if inner, ptr := embeddedStruct(v.Type()); inner != nil {
				collectFields(inner, depth+1, viaPointer || ptr, seen, out)
				continue
			}
		}
		if !v.Exported() {
			continue
		}
		name := tag
		if name == "" {
			name = v.Name()
		}
		*out = append(*out, jsonField{
			name: name, typ: v.Type(), depth: depth, tagged: tag != "", viaPointer: viaPointer,
			omitEmpty: hasOption(opts, "omitempty"), omitZero: hasOption(opts, "omitzero"), quoted: hasOption(opts, "string"),
		})
	}
}

// embeddedStruct is the struct an embedded field promotes, and whether it is
// reached through a pointer (a nil pointer hides all its keys).
func embeddedStruct(t types.Type) (*types.Struct, bool) {
	ptr := false
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t, ptr = p.Elem(), true
	}
	if _, isNamed := types.Unalias(t).(*types.Named); isNamed && (implements(t, "MarshalJSON") || implements(t, "MarshalText")) {
		return nil, false
	}
	st, _ := t.Underlying().(*types.Struct)
	return st, ptr
}

func hasOption(opts, name string) bool {
	for _, o := range strings.Split(opts, ",") {
		if o == name {
			return true
		}
	}
	return false
}
