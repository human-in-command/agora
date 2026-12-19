package webcontract

import (
	"fmt"
	"go/types"
	"sort"
	"strings"
)

// untyped is the TypeScript name of a value that has no Go type yet (any,
// map[string]any, json.RawMessage): equivalent to any, counted by a ceiling.
const untyped = "Untyped"

// declareMethod is the method a type with its own MarshalJSON uses to declare
// its TypeScript shape: `func (T) WebContractType() string { return "string | null" }`.
const declareMethod = "WebContractType"

// stdShapes are the standard-library types that marshal themselves; they cannot
// carry a declaration method, so their JSON shape is stated here.
var stdShapes = map[string]tsType{
	"time.Time":                    {text: "string"},
	"encoding/json.RawMessage":     {text: untyped},
	"encoding/json/jsontext.Value": {text: untyped},
	"encoding/json.Number":         {text: "number"},
}

// tsType is a rendered TypeScript type; null says the Go value may encode as null.
type tsType struct {
	text string
	null bool
}

func (t tsType) String() string {
	if t.null && t.text != untyped {
		return t.text + " | null"
	}
	return t.text
}

// elem renders t as an array element or union member, in parentheses when needed.
func (t tsType) elem() string {
	s := t.String()
	if strings.Contains(s, "|") {
		return "(" + s + ")"
	}
	return s
}

// Renderer turns Go types into TypeScript declarations.
type Renderer struct {
	target   *types.Package
	declared func(fn *types.Func) (string, bool)
	decls    map[string]string
	owners   map[string]string
	errs     []string
}

// NewRenderer renders types for the target package. declared returns the
// constant a WebContractType method returns, when its body is readable.
func NewRenderer(target *types.Package, declared func(fn *types.Func) (string, bool)) *Renderer {
	return &Renderer{target: target, declared: declared, decls: map[string]string{}, owners: map[string]string{}}
}

// Type renders t as a TypeScript type expression, declaring the named types it uses.
func (r *Renderer) Type(t types.Type) string { return r.expr(t).String() }

// union renders the types a route may write, null last when one of them is nullable.
func (r *Renderer) union(ts []types.Type) string {
	u := tsType{}
	members := make([]string, 0, len(ts))
	for _, t := range ts {
		m := r.expr(t)
		u.null = u.null || m.null
		m.null = false
		members = append(members, m.elem())
	}
	u.text = strings.Join(members, " | ")
	if len(members) == 1 {
		u.text = r.expr(ts[0]).text
	}
	return u.String()
}

// Err reports every type the renderer could not translate.
func (r *Renderer) Err() error {
	if len(r.errs) == 0 {
		return nil
	}
	unique := map[string]bool{}
	for _, e := range r.errs {
		unique[e] = true
	}
	lines := make([]string, 0, len(unique))
	for e := range unique {
		lines = append(lines, e)
	}
	sort.Strings(lines)
	return fmt.Errorf("unsupported response types:\n  %s", strings.Join(lines, "\n  "))
}

func (r *Renderer) fail(format string, args ...any) tsType {
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
	return tsType{text: untyped}
}

func (r *Renderer) expr(t types.Type) tsType {
	t = types.Unalias(t)
	if shape, ok := r.ownShape(t); ok {
		return shape
	}
	switch x := t.(type) {
	case *types.Basic:
		return r.basic(x)
	case *types.Pointer:
		inner := r.expr(x.Elem())
		return tsType{text: inner.text, null: true}
	case *types.Slice:
		if b, ok := types.Unalias(x.Elem()).(*types.Basic); ok && b.Kind() == types.Byte {
			return tsType{text: "string", null: true}
		}
		return tsType{text: r.expr(x.Elem()).elem() + "[]", null: true}
	case *types.Array:
		return r.array(x)
	case *types.Map:
		return r.mapType(x)
	case *types.Struct:
		return tsType{text: r.object(x, false)}
	case *types.Interface:
		return tsType{text: untyped}
	case *types.Named:
		return r.named(x)
	}
	return r.fail("%s: no JSON encoding", t)
}

func (r *Renderer) basic(b *types.Basic) tsType {
	switch {
	case b.Info()&types.IsBoolean != 0:
		return tsType{text: "boolean"}
	case b.Info()&types.IsString != 0:
		return tsType{text: "string"}
	case b.Info()&types.IsNumeric != 0 && b.Info()&types.IsComplex == 0:
		return tsType{text: "number"}
	}
	return r.fail("%s: no JSON encoding", b)
}

func (r *Renderer) array(a *types.Array) tsType {
	el := r.expr(a.Elem()).elem()
	if a.Len() > 8 {
		return tsType{text: el + "[]"}
	}
	parts := make([]string, a.Len())
	for i := range parts {
		parts[i] = el
	}
	return tsType{text: "[" + strings.Join(parts, ", ") + "]"}
}

func (r *Renderer) mapType(m *types.Map) tsType {
	key := types.Unalias(m.Key())
	b, isBasic := key.Underlying().(*types.Basic)
	textKey := implements(key, "MarshalText")
	if !textKey && (!isBasic || b.Info()&(types.IsString|types.IsInteger) == 0) {
		return r.fail("%s: map key cannot encode as a JSON object key", m)
	}
	return tsType{text: "Record<string, " + r.expr(m.Elem()).String() + ">", null: true}
}

