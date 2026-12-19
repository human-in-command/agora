package webcontract

import (
	"strings"
	"testing"
)

const compareFixture = `package api
import "net/http"
type Router struct{ mux *http.ServeMux }
type child struct{ Label string ` + "`json:\"label\"`" + ` }
type thing struct {
	ID    int64   ` + "`json:\"id\"`" + `
	Name  *string ` + "`json:\"name\"`" + `
	Tags  []string ` + "`json:\"tags,omitempty\"`" + `
	Child child   ` + "`json:\"child\"`" + `
	Extra string  ` + "`json:\"extra\"`" + `
}
func WriteJSON(w http.ResponseWriter, status int, payload any) {}
func (rt *Router) routes() {
	rt.mux.HandleFunc("GET /api/v3/things/{id}", rt.get)
	rt.mux.HandleFunc("GET /api/v3/new", rt.get)
	rt.mux.HandleFunc("GET /api/v3/file", rt.file)
}
func (rt *Router) get(w http.ResponseWriter, r *http.Request) { WriteJSON(w, 200, thing{}) }
func (rt *Router) file(w http.ResponseWriter, r *http.Request) { w.Write(nil) }
`

const compareSpec = `
paths:
  /api/v3/things/{thing_id}:
    get:
      responses:
        '200':
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Thing'}
  /api/v3/gone:
    get:
      responses: {}
  /api/v3/file:
    get:
      responses: {}
components:
  schemas:
    Thing:
      type: object
      required: [id, name, tags, child]
      properties:
        id: {type: integer}
        name: {type: string}
        tags: {type: array, items: {type: string}}
        child: {$ref: '#/components/schemas/Child'}
        stale: {type: string}
    Child:
      type: object
      properties:
        label: {type: integer}
`

func TestCompareListsEachDifferenceBetweenTheCodeAndTheSpec(t *testing.T) {
	spec, err := ReadSpec([]byte(compareSpec))
	if err != nil {
		t.Fatal(err)
	}
	report, err := Compare(fixture(t, compareFixture), "/api/v3", spec)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"GET /api/v3/things/{id} $.child.label: type differs (code string, spec number)",
		"GET /api/v3/things/{id} $.child: spec lists no required keys, the code requires some",
		"GET /api/v3/things/{id} $.extra: field missing from spec",
		"GET /api/v3/things/{id} $.name: nullable in code, not in spec",
		"GET /api/v3/things/{id} $.stale: field missing from code",
		"GET /api/v3/things/{id} $.tags: optional in code, required in spec",
		"route missing from code: GET /api/v3/gone",
		"route missing from spec: GET /api/v3/new",
	}
	if strings.Join(report.Differences, "\n") != strings.Join(want, "\n") {
		t.Errorf("differences:\n%s\nwant:\n%s", strings.Join(report.Differences, "\n"), strings.Join(want, "\n"))
	}
	if got := strings.Join(report.Untypable, ","); got != "GET /api/v3/file" {
		t.Errorf("untypable = %q", got)
	}
}

func TestReadSpecCountsTransitionalAliasesAsDocumentedRoutes(t *testing.T) {
	spec, err := ReadSpec([]byte(`
paths:
  /api/v3/projects/{repo_id}:
    get: {responses: {}}
x-odea-transitional-aliases:
- {method: GET, alias: '/api/v3/repositories/{repo_id}', canonical: '/api/v3/projects/{repo_id}'}
- {method: GET, alias: '/api/v3/projects/{id}', canonical: '/api/v3/projects/{repo_id}'}
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(spec.ops) != 2 {
		t.Fatalf("ops = %d, want 2 (an alias never replaces a documented operation)", len(spec.ops))
	}
	if _, ok := spec.ops["GET /api/v3/repositories/{}"]; !ok {
		t.Error("the alias is not a documented route")
	}
}
