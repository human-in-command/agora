package webcontract

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// fakeStd stands in for the standard-library packages the fixtures import: the
// renderer only reads their paths, names and method sets.
var fakeStd = map[string]string{
	"net/http": `package http
type ResponseWriter interface{ Write([]byte) (int, error) }
type Request struct{}
type ServeMux struct{}
func (m *ServeMux) HandleFunc(pattern string, h func(ResponseWriter, *Request)) {}
func (m *ServeMux) Handle(pattern string, h any) {}
`,
	"time": `package time
type Time struct{ wall uint64 }
func (Time) MarshalJSON() ([]byte, error) { return nil, nil }
`,
}

type fakeImporter struct {
	fset *token.FileSet
	done map[string]*types.Package
}

func (f *fakeImporter) Import(path string) (*types.Package, error) {
	if p, ok := f.done[path]; ok {
		return p, nil
	}
	src, ok := fakeStd[path]
	if !ok {
		return nil, fmt.Errorf("no fake package %s", path)
	}
	file, err := parser.ParseFile(f.fset, path+".go", src, 0)
	if err != nil {
		return nil, err
	}
	pkg, err := (&types.Config{Importer: f}).Check(path, f.fset, []*ast.File{file}, nil)
	if err != nil {
		return nil, err
	}
	f.done[path] = pkg
	return pkg, nil
}

// fixture type-checks one source file as package odea/fixture/api.
func fixture(t *testing.T, src string) *Package {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "api.go", src, 0)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	pkg, err := Check("odea/fixture/api", fset, []*ast.File{file}, &fakeImporter{fset: fset, done: map[string]*types.Package{}})
	if err != nil {
		t.Fatalf("check fixture: %v", err)
	}
	return pkg
}

const routesFixture = `package api
import "net/http"
type Router struct{ mux *http.ServeMux }
type thing struct{ ID int64 ` + "`json:\"id\"`" + ` }
type other struct{ Name string ` + "`json:\"name\"`" + ` }
type errorBody struct{ Error string ` + "`json:\"error\"`" + ` }
func WriteJSON(w http.ResponseWriter, status int, payload any) {}
func WriteError(w http.ResponseWriter, err error) { WriteJSON(w, 500, errorBody{}) }
func writeOK(w http.ResponseWriter, payload any) { WriteJSON(w, http200, payload) }
const http200 = 200
func (rt *Router) routes() {
	rt.mux.HandleFunc("GET /api/v3/things", rt.list)
	rt.mux.HandleFunc("GET /healthz", rt.list)
	rt.mux.HandleFunc("GET /api/v3/file", rt.file)
	for _, prefix := range []string{"/api/v3/a", "/api/v3/b"} {
		rt.mux.HandleFunc("POST "+prefix+"/{id}", rt.create)
	}
}
func (rt *Router) list(w http.ResponseWriter, r *http.Request) {
	if r == nil {
		WriteError(w, nil)
		return
	}
	WriteJSON(w, 400, errorBody{})
	writeOK(w, []thing{})
}
func (rt *Router) create(w http.ResponseWriter, r *http.Request) {
	if r == nil {
		WriteJSON(w, 201, thing{})
		return
	}
	rt.answer(w)
}
func (rt *Router) answer(w http.ResponseWriter) { WriteJSON(w, 200, &other{}) }
func (rt *Router) file(w http.ResponseWriter, r *http.Request) { w.Write(nil) }
`