// ownShape handles a type that marshals itself: a standard-library type with a
// known shape, a declared WebContractType, or a text marshaler (a JSON string).
func (r *Renderer) ownShape(t types.Type) (tsType, bool) {
	named, ok := t.(*types.Named)
	if !ok {
		return tsType{}, false
	}
	if named.Obj().Pkg() != nil {
		if shape, known := stdShapes[named.Obj().Pkg().Path()+"."+named.Obj().Name()]; known {
			return shape, true
		}
	}
	if fn := method(named, declareMethod); fn != nil {
		if text, ok := r.declared(fn); ok {
			return tsType{text: text}, true
		}
		return r.fail("%s.%s must return a constant string", named, declareMethod), true
	}
	if implements(named, "MarshalJSON") {
		return r.fail("%s has its own MarshalJSON: declare its TypeScript shape with a %s() string method returning a constant", named, declareMethod), true
	}
	if implements(named, "MarshalText") {
		return tsType{text: "string"}, true
	}
	return tsType{}, false
}

// method finds a method of T or *T by name.
func method(t types.Type, name string) *types.Func {
	obj, _, _ := types.LookupFieldOrMethod(types.NewPointer(t), true, nil, name)
	fn, _ := obj.(*types.Func)
	return fn
}

func implements(t types.Type, name string) bool { return method(t, name) != nil }

func (r *Renderer) named(n *types.Named) tsType {
	switch u := n.Underlying().(type) {
	case *types.Struct:
		name := r.claim(n)
		if _, done := r.decls[name]; !done {
			r.decls[name] = "" // reserves the name before the fields, for recursive types
			r.decls[name] = "export interface " + name + " " + r.object(u, true) + "\n"
		}
		return tsType{text: name}
	case *types.Basic:
		if values := closedValues(n); len(values) > 0 && u.Info()&types.IsString != 0 {
			name := r.claim(n)
			r.decls[name] = "export type " + name + " = " + strings.Join(values, " | ") + ";\n"
			return tsType{text: name}
		}
	case *types.Interface:
		if members := r.sealedMembers(n, u); members != nil {
			name := r.claim(n)
			r.decls[name] = "export type " + name + " = " + strings.Join(members, " | ") + ";\n"
			return tsType{text: name}
		}
		return tsType{text: untyped}
	}
	return r.expr(n.Underlying())
}

// claim returns the TypeScript name of a named Go type: its name with an upper
// first letter, prefixed by its package name outside the target package.
func (r *Renderer) claim(n *types.Named) string {
	obj := n.Obj()
	name := upperFirst(obj.Name())
	if obj.Pkg() != nil && obj.Pkg() != r.target {
		name = upperFirst(obj.Pkg().Name()) + name
	}
	for i := 0; i < n.TypeArgs().Len(); i++ {
		arg, ok := types.Unalias(n.TypeArgs().At(i)).(*types.Named)
		if !ok {
			r.fail("%s: a generic type argument must be a named type", n)
			continue
		}
		name += "Of" + r.claim(arg)
	}
	key := types.TypeString(n, nil)
	if owner, taken := r.owners[name]; taken && owner != key {
		r.fail("%s and %s both render as %s", owner, key, name)
	}
	r.owners[name] = key
	return name
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// closedValues lists, quoted and sorted, the constants declared with exactly the
// type n in its package: the closed list of its values.
func closedValues(n *types.Named) []string {
	pkg := n.Obj().Pkg()
	if pkg == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, name := range pkg.Scope().Names() {
		c, ok := pkg.Scope().Lookup(name).(*types.Const)
		if ok && types.Identical(c.Type(), n) {
			seen[c.Val().ExactString()] = true
		}
	}
	values := make([]string, 0, len(seen))
	for v := range seen {
		values = append(values, "'"+strings.ReplaceAll(strings.Trim(v, `"`), "'", `\'`)+"'")
	}
	sort.Strings(values)
	return values
}

// sealedMembers lists the types of n's package that implement an interface with
// an unexported method (only that package can implement it): the closed list of
// what a field of that interface type holds. nil when the interface is open.
func (r *Renderer) sealedMembers(n *types.Named, iface *types.Interface) []string {
	sealed := false
	for i := 0; i < iface.NumMethods(); i++ {
		sealed = sealed || !iface.Method(i).Exported()
	}
	pkg := n.Obj().Pkg()
	if !sealed || pkg == nil {
		return nil
	}
	members := []string{}
	for _, name := range pkg.Scope().Names() {
		tn, ok := pkg.Scope().Lookup(name).(*types.TypeName)
		if !ok || tn.IsAlias() || types.IsInterface(tn.Type()) {
			continue
		}
		if types.Implements(types.NewPointer(tn.Type()), iface) {
			members = append(members, r.expr(tn.Type()).elem())
		}
	}
	if len(members) == 0 {
		r.fail("%s: sealed interface without implementation", n)
		return nil
	}
	sort.Strings(members)
	return members
}
