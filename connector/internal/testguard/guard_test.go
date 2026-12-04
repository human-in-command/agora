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
	"os/exec":           {"Command": "lance un processus", "CommandContext": "lance un processus", "LookPath": "cherche un binaire à lancer"},
	"os":                {"StartProcess": "lance un processus", "Executable": "relance le binaire de test", "Args": "relance le binaire de test"},
	"syscall":           {"ForkExec": "lance un processus", "Exec": "relance un binaire", "StartProcess": "lance un processus"},
	"net/http/httptest": {"NewServer": "démarre un serveur", "NewTLSServer": "démarre un serveur", "NewUnstartedServer": "démarre un serveur"},
	"net":               {"Listen": "démarre un serveur", "ListenTCP": "démarre un serveur", "ListenUnix": "démarre un serveur", "ListenPacket": "démarre un serveur", "Dial": "ouvre une connexion réelle"},
	"net/http":          {"ListenAndServe": "démarre un serveur", "Serve": "démarre un serveur"},
	"time":              {"Sleep": "dort pour de vrai", "NewTimer": "attend un minuteur réel", "NewTicker": "attend un minuteur réel", "Tick": "attend un minuteur réel", "AfterFunc": "attend un minuteur réel"},
}

// script: an executable written by the test, which the code will run.
const script = "#" + "!/"

func TestNoTestStartsServerProcessOrWait(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("racine du module introuvable : %v", err)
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
		t.Fatalf("seulement %d fichiers de test lus sous %s : la garde ne voit pas le module", nb, root)
	}
	if len(faults) > 0 {
		t.Errorf("%d motif(s) interdit(s) dans les tests Go.\n"+
			"Règle (README « Tests ») : un test est unitaire et quasi instantané, "+
			"ni processus, ni serveur, ni attente réelle. Un test qui le fait n'est ni ajouté ni adapté : on le supprime.\n  %s",
			len(faults), strings.Join(faults, "\n  "))
	}
}

func read(t *testing.T, p, rel string) []string {
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, p, nil, 0)
	if err != nil {
		t.Fatalf("%s : %v", rel, err)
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
				faults = append(faults, fset.Position(v.Pos()).String()[len(p)-len(rel):]+" : "+id.Name+"."+v.Sel.Name+" "+pattern)
			}
		case *ast.BasicLit:
			if v.Kind == token.STRING && strings.Contains(v.Value, script) {
				faults = append(faults, fset.Position(v.Pos()).String()[len(p)-len(rel):]+" : script exécutable écrit pour être lancé")
			}
		}
		return true
	})
	return faults
}
