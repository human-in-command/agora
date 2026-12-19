package testguard

// The test rule applies to Go too. A test is a unit test and nearly
// instantaneous: it starts no process, starts no server, and does not really
// sleep. A test that does is neither added nor adapted: it is deleted
// (README, "Tests").
//
// This guard reads every `_test.go` of the `connector/` module and fails on
// these patterns, called through the package they really import.
// `time.After` stays allowed: used as a safety net in a `select`, it does
// not make a successful test wait.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// forbidden: import path → functions that start a process, start a server or
// really wait.
var forbidden = map[string]map[string]string{
	"os/exec":           {"Command": "starts a process", "CommandContext": "starts a process", "LookPath": "looks up an executable to run"},
	"os":                {"StartProcess": "starts a process", "Executable": "restarts the test binary", "Args": "restarts the test binary"},
	"syscall":           {"ForkExec": "starts a process", "Exec": "restarts a binary", "StartProcess": "starts a process"},
	"net/http/httptest": {"NewServer": "starts a server", "NewTLSServer": "starts a server", "NewUnstartedServer": "starts a server"},
	"net":               {"Listen": "starts a server", "ListenTCP": "starts a server", "ListenUnix": "starts a server", "ListenPacket": "starts a server", "Dial": "opens a real connection"},
	"net/http":          {"ListenAndServe": "starts a server", "Serve": "starts a server"},
	"time":              {"Sleep": "sleeps in real time", "NewTimer": "waits for a real timer", "NewTicker": "waits for a real timer", "Tick": "waits for a real timer", "AfterFunc": "waits for a real timer"},
}

// script: an executable written by the test, which the code will run.
const script = "#" + "!/"

func TestNoTestStartsServerProcessOrWait(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("cannot find the module root: %v", err)
	}
	self, _ := filepath.Abs("guard_test.go")
	var faults []string
	nb := 0
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) && p != root {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, "_test.go") || p == self {
			return nil
		}
		nb++
		rel, _ := filepath.Rel(root, p)
		faults = append(faults, read(t, p, rel)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if nb < 50 {
		t.Fatalf("read only %d test files under %s: the guard cannot see the whole module", nb, root)
	}
	if len(faults) > 0 {
		t.Errorf("Found %d forbidden pattern(s) in Go tests.\n"+
			"Rule (README, “Tests”): unit tests must be nearly instantaneous. "+
			"Do not start processes or servers or wait in real time. Remove tests that do.\n  %s",
			len(faults), strings.Join(faults, "\n  "))
	}
}

func read(t *testing.T, p, rel string) []string {
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, p, nil, 0)
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	names := map[string]string{} // local name → import path
	for _, im := range af.Imports {
		path, _ := strconv.Unquote(im.Path.Value)
		name := path[strings.LastIndex(path, "/")+1:]
		if im.Name != nil {
			name = im.Name.Name
		}
		names[name] = path
	}
	var faults []string
	ast.Inspect(af, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.SelectorExpr:
			id, ok := v.X.(*ast.Ident)
			if !ok || id.Obj != nil {
				return true
			}
			if pattern, ok := forbidden[names[id.Name]][v.Sel.Name]; ok {
				faults = append(faults, fset.Position(v.Pos()).String()[len(p)-len(rel):]+": "+id.Name+"."+v.Sel.Name+" "+pattern)
			}
		case *ast.BasicLit:
			if v.Kind == token.STRING && strings.Contains(v.Value, script) {
				faults = append(faults, fset.Position(v.Pos()).String()[len(p)-len(rel):]+": writes an executable script to run")
			}
		}
		return true
	})
	return faults
}