func TestRoutesFollowRegistrationsToTheirSuccessTypes(t *testing.T) {
	routes, err := Routes(fixture(t, routesFixture), "/api/v3")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range routes {
		names := make([]string, 0, len(r.Types))
		for _, typ := range r.Types {
			names = append(names, types.TypeString(typ, (*types.Package).Name))
		}
		got[r.Pattern] = strings.Join(names, " | ")
	}
	want := map[string]string{
		"GET /api/v3/things":  "[]api.thing",
		"GET /api/v3/file":    "",
		"POST /api/v3/a/{id}": "*api.other | api.thing",
		"POST /api/v3/b/{id}": "*api.other | api.thing",
	}
	if len(got) != len(want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	for pattern, types := range want {
		if got[pattern] != types {
			t.Errorf("%s writes %q, want %q", pattern, got[pattern], types)
		}
	}
}

func TestRoutesRefuseAPatternTheyCannotCompute(t *testing.T) {
	src := `package api
import "net/http"
type Router struct{ mux *http.ServeMux }
func (rt *Router) routes(p string) { rt.mux.HandleFunc("GET "+p, nil) }
`
	if _, err := Routes(fixture(t, src), "/api/v3"); err == nil || !strings.Contains(err.Error(), "not computable") {
		t.Fatalf("err = %v, want a pattern not computable", err)
	}
}

// generate renders the fixture route GET /api/v3/x, which writes reply{}.
func generate(t *testing.T, decls string) (string, error) {
	t.Helper()
	src := `package api
import (
	"net/http"
	"time"
)
var _ time.Time
type Router struct{ mux *http.ServeMux }
func WriteJSON(w http.ResponseWriter, status int, payload any) {}
func (rt *Router) routes() { rt.mux.HandleFunc("GET /api/v3/x", rt.x) }
func (rt *Router) x(w http.ResponseWriter, r *http.Request) { WriteJSON(w, 200, reply{}) }
` + decls
	return Generate(fixture(t, src), "/api/v3")
}

func TestGenerateFollowsEncodingJSONRules(t *testing.T) {
	out, err := generate(t, "type reply struct {\n"+
		"\tPlain    string            `json:\"plain\"`\n"+
		"\tPtr      *int              `json:\"ptr\"`\n"+
		"\tList     []string          `json:\"list\"`\n"+
		"\tBytes    []byte            `json:\"bytes\"`\n"+
		"\tTuple    [2]float64        `json:\"tuple\"`\n"+
		"\tDict     map[string]bool   `json:\"dict\"`\n"+
		"\tWhen     time.Time         `json:\"when\"`\n"+
		"\tGone     *string           `json:\"gone,omitempty\"`\n"+
		"\tEmpty    []int             `json:\"empty,omitempty\"`\n"+
		"\tZero     *int              `json:\"zero,omitzero\"`\n"+
		"\tQuoted   int64             `json:\"quoted,string\"`\n"+
		"\tLoose    any               `json:\"loose\"`\n"+
		"\tSkipped  int               `json:\"-\"`\n"+
		"\thidden   int\n"+
		"\tNoTag    bool\n"+
		"\tbase\n"+
		"\t*maybe\n"+
		"}\n"+
		"type base struct{ Inner int `json:\"inner\"` }\n"+
		"type maybe struct{ Late int `json:\"late\"` }\n")
	if err != nil {
		t.Fatal(err)
	}
	want := `export interface Reply {
  plain: string;
  ptr: number | null;
  list: string[] | null;
  bytes: string | null;
  tuple: [number, number];
  dict: Record<string, boolean> | null;
  when: string;
  gone?: string;
  empty?: number[];
  zero?: number;
  quoted: string;
  loose: Untyped;
  NoTag: boolean;
  inner: number;
  late?: number;
}`
	if !strings.Contains(out, want) {
		t.Fatalf("generated:\n%s\nwant it to contain:\n%s", out, want)
	}
	if !strings.Contains(out, "  'GET /api/v3/x': Reply;\n") {
		t.Fatalf("route table misses GET /api/v3/x:\n%s", out)
	}
}

func TestGenerateNamesClosedListsAndSealedUnions(t *testing.T) {
	out, err := generate(t, "type reply struct {\n"+
		"\tState state   `json:\"state\"`\n"+
		"\tItems []entry `json:\"items\"`\n"+
		"}\n"+
		"type state string\n"+
		"const (\n\tstateOpen state = \"open\"\n\tstateDone state = \"done\"\n)\n"+
		"type entry interface{ isEntry() }\n"+
		"type full struct{ ID int `json:\"id\"` }\n"+
		"type short struct{ N int `json:\"n\"` }\n"+
		"func (full) isEntry()  {}\n"+
		"func (short) isEntry() {}\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"export type State = 'done' | 'open';",
		"export type Entry = Full | Short;",
		"  items: Entry[] | null;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("generated file misses %q:\n%s", want, out)
		}
	}
}

func TestGenerateRequiresADeclaredShapeForACustomMarshaler(t *testing.T) {
	custom := "type reply struct{ V odd `json:\"v\"` }\n" +
		"type odd struct{}\n" +
		"func (odd) MarshalJSON() ([]byte, error) { return nil, nil }\n"
	if _, err := generate(t, custom); err == nil || !strings.Contains(err.Error(), declareMethod) {
		t.Fatalf("err = %v, want a request to declare %s", err, declareMethod)
	}
	out, err := generate(t, custom+"func (odd) WebContractType() string { return \"string | null\" }\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "  v: string | null;") {
		t.Fatalf("declared shape not used:\n%s", out)
	}
}

func TestGenerateIsStableAndSorted(t *testing.T) {
	decls := "type reply struct{ B b `json:\"b\"`; A a `json:\"a\"` }\n" +
		"type b struct{ X int `json:\"x\"` }\n" +
		"type a struct{ Y int `json:\"y\"` }\n"
	first, err := generate(t, decls)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := generate(t, decls)
	if first != second {
		t.Fatal("two runs on the same types differ")
	}
	if strings.Index(first, "export interface A ") > strings.Index(first, "export interface B ") {
		t.Fatalf("declarations are not sorted by name:\n%s", first)
	}
}
